package tui

import (
	"slices"
	"strings"
	"testing"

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
	d.On("FROM pg_catalog.pg_stat_all_tables s", rowsOf(nil))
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
				if text, _, _ := scr.Get(x, y); !db.rect.Contains(x, y) && text != "#" {
					t.Fatalf("a %v panel drew outside its bounds at (%d,%d)", size, x, y)
				}
			}
		}
	}
	db.SetBounds(0, 0, 100, 30)
}

func paneKey(k tcell.Key) *tcell.EventKey { return tcell.NewEventKey(k, "", tcell.ModNone) }

// A table's Details is the composite: its folders in a narrow selector
// beside its metrics, the first folder listed by the embedded grid below,
// a folder selected in the selector listed there, F5 keeping the folder
// selected, Tab cycling the selector and the grid and leaving the last for
// Object Explorer, and leaving the table dropping it all.
func TestTableDetailsComposite(t *testing.T) {
	f := compositeFake(t)
	a, db, node := showComposite(t, f, nodeData{Type: NodeTable, Schema: "app", Name: "orders"})
	p := db.objectPane
	if p == nil || p.child == nil || p.definition != nil {
		t.Fatalf("pane %+v: want a table composite", p)
	}
	want := []string{"Columns", "Constraints", "Indexes", "Triggers", "Policies", "Rules", "Statistics"}
	if got := column(db, "Name"); !slices.Equal(got, want) {
		t.Errorf("selector %q, want %q", got, want)
	}
	if c := p.child.currentNode; c.data.Type != NodeColumns || c.Parent != node || c.data.Name != "orders" {
		t.Errorf("child shows %+v, want the table's Columns", c.data)
	}
	drainUntil(t, a, func() bool { return propertyValue(p, "Total Size") != "" }, "the metrics")
	for label, want := range map[string]string{
		"Name": "orders", "Owner": "own", "Columns": "0", "Rows (est.)": "N/A",
		"Data Size": core.FormatBytes(8192), "Total Size": core.FormatBytes(24576), "Last Vacuum": "N/A",
	} {
		if got := propertyValue(p, label); got != want {
			t.Errorf("%s = %q, want %q", label, got, want)
		}
	}

	if r := db.grid.Bounds(); r.W != objectSelectorWidth || r.Y != 1 || p.propsRect.X != r.X+r.W+1 {
		t.Errorf("selector %v, summary %v: want a %d-wide selector, the summary beside it", r, p.propsRect, objectSelectorWidth)
	}
	if c := p.child.rect; c.Y <= db.grid.Bounds().Bottom() || c.Bottom() > db.rect.Bottom() {
		t.Errorf("child %v not below the selector in %v", c, db.rect)
	}
	assertDrawsInside(t, db)

	db.SetActive(true)
	for range 3 {
		db.HandleKey(paneKey(tcell.KeyDown))
	}
	drainUntil(t, a, func() bool {
		c := p.child.currentNode
		return c.data.Type == NodeTriggers && p.child.run.Idle()
	}, "the Triggers folder")
	if got := column(p.child, "Name"); len(got) != 1 || !strings.Contains(got[0], "touch_orders") {
		t.Errorf("Triggers listed %q, want touch_orders", got)
	}
	triggers := p.child.currentNode

	db.HandleKey(paneKey(tcell.KeyF5))
	waitComposite(t, a, db)
	if db.objectPane != p || p.child.currentNode != triggers || db.grid.SelectedRow() != 3 {
		t.Errorf("F5 moved the composite: pane kept %v, folder %v, row %d", db.objectPane == p, p.child.currentNode.label, db.grid.SelectedRow())
	}

	if !db.HandleKey(paneKey(tcell.KeyTab)) || p.focused != objectChild || !p.child.active || db.grid.Focused() {
		t.Error("Tab from the selector did not focus the child grid alone")
	}
	if db.HandleKey(paneKey(tcell.KeyTab)) || p.focused != objectSelector {
		t.Error("Tab from the last part kept the focus in the panel")
	}
	if !db.HandleKey(paneKey(tcell.KeyBacktab)) || p.focused != objectChild {
		t.Error("Shift+Tab from the selector did not go back to the child grid")
	}

	db.ShowNodeDetails(a, nil)
	if db.objectPane != nil || !p.child.run.Idle() {
		t.Error("leaving the table kept its composite or its child's run")
	}
}

// A view's composite has its definition beside the selector, read as
// pgmo scripts it; the definition takes the clipboard while focused, keeps
// its selection across an unchanged Refresh, and Tab runs selector,
// definition, child.
func TestViewDetailsComposite(t *testing.T) {
	f := pgmotest.New(t)
	d := f.Database("appdb")
	d.On("WHERE c.relkind = 'v'", rowsOf(viewTypes, viewRow(" SELECT 1 AS one;")))
	d.On("FROM pg_catalog.pg_attribute a", rowsOf(nil))
	a, db, _ := showComposite(t, f, nodeData{Type: NodeView, Schema: "app", Name: "v"})
	p := db.objectPane
	if p == nil || p.child == nil || p.definition == nil {
		t.Fatalf("pane %+v: want a view composite", p)
	}
	if got := column(db, "Name"); !slices.Equal(got, []string{"Columns", "Triggers", "Rules"}) {
		t.Errorf("selector %q", got)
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
	if db.FocusedClipboardTarget() == core.ClipboardTarget(p.definition) {
		t.Error("the unfocused definition took the clipboard")
	}
	db.HandleKey(paneKey(tcell.KeyTab))
	if p.focused != objectDefinition || !p.definition.Focused() || db.FocusedClipboardTarget() != core.ClipboardTarget(p.definition) {
		t.Error("Tab from the selector did not give the definition the focus and the clipboard")
	}
	p.definition.SelectAll()
	db.HandleKey(paneKey(tcell.KeyF5))
	waitComposite(t, a, db)
	drainUntil(t, a, func() bool { return db.cache[db.currentNode] != nil }, "the refreshed definition")
	if p.definition.SelectedText() != want {
		t.Error("an unchanged Refresh dropped the definition's selection")
	}
	db.HandleKey(paneKey(tcell.KeyTab))
	if p.focused != objectChild {
		t.Error("Tab from the definition did not reach the child grid")
	}
	if db.HandleKey(paneKey(tcell.KeyTab)) || p.focused != objectSelector {
		t.Error("Tab from the child grid kept the focus in the panel")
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

// A failed folder read shows its error in the selector and the summary and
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
	for range 3 {
		db.HandleKey(paneKey(tcell.KeyDown))
	}
	drainUntil(t, a, func() bool { return p.child.currentNode.data.Type == NodeTriggers && p.child.run.Idle() }, "Triggers")
	if p.child.currentNode == triggers {
		t.Fatal("the composite listed the tree's own folder node")
	}
	if !a.drillIntoRow(p.child, 0) {
		t.Fatal("the embedded row drilled nowhere")
	}
	if a.explorer.Selected() != trig {
		t.Errorf("selected %v, want the tree's touch_orders", a.explorer.Selected())
	}
}
