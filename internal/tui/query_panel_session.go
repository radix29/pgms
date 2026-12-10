package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
)

// query_panel_session.go is the query panel's session settings toolbar
// (P9.8), the row under its connection bar: the database (a picker that
// reconnects the tab — PostgreSQL has no USE), search_path,
// statement_timeout and Autocommit. Database switching is gossms's
// query_panel_database.go at 1613e24866d7 (Use Database on a database node,
// the active window's database emphasised in Object Explorer), its USE
// replaced by a new connection to the database.

// Session toolbar cells, in buildSessionTools' order.
const (
	sessToolDatabase = iota
	sessToolSearchPath
	sessToolTimeout
	sessToolAutocommit
)

// sessionLabelMax caps a value on a toolbar cell, so a long search_path
// leaves room for the cells after it.
const sessionLabelMax = 32

// sessionPin is a setting chosen on the toolbar: set again on the next
// session the tab opens (Reconnect, a database change), as SSMS re-issues a
// window's query options on its new connection.
type sessionPin struct{ name, value string }

// buildSessionTools defines the toolbar, in sessTool* order.
func (p *QueryPanel) buildSessionTools() {
	p.sessionTools = controls.ToolRow{ReasonOnly: true, Cells: []controls.ToolCell{
		{Action: p.showDatabaseMenu, KeepVisible: true},
		{Action: func() { p.promptSetting(query.SettingSearchPath) }},
		{Action: func() { p.promptSetting(query.SettingStatementTimeout) }},
		{Action: p.toggleAutocommit},
	}}
	p.sessionTools.Disabled, p.sessionTools.Reason, p.sessionTools.Status = p.sessionToolDisabled, p.sessionToolReason, p.app.setStatus
}

// refreshSessionLabels writes the session's state onto the cells; Draw
// calls it, so they never show a value the panel no longer holds.
func (p *QueryPanel) refreshSessionLabels() {
	c := p.sessionTools.Cells
	database := cmp.Or(p.database, "(none)")
	c[sessToolDatabase].Label = "Database: " + core.Truncate(database, sessionLabelMax) + " ▾"
	c[sessToolDatabase].Shorts = []string{"DB: " + core.Truncate(database, 16) + " ▾"}
	path := p.settings.SearchPath
	if p.settings.SearchPath == "" && !p.connected() {
		path = "—"
	}
	c[sessToolSearchPath].Label = "search_path: " + core.Truncate(path, sessionLabelMax)
	c[sessToolSearchPath].Shorts = []string{"Path: " + core.Truncate(path, 20)}
	timeout := cmp.Or(p.settings.StatementTimeout, "—")
	if timeout == "0" {
		timeout = "none"
	}
	c[sessToolTimeout].Label = "Timeout: " + timeout
	c[sessToolTimeout].Shorts = []string{"TO: " + timeout}
	c[sessToolAutocommit].Label = "Autocommit: On"
	c[sessToolAutocommit].Shorts = []string{"Auto: On"}
	if p.manualCommit {
		c[sessToolAutocommit].Label = "Autocommit: Off"
		c[sessToolAutocommit].Shorts = []string{"Auto: Off"}
	}
	c[sessToolAutocommit].Selected = p.manualCommit
}

// sessionToolDisabled is the toolbar's gate. Autocommit is the window's own
// choice, taken by the next run, so it is never withheld; the rest need an
// idle session, and the two settings one outside a transaction block (Set's
// ErrTransactionOpen).
func (p *QueryPanel) sessionToolDisabled(i int) bool {
	return p.sessionToolReason(i) != ""
}

// sessionToolReason says why cell i is withheld, "" when it is not.
func (p *QueryPanel) sessionToolReason(i int) string {
	switch {
	case i == sessToolAutocommit:
		return ""
	case p.connectingTo != "":
		return "Still connecting"
	case !p.connected():
		return "Not connected — use Query > Reconnect or Connect"
	case p.executing:
		return "A query is executing in this window"
	case i != sessToolDatabase && p.tx.Open():
		return "Commit or roll back the open transaction first: a ROLLBACK would undo the setting"
	}
	return ""
}

// toggleAutocommit flips Autocommit for the next run. Turning it back on
// leaves an open transaction open, as psql does: COMMIT or ROLLBACK ends it.
func (p *QueryPanel) toggleAutocommit() {
	p.manualCommit = !p.manualCommit
	switch {
	case !p.manualCommit && p.tx.Open():
		p.app.setStatus("Autocommit on — the open transaction stays open until COMMIT or ROLLBACK")
	case !p.manualCommit:
		p.app.setStatus("Autocommit on: every statement outside BEGIN … COMMIT commits on its own")
	default:
		p.app.setStatus("Autocommit off: the next statement opens a transaction; COMMIT or ROLLBACK ends it")
	}
}

// promptSetting asks for a new value of setting name and sets it on the
// session; the server validates it.
func (p *QueryPanel) promptSetting(name string) {
	initial, hint := p.settings.SearchPath, "Schemas in order, comma-separated, as SET search_path takes them (\"$user\", public)."
	if name == query.SettingStatementTimeout {
		initial, hint = p.settings.StatementTimeout, "A duration such as 30s, 5min or 250ms; a bare number is milliseconds; 0 for none."
	}
	p.app.promptDialog().ShowPrompt("Set "+name, hint, name+":", initial, func(v string) { p.setSetting(name, v) })
}

// setSetting sets name to value on the session in the background, pins it
// for the tab's next session on success, and reports the server's refusal
// otherwise.
func (p *QueryPanel) setSetting(name, value string) {
	if reason := p.sessionToolReason(sessToolSearchPath); reason != "" {
		p.app.setStatus(reason) // the session moved on while the prompt was open
		return
	}
	sess := p.session
	ctx := p.conn.Server.Context()
	p.app.setStatus(fmt.Sprintf("Setting %s...", name))
	p.app.safego("setting a query session's "+name, func() {
		st, err := sess.Set(ctx, name, value)
		p.app.postAndWake(func() {
			if p.session != sess {
				return
			}
			if err != nil {
				if errors.Is(err, query.ErrSessionLost) || sess.Lost() {
					p.closeConnection()
				}
				p.app.setStatus(fmt.Sprintf("Could not set %s", name))
				p.app.alertDialog().ShowAlert("Set "+name, settingErrorText(err))
				return
			}
			p.settings = st
			p.pin(name, value)
			p.app.reloadCompletionPath(p)
			p.app.setStatus(fmt.Sprintf("%s set for %s", name, p.Title()))
		})
	})
}

// pin records name = value to be set on the tab's next session.
func (p *QueryPanel) pin(name, value string) {
	i := slices.IndexFunc(p.pins, func(s sessionPin) bool { return s.name == name })
	if i < 0 {
		p.pins = append(p.pins, sessionPin{name, value})
		return
	}
	p.pins[i].value = value
}

// applyPins sets pins on a new session, off the UI goroutine, returning the
// settings they leave and the failures (a schema the new database lacks is
// not one: search_path takes any name).
func applyPins(ctx context.Context, sess *query.Session, pins []sessionPin, st query.Settings) (query.Settings, []string) {
	var failed []string
	for _, pin := range pins {
		got, err := sess.Set(ctx, pin.name, pin.value)
		if err != nil {
			failed = append(failed, fmt.Sprintf("%s: %s", pin.name, settingErrorText(err)))
			continue
		}
		st = got
	}
	return st, failed
}

// showDatabaseMenu reads the server's databases and drops the picker under
// the Database cell: choosing one reconnects the tab there.
func (p *QueryPanel) showDatabaseMenu() {
	if reason := p.sessionToolReason(sessToolDatabase); reason != "" {
		p.app.setStatus(reason)
		return
	}
	sc := p.conn
	p.app.setStatus("Reading databases...")
	p.app.safego("listing databases for the query window", func() {
		ctx, cancel := context.WithTimeout(sc.Server.Context(), childFetchTimeout)
		defer cancel()
		dbs, err := sc.Server.Databases(ctx, pgmo.ObjectFilter{})
		p.app.postAndWake(func() {
			if p.conn != sc || !p.app.panelHosted(p) {
				return
			}
			if err != nil {
				p.app.setStatus("Could not read the databases: " + settingErrorText(err))
				return
			}
			p.app.setStatus("")
			x, y := p.sessionTools.MenuAnchor(sessToolDatabase, p.rect)
			p.app.contextMenu.Show(x, y, p.databaseMenuItems(dbs))
		})
	})
}

// databaseMenuItems lists dbs for the picker, the tab's own marked; one
// nobody may connect to is listed but withheld, with the reason.
func (p *QueryPanel) databaseMenuItems(dbs []*pgmo.Database) []controls.MenuItem {
	items := make([]controls.MenuItem, 0, len(dbs))
	for _, d := range dbs {
		label := d.Name
		if d.Name == p.database {
			label = controls.ChoiceMark + label
		}
		name, ok := d.Name, d.AllowConnections && !d.IsInvalid()
		note := "does not allow connections"
		if d.IsInvalid() {
			note = "invalid (a DROP DATABASE was interrupted)"
		}
		items = append(items, controls.MenuItem{
			Label:   label,
			Enabled: func() bool { return ok },
			Note:    note,
			Action:  func() { p.changeDatabase(name) },
		})
	}
	return items
}

// changeDatabase moves the tab to database: a new connection and session
// there, PostgreSQL having no USE. An open transaction is offered for commit
// first, as Reconnect does; the toolbar's settings are set again on the new
// session. A failed dial leaves the tab where it was.
func (p *QueryPanel) changeDatabase(database string) {
	switch {
	case database == p.database:
		return
	case p.sessionToolReason(sessToolDatabase) != "":
		p.app.setStatus(p.sessionToolReason(sessToolDatabase))
		return
	}
	p.editor.CloseCompletion()
	p.app.confirmOpenTransaction(p, "changing the database", func() {
		p.app.connectForQueryPanel(p, p.conn, database, func() {
			p.app.setStatus(fmt.Sprintf("Now in database %s — new session (PID %d)", p.database, p.pid))
		})
	})
}

// onExplorerConnection reports whether p is connected under the same
// identity (server, user, service) as Object Explorer's sc, so a database
// node of sc names a database p could move to. Identity, not pointer: a
// query panel opens its own connection from the same options. A nil p is
// never on it.
func (p *QueryPanel) onExplorerConnection(sc *db.ServerConn) bool {
	return p != nil && p.connected() && sc != nil &&
		p.conn.Opts.IdentityKey() == sc.Opts.IdentityKey()
}

// activeDatabase reports whether the database name on Object Explorer's
// connection sc is p's: the one row Object Explorer draws emphasised.
func activeDatabase(p *QueryPanel, sc *db.ServerConn, name string) bool {
	return p.onExplorerConnection(sc) && p.database == name
}

// canUseDatabase reports whether Use Database on node can run in p now: p
// is idle on sc's identity, and node is a database it may connect to other
// than p's.
func (p *QueryPanel) canUseDatabase(sc *db.ServerConn, node *explorerNode) bool {
	return p.onExplorerConnection(sc) && sc.IsOpen() && p.sessionToolReason(sessToolDatabase) == "" &&
		!node.data.Disabled && node.data.DBName != "" && p.database != node.data.DBName
}

// useDatabaseMenuItem is a database node's Use Database item: it moves the
// active query panel to node's database (changeDatabase), disabled while
// that is already the panel's.
func (a *App) useDatabaseMenuItem(sc *db.ServerConn, node *explorerNode) controls.MenuItem {
	return controls.MenuItem{
		Label: "Use Database",
		Enabled: func() bool {
			return a.activeQueryPanel().canUseDatabase(sc, node)
		},
		Action: func() {
			p := a.activeQueryPanel()
			if !p.canUseDatabase(sc, node) {
				a.setStatus("Database context cannot be changed for the active query panel")
				return
			}
			p.changeDatabase(node.data.DBName)
		},
	}
}

// sessionMenuItems are the Query menu's way to the toolbar from the
// keyboard: each runs its cell through the toolbar's gate.
func (a *App) sessionMenuItems() []controls.MenuItem {
	cell := func(label string, i int) controls.MenuItem {
		return controls.MenuItem{Label: label,
			Action: func() { a.withQueryPanel(func(qp *QueryPanel) { qp.sessionTools.RunCell(i) }) },
			Enabled: func() bool {
				qp := a.activeQueryPanel()
				return qp != nil && !qp.sessionToolDisabled(i)
			}}
	}
	autocommit := cell("Autocommit", sessToolAutocommit)
	autocommit.Checked = func() bool { qp := a.activeQueryPanel(); return qp != nil && !qp.manualCommit }
	return []controls.MenuItem{
		cell("Change Database...", sessToolDatabase),
		cell("Set search_path...", sessToolSearchPath),
		cell("Set statement_timeout...", sessToolTimeout),
		autocommit,
	}
}

// sessionPath is the path IntelliSense resolves the panel's bare names
// through: its own session's current_schemas, nil until read (the
// database's pool's then answers).
func (p *QueryPanel) sessionPath() []string {
	if !p.connected() {
		return nil
	}
	return p.settings.Schemas
}

// reloadCompletionPath re-asks an open completion list after p's path
// changed. The catalog snapshot stays: only the path names resolve through
// moved.
func (a *App) reloadCompletionPath(p *QueryPanel) {
	if p.editor.OverlayActive() {
		p.editor.RefreshCompletion()
	}
}

// settingErrorText is a refused setting's reason as the server gave it:
// its message, then DETAIL and HINT ("List syntax is invalid.").
func settingErrorText(err error) string {
	pe, ok := errors.AsType[*pgconn.PgError](err)
	if !ok {
		return err.Error()
	}
	text := pe.Message
	for _, s := range []string{pe.Detail, pe.Hint} {
		if s != "" {
			text += "\n" + s
		}
	}
	return text
}
