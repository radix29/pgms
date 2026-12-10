package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/tuikit/controls"
)

// The toolbar sits on the row under the connection bar, and the editor
// starts under it.
func TestSessionToolbarLayout(t *testing.T) {
	_, qp := newQueryApp(t)
	if qp.toolRect.Y != qp.rect.Y+1 || qp.toolRect.H != 1 {
		t.Fatalf("toolbar rect %+v under panel %+v", qp.toolRect, qp.rect)
	}
	if r := qp.editor.Bounds(); r.Y != qp.rect.Y+2 {
		t.Errorf("editor at row %d, want %d", r.Y, qp.rect.Y+2)
	}
	if r := qp.sessionTools.Cells[sessToolDatabase].Rect; r.W == 0 {
		t.Error("the Database cell was not placed")
	}
}

// The labels carry the session's values; the gate withholds what needs an
// idle session, and the two settings inside a transaction block, saying
// why. Autocommit is the window's own and never withheld.
func TestSessionToolbarGate(t *testing.T) {
	_, qp := newQueryApp(t)
	for _, i := range []int{sessToolDatabase, sessToolSearchPath, sessToolTimeout} {
		if !qp.sessionToolDisabled(i) || !strings.Contains(qp.sessionToolReason(i), "Not connected") {
			t.Errorf("unconnected cell %d: %q", i, qp.sessionToolReason(i))
		}
	}
	if qp.sessionToolDisabled(sessToolAutocommit) {
		t.Error("Autocommit withheld on an unconnected window")
	}

	fakeSession(qp, query.TxIdle)
	qp.settings = query.Settings{SearchPath: `"$user", public`, StatementTimeout: "0"}
	qp.refreshSessionLabels()
	c := qp.sessionTools.Cells
	for i, want := range []string{"Database: app ▾", `search_path: "$user", public`, "Timeout: none", "Autocommit: On"} {
		if c[i].Label != want {
			t.Errorf("cell %d = %q, want %q", i, c[i].Label, want)
		}
		if qp.sessionToolDisabled(i) {
			t.Errorf("idle cell %d withheld: %q", i, qp.sessionToolReason(i))
		}
	}

	qp.tx = query.TxActive
	if qp.sessionToolDisabled(sessToolDatabase) {
		t.Error("the database picker is withheld in a transaction (it asks to commit instead)")
	}
	for _, i := range []int{sessToolSearchPath, sessToolTimeout} {
		if !strings.Contains(qp.sessionToolReason(i), "transaction") {
			t.Errorf("in a transaction, cell %d: %q", i, qp.sessionToolReason(i))
		}
	}
	qp.tx = query.TxIdle
	qp.executing = true
	if !qp.sessionToolDisabled(sessToolDatabase) {
		t.Error("the picker is live while a query executes")
	}
}

// A click on Autocommit flips it; the next run is sent with it off.
func TestSessionToolbarAutocommitClick(t *testing.T) {
	a, qp := newQueryApp(t)
	a.layoutAll()
	r := qp.sessionTools.Cells[sessToolAutocommit].Rect
	if r.W == 0 {
		t.Fatal("Autocommit cell not placed")
	}
	a.handleEvent(tcell.NewEventMouse(r.X+1, r.Y, tcell.Button1, tcell.ModNone))
	a.handleEvent(tcell.NewEventMouse(r.X+1, r.Y, tcell.ButtonNone, tcell.ModNone))
	if !qp.manualCommit {
		t.Fatal("the click did not turn Autocommit off")
	}
	qp.refreshSessionLabels()
	if got := qp.sessionTools.Cells[sessToolAutocommit].Label; got != "Autocommit: Off" {
		t.Errorf("label %q", got)
	}
}

// The picker lists every database, the window's marked, one nobody may
// connect to withheld with its reason.
func TestDatabaseMenuItems(t *testing.T) {
	_, qp := newQueryApp(t)
	fakeSession(qp, query.TxIdle)
	items := qp.databaseMenuItems([]*pgmo.Database{
		{Name: "app", AllowConnections: true},
		{Name: "other", AllowConnections: true},
		{Name: "template0"},
	})
	if got, want := menuLabels(items), []string{controls.ChoiceMark + "app", "other", "template0"}; !slices.Equal(got, want) {
		t.Fatalf("items %q, want %q", got, want)
	}
	if !items[1].Enabled() || items[2].Enabled() || items[2].Note == "" {
		t.Errorf("gates: other %v, template0 %v (%q)", items[1].Enabled(), items[2].Enabled(), items[2].Note)
	}
}

// A database node offers Use Database above New Query, enabled for another
// database on the active window's identity, and Object Explorer emphasises
// the window's own database.
func TestUseDatabaseMenuItem(t *testing.T) {
	a, qp := newQueryApp(t)
	sc := addTestConn(a, "srv")
	fakeSession(qp, query.TxIdle)
	qp.conn.Opts = sc.Opts
	other := &explorerNode{label: "other", data: nodeData{Type: NodeDatabase, Name: "other", DBName: "other", conn: sc}}
	own := &explorerNode{label: "app", data: nodeData{Type: NodeDatabase, Name: "app", DBName: "app", conn: sc}}
	items := a.contextMenuItemsForNode(other)
	if got := menuLabels(items[:3]); !slices.Equal(got, []string{"Use Database", "New Query", "-"}) {
		t.Fatalf("database menu leads with %q", got)
	}
	if !items[0].Enabled() {
		t.Error("Use Database withheld for another database")
	}
	if a.contextMenuItemsForNode(own)[0].Enabled() {
		t.Error("Use Database enabled for the window's own database")
	}
	if !activeDatabase(qp, sc, "app") || activeDatabase(qp, sc, "other") {
		t.Error("the window's database is not the one emphasised")
	}
	if !a.explorer.row(own, 1).Emphasis || a.explorer.row(other, 1).Emphasis {
		t.Error("Object Explorer row emphasis wrong")
	}
	stranger := &db.ServerConn{Opts: config.Connection{Host: "elsewhere"}}
	if qp.onExplorerConnection(stranger) {
		t.Error("another server's node counts as the window's")
	}
	other.data.Disabled = true
	if items[0].Enabled() {
		t.Error("Use Database enabled on a database nobody may connect to")
	}
}

// IntelliSense resolves through the window's own session path once read,
// the catalog's before.
func TestCompletionUsesSessionPath(t *testing.T) {
	_, qp := newQueryApp(t)
	c := &sqlCompletion{path: qp.sessionPath}
	inv := &completionInventory{catalog: &pgmo.Catalog{SearchPath: []string{"pg_catalog", "public"}}}
	if got := c.searchPath(inv); !slices.Equal(got, []string{"pg_catalog", "public"}) {
		t.Errorf("unconnected: %q", got)
	}
	fakeSession(qp, query.TxIdle)
	qp.settings.Schemas = []string{"pg_catalog", "app"}
	if got := c.searchPath(inv); !slices.Equal(got, []string{"pg_catalog", "app"}) {
		t.Errorf("session path: %q", got)
	}
}

// A pinned setting replaces an earlier pin of the same name, in place.
func TestSessionPins(t *testing.T) {
	_, qp := newQueryApp(t)
	qp.pin(query.SettingStatementTimeout, "1s")
	qp.pin(query.SettingSearchPath, "app")
	qp.pin(query.SettingStatementTimeout, "2s")
	want := []sessionPin{{query.SettingStatementTimeout, "2s"}, {query.SettingSearchPath, "app"}}
	if !slices.Equal(qp.pins, want) {
		t.Errorf("pins %+v, want %+v", qp.pins, want)
	}
}

// The Query menu reaches every cell from the keyboard; Autocommit is
// checked while on.
func TestQueryMenuSessionItems(t *testing.T) {
	a, qp := newQueryApp(t)
	items := a.queryMenu().Items
	var auto *controls.MenuItem
	for i := range items {
		if items[i].Label == "Autocommit" {
			auto = &items[i]
		}
	}
	for _, l := range []string{"Change Database...", "Set search_path...", "Set statement_timeout...", "Autocommit"} {
		if !slices.Contains(menuLabels(items), l) {
			t.Errorf("Query menu lacks %q", l)
		}
	}
	if auto == nil || !auto.Checked() {
		t.Fatal("Autocommit not checked by default")
	}
	auto.Action()
	if !qp.manualCommit || auto.Checked() {
		t.Error("the menu item did not turn Autocommit off")
	}
}
