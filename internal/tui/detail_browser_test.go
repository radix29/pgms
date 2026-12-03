package tui

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
	dbconn "github.com/radix29/pgms/internal/db"
)

// newConnectedNode builds a standalone leaf with no listing folder above it
// (fetchNodeDetails answers it from the node alone, never touching
// sc.Server) on a connection that reads open — safe for ShowNodeDetails'
// cache and dispatch logic without a server.
func newConnectedNode(label string) (*explorerNode, *dbconn.ServerConn) {
	sc := &dbconn.ServerConn{}
	return &explorerNode{label: label, data: nodeData{Type: NodeColumn, Name: label, conn: sc}}, sc
}

func TestShowNodeDetailsUsesCache(t *testing.T) {
	a := newTestApp()
	node, _ := newConnectedNode("cached-node")

	db := NewDetailBrowser()
	db.cache[node] = &detailResult{
		cols: propertyValueColumns,
		rows: [][]string{{"Name", "cached-node"}, {"Type", "Column"}},
	}

	db.ShowNodeDetails(a, node)

	if got := db.grid.Row(0); got[1] != "cached-node" {
		t.Fatalf("grid row 0 = %v, want cached data to be shown synchronously", got)
	}
	if db.grid.Status() == "Loading..." {
		t.Error("status = Loading..., want the cached result applied instead of a fresh fetch")
	}
	if got, want := db.Title(), detailTitlePrefix+" — cached-node"; got != want {
		t.Errorf("title = %q, want %q", got, want)
	}
}

// RefreshCurrent refetches the node the panel is displaying, not whatever the
// explorer has selected, and leaves other nodes' entries alone.
func TestRefreshCurrentRefetchesThePanelsOwnNode(t *testing.T) {
	a := newTestApp()
	shown, _ := newConnectedNode("shown-node")
	other, _ := newConnectedNode("other-node")

	db := NewDetailBrowser()
	db.cache[shown] = &detailResult{cols: propertyValueColumns, rows: [][]string{{"Name", "stale"}}}
	db.cache[other] = &detailResult{cols: propertyValueColumns, rows: [][]string{{"Name", "other"}}}
	db.ShowNodeDetails(a, shown)

	db.RefreshCurrent(a)

	if _, ok := db.cache[shown]; ok {
		t.Error("cache still has an entry for the displayed node after RefreshCurrent")
	}
	if _, ok := db.cache[other]; !ok {
		t.Error("RefreshCurrent dropped the cache entry for a node it isn't showing")
	}
	if db.grid.Status() != "Loading..." {
		t.Errorf("status = %q, want Loading... after RefreshCurrent", db.grid.Status())
	}
	// The refetch lands and is cached.
	drainUntil(t, a, func() bool { _, ok := db.cache[shown]; return ok }, "the refetch to be cached")
}

// RefreshCurrent with nothing displayed is a no-op, not a fetch for a nil
// node — the panel is in that state right after PurgeConn empties it.
func TestRefreshCurrentWithNoNodeIsANoOp(t *testing.T) {
	a := newTestApp()
	db := NewDetailBrowser()
	db.RefreshCurrent(a)
	if db.grid.Status() == "Loading..." {
		t.Error("RefreshCurrent started a fetch with no node displayed")
	}
}

func TestInvalidateRefetchesOnlyTheDisplayedNode(t *testing.T) {
	a := newTestApp()
	nodeA, _ := newConnectedNode("node-a")
	nodeB, _ := newConnectedNode("node-b")

	db := NewDetailBrowser()
	db.cache[nodeA] = &detailResult{cols: propertyValueColumns, rows: [][]string{{"Name", "a"}}}
	db.cache[nodeB] = &detailResult{cols: propertyValueColumns, rows: [][]string{{"Name", "b"}}}
	db.ShowNodeDetails(a, nodeB)

	db.Invalidate(a, nodeA)
	if _, ok := db.cache[nodeA]; ok {
		t.Error("cache still has an entry for nodeA after Invalidate")
	}
	if got := db.grid.Row(0); got[1] != "b" {
		t.Errorf("grid row 0 = %v, want nodeB's cached data still shown", got)
	}

	db.Invalidate(a, nodeB)
	if db.grid.Status() != "Loading..." {
		t.Errorf("status = %q, want Loading... (Invalidate refetches the displayed node)", db.grid.Status())
	}

	var nilPane *DetailBrowser
	nilPane.Invalidate(a, nodeA) // must not panic: newTestApp has no pane
}

func TestShowNodeDetailsNotConnected(t *testing.T) {
	a := newTestApp()
	sc := &dbconn.ServerConn{}
	sc.Close()
	node := &explorerNode{label: "n", data: nodeData{Type: NodeColumn, conn: sc}}

	db := NewDetailBrowser()
	db.ShowNodeDetails(a, node)

	if got := db.grid.Row(0); got[1] != "Not connected" {
		t.Errorf("grid row 0 = %v, want a Not connected status row", got)
	}
}

// A node's rows must not stay on screen under "Loading..." for another node:
// a double-click would drill from them.
func TestShowNodeDetailsLoadingDropsThePreviousNode(t *testing.T) {
	a := newTestApp()
	prev, _ := newConnectedNode("prev")
	next, _ := newConnectedNode("next")
	db := NewDetailBrowser()
	db.cache[prev] = &detailResult{cols: []string{"Name"}, rows: [][]string{{"x"}},
		objs: []nodeData{{Type: NodeColumn, Name: "x"}}}
	db.ShowNodeDetails(a, prev)
	if db.rowObjsNode != prev {
		t.Fatal("the cached rows' objects were not installed")
	}
	db.ShowNodeDetails(a, next)
	if db.grid.Row(0) != nil || db.rowObjs != nil || db.rowObjsNode != nil {
		t.Errorf("loading another node kept row %v and objects %v", db.grid.Row(0), db.rowObjs)
	}
}

// The title bar's refresh button runs OnRefresh on a fresh press only, not
// on the held-button resends before the release.
func TestRefreshButtonFiresOnceOnPress(t *testing.T) {
	db := NewDetailBrowser()
	db.SetBounds(0, 0, 80, 20)
	fired := 0
	db.OnRefresh = func() { fired++ }

	x, y := db.refreshRect.X, db.refreshRect.Y
	db.HandleMouse(tcell.NewEventMouse(x, y, tcell.Button1, 0))
	db.HandleMouse(tcell.NewEventMouse(x, y, tcell.Button1, 0))
	if fired != 1 {
		t.Fatalf("OnRefresh fired %d times on press+hold, want 1", fired)
	}
	db.HandleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, 0))
	db.HandleMouse(tcell.NewEventMouse(x, y, tcell.Button1, 0))
	if fired != 2 {
		t.Fatalf("OnRefresh fired %d times after release + fresh press, want 2", fired)
	}
}

// A press below the title bar reaches the grid.
func TestRefreshButtonMissDelegatesToGrid(t *testing.T) {
	db := NewDetailBrowser()
	db.SetBounds(0, 0, 80, 20)
	db.OnRefresh = func() { t.Error("OnRefresh fired for a press outside the button") }
	db.grid.SetData(propertyValueColumns, [][]string{{"Name", "a"}, {"Type", "b"}})

	db.HandleMouse(tcell.NewEventMouse(2, db.refreshRect.Y+4, tcell.Button1, 0))
	if db.grid.SelectedRow() != 1 {
		t.Errorf("grid selected row = %d, want 1 (press should reach the grid)", db.grid.SelectedRow())
	}
}

// The pane is wired into the app: it is the first panel and can't be
// closed, a tree selection shows the node in it, and a disconnect empties it.
func TestDetailsFollowTheTreeAndTheConnection(t *testing.T) {
	a := newFrameApp(100, 30)
	if a.panels.PanelAt(0) != a.detailBrowser || a.detailBrowser.Closable() {
		t.Fatal("Object Explorer Details is not the first, unclosable panel")
	}
	sc := addTestConn(a, "srv")
	root := a.explorer.tree.Roots()[0]
	a.explorer.tree.Load = func(*explorerNode) {}
	folder := testFolder(sc, NodeRoles)
	a.explorer.SetChildren(root, []*explorerNode{folder})
	root.Expanded = true
	a.explorer.rebuild()
	a.explorer.view.SelectID(folder.ID())
	if a.detailBrowser.currentNode != folder || !strings.HasSuffix(a.detailBrowser.Title(), "— Roles") {
		t.Fatalf("selecting Roles showed %q", a.detailBrowser.Title())
	}
	drainUntil(t, a, func() bool { return len(a.detailBrowser.perm) == 2 }, "the Roles folder's two folders")
	if _, ok := a.detailBrowser.cache[folder]; !ok {
		t.Fatal("the Roles folder's details were not cached")
	}
	// A Refresh (F5) of the node re-reads its Details too.
	a.explorer.Reload(folder)
	if _, ok := a.detailBrowser.cache[folder]; ok || a.detailBrowser.grid.Status() != "Loading..." {
		t.Error("Refresh of the node shown left its Details as they were")
	}
	drainUntil(t, a, func() bool { return len(a.detailBrowser.perm) == 2 }, "the refetched folders")

	a.disconnect(sc)
	if a.detailBrowser.currentNode != nil || a.detailBrowser.Title() != detailTitlePrefix || len(a.detailBrowser.cache) != 0 {
		t.Errorf("after the disconnect: node %v, title %q, %d cached", a.detailBrowser.currentNode,
			a.detailBrowser.Title(), len(a.detailBrowser.cache))
	}
}

// A folder lists its children as the tree's loader builds them: an object's
// cells under the folder's columns, a sub-folder by its label, each row's
// object its node's data.
func TestFolderDetailsListTheLoadersChildren(t *testing.T) {
	f, l := fakeLoader(t)
	f.On("FROM pg_catalog.pg_class c\nJOIN", rowsOf(tableTypes,
		tableRow("app", "orders", "", false),
		tableRow("app", "orders_2026", "", true)))
	r := folderDetails(l, l.folder(NodeTables, pgmotest.DefaultDatabase))
	if r.err != nil {
		t.Fatal(r.err)
	}
	if wantCols := slices.Concat(tableColumns, tableSizeColumns); !slices.Equal(r.cols, wantCols) {
		t.Errorf("cols = %v, want %v", r.cols, wantCols)
	}
	// The size columns wait for the fill: "…" on a table, blank on the
	// System Tables row.
	want := [][]string{
		{"System Tables", "", "", "", "", "", "", "", "", ""},
		{"app.orders", "own", "table", "permanent", "0", "", "Off", "…", "…", "…"},
	}
	if r.fill == nil || r.fill.of != NodeTable || r.fill.whole == nil {
		t.Errorf("fill = %+v, want the Tables' whole-folder read", r.fill)
	}
	if !reflect.DeepEqual(r.rows, want) {
		t.Errorf("rows = %q, want %q", r.rows, want)
	}
	if len(r.objs) != 2 || r.objs[0].Type != NodeSystemTables || r.objs[1].key() != (nodeKey{Type: NodeTable, DBName: pgmotest.DefaultDatabase, Schema: "app", Name: "orders"}) {
		t.Errorf("objs = %+v", r.objs)
	}

	// A folder with no columns of its own lists its children by name.
	roles := folderDetails(l, l.folder(NodeRoles, ""))
	if !slices.Equal(roles.cols, []string{"Name"}) || !reflect.DeepEqual(roles.rows, [][]string{{"Login Roles"}, {"Group Roles"}}) {
		t.Errorf("Roles = %v %q", roles.cols, roles.rows)
	}
}

// An object's record reads its folder's listing narrowed to it — the name
// and schema in the query, quoted so they fold back exactly — and leads
// with the object's own folders.
func TestObjectDetailsReadTheNarrowedListing(t *testing.T) {
	f, l := fakeLoader(t)
	f.On("FROM pg_catalog.pg_class c\nJOIN", rowsOf(tableTypes, tableRow("App", "Orders", "", false)))
	folder := l.folder(NodeTables, pgmotest.DefaultDatabase)
	table := l.schemaNode(NodeTable, pgmotest.DefaultDatabase, "App", "Orders", "")
	table.Parent = folder

	listing := detailListing(table)
	r := fetchNodeDetails(l.ctx, l.sc, table.snapshot(), listing)
	if r.err != nil {
		t.Fatal(r.err)
	}
	var args []any
	for _, q := range f.Queries() {
		if strings.Contains(q.Text, "pg_class c\nJOIN") {
			args = q.Args
		}
	}
	if !slices.Contains(args, any("Orders")) || !slices.Contains(args, any("App")) {
		t.Errorf("listing args = %v, want the exact name and schema", args)
	}
	if folder.data.Filter != nil {
		t.Error("narrowing wrote a filter into the live folder")
	}
	if !isPropertyValueColumns(r.cols) {
		t.Fatalf("cols = %v, want a record", r.cols)
	}
	if r.rows[0][0] != "Columns" || r.rows[0][1] != detailFolderValue {
		t.Errorf("first row = %v, want the Columns folder", r.rows[0])
	}
	for _, want := range [][]string{{"Name", "Orders"}, {"Schema", "App"}, {"Type", "Table"}, {"Owner", "own"}, {"Row Security", "Off"}} {
		if !slices.ContainsFunc(r.rows, func(row []string) bool { return slices.Equal(row, want) }) {
			t.Errorf("record lacks %v: %q", want, r.rows)
		}
	}
	if slices.ContainsFunc(r.rows, func(row []string) bool { return row[0] == "Name" && row[1] == "App.Orders" }) {
		t.Error("the record's Name is the list's schema.name cell")
	}
}

// An object its listing no longer has says so, rather than showing what the
// tree last read.
func TestObjectDetailsOfADroppedObject(t *testing.T) {
	f, l := fakeLoader(t)
	f.On("FROM pg_catalog.pg_class c\nJOIN", rowsOf(tableTypes))
	folder := l.folder(NodeTables, pgmotest.DefaultDatabase)
	table := l.schemaNode(NodeTable, pgmotest.DefaultDatabase, "app", "gone", "")
	table.Parent = folder
	r := fetchNodeDetails(l.ctx, l.sc, table.snapshot(), detailListing(table))
	if r.err == nil || !strings.Contains(r.err.Error(), "no longer exists") {
		t.Errorf("err = %v, want the object reported gone", r.err)
	}
}

// narrowFilter adds Name (and Schema where the folder has one) to the
// folder's own criteria, quoted; a setting's name goes bare, as pgmo
// compares it case-insensitively; a folder taking no filter is left as is.
func TestNarrowFilter(t *testing.T) {
	own := &nodeFilter{criteria: []filterCriterion{{prop: filterProp{id: fpName, name: "Name"}, op: opContains, value: "ord"}}}
	got := narrowFilter(own, NodeTables, nodeData{Schema: "Sales", Name: "Order"}).objectFilter(pgmo.ObjectFilter{})
	if len(got.Name) != 2 || got.Name[1] != (pgmo.TextCriterion{Op: pgmo.TextEquals, Value: `"Order"`}) ||
		len(got.Schema) != 1 || got.Schema[0].Value != `"Sales"` {
		t.Errorf("Tables narrowed = %+v", got)
	}
	if len(own.criteria) != 1 {
		t.Error("narrowing wrote into the folder's own filter")
	}
	if got := narrowFilter(nil, NodeSettings, nodeData{Name: "DateStyle"}).objectFilter(pgmo.ObjectFilter{}); got.Name[0].Value != "DateStyle" {
		t.Errorf("Settings narrowed to %q, want the bare name", got.Name[0].Value)
	}
	if got := narrowFilter(nil, NodeExtensions, nodeData{Name: "postgis"}).objectFilter(pgmo.ObjectFilter{}); len(got.Schema) != 0 {
		t.Errorf("an extension (no Schema in its node) narrowed on schema %+v", got.Schema)
	}
	if got := narrowFilter(own, NodeColumns, nodeData{Name: "id"}); got != own {
		t.Error("a folder with no filter got one")
	}
}

// Every object's cells line up with its folder's columns: a short row would
// put each value under the wrong header (and detailRow drops it to a label).
func TestDetailCellsMatchTheirColumns(t *testing.T) {
	for folder, d := range map[NodeType]*nodeDetail{
		NodeDatabases:           databaseDetail(&pgmo.Database{}),
		NodeLoginRoles:          roleDetail(&pgmo.Role{}),
		NodeTablespaces:         tablespaceDetail(&pgmo.Tablespace{}),
		NodeSettings:            settingDetail(&pgmo.Setting{}),
		NodeSchemas:             schemaDetail(&pgmo.Schema{}),
		NodeTables:              tableDetail(&pgmo.Table{}),
		NodeViews:               viewDetail(&pgmo.View{}),
		NodeMaterializedViews:   materializedViewDetail(&pgmo.MaterializedView{}),
		NodeForeignTables:       foreignTableDetail(&pgmo.ForeignTable{}),
		NodeFunctions:           functionDetail(&pgmo.Function{}),
		NodeProcedures:          procedureDetail(&pgmo.Procedure{}),
		NodeAggregates:          aggregateDetail(&pgmo.Aggregate{}),
		NodeSequences:           sequenceDetail(&pgmo.Sequence{}),
		NodeDataTypes:           typeDetail(&pgmo.Type{}),
		NodeDomains:             domainDetail(&pgmo.Domain{}),
		NodeExtensions:          extensionDetail(&pgmo.Extension{}),
		NodeEventTriggers:       eventTriggerDetail(&pgmo.EventTrigger{}),
		NodeForeignDataWrappers: foreignDataWrapperDetail(&pgmo.ForeignDataWrapper{}),
		NodeColumns:             columnDetail(&pgmo.Column{}),
		NodeConstraints:         constraintDetail(&pgmo.Constraint{}),
		NodeIndexes:             indexDetail(&pgmo.Index{}),
		NodeTriggers:            triggerDetail(&pgmo.Trigger{}),
		NodePolicies:            policyDetail(&pgmo.Policy{}),
		NodePartitions:          partitionDetail(pgmo.ChildTable{}),
		NodeRules:               ruleDetail(&pgmo.Rule{}),
		NodeStatistics:          statisticDetail(&pgmo.StatisticsObject{}),
	} {
		if got, want := len(d.cells), len(folderColumns(folder)); got != want {
			t.Errorf("%s: %d cells for %d columns", nodeTypeName(folder), got, want)
		}
		// A record lists Name and Type itself (and the Schema of a node that
		// has one: an extension's is a column), then the columns, then the
		// extra rows: no property may appear twice.
		seen := map[string]bool{"Name": true, "Type": true}
		for _, c := range folderColumns(folder)[1:] {
			if seen[c] {
				t.Errorf("%s: column %q repeats a record property", nodeTypeName(folder), c)
			}
			seen[c] = true
		}
		for _, e := range d.extra {
			if seen[e[0]] {
				t.Errorf("%s: extra row %q repeats a record property", nodeTypeName(folder), e[0])
			}
			seen[e[0]] = true
		}
	}
	// Every folder listing objects has its columns, its System twin
	// included; only a folder of folders lists by name.
	foldersOnly := map[NodeType]bool{NodeRoles: true}
	for ft := range childLoaders {
		if _, ok := detailColumns[ft]; isContainerNode(ft) && !ok && !foldersOnly[ft] {
			t.Errorf("%s lists objects but has no Details columns", nodeTypeName(ft))
		}
	}
}

// A record names its object, says where it lives (a part's relation, an
// object's schema) and its type, then the cells under their columns and the
// extra rows.
func TestDetailProps(t *testing.T) {
	col := &explorerNode{label: "id (integer, not null)",
		data:   nodeData{Type: NodeColumn, Schema: "app", Name: "id", Table: "orders", Relation: NodeTable},
		detail: &nodeDetail{cells: []string{"id", "integer"}, extra: [][]string{{"Position", "1"}}}}
	want := [][]string{{"Name", "id"}, {"Table", "app.orders"}, {"Type", "Column"}, {"Data Type", "integer"}, {"Position", "1"}}
	if got := col.detailProps([]string{"Name", "Data Type"}); !reflect.DeepEqual(got, want) {
		t.Errorf("column record = %q, want %q", got, want)
	}
	stat := &explorerNode{data: nodeData{Type: NodeStatistic, Schema: "other", Name: "s", Table: "orders"}}
	if got := stat.detailProps(nil); !reflect.DeepEqual(got, [][]string{{"Name", "s"}, {"Schema", "other"}, {"Type", "Statistic"}}) {
		t.Errorf("statistic record = %q: its schema is its own, not its table's", got)
	}
}
