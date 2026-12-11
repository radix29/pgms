package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
)

// Connection management: gossms's app_connections.go at 765e0891e2a3, the
// Object Explorer connections only (query panels and the Activity Monitor
// bring their own dials with P9 and P11).

// connectServer dials opts in the background and passes the outcome to done
// on the UI goroutine before acting on it. done may be nil; it reports
// whether the caller still wants the attempt.
//
// Cancelling ctx aborts the dial (the Connect dialog's Cancel does, then
// answers false). A cancelled attempt that connected anyway is closed rather
// than added to Object Explorer.
func (a *App) connectServer(ctx context.Context, opts config.Connection, done func(err error) bool) {
	target := connectTarget(opts)
	a.setStatus(fmt.Sprintf("Connecting to %s...", target))

	a.safego("connecting to the server", func() {
		sc, err := db.Connect(ctx, opts, db.RoleExplorer)
		a.postAndWake(func() {
			wanted := true
			if done != nil {
				wanted = done(err)
			}
			switch {
			case err != nil && !wanted && errors.Is(err, context.Canceled):
				a.setStatus(fmt.Sprintf("Cancelled connecting to %s", target))
			case err != nil:
				a.reportConnectError(target, err, wanted)
			case !wanted:
				// Nothing else references sc: close it so a cancelled attempt
				// does not leak a session.
				sc.Close()
				a.setStatus(fmt.Sprintf("Cancelled connecting to %s", target))
			default:
				a.connections = append(a.connections, sc)
				// Expanded immediately, as SSMS opens a new connection.
				a.explorer.ExpandNode(a.addServerRoot(sc))
				a.setStatus("Connected to " + sc.Label())
				a.rememberConnection(opts)
				a.connectStartupPanel(sc)
			}
		})
	})
}

// addServerRoot adds sc's root to Object Explorer, showing the explorer first
// if its [x] hid it: otherwise a connect lands in a tree nobody can see.
func (a *App) addServerRoot(sc *db.ServerConn) *explorerNode {
	a.showExplorer()
	return a.explorer.AddRoot(sc)
}

// connectTarget names opts in a status message: the host, or the service,
// or libpq's default.
func connectTarget(opts config.Connection) string {
	switch {
	case opts.Host != "":
		return opts.Host
	case opts.Service != "":
		return "service " + opts.Service
	}
	return "the default server"
}

// reportConnectError puts a failed dial on the status bar and, when the
// attempt is still wanted, in an alert.
func (a *App) reportConnectError(target string, err error, wanted bool) {
	cause := err.Error()
	a.setStatus(fmt.Sprintf("Connection error [%s]: %s", target, firstErrorLine(cause)))
	if strings.Contains(cause, "\n") {
		// The status bar has one line; the log and status history keep the rest.
		a.logStatus("connect to %s: %s", target, cause)
	}
	if wanted {
		a.alertDialog().ShowAlert("Connection Error",
			fmt.Sprintf("Could not connect to %s: %s", target, cause))
	}
}

// rememberConnection saves a connection the Connect dialog just made for its
// History pane (auto-named, most recent first, capped at
// config.MaxSavedConnections).
func (a *App) rememberConnection(opts config.Connection) {
	a.cfg.AddOrUpdate(opts)
	a.saveConfig(func(err error) {
		if err != nil {
			a.logStatus("save config: %v", err)
		}
	})
}

// firstErrorLine is an error's first non-blank line, for the one-row status
// bar.
func firstErrorLine(msg string) string {
	for line := range strings.Lines(msg) {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return strings.TrimSpace(msg)
}

// disconnectActive runs File > Disconnect on the selected connection.
func (a *App) disconnectActive() {
	sc := a.selectedServerConn()
	if sc == nil {
		a.setStatus("Select a connected server in Object Explorer first")
		return
	}
	a.disconnect(sc)
}

// selectedServerConn is the connection owning the selected Object Explorer
// node, or nil.
func (a *App) selectedServerConn() *db.ServerConn {
	return a.explorer.selectedConn()
}

// activeServerConn is the selected node's connection, else the first open
// one, else nil: what a Tools item with no node of its own acts on.
func (a *App) activeServerConn() *db.ServerConn {
	if sc := a.selectedServerConn(); sc != nil {
		return sc
	}
	if len(a.connections) > 0 {
		return a.connections[0]
	}
	return nil
}

// connOrFirst is activeServerConn that reports a missing connection on the
// status bar: `sc := a.connOrFirst(); if sc == nil { return }`.
func (a *App) connOrFirst() *db.ServerConn {
	sc := a.activeServerConn()
	if sc == nil {
		a.setStatus(notConnectedMessage)
	}
	return sc
}

// connectForActivityMonitor opens the Activity Monitor's own connection
// (RoleActivityMonitor, so pg_stat_activity names it) and starts the
// collector. The panel owns and closes it; its reads every few seconds
// mustn't queue behind Object Explorer's work.
func (a *App) connectForActivityMonitor(am *ActivityMonitor, sc *db.ServerConn) {
	if am.connecting {
		return
	}
	am.connecting = true
	if a.panelHosted(am) {
		am.buildTools()
	}
	opts := sc.Opts
	// Scoped to sc for the duration of the dial only, exactly as
	// connectForQueryPanel is.
	parent := sc.Server.Context()
	a.safego("connecting Activity Monitor", func() {
		newConn, err := db.Connect(parent, opts, db.RoleActivityMonitor)
		a.postAndWake(func() {
			am.connecting = false
			if err != nil {
				// The collector will not start, so the header says why.
				am.act.status = "Connection failed: " + firstErrorLine(err.Error())
				if a.panelHosted(am) {
					am.buildTools()
				}
				return
			}
			if !a.panelHosted(am) {
				// Panel closed while connecting; close newConn here.
				newConn.Close()
				return
			}
			am.startCollector(newConn)
			am.buildTools()
		})
	})
}

// disconnect closes sc and removes it from the connection list and tree.
func (a *App) disconnect(sc *db.ServerConn) {
	sc.Close()
	if i := slices.Index(a.connections, sc); i >= 0 {
		a.connections = slices.Delete(a.connections, i, i+1)
	}
	// Before the tree drops the nodes: PurgeConn finds them by connection.
	a.detailBrowser.PurgeConn(sc)
	a.purgeCompletion(sc)
	a.explorer.RemoveRootByConn(sc)
	a.setStatus("Disconnected")
}

// closeConnections closes every Object Explorer connection, as the event
// loop ends: each pgmo.Server's Close ends its sessions on the server rather
// than leaving them to time out.
func (a *App) closeConnections() {
	for _, sc := range a.connections {
		sc.Close()
	}
	a.connections = nil
}
