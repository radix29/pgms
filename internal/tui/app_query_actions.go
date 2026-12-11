package tui

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/radix29/gokit/fileutil"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/format"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/dialogs"
)

// app_query_actions.go is what the Query menu, the toolbar and the footer do
// with query panels: open one, connect it, run, cancel, reconnect, save it
// to a file, and the open-transaction prompt that guards ending a session
// (gossms's app_panel_actions.go, app_query_actions.go and the query half of
// app_connections.go and app_panel_close.go, adapted).

// newQueryPanel opens a query panel on the selected Object Explorer
// connection and database (Ctrl+N, Query > New Query), unconnected when
// nothing is connected.
func (a *App) newQueryPanel() {
	sc, database := a.selectedConnTarget()
	a.openQueryWithText(sc, database, "")
}

// openQueryWithText opens a query panel holding text, with its own
// connection cloned from sc in database ("" for sc's own), or unconnected
// for a nil sc.
func (a *App) openQueryWithText(sc *db.ServerConn, database, text string) *QueryPanel {
	return a.openQueryWithTextThen(sc, database, text, nil)
}

// openQueryWithTextThen is openQueryWithText with onConnected run once the
// window's connection lands (connectForQueryPanel): a caller's status
// message set then is not overwritten by "Connected to …" (gossms
// 1613e24866d7, app_panel_actions.go).
func (a *App) openQueryWithTextThen(sc *db.ServerConn, database, text string, onConnected func()) *QueryPanel {
	a.queryPanelCnt++
	qp := NewQueryPanel(a, fmt.Sprintf("Query %d", a.queryPanelCnt))
	if text != "" {
		qp.editor.SetText(text)
	}
	a.panels.SetActiveIndex(a.panels.AddPanel(qp))
	a.focusPanels()
	if sc != nil {
		a.connectForQueryPanel(qp, sc, database, onConnected)
	}
	return qp
}

// selectedConnTarget is the connection and database a new query opens on:
// the selected node's, else the first open connection in its own database.
// nil sc when nothing is connected.
func (a *App) selectedConnTarget() (sc *db.ServerConn, database string) {
	if node := a.explorer.Selected(); node != nil {
		if c := resolveConn(node); isConnected(c) {
			return c, node.data.DBName
		}
	}
	for _, c := range a.connections {
		if c.IsOpen() {
			return c, ""
		}
	}
	return nil, ""
}

// connectForQueryPanel opens qp's own connection from sc's options: every
// query window has its own (db.RoleQuery, application_name "pgMS - Query"),
// outliving Object Explorer's, and on it the one session every run uses
// (query.Open, pgmo's Server.OpenSession). database, if set, is where the
// session is; PostgreSQL binds a connection to one database. Async:
// qp.conn stays as it was until the dial lands; onConnected, if set, runs
// once it has.
func (a *App) connectForQueryPanel(qp *QueryPanel, sc *db.ServerConn, database string, onConnected func()) {
	opts := sc.Opts
	if database != "" {
		opts.Database = database
	}
	// Scoped to sc, so disconnecting it aborts a dial still in flight —
	// unless sc is already closed (Reconnect hands in the panel's own,
	// just closed), when only the connect timeout bounds it.
	parent := context.Background()
	if sc.Server != nil && sc.Server.Context().Err() == nil {
		parent = sc.Server.Context()
	}
	profile := a.profileOf(sc.Opts)
	if profile == "" && sc == qp.conn {
		profile = qp.profile
	}
	a.dialQueryPanel(parent, qp, opts, profile, nil, onConnected)
}

// dialQueryPanel dials opts for qp in the background, then opens the
// session, replacing qp's previous connection once both are up. A failure
// leaves the previous one (closed or not) in place, so Reconnect can retry.
//
// done is the Connect dialog's, when it dials for qp
// (ConnectDialog.ShowForQueryPanel): told the outcome first, it reports
// whether the attempt is still wanted, and a failure it wants gets an alert
// as well as the status bar.
func (a *App) dialQueryPanel(ctx context.Context, qp *QueryPanel, opts config.Connection, profile string,
	done func(err error) bool, onConnected func()) {
	target := cmp.Or(profile, connectTarget(opts))
	qp.connectingTo, qp.connectingDB = target, opts.Database
	pins := slices.Clone(qp.pins)
	a.setStatus(fmt.Sprintf("Connecting to %s...", target))

	a.safego("connecting the query panel", func() {
		newConn, err := db.Connect(ctx, opts, db.RoleQuery)
		var sess *query.Session
		var state query.SessionState
		var pinFailures []string
		if err == nil {
			octx, cancel := context.WithTimeout(newConn.Server.Context(), childFetchTimeout)
			sess, state, err = query.Open(octx, newConn.Server, "")
			if err == nil && len(pins) > 0 {
				state.Settings, pinFailures = applyPins(octx, sess, pins, state.Settings)
			}
			cancel()
			if err != nil {
				newConn.Close()
				err = fmt.Errorf("open a session: %w", err)
			}
		}
		a.postAndWake(func() {
			qp.connectingTo, qp.connectingDB = "", ""
			wanted := true
			if done != nil {
				wanted = done(err)
			}
			if err != nil {
				a.reportConnectError(target, err, done != nil && wanted)
				return
			}
			if !wanted || !a.panelHosted(qp) {
				// Cancelled, or qp closed while connecting; nothing else
				// references them.
				a.safego("closing a query session", sess.Close)
				newConn.Close()
				if !wanted {
					a.setStatus(fmt.Sprintf("Cancelled connecting to %s", target))
				}
				return
			}
			if qp.conn != nil {
				qp.closeConnection()
			}
			qp.conn, qp.session, qp.profile = newConn, sess, profile
			qp.database, qp.pid, qp.tx, qp.settings = state.Database, state.PID, state.Tx, state.Settings
			a.setStatus(fmt.Sprintf("Connected to %s, database %s (PID %d)", target, state.Database, state.PID))
			if onConnected != nil {
				onConnected()
			}
			if len(pinFailures) > 0 {
				a.alertDialog().ShowAlert("Session Settings",
					"The new session did not take the toolbar's settings:\n"+strings.Join(pinFailures, "\n"))
			}
		})
	})
}

// panelHosted reports whether p is still one of App's panels: how an async
// operation holding a panel detects it closed while in flight.
func (a *App) panelHosted(p any) bool {
	for i := range a.panels.Count() {
		if any(a.panels.PanelAt(i)) == p {
			return true
		}
	}
	return false
}

// activeQueryPanel is the active panel as a *QueryPanel, or nil.
func (a *App) activeQueryPanel() *QueryPanel {
	qp, _ := a.panels.ActivePanel().(*QueryPanel)
	return qp
}

// withQueryPanel runs fn on the active query panel, or says there is none.
func (a *App) withQueryPanel(fn func(qp *QueryPanel)) {
	if qp := a.activeQueryPanel(); qp != nil {
		fn(qp)
		return
	}
	a.setStatus("No active query window")
}

func (a *App) executeActiveQuery() { a.withQueryPanel(func(qp *QueryPanel) { qp.Execute() }) }

// executeSelectedQuery runs the toolbar's Execute Selection.
func (a *App) executeSelectedQuery() {
	a.withQueryPanel(func(qp *QueryPanel) { qp.ExecuteSelection() })
}

// cancelExecutingQuery runs Query > Cancel Executing Query and the toolbar's
// Stop.
func (a *App) cancelExecutingQuery() {
	a.withQueryPanel(func(qp *QueryPanel) { qp.CancelExecution() })
}

// reconnectActiveQuery runs Query > Reconnect.
func (a *App) reconnectActiveQuery() {
	a.withQueryPanel(func(qp *QueryPanel) { qp.Reconnect() })
}

// refreshCompletionCache runs Query > Refresh IntelliSense Cache (Ctrl+R).
func (a *App) refreshCompletionCache() {
	a.withQueryPanel(func(qp *QueryPanel) { qp.refreshCompletionCache() })
}

// refreshCompletionCache re-reads the IntelliSense catalog of the panel's
// database.
func (p *QueryPanel) refreshCompletionCache() {
	if !isConnected(p.conn) {
		p.app.setStatus(p.notConnectedMessage())
		return
	}
	p.app.reloadCompletion(p.conn, p.database)
	p.app.setStatus("Refreshing IntelliSense for " + p.database + "...")
}

// saveQuery runs File > Save (saveAs=false) or File > Save As... (saveAs=true).
func (a *App) saveQuery(saveAs bool) {
	// A picture panel holds no editable text — its Save is the cell's
	// original bytes.
	if pp, ok := a.panels.ActivePanel().(*PicturePanel); ok {
		a.savePicturePanel(pp, saveAs)
		return
	}
	qp := a.activeQueryPanel()
	if qp == nil {
		a.setStatus("No active query to save")
		return
	}
	a.saveQueryPanel(qp, saveAs, nil)
}

// canSaveActivePanel gates File > Save / Save As...: a query panel saves its
// text, a picture panel its picture; nothing else has anything to write.
func (a *App) canSaveActivePanel() bool {
	if a.activeQueryPanel() != nil {
		return true
	}
	_, ok := a.panels.ActivePanel().(*PicturePanel)
	return ok
}

// saveQueryPanel saves qp — straight to qp.filePath when it has one and saveAs
// is false, otherwise via a path prompt — calling then only once the write
// succeeds, so requestClosePanel's panel closes only after the changes land.
func (a *App) saveQueryPanel(qp *QueryPanel, saveAs bool, then func()) {
	if !saveAs && qp.filePath != "" {
		if a.writeQueryFile(qp, qp.filePath) && then != nil {
			then()
		}
		return
	}
	initial := qp.filePath
	if initial == "" {
		// The panel's own extension, not always .sql: a JSON cell value
		// offered as query.sql would turn SQL on the save (writeQueryFile).
		initial = "query" + qp.lang.Ext()
	}
	title := "Save Query"
	if saveAs {
		title = "Save Query As"
	}
	a.fileDialog().ShowSave(title, initial, func(path string) {
		if a.writeQueryFile(qp, path) && then != nil {
			then()
		}
	})
}

// writeQueryFile writes qp's editor content to path, reporting whether it
// succeeded so callers can proceed only then.
//
// The bytes are re-encoded in whatever shape the panel's file was opened in; a
// panel never opened from a file writes LF-separated UTF-8, fileEnc/fileEOL's
// zero value. WriteAtomic for the same reason config.Save uses it: a plain
// os.WriteFile truncates first, so a full disk mid-write leaves the user with
// neither their script nor the file it replaced.
func (a *App) writeQueryFile(qp *QueryPanel, path string) bool {
	if err := fileutil.WriteAtomic(path, encodeTextFile(qp.editor.Text(), qp.fileEnc, qp.fileEOL), 0o644); err != nil {
		a.setStatus(fmt.Sprintf("Save failed: %v", err))
		return false
	}
	qp.filePath = path
	// Saved under a known extension, the panel becomes that kind of file — a
	// script saved as doc.json highlights (and formats) as JSON from now on.
	// Any other extension leaves the language alone.
	if l, ok := format.LanguageForExt(filepath.Ext(path)); ok && l != qp.lang {
		qp.setLanguage(l)
	}
	qp.markSaved()
	a.setStatus("Saved to " + path)
	return true
}

// queryReconnectable is Reconnect's Enabled: a panel that had a connection,
// idle.
func queryReconnectable(qp *QueryPanel) bool {
	return qp != nil && qp.conn != nil && !qp.executing && qp.connectingTo == ""
}

// queryMenu is the Query menu (gossms's, holding what P9.4 brings: plans
// are P12, Results To Text/File P9.5).
func (a *App) queryMenu() controls.Menu {
	anyPanel := func() bool { return a.activeQueryPanel() != nil }
	return controls.Menu{Label: "Query", Items: append(append([]controls.MenuItem{
		{Label: "New Query", Shortcut: "Ctrl+N", Action: a.newQueryPanel},
		{Divider: true},
		{Label: "Execute", Shortcut: "F5", Action: a.executeActiveQuery, Enabled: anyPanel},
		{Label: "Execute at Cursor", Shortcut: "Ctrl+Enter", Action: a.selectStatementAtCursor, Enabled: anyPanel},
		{Label: "Cancel Executing Query", Action: a.cancelExecutingQuery,
			Enabled: func() bool { qp := a.activeQueryPanel(); return qp != nil && qp.cancellable() }},
		{Label: "Reconnect", Action: a.reconnectActiveQuery,
			Enabled: func() bool { return queryReconnectable(a.activeQueryPanel()) }},
		{Divider: true},
	}, a.sessionMenuItems()...), []controls.MenuItem{
		{Divider: true},
		{Label: "Refresh IntelliSense Cache", Shortcut: "Ctrl+R", Action: a.refreshCompletionCache, Enabled: anyPanel},
		{Divider: true},
		a.resultsModeItem("Results To Text", ResultsModeText),
		a.resultsModeItem("Results To Grid", ResultsModeGrid),
		a.resultsModeItem("Results To File", ResultsModeFile),
	}...)}
}

// resultsModeItem is the Query menu's Results To item for mode, checked
// while it is the active query panel's.
func (a *App) resultsModeItem(label string, mode ResultsMode) controls.MenuItem {
	return controls.MenuItem{Label: label,
		Action:  func() { a.withQueryPanel(func(qp *QueryPanel) { qp.SetResultsMode(mode) }) },
		Enabled: func() bool { return a.activeQueryPanel() != nil },
		Checked: func() bool { qp := a.activeQueryPanel(); return qp != nil && qp.resultsMode == mode }}
}

// queryToolbar is the toolbar: gossms's buildToolbar's query buttons and
// Activity Monitor (P11.2); the plan toggles come with P12.
func (a *App) queryToolbar() []controls.ToolbarButton {
	anyPanel := func() bool { return a.activeQueryPanel() != nil }
	return []controls.ToolbarButton{
		{Icon: "✚", Tooltip: "New Query", Action: a.newQueryPanel, DropRank: 2},
		{Divider: true, Icon: "|"},
		{Icon: "▶", Tooltip: "Execute", Action: a.executeActiveQuery, Enabled: anyPanel},
		{Icon: "▷", Tooltip: "Execute Selection", Action: a.executeSelectedQuery, DropRank: 3, Enabled: anyPanel},
		{Icon: "■", Tooltip: "Stop Execution", Action: a.cancelExecutingQuery, DropRank: 1,
			Enabled: func() bool { qp := a.activeQueryPanel(); return qp != nil && qp.cancellable() }},
		{Divider: true, Icon: "|"},
		{Icon: "📈", Tooltip: "Activity Monitor", Action: a.showActivityMonitor, DropRank: 4,
			Enabled: a.activityMonitorEnabled},
	}
}

// hasOpenTransaction reports whether p's session holds a transaction block
// that ending the session would roll back. A panel mid-run is left out: its
// state is from before the run, which closing cancels anyway.
func (p *QueryPanel) hasOpenTransaction() bool {
	return p.tx.Open() && p.connected() && !p.executing
}

// confirmOpenTransaction asks SSMS's "There are uncommitted transactions"
// question before something that ends qp's session — closing it,
// reconnecting, exiting — and runs then once the transaction is dealt with:
// Yes commits, No rolls back, Cancel abandons the action. A failed
// transaction can only be rolled back, and the question says so.
func (a *App) confirmOpenTransaction(qp *QueryPanel, action string, then func()) {
	if !qp.hasOpenTransaction() {
		then()
		return
	}
	if qp.tx == query.TxFailed {
		a.confirmDialog().ShowConfirm("Failed Transaction",
			fmt.Sprintf("The transaction in %s has failed and can only be rolled back. Roll it back before %s?", qp.Title(), action),
			func(yes bool) {
				if yes {
					qp.endTransaction(false, then)
				}
			})
		return
	}
	a.confirmDialog().ShowConfirmCancel("Uncommitted Transaction",
		fmt.Sprintf("There is an uncommitted transaction in %s. Do you wish to commit it before %s?", qp.Title(), action),
		func(answer dialogs.ConfirmAnswer) {
			switch answer {
			case dialogs.ConfirmYes:
				qp.endTransaction(true, then)
			case dialogs.ConfirmNo:
				qp.endTransaction(false, then)
			}
			// ConfirmCancel: nothing happens; the transaction stays open.
		})
}
