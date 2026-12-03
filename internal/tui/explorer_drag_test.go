package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/core"
)

// The drop text is the name as a statement writes it, quoted only when
// needed (D14): schema objects qualified — an index and a statistics object
// too, unlike gossms's — a relation's other parts and schemaless objects
// bare, a routine without its arguments, a setting unquoted, a group its
// schema.
func TestExplorerDragText(t *testing.T) {
	n := func(nt NodeType, schema, name string) *explorerNode {
		return &explorerNode{data: nodeData{Type: nt, Schema: schema, Name: name, Table: "orders"}}
	}
	cases := []struct {
		node *explorerNode
		want string
	}{
		{n(NodeTable, "app", "orders"), "app.orders"},
		{n(NodeTable, "Sales", "Customers"), `"Sales"."Customers"`},
		{n(NodeTable, "app", "order"), `app."order"`}, // a keyword
		{n(NodeView, "app", `we"ird`), `app."we""ird"`},
		{n(NodeMaterializedView, "app", "mv"), "app.mv"},
		{n(NodeForeignTable, "app", "ft"), "app.ft"},
		{&explorerNode{data: nodeData{Type: NodeFunction, Schema: "app", Name: "cust_count", Args: "integer"}}, "app.cust_count"},
		{n(NodeProcedure, "app", "Run"), `app."Run"`},
		{n(NodeAggregate, "pg_catalog", "sum"), "pg_catalog.sum"},
		{n(NodeSequence, "app", "s"), "app.s"},
		{n(NodeDataType, "app", "mood"), "app.mood"},
		{n(NodeDomain, "app", "posint"), "app.posint"},
		{n(NodeIndex, "app", "orders_pkey"), "app.orders_pkey"},
		{n(NodeStatistic, "stats", "orders_st"), "stats.orders_st"},
		{n(NodeColumn, "app", "Id"), `"Id"`},
		{n(NodeConstraint, "app", "orders_pkey"), "orders_pkey"},
		{n(NodeTrigger, "app", "touch"), "touch"},
		{n(NodePolicy, "app", "own rows"), `"own rows"`},
		{n(NodeRule, "app", "r"), "r"},
		{n(NodeDatabase, "", "App"), `"App"`},
		{n(NodeSchema, "", "app"), "app"},
		{n(NodeLoginRole, "", "alice"), "alice"},
		{n(NodeGroupRole, "", "user"), `"user"`},
		{n(NodeTablespace, "", "pg_default"), "pg_default"},
		{n(NodeExtension, "", "pg_trgm"), "pg_trgm"},
		{n(NodeEventTrigger, "", "audit_ddl"), "audit_ddl"},
		{n(NodeForeignDataWrapper, "", "postgres_fdw"), "postgres_fdw"},
		{n(NodeSetting, "", "DateStyle"), "DateStyle"},
		{n(NodeSetting, "", "cron.database_name"), "cron.database_name"},
		{&explorerNode{data: nodeData{Type: NodeSchemaGroup, Schema: "Sales", GroupOf: NodeTables}}, `"Sales"`},
		{&explorerNode{data: nodeData{Type: NodeSchemaGroup, Schema: "app", GroupOf: NodeTables}}, "app"},
	}
	for _, c := range cases {
		if got := explorerDragText(c.node); got != c.want {
			t.Errorf("explorerDragText(%s %q.%q) = %s, want %s",
				nodeTypeName(c.node.data.Type), c.node.data.Schema, c.node.data.Name, got, c.want)
		}
	}
}

// Every object drags; no folder but a group does, nor the server root or a
// note. Over every NodeType, so a new one is decided.
func TestIsDraggableNode(t *testing.T) {
	for nt := NodeType(0); nt < nodeTypeCount; nt++ {
		want := !isContainerNode(nt) && nt != NodeServer && nt != NodeLoading && nt != NodeError
		if nt == NodeSchemaGroup {
			want = true
		}
		if got := isDraggableNode(nt); got != want {
			t.Errorf("isDraggableNode(%s) = %v, want %v", nodeTypeName(nt), got, want)
		}
	}
	for _, nt := range []NodeType{NodeTables, NodeColumns, NodeDatabases, NodeServer, NodeError} {
		if isDraggableNode(nt) {
			t.Errorf("%s drags", nodeTypeName(nt))
		}
	}
}

// newDragTestApp is the real frame (100x30) with one expanded server root
// holding count columns: draggable, and childless, so a click loads nothing.
func newDragTestApp(t *testing.T, count int) *App {
	t.Helper()
	a := newFrameApp(100, 30)
	sc := addTestConn(a, "testsrv")
	root := a.explorer.tree.Roots()[0]
	kids := make([]*explorerNode, count)
	for i := range kids {
		kids[i] = &explorerNode{label: "col", data: nodeData{Type: NodeColumn, Schema: "app", Name: "Col", conn: sc}}
	}
	root.Expanded = true
	a.explorer.SetChildren(root, kids)
	a.draw()
	return a
}

// dragLabelX is a column over every row's label, clear of the expander.
const dragLabelX = 10

// draggableRow is the screen row of the first draggable node.
func draggableRow(t *testing.T, a *App) int {
	t.Helper()
	for y := range 30 {
		if n := a.explorer.NodeAt(dragLabelX, y); n != nil && isDraggableNode(n.data.Type) {
			return y
		}
	}
	t.Fatal("no draggable row in the explorer pane")
	return 0
}

func draggedNode(a *App) *explorerNode {
	n, _ := a.drag.Payload()
	return n
}

func press(a *App, x, y int) { a.handleMouse(tcell.NewEventMouse(x, y, tcell.Button1, tcell.ModNone)) }
func release(a *App, x, y int) {
	a.handleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, tcell.ModNone))
}

// selectDraggable leaves the selection on a draggable node: arming once read
// Selected() rather than what the press landed on (gossms).
func selectDraggable(t *testing.T, a *App) {
	t.Helper()
	y := draggableRow(t, a)
	press(a, dragLabelX, y)
	release(a, dragLabelX, y)
	if n := a.explorer.Selected(); n == nil || !isDraggableNode(n.data.Type) {
		t.Fatalf("setup: selection is %+v", n)
	}
}

// A press on the tree's scrollbar or on blank space below the last row arms
// nothing, whatever is selected: an armed drag swallows every later event,
// which killed the scrollbar drag in gossms.
func TestPressOffANodeDoesNotArmADrag(t *testing.T) {
	a := newDragTestApp(t, 60)
	selectDraggable(t, a)
	sbX := a.explorerSplit.FirstRect().Right() - 1
	press(a, sbX, 10)
	if draggedNode(a) != nil {
		t.Error("a press on the scrollbar armed a node drag")
	}
	release(a, sbX, 10)

	a = newDragTestApp(t, 2)
	selectDraggable(t, a)
	press(a, dragLabelX, 20)
	if draggedNode(a) != nil {
		t.Error("a press on blank space armed a node drag")
	}
	release(a, dragLabelX, 20)
}

// A press on a node's row arms that node; the drag starts only past the
// threshold; a release ends it.
func TestNodeDragArmsAndStartsPastThreshold(t *testing.T) {
	a := newDragTestApp(t, 5)
	y := draggableRow(t, a)
	press(a, dragLabelX, y)
	press(a, dragLabelX+core.DefaultDragThreshold-1, y)
	if n := draggedNode(a); n == nil || n.data.Type != NodeColumn {
		t.Fatalf("armed %+v, want the column under the press", n)
	}
	if a.drag.Active() {
		t.Fatal("the drag started before the threshold")
	}
	press(a, dragLabelX+core.DefaultDragThreshold, y)
	if !a.drag.Active() {
		t.Fatal("the drag did not start past the threshold")
	}
	release(a, dragLabelX, y)
	if draggedNode(a) != nil || a.drag.Active() {
		t.Error("release left the drag armed")
	}
	if a.statusText == "Drop target must be a query window to insert \"Col\"" {
		t.Error("a drop back on Object Explorer reported a refusal; it is a cancel")
	}
}

// While started, the ghost carries the drop text next to the pointer.
func TestDragGhostShowsTheDropText(t *testing.T) {
	a := newDragTestApp(t, 5)
	y := draggableRow(t, a)
	press(a, dragLabelX, y)
	press(a, 60, 12)
	a.draw()
	if x, gy, ok := screenOf(a).Find(`"Col"`); !ok || gy != 12 || x != 61 {
		t.Errorf("ghost at (%d,%d) found=%v, want (61,12)", x, gy, ok)
	}
	release(a, 60, 12)
	a.draw()
	if _, gy, ok := screenOf(a).Find(`"Col"`); ok && gy == 12 {
		t.Error("the ghost outlived the release")
	}
}

// A drop outside Object Explorer says why nothing was inserted, naming the
// text it would have; there is no query editor yet (P9).
func TestDropOutsideTheExplorerSaysWhy(t *testing.T) {
	a := newDragTestApp(t, 5)
	y := draggableRow(t, a)
	press(a, dragLabelX, y)
	press(a, 60, 12)
	release(a, 60, 12)
	if want := `Drop target must be a query window to insert "Col"`; a.statusText != want {
		t.Errorf("status = %q, want %q", a.statusText, want)
	}
}

// A dialog opened mid-drag swallows the drop, and hiding Object Explorer
// cancels the drag outright.
func TestDropIsCancelledByADialogOrHidingTheExplorer(t *testing.T) {
	a := newDragTestApp(t, 5)
	y := draggableRow(t, a)
	press(a, dragLabelX, y)
	press(a, 60, 12)
	before := a.statusText
	a.helpDialog().Show()
	a.modals.Sync()
	release(a, 60, 12)
	if a.statusText != before {
		t.Errorf("a drop under a dialog set the status %q", a.statusText)
	}
	if draggedNode(a) != nil {
		t.Error("the release left the drag armed")
	}

	a = newDragTestApp(t, 5)
	press(a, dragLabelX, y)
	press(a, 60, 12)
	a.hideExplorer()
	if draggedNode(a) != nil || a.drag.Active() {
		t.Error("hiding Object Explorer left the drag armed")
	}
}

// A schema group drags its schema; a press on its row arms the group, not
// an object inside it.
func TestSchemaGroupDrag(t *testing.T) {
	a := newDragTestApp(t, 0)
	a.groupBySchema = true
	root := a.explorer.tree.Roots()[0]
	folder := &explorerNode{label: "Tables", explorerItem: explorerItem{Expanded: true},
		data: nodeData{Type: NodeTables, DBName: "db1", conn: root.data.conn}}
	a.explorer.SetChildren(root, []*explorerNode{folder})
	a.explorer.SetChildren(folder, []*explorerNode{obj(NodeTable, "Sales", "t1")})
	a.draw()
	_, y, ok := screenOf(a).Find("Sales")
	if !ok {
		t.Fatal("no schema group row")
	}
	press(a, dragLabelX, y)
	if n := draggedNode(a); n == nil || n.data.Type != NodeSchemaGroup {
		t.Fatalf("armed %+v, want the group", n)
	}
	if got := explorerDragText(draggedNode(a)); got != `"Sales"` {
		t.Errorf("group drops %s, want \"Sales\"", got)
	}
	release(a, dragLabelX, y)
}

// The folder a group sits in does not drag.
func TestFolderPressDoesNotArm(t *testing.T) {
	a := newDragTestApp(t, 0)
	root := a.explorer.tree.Roots()[0]
	a.explorer.tree.Load = func(*explorerNode) {}
	a.explorer.SetChildren(root, []*explorerNode{{label: "Tables", data: nodeData{Type: NodeTables, conn: root.data.conn}}})
	a.draw()
	_, y, ok := screenOf(a).Find("Tables")
	if !ok {
		t.Fatal("no folder row")
	}
	press(a, dragLabelX, y)
	if n := draggedNode(a); n != nil {
		t.Errorf("a press on a folder armed %s", strings.TrimSpace(n.label))
	}
	release(a, dragLabelX, y)
}

// Only a fresh Button1 press arms: a right-click on a node opens its menu
// and carries nothing.
func TestRightClickDoesNotArmADrag(t *testing.T) {
	a := newDragTestApp(t, 5)
	y := draggableRow(t, a)
	a.handleMouse(tcell.NewEventMouse(dragLabelX, y, tcell.Button2, tcell.ModNone))
	if n := draggedNode(a); n != nil {
		t.Errorf("a right-click armed a drag of %s", n.label)
	}
	release(a, dragLabelX, y)
}
