package tui

import (
	"slices"
	"testing"
)

// A group's Details run as its folder's — the folder's type, label and
// filter, the group's database and connection, and no schema, so the
// folder's loader lists what it lists for the folder itself.
func TestSchemaGroupFolder(t *testing.T) {
	a := newTestApp()
	a.groupBySchema = true
	folder := groupTree(t, a, NodeViews, obj(NodeView, "public", "v1"), obj(NodeView, "app", "v2"))
	folder.data.Filter = &nodeFilter{criteria: []filterCriterion{{prop: filterProp{id: fpName, name: "Name"}, op: opContains, value: "v"}}}
	a.explorer.applyGrouping(folder)
	g := folder.Children[1]
	if g.data.Type != NodeSchemaGroup || g.data.Schema != "public" {
		t.Fatalf("children[1] = %v %q, want the public group", g.data.Type, g.data.Schema)
	}
	got := schemaGroupFolder(g)
	if got.data.Type != NodeViews || got.data.Schema != "" || got.data.DBName != "db1" ||
		got.data.conn != folder.data.conn || got.data.Filter != folder.data.Filter || got.label != folder.label {
		t.Errorf("schemaGroupFolder = %q %+v, want the Views folder's type, label, filter and connection, no schema", got.label, got.data)
	}
	if got == g || g.data.Type != NodeSchemaGroup {
		t.Error("schemaGroupFolder must return a snapshot, leaving the group as it was")
	}
}

// A group keeps its schema's objects' rows, by the objects (not the Name
// cell), case-sensitively as the groups are; a sub-folder's row has no
// schema and goes; rows it cannot attribute are dropped.
func TestRowsInSchema(t *testing.T) {
	rows := [][]string{{"System Views"}, {"app.a"}, {"web.b"}, {"app.c"}, {"App.d"}}
	objs := []nodeData{{Type: NodeSystemViews}, {Type: NodeView, Schema: "app", Name: "a"}, {Type: NodeView, Schema: "web", Name: "b"},
		{Type: NodeView, Schema: "app", Name: "c"}, {Type: NodeView, Schema: "App", Name: "d"}}
	gotRows, gotObjs := rowsInSchema(rows, objs, "app")
	if want := [][]string{{"app.a"}, {"app.c"}}; !slices.EqualFunc(gotRows, want, slices.Equal) {
		t.Errorf("rows = %q, want %q", gotRows, want)
	}
	if len(gotObjs) != 2 || gotObjs[0].Name != "a" || gotObjs[1].Name != "c" {
		t.Errorf("objs = %+v, want a and c alongside their rows", gotObjs)
	}
	if r, o := rowsInSchema(rows, objs[:3], "app"); r != nil || o != nil {
		t.Errorf("rows without a parallel object list: got %q %+v, want none", r, o)
	}
}

// A grouped folder's rows are its schemas in the tree's order
// (case-insensitive, first seen breaking ties), each counted, with no row
// for a sub-folder; each row stands for its group, keyed as the tree's.
func TestSchemaCountRows(t *testing.T) {
	folder := nodeData{Type: NodeFunctions, DBName: "db1"}
	objs := []nodeData{
		{Type: NodeSystemFunctions},
		{Type: NodeFunction, Schema: "sales"}, {Type: NodeFunction, Schema: "public"},
		{Type: NodeFunction, Schema: "Sales"}, {Type: NodeFunction, Schema: "public"},
		{Type: NodeFunction, Schema: "app"},
	}
	want := [][]string{{"app", "1"}, {"public", "2"}, {"sales", "1"}, {"Sales", "1"}}
	rows, groups := schemaCountRows(folder, objs)
	if !slices.EqualFunc(rows, want, slices.Equal) {
		t.Errorf("rows = %q, want %q", rows, want)
	}
	if g := groups[3]; g.key() != (nodeKey{Type: NodeSchemaGroup, DBName: "db1", Schema: "Sales"}) || g.GroupOf != NodeFunctions {
		t.Errorf("Sales row's object = %+v, want its group", g)
	}
	if rows, _ := schemaCountRows(folder, nil); len(rows) != 0 {
		t.Errorf("no objects: rows = %q, want none", rows)
	}
}

// A grouped folder's schema row drills into its group.
func TestGroupedFolderRowDrillsIntoItsGroup(t *testing.T) {
	a := newTestApp()
	a.groupBySchema = true
	folder := groupTree(t, a, NodeTables, obj(NodeTable, "public", "a"), obj(NodeTable, "app", "b"))
	pane := a.newDetailBrowser()
	pane.SetBounds(0, 0, 80, 20)
	pane.currentNode = folder
	rows, groups := schemaCountRows(folder.data, []nodeData{folder.Children[0].Children[0].data, folder.Children[1].Children[0].data})
	pane.showRows(groupedFolderColumns, rows, groups)
	doubleClickRow(pane, 1)
	if got := a.explorer.Selected(); got == nil || got.data.Type != NodeSchemaGroup || got.data.Schema != "public" {
		t.Errorf("selected %v, want the public group", got)
	}
}

// A cached Details entry for a grouped folder or a group was built in the
// other mode, so the toggle drops it; every other node's entry is kept.
func TestGroupToggleInvalidatesDetails(t *testing.T) {
	a := newTestApp()
	folder := groupTree(t, a, NodeTables, obj(NodeTable, "public", "A"))
	other := subFolder(NodeRules)
	a.detailBrowser = NewDetailBrowser()
	dbr := a.detailBrowser

	a.toggleGroupBySchema()
	group := folder.Children[0]
	if group.data.Type != NodeSchemaGroup {
		t.Fatalf("children[0] = %v, want a schema group", group.data.Type)
	}
	for _, n := range []*explorerNode{folder, group, other, folder.Parent} {
		dbr.cache[n] = &detailResult{cols: []string{"Name"}}
	}
	a.toggleGroupBySchema()
	for n, want := range map[*explorerNode]bool{folder: false, group: false, other: true, folder.Parent: true} {
		if _, ok := dbr.cache[n]; ok != want {
			t.Errorf("%s: cached = %v after the toggle, want %v", n.label, ok, want)
		}
	}
}
