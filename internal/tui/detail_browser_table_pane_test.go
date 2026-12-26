package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo/pgmotest"
	"github.com/radix29/tuikit/core"
)

// viewTypes are pgmo's view read (viewSelect), in SELECT order.
var viewTypes = []uint32{pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.BoolOID, pgtype.TextOID,
	pgtype.TextOID, pgtype.TextOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.TextArrayOID, pgtype.BoolOID,
	pgtype.TextArrayOID, pgtype.TextArrayOID, pgtype.TextArrayOID, pgtype.BoolArrayOID, pgtype.TextOID}

// viewRow is the view app.v, its query as pg_get_viewdef renders it.
func viewRow(def string) []any {
	return []any{uint32(50001), "app", "v", "own", false, "",
		def, "", false, false, nil, true,
		nil, nil, nil, nil, ""}
}

// compositeFake answers what a composite of app.orders reads: the table,
// its columns (none), its statistics (no row) and sizes, its triggers
// (touch_orders).
func compositeFake(t *testing.T) *pgmotest.Fake {
	f := pgmotest.New(t)
	d := f.Database("appdb")
	d.On("FROM pg_catalog.pg_class c\nJOIN", rowsOf(tableTypes, tableRow("app", "orders", "", false)))
	d.On("FROM pg_catalog.pg_attribute a", rowsOf(nil))
	// Down from Columns to Triggers passes Constraints and Indexes; whether
	// their loads start before the next key supersedes them is scheduling,
	// so they need answers (unanswered, they failed 1 run in 6 under -race).
	d.On("FROM pg_catalog.pg_constraint co", rowsOf(nil))
	d.On("FROM pg_catalog.pg_index i", rowsOf(nil))
	d.On("FROM pg_catalog.pg_stat_all_tables s", rowsOf(nil))
	d.On("FROM pg_catalog.pg_stat_autovacuum_scores s", rowsOf([]uint32{pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID,
		pgtype.Float8OID, pgtype.Float8OID, pgtype.Float8OID, pgtype.Float8OID, pgtype.Float8OID, pgtype.Float8OID,
		pgtype.BoolOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.TimestamptzOID},
		[]any{uint32(1), "app", "orders", 1.5, 0.1, 0.0, 1.5, 0.0, 0.2, true, false, false, time.Now()}))
	d.On("FROM pg_catalog.pg_class c WHERE c.oid = $1", rowsOf([]uint32{pgtype.Int8OID, pgtype.Int8OID, pgtype.Int8OID},
		[]any{int64(8192), int64(16384), int64(24576)}))
	d.On("FROM pg_catalog.pg_trigger tg", rowsOf(triggerTypes,
		triggerRow("touch_orders", "CREATE TRIGGER touch_orders BEFORE INSERT ON app.orders FOR EACH ROW EXECUTE FUNCTION app.touch()")))
	return f
}

// showComposite shows node in a fresh Details pane over f and waits for the
// owner's run, its summary and the child's first folder.
func showComposite(t *testing.T, f *pgmotest.Fake, data nodeData) (*App, *DetailBrowser, *explorerNode) {
	t.Helper()
	a, db, sc := detailsApp(f)
	db.SetBounds(0, 0, 100, 30)
	data.DBName, data.conn = "appdb", sc
	node := &explorerNode{label: data.Schema + "." + data.Name, data: data}
	db.ShowNodeDetails(a, node)
	waitComposite(t, a, db)
	return a, db, node
}

// waitComposite waits for the owner's and the child's runs to land.
func waitComposite(t *testing.T, a *App, db *DetailBrowser) {
	t.Helper()
	drainUntil(t, a, func() bool {
		p := db.objectPane
		return db.run.Idle() && p != nil && p.child.currentNode != nil && p.child.run.Idle()
	}, "the composite")
}

// propertyValue is the summary's value for label, "" when it has none.
func propertyValue(p *objectDetailPane, label string) string {
	for _, row := range p.properties {
		if row[0] == label {
			return row[1]
		}
	}
	return ""
}

// assertDrawsInside fails when db, at each size, draws outside its rect.
func assertDrawsInside(t *testing.T, db *DetailBrowser) {
	t.Helper()
	for _, size := range [][2]int{{100, 30}, {20, 6}, {3, 3}, {1, 2}, {0, 0}} {
		db.SetBounds(3, 3, size[0], size[1])
		scr := core.NewBuffer(110, 40)
		core.FillRect(scr, core.Rect{W: 110, H: 40}, '#', tcell.StyleDefault)
		db.Draw(scr)
		for y := range 40 {
			for x := range 110 {
				if text, _, _ := scr.Get(x, y); !db.frame.Bounds().Contains(x, y) && text != "#" {
					t.Fatalf("a %v panel drew outside its bounds at (%d,%d)", size, x, y)
				}
			}
		}
	}
	db.SetBounds(0, 0, 100, 30)
}

func paneKey(k tcell.Key) *tcell.EventKey { return tcell.NewEventKey(k, "", tcell.ModNone) }

// ctrlKey is k with Ctrl.
func ctrlKey(k tcell.Key) *tcell.EventKey { return tcell.NewEventKey(k, "", tcell.ModCtrl) }

// selectFolderTab switches p to folder tab i and waits for its listing.
func selectFolderTab(t *testing.T, a *App, p *objectDetailPane, i int) {
	t.Helper()
	p.tabs.SetActiveIndex(i)
	drainUntil(t, a, func() bool {
		return p.child.currentNode != nil && p.child.currentNode.data.key() == p.tabFolders[i].key() && p.child.run.Idle()
	}, "folder "+p.tabs.Labels[i])
}

// A table's Details is the composite (gossms 8953d7ef): its metrics as a
// property sheet over the whole width on top, its folders as tabs below
// the splitter sharing the embedded grid, which lists the first; Ctrl+PgDn
// lists another folder there, F5 keeps the tab, Tab runs the property rows
// then the list and leaves the last for Object Explorer, and leaving the
// table drops it all.
func TestTableDetailsComposite(t *testing.T) {
	f := compositeFake(t)
	a, db, node := showComposite(t, f, nodeData{Type: NodeTable, Schema: "app", Name: "orders"})
	p := db.objectPane
	if p == nil || p.child == nil || p.tabs == nil || p.definition != nil {
		t.Fatalf("pane %+v: want a table composite", p)
	}
	want := []string{"Columns", "Constraints", "Indexes", "Triggers", "Policies", "Rules", "Statistics", "Used by"}
	if got := p.tabs.Labels; !slices.Equal(got, want) {
		t.Errorf("tabs %q, want %q", got, want)
	}
	if c := p.child.currentNode; c.data.Type != NodeColumns || c.Parent != node || c.data.Name != "orders" {
		t.Errorf("child shows %+v, want the table's Columns", c.data)
	}
	drainUntil(t, a, func() bool { return propertyValue(p, "Total Size") != "" }, "the metrics")
	for label, want := range map[string]string{
		"Name": "orders", "Owner": "own", "Columns": "0", "Rows (est.)": "N/A",
		"Data Size": core.FormatBytes(8192), "Total Size": core.FormatBytes(24576), "Last Vacuum": "N/A",
		"Autovacuum Priority": "1.50 (dead rows): vacuum due",
	} {
		if got := propertyValue(p, label); got != want {
			t.Errorf("%s = %q, want %q", label, got, want)
		}
	}
	if len(p.summary.Rows()) != len(p.properties) {
		t.Errorf("summary has %d rows, want the %d metrics", len(p.summary.Rows()), len(p.properties))
	}

	body := db.bodyRect()
	if r := db.grid.Bounds(); r.W != 0 || r.H != 0 {
		t.Errorf("the panel's grid kept %v under the composite", r)
	}
	if p.propsRect != p.split.FirstRect() || p.propsRect.W != body.W || p.propsRect.Y != body.Y ||
		p.summary.Bounds() != p.propsRect {
		t.Errorf("summary %v, sheet %v: want the whole top of %v", p.propsRect, p.summary.Bounds(), body)
	}
	if p.tabs.ActiveContent() != p.child || p.child.Bounds() != p.tabs.Rects().Content ||
		p.detailTabsRect().Y <= p.propsRect.Bottom() || p.child.Bounds().Bottom() > body.Bottom() {
		t.Errorf("tabs %v, child %v: want the strip, then the shared list, below the summary",
			p.detailTabsRect(), p.child.Bounds())
	}
	assertDrawsInside(t, db)

	db.SetActive(true)
	if p.focusGroup.Selected() != objectSummary || !p.summary.Focused() || p.child.active {
		t.Error("the composite did not start on the summary alone")
	}
	for range 3 {
		if !db.HandleKey(ctrlKey(tcell.KeyPgDn)) {
			t.Fatal("Ctrl+PgDn was not the tabs'")
		}
	}
	drainUntil(t, a, func() bool {
		c := p.child.currentNode
		return c.data.Type == NodeTriggers && p.child.run.Idle()
	}, "the Triggers folder")
	if p.tabs.ActiveIndex() != 3 || p.focusGroup.Selected() != objectSummary {
		t.Errorf("Ctrl+PgDn x3: tab %d, focus %v; want Triggers, the summary kept", p.tabs.ActiveIndex(), p.focusGroup.Selected())
	}
	if got := column(p.child, "Name"); len(got) != 1 || !strings.Contains(got[0], "touch_orders") {
		t.Errorf("Triggers listed %q, want touch_orders", got)
	}
	triggers := p.child.currentNode
	db.HandleKey(ctrlKey(tcell.KeyPgUp))
	drainUntil(t, a, func() bool { return p.child.currentNode.data.Type == NodeIndexes && p.child.run.Idle() }, "Ctrl+PgUp's Indexes")
	db.HandleKey(ctrlKey(tcell.KeyPgDn))
	drainUntil(t, a, func() bool { return p.child.currentNode == triggers && p.child.run.Idle() }, "Triggers again")

	db.HandleKey(paneKey(tcell.KeyF5))
	waitComposite(t, a, db)
	if db.objectPane != p || p.child.currentNode != triggers || p.tabs.ActiveIndex() != 3 {
		t.Errorf("F5 moved the composite: pane kept %v, folder %v, tab %d", db.objectPane == p, p.child.currentNode.label, p.tabs.ActiveIndex())
	}

	// Tab runs the property rows, then the list.
	for range len(p.summary.Rows()) - 1 {
		if !db.HandleKey(paneKey(tcell.KeyTab)) || p.focusGroup.Selected() != objectSummary {
			t.Fatal("Tab left the summary before its last row")
		}
	}
	if !db.HandleKey(paneKey(tcell.KeyTab)) || p.focusGroup.Selected() != objectChild || !p.child.active ||
		p.summary.Focused() || db.grid.Focused() {
		t.Error("Tab from the summary's last row did not focus the child grid alone")
	}
	if src, _ := statusDetailsSource(db); src != p.child {
		t.Error("the status bar did not follow the focused list")
	}
	if db.HandleKey(paneKey(tcell.KeyTab)) {
		t.Error("Tab from the last part kept the focus in the panel")
	}
	db.FocusEntry(false)
	if p.focusGroup.Selected() != objectSummary {
		t.Error("Tab entry did not land on the summary")
	}
	if db.HandleKey(paneKey(tcell.KeyBacktab)) {
		t.Error("Shift+Tab from the first part kept the focus in the panel")
	}
	db.FocusEntry(true)
	if p.focusGroup.Selected() != objectChild {
		t.Error("Shift+Tab entry did not land on the child grid")
	}

	db.ShowNodeDetails(a, nil)
	if db.objectPane != nil || !p.child.run.Idle() {
		t.Error("leaving the table kept its composite or its child's run")
	}
}

// A press on a folder tab lists that folder and focuses the list; a press
// on the summary takes the focus back; a press on the splitter's bar drags
// it, the list keeping its rows.
func TestCompositeFolderTabsMouse(t *testing.T) {
	f := compositeFake(t)
	a, db, _ := showComposite(t, f, nodeData{Type: NodeTable, Schema: "app", Name: "orders"})
	p := db.objectPane
	db.SetActive(true)
	scr := core.NewBuffer(100, 30)
	db.Draw(scr)
	r := p.detailTabsRect()
	line := scr.Row(r.Y)
	pos := strings.Index(line, "Triggers")
	if pos < 0 {
		t.Fatalf("strip %q has no Triggers tab", line)
	}
	x := core.DisplayWidth(line[:pos])
	db.HandleMouse(tcell.NewEventMouse(x, r.Y, tcell.Button1, 0))
	db.HandleMouse(tcell.NewEventMouse(x, r.Y, tcell.ButtonNone, 0))
	drainUntil(t, a, func() bool { return p.child.currentNode.data.Type == NodeTriggers && p.child.run.Idle() }, "the clicked Triggers")
	if p.tabs.ActiveIndex() != 3 || p.focusGroup.Selected() != objectChild || !p.child.active || p.summary.Focused() {
		t.Errorf("tab click: tab %d, focus %v; want Triggers and the list focused", p.tabs.ActiveIndex(), p.focusGroup.Selected())
	}

	s := p.propsRect
	db.HandleMouse(tcell.NewEventMouse(s.X+1, s.Y, tcell.Button1, 0))
	db.HandleMouse(tcell.NewEventMouse(s.X+1, s.Y, tcell.ButtonNone, 0))
	if p.focusGroup.Selected() != objectSummary || !p.summary.Focused() || p.child.active {
		t.Error("a press on the summary did not take the focus back")
	}

	bar := p.split.SplitPos()
	db.HandleMouse(tcell.NewEventMouse(s.X+30, bar, tcell.Button1, 0))
	db.HandleMouse(tcell.NewEventMouse(s.X+30, bar+3, tcell.Button1, 0))
	db.HandleMouse(tcell.NewEventMouse(s.X+30, bar+3, tcell.ButtonNone, 0))
	if p.split.SplitPos() != bar+3 || p.propsRect.H != s.H+3 || p.child.Bounds() != p.tabs.Rects().Content {
		t.Errorf("dragging the bar from %d to %d left it at %d", bar, bar+3, p.split.SplitPos())
	}
	db.HandleMouse(tcell.NewEventMouse(s.X+30, p.split.SplitPos(), tcell.Button1, 0))
	db.HandleMouse(tcell.NewEventMouse(s.X+30, db.bodyRect().Bottom(), tcell.Button1, 0))
	db.HandleMouse(tcell.NewEventMouse(s.X+30, db.bodyRect().Bottom(), tcell.ButtonNone, 0))
	if p.child.grid.Bounds().H < 4 {
		t.Errorf("a drag to the bottom left the list %v: no data row", p.child.grid.Bounds())
	}
}

// A view's composite has its definition above the folder tabs, read as
// pgmo scripts it; the definition takes the clipboard while focused, keeps
// its selection across an unchanged Refresh, and Tab runs definition, folder
// grid.
func TestViewDetailsComposite(t *testing.T) {
	f := pgmotest.New(t)
	d := f.Database("appdb")
	d.On("WHERE c.relkind = 'v'", rowsOf(viewTypes, viewRow(" SELECT 1 AS one;")))
	d.On("FROM pg_catalog.pg_attribute a", rowsOf(nil))
	d.On("FROM pg_catalog.pg_trigger tg", rowsOf(triggerTypes))
	a, db, _ := showComposite(t, f, nodeData{Type: NodeView, Schema: "app", Name: "v"})
	p := db.objectPane
	if p == nil || p.tabs == nil || p.definition == nil {
		t.Fatalf("pane %+v: want a view composite", p)
	}
	if got := p.tabs.Labels; !slices.Equal(got, []string{"Columns", "Triggers", "Rules", "Used by"}) {
		t.Errorf("tabs %q", got)
	}
	drainUntil(t, a, func() bool { return p.definitionSource != "" }, "the definition")
	const want = "CREATE VIEW app.v AS\nSELECT 1 AS one;"
	if got := p.definition.Text(); got != want {
		t.Errorf("definition =\n%q\nwant\n%q", got, want)
	}
	if p.definition.Bounds() != p.propsRect || !p.definition.ReadOnly() {
		t.Errorf("editor %v, summary %v: want the read-only editor in the summary's place", p.definition.Bounds(), p.propsRect)
	}
	assertDrawsInside(t, db)

	db.SetActive(true)
	db.FocusEntry(true)
	if db.FocusedClipboardTarget() == core.ClipboardTarget(p.definition) {
		t.Error("the unfocused definition took the clipboard")
	}
	db.HandleKey(paneKey(tcell.KeyBacktab))
	if p.focusGroup.Selected() != objectDefinition || !p.definition.Focused() || db.FocusedClipboardTarget() != core.ClipboardTarget(p.definition) {
		t.Error("Shift+Tab from the folder grid did not give the definition the focus and the clipboard")
	}
	p.definition.SelectAll()
	db.HandleKey(paneKey(tcell.KeyF5))
	waitComposite(t, a, db)
	drainUntil(t, a, func() bool { return db.cache[db.currentNode] != nil }, "the refreshed definition")
	if p.definition.SelectedText() != want {
		t.Error("an unchanged Refresh dropped the definition's selection")
	}
	if !db.HandleKey(paneKey(tcell.KeyTab)) || p.focusGroup.Selected() != objectChild {
		t.Error("Tab from the definition did not reach the folder grid")
	}
	if db.HandleKey(paneKey(tcell.KeyTab)) {
		t.Error("Tab from the folder grid kept the focus in the panel")
	}
	db.FocusEntry(false)
	db.HandleKey(ctrlKey(tcell.KeyPgDn))
	drainUntil(t, a, func() bool { return p.child.currentNode.data.Type == NodeTriggers && p.child.run.Idle() }, "the view's Triggers")
	if !p.definition.Focused() {
		t.Error("Ctrl+PgDn took the focus from the definition")
	}
}

// A change to one of the composite's folders — a tree Reload of the real
// folder, or a ReloadFolders the tree had nothing loaded for — refetches
// the child's listing and the owner's metrics; an unrelated one neither.
func TestCompositeFollowsItsFolders(t *testing.T) {
	f := compositeFake(t)
	a, db, node := showComposite(t, f, nodeData{Type: NodeTable, Schema: "app", Name: "orders"})
	a.detailBrowser = db
	p := db.objectPane
	columns := p.child.currentNode
	reads := func(match string) int {
		n := 0
		for _, q := range f.Database("appdb").Queries() {
			if strings.Contains(q.Text, match) {
				n++
			}
		}
		return n
	}
	const sizes = "FROM pg_catalog.pg_class c WHERE c.oid = $1"
	drainUntil(t, a, func() bool { return reads(sizes) == 1 }, "the first metrics")

	other := &explorerNode{data: nodeData{Type: NodeColumns, DBName: "appdb", Schema: "app", Name: "other", conn: node.data.conn}}
	db.Invalidate(a, other)
	if p.child.cache[columns] == nil || db.cache[node] == nil {
		t.Fatal("an unrelated folder's change dropped the composite's cache")
	}

	real := &explorerNode{data: columns.data, Parent: node}
	db.Invalidate(a, real)
	waitComposite(t, a, db)
	drainUntil(t, a, func() bool { return reads(sizes) == 2 }, "the metrics after the folder's Reload")

	a.explorer.ReloadFolders(node.data.conn, sameFolderAs(columns))
	waitComposite(t, a, db)
	drainUntil(t, a, func() bool { return reads(sizes) == 3 }, "the metrics after a ReloadFolders miss")
	if db.objectPane != p || p.child.currentNode != columns {
		t.Error("a folder's refresh replaced the composite or moved its folder")
	}
}

// A write's completion that both invalidates the table on screen and
// reloads one of its folders (a REINDEX: afterMaintenance) reads the
// composite once, after it, inside batchInvalidations (gossms 7a4eea0).
func TestCompositeBatchesInvalidations(t *testing.T) {
	f := compositeFake(t)
	a, db, node := showComposite(t, f, nodeData{Type: NodeTable, Schema: "app", Name: "orders"})
	a.detailBrowser = db
	p := db.objectPane
	columns := p.child.currentNode
	const sizes = "FROM pg_catalog.pg_class c WHERE c.oid = $1"
	reads := func() int {
		n := 0
		for _, q := range f.Database("appdb").Queries() {
			if strings.Contains(q.Text, sizes) {
				n++
			}
		}
		return n
	}
	drainUntil(t, a, func() bool { return reads() == 1 }, "the first metrics")

	db.batchInvalidations(a, func() {
		db.Invalidate(a, node)
		a.explorer.ReloadFolders(node.data.conn, sameFolderAs(columns))
		if !db.run.Idle() || !p.child.run.Idle() {
			t.Error("an invalidation inside the batch started a read")
		}
	})
	if db.invalidationDepth != 0 || p.child.invalidationDepth != 0 || db.invalidatedNode != nil {
		t.Errorf("batch left depth %d/%d, pending %v", db.invalidationDepth, p.child.invalidationDepth, db.invalidatedNode)
	}
	waitComposite(t, a, db)
	drainUntil(t, a, func() bool { return db.cache[node] != nil }, "the refetched metrics")
	if got := reads(); got != 2 {
		t.Errorf("metrics read %d times, want 2: one after the batch", got)
	}
	if db.objectPane != p || p.child.currentNode != columns {
		t.Error("the batch replaced the composite or moved its folder")
	}

	// Nil-safe: a nil pane still runs the action.
	ran := false
	(*DetailBrowser)(nil).batchInvalidations(a, func() { ran = true })
	if !ran {
		t.Error("a nil pane's batch skipped its action")
	}
}

// A failed folder read shows its error in the summary and
// empties the child; a node of the same connection disconnected says so.
func TestCompositeShowsItsFailure(t *testing.T) {
	f := pgmotest.New(t)
	a, db, sc := detailsApp(f)
	db.SetBounds(0, 0, 100, 30)
	node := &explorerNode{label: "app.orders", data: nodeData{Type: NodeTable, DBName: "appdb", Schema: "app", Name: "orders", conn: sc}}
	db.applyResult(&detailResult{err: errDetailFetchPanicked}) // no pane: the grid's
	db.currentNode = node
	db.prepareObjectPane(a, node)
	p := db.objectPane
	p.child.ShowNodeDetails(a, &explorerNode{label: "Columns", Parent: node, data: nodeData{Type: NodeColumns, DBName: "appdb", Schema: "app", Name: "orders"}})
	db.applyResult(&detailResult{err: errDetailFetchPanicked})
	if got := propertyValue(p, "Status"); got != errDetailFetchPanicked.Error() {
		t.Errorf("summary status %q", got)
	}
	if p.child.currentNode != nil {
		t.Error("the child kept a folder under a failed composite")
	}
	assertDrawsInside(t, db)
}

// An embedded grid's double-click drills through the live tree: to the
// tree's own folder under the table, then the row's object in it.
func TestEmbeddedDrillFindsTheTreeFolder(t *testing.T) {
	f := compositeFake(t)
	f.On("pg_catalog.has_database_privilege", rowsOf(
		[]uint32{pgtype.TextOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.BoolOID},
		[]any{"appdb", true, true, true, true, false}))
	a, db, sc := detailsApp(f)
	a.explorer.AddRoot(sc)
	root := a.explorer.tree.Roots()[0]
	table := &explorerNode{label: "app.orders", data: nodeData{Type: NodeTable, DBName: "appdb", Schema: "app", Name: "orders"}}
	a.explorer.SetChildren(root, []*explorerNode{table})
	root.Expanded = true
	triggers := &explorerNode{label: "Triggers", data: nodeData{Type: NodeTriggers, DBName: "appdb", Schema: "app", Name: "orders", Relation: NodeTable}}
	columns := &explorerNode{label: "Columns", data: nodeData{Type: NodeColumns, DBName: "appdb", Schema: "app", Name: "orders", Relation: NodeTable}}
	a.explorer.SetChildren(table, []*explorerNode{columns, triggers})
	trig := &explorerNode{label: "touch_orders", data: nodeData{Type: NodeTrigger, DBName: "appdb", Schema: "app", Table: "orders", Name: "touch_orders"}}
	a.explorer.SetChildren(triggers, []*explorerNode{trig})

	db.SetBounds(0, 0, 100, 30)
	db.ShowNodeDetails(a, table)
	waitComposite(t, a, db)
	p := db.objectPane
	db.SetActive(true)
	selectFolderTab(t, a, p, 3)
	if p.child.currentNode == triggers {
		t.Fatal("the composite listed the tree's own folder node")
	}
	if !a.drillIntoRow(p.child, 0) {
		t.Fatal("the embedded row drilled nowhere")
	}
	if a.explorer.Selected() != trig {
		t.Errorf("selected %v, want the tree's touch_orders", a.explorer.Selected())
	}
	drainUntil(t, a, func() bool {
		_, known := sc.CachedDatabasePrivileges("appdb")
		// The drill's selection reloads the Details pane; no read may be in
		// flight when the fake closes.
		return known && db.run.Idle() && (db.objectPane == nil || db.objectPane.child.run.Idle())
	}, "the database privilege probe and the Details reload")
}

// A grid too short to show a data row claims no key (gossms f47631a's
// Details half): Enter would open the hidden selected row's child, an
// arrow move to a row nobody sees, Ctrl+Space open a menu for it. Grown
// back, the same keys act.
func TestDetailsGridShowingNoRowRefusesKeys(t *testing.T) {
	a := newTestApp()
	db := a.newDetailBrowser()
	entered := 0
	db.OnRowEnter = func(int) bool { entered++; return true }
	db.showRows([]string{"Name"}, [][]string{{"alice"}, {"bob"}}, nil)
	for _, h := range []int{1, 2, 3, 4} { // the title row, then the grid's 0..3
		db.SetBounds(0, 0, 60, h)
		for _, k := range []*tcell.EventKey{paneKey(tcell.KeyEnter), paneKey(tcell.KeyDown),
			tcell.NewEventKey(tcell.KeyRune, " ", tcell.ModCtrl)} {
			if db.HandleKey(k) {
				t.Errorf("grid of height %d claimed %v", db.grid.Bounds().H, k.Name())
			}
		}
		if entered != 0 || db.grid.SelectedRow() != 0 || db.grid.OverlayActive() {
			t.Fatalf("grid of height %d acted on a hidden row: entered %d, row %d, menu %v",
				db.grid.Bounds().H, entered, db.grid.SelectedRow(), db.grid.OverlayActive())
		}
	}
	db.SetBounds(0, 0, 60, 5) // one data row shows
	if !db.HandleKey(paneKey(tcell.KeyEnter)) || entered != 1 {
		t.Errorf("Enter on a visible row: handled %d times, want once", entered)
	}
}

// A composite too short for the tab strip does not switch folders unseen;
// grown back, it does.
func TestCompositeHiddenTabsRefuseKeys(t *testing.T) {
	f := compositeFake(t)
	a, db, _ := showComposite(t, f, nodeData{Type: NodeTable, Schema: "app", Name: "orders"})
	p := db.objectPane
	db.SetActive(true)
	db.SetBounds(0, 0, 100, 7) // the title row, then a body of 6
	if p.tabs.Rects().Tabs.H != 0 {
		t.Fatalf("fixture still shows the strip: %+v", p.tabs.Rects())
	}
	for _, zone := range []objectDetailZone{objectSummary, objectChild} {
		p.focusGroup.Select(zone)
		if db.HandleKey(ctrlKey(tcell.KeyPgDn)); p.child.currentNode.data.Type != NodeColumns {
			t.Fatalf("hidden tabs moved to %v from zone %v", p.child.currentNode.data.Type, zone)
		}
	}
	db.SetBounds(0, 0, 100, 30)
	if !db.HandleKey(ctrlKey(tcell.KeyPgDn)) {
		t.Fatal("visible tabs refused Ctrl+PgDn")
	}
	waitComposite(t, a, db)
	if p.child.currentNode.data.Type != NodeConstraints {
		t.Errorf("Ctrl+PgDn showed %v, want Constraints", p.child.currentNode.data.Type)
	}
}

// The composite shrunk: the strip hides on a short body, and Ctrl+PgDn
// then shows no folder unseen; a list showing no data row is no Tab stop;
// grown back, both act again.
func TestCompositeSmallLayouts(t *testing.T) {
	f := compositeFake(t)
	a, db, _ := showComposite(t, f, nodeData{Type: NodeTable, Schema: "app", Name: "orders"})
	p := db.objectPane
	db.SetActive(true)
	db.SetBounds(0, 0, 100, 7) // a body of six rows
	if p.detailTabsRect().H != 0 || p.child.Bounds() != p.tabs.Rects().Content || p.child.Bounds().H <= 0 {
		t.Fatalf("a six-row body kept the strip %v, or the list lost its rows %v", p.detailTabsRect(), p.child.Bounds())
	}
	// With the strip hidden the key falls to the focused part (gossms keeps
	// it there too; nothing app-wide binds it): no folder changes unseen.
	if db.HandleKey(ctrlKey(tcell.KeyPgDn)); p.tabs.ActiveIndex() != 0 || p.child.currentNode.data.Type != NodeColumns {
		t.Fatalf("Ctrl+PgDn with the strip hidden showed another folder: tab %d, %v", p.tabs.ActiveIndex(), p.child.currentNode.data.Type)
	}
	db.SetBounds(0, 0, 100, 4)
	if !gridShowsNoRows(p.child.grid) {
		t.Fatalf("a list of %v counts as visible", p.child.grid.Bounds())
	}
	db.FocusEntry(true)
	if p.focusGroup.Selected() == objectChild {
		t.Error("Shift+Tab entry landed on a list showing no row")
	}
	assertDrawsInside(t, db)
	db.SetBounds(0, 0, 100, 30)
	if !db.HandleKey(ctrlKey(tcell.KeyPgDn)) {
		t.Fatal("a visible strip refused Ctrl+PgDn")
	}
	waitComposite(t, a, db)
	if p.child.currentNode.data.Type != NodeConstraints || p.propsRect.W != db.bodyRect().W {
		t.Errorf("Ctrl+PgDn showed %v, want Constraints", p.child.currentNode.data.Type)
	}
}
