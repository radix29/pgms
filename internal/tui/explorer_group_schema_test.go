package tui

import (
	"slices"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/tuikit/controls"
)

// groupTree is a connection's tree holding one loaded, expanded folder of
// type ft in database db1, its children set by SetChildren, as a load would.
// Loads are the test's to land.
func groupTree(t *testing.T, a *App, ft NodeType, children ...*explorerNode) *explorerNode {
	t.Helper()
	sc := addTestConn(a, "srv")
	root := a.explorer.tree.Roots()[len(a.explorer.tree.Roots())-1]
	a.explorer.tree.Load = func(*explorerNode) {}
	folder := &explorerNode{label: nodeTypeName(ft), explorerItem: explorerItem{Expanded: true},
		data: nodeData{Type: ft, DBName: "db1", conn: sc}}
	root.Expanded = true
	a.explorer.SetChildren(root, []*explorerNode{folder})
	a.explorer.SetChildren(folder, children)
	return folder
}

func obj(nt NodeType, schema, name string) *explorerNode {
	return &explorerNode{label: schema + "." + name, data: nodeData{Type: nt, DBName: "db1", Schema: schema, Name: name}}
}

func subFolder(nt NodeType) *explorerNode {
	return &explorerNode{label: nodeTypeName(nt), data: nodeData{Type: nt, DBName: "db1"}}
}

// shape renders a folder's children as labels, a group's as "schema[a b]".
func shape(n *explorerNode) []string {
	var out []string
	for _, c := range n.Children {
		if c.data.Type != NodeSchemaGroup {
			out = append(out, c.label)
			continue
		}
		s := c.label + "["
		for i, gc := range c.Children {
			if i > 0 {
				s += " "
			}
			s += gc.label
		}
		out = append(out, s+"]")
	}
	return out
}

func nodeByID(a *App, id controls.TreeNodeID) *explorerNode {
	n, _ := a.explorer.tree.ByID(id)
	return n
}

// TestApplyGroupingShapes is the transform over the folder shapes a load can
// produce: sub-folders and error rows stay first, objects bucket by schema in
// loaded order, groups sort case-insensitively with the server's order
// breaking ties ("Sales" and sales are two schemas), and OFF leaves the
// loaded list untouched.
func TestApplyGroupingShapes(t *testing.T) {
	tables := func() []*explorerNode {
		return []*explorerNode{
			subFolder(NodeSystemTables),
			obj(NodeTable, "sales", "orders"), obj(NodeTable, "public", "a"),
			obj(NodeTable, "Sales", "big"), obj(NodeTable, "public", "b"), obj(NodeTable, "app", "z"),
		}
	}
	errRow := func() *explorerNode { return &explorerNode{label: "Error: boom", data: nodeData{Type: NodeError}} }
	tests := []struct {
		name     string
		ft       NodeType
		children func() []*explorerNode
		on, off  []string
	}{
		{"mixed schemas, sub-folder first, case-only differences", NodeTables, tables,
			[]string{"System Tables", "app[app.z]", "public[public.a public.b]", "sales[sales.orders]", "Sales[Sales.big]"},
			[]string{"System Tables", "sales.orders", "public.a", "Sales.big", "public.b", "app.z"}},
		{"error row", NodeViews, func() []*explorerNode { return []*explorerNode{errRow()} },
			[]string{"Error: boom"}, []string{"Error: boom"}},
		{"an object with no schema stays in the folder, no empty-named group", NodeDataTypes,
			func() []*explorerNode {
				return []*explorerNode{obj(NodeDataType, "", "odd"), obj(NodeDataType, "public", "t")}
			},
			[]string{".odd", "public[public.t]"}, []string{".odd", "public.t"}},
		{"empty folder", NodeSequences, func() []*explorerNode { return nil }, nil, nil},
		{"only a sub-folder", NodeDomains,
			func() []*explorerNode { return []*explorerNode{subFolder(NodeSystemDomains)} },
			[]string{"System Domains"}, []string{"System Domains"}},
		{"single schema, overloads", NodeFunctions, func() []*explorerNode {
			f1, f2 := obj(NodeFunction, "public", "f"), obj(NodeFunction, "public", "f")
			f1.data.Args, f2.data.Args = "integer", "text"
			f1.label, f2.label = "public.f(integer)", "public.f(text)"
			return []*explorerNode{subFolder(NodeSystemFunctions), f2, f1}
		}, []string{"System Functions", "public[public.f(text) public.f(integer)]"},
			[]string{"System Functions", "public.f(text)", "public.f(integer)"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, on := range []bool{false, true} {
				a := newTestApp()
				a.groupBySchema = on
				folder := groupTree(t, a, tt.ft, tt.children()...)
				want := tt.off
				if on {
					want = tt.on
				}
				if got := shape(folder); !slices.Equal(got, want) {
					t.Errorf("groupBySchema=%v: children = %q, want %q", on, got, want)
				}
				for _, g := range folder.Children {
					if g.data.Type != NodeSchemaGroup {
						continue
					}
					if g.Parent != folder || !g.Loaded || g.data.GroupOf != tt.ft || g.data.DBName != "db1" ||
						g.data.conn != folder.data.conn || nodeByID(a, g.ID()) != g {
						t.Errorf("group %s: parent/Loaded/GroupOf/DBName/conn/byID not set up: %+v", g.label, g.data)
					}
					for _, c := range g.Children {
						if c.Parent != g {
							t.Errorf("%s's parent is not its group", c.label)
						}
					}
				}
			}
		})
	}
}

// TestGroupingToggleIsLossless flips a loaded Tables folder ON, OFF and ON
// again: the same object nodes come back in the loaded order with their ids,
// expanded flags and loaded subtrees, an open group reopens, and a retired
// group leaves the tree with the next rebuild.
func TestGroupingToggleIsLossless(t *testing.T) {
	a := newTestApp()
	oe := a.explorer
	loaded := []*explorerNode{subFolder(NodeSystemTables),
		obj(NodeTable, "sales", "orders"), obj(NodeTable, "public", "a"), obj(NodeTable, "public", "b")}
	folder := groupTree(t, a, NodeTables, loaded...)
	orders := loaded[1]
	orders.Expanded = true
	cols := &explorerNode{label: "Columns", data: nodeData{Type: NodeColumns, DBName: "db1", Schema: "sales", Name: "orders"}}
	oe.SetChildren(orders, []*explorerNode{cols})
	ids := map[*explorerNode]controls.TreeNodeID{}
	for _, c := range loaded {
		ids[c] = c.ID()
	}

	a.groupBySchema = true
	oe.regroupAll()
	sales := folder.Children[2]
	if sales.label != "sales" {
		t.Fatalf("children = %q, want the sales group last", shape(folder))
	}
	sales.Expanded = true
	salesID := sales.ID()
	oe.regroupAll() // ON again: the live group is reused, not rebuilt
	if folder.Children[2] != sales || sales.Retired() {
		t.Fatal("re-applying ON replaced a live group")
	}

	a.groupBySchema = false
	oe.regroupAll()
	if !slices.Equal(folder.Children, loaded) {
		t.Fatalf("OFF: children = %q, want the loaded list", shape(folder))
	}
	if !sales.Retired() || nodeByID(a, salesID) != nil {
		t.Error("OFF: the sales group is still live or still registered after the rebuild")
	}

	a.groupBySchema = true
	oe.regroupAll()
	if got, want := shape(folder), []string{"System Tables", "public[public.a public.b]", "sales[sales.orders]"}; !slices.Equal(got, want) {
		t.Fatalf("ON again: children = %q, want %q", got, want)
	}
	if g := folder.Children[2]; !g.Expanded || g == sales {
		t.Errorf("ON again: sales group expanded = %v, reused retired node = %v; want a new, expanded group", g.Expanded, g == sales)
	}
	for _, c := range loaded {
		if c.ID() != ids[c] || nodeByID(a, c.ID()) != c || c.Retired() {
			t.Errorf("%s: id %d → %d, registered = %v, retired = %v", c.label, ids[c], c.ID(), nodeByID(a, c.ID()) == c, c.Retired())
		}
	}
	if !orders.Expanded || !orders.Loaded || len(orders.Children) != 1 || orders.Children[0] != cols {
		t.Error("the expanded table lost its loaded Columns subtree across the toggle")
	}
	if !slices.Equal(folder.flat, loaded) {
		t.Error("flat no longer holds the loaded list")
	}
}

// TestGroupingSurvivesReload: a Refresh of a grouped folder rebuilds its
// groups from the new load, reopening the ones that were open.
func TestGroupingSurvivesReload(t *testing.T) {
	a := newTestApp()
	a.groupBySchema = true
	folder := groupTree(t, a, NodeViews, obj(NodeView, "public", "v1"), obj(NodeView, "app", "v2"))
	folder.Children[1].Expanded = true // public
	old := folder.Children[1]

	a.explorer.Reload(folder)
	if len(folder.flat) != 0 || len(folder.Children) != 0 || !old.Retired() {
		t.Fatal("Reload left the folder's flat list, children or groups in place")
	}
	a.explorer.SetChildren(folder, []*explorerNode{obj(NodeView, "public", "v1_renamed"), obj(NodeView, "app", "v2")})
	if got, want := shape(folder), []string{"app[app.v2]", "public[public.v1_renamed]"}; !slices.Equal(got, want) {
		t.Fatalf("children = %q, want %q", got, want)
	}
	if !folder.Children[1].Expanded || folder.Children[0].Expanded {
		t.Error("the reloaded groups did not keep which one was open")
	}
}

// TestGroupingLeavesOtherFamiliesFlat: with the flag ON, a folder outside
// groupedFolderTypes keeps its loaded children as they are — Schemas lists
// schemas, a relation's Partitions folder its partitions.
func TestGroupingLeavesOtherFamiliesFlat(t *testing.T) {
	for _, ft := range []NodeType{NodeSchemas, NodePartitions, NodeStatistics, NodeExtensions, NodeColumns} {
		a := newTestApp()
		a.groupBySchema = true
		children := []*explorerNode{obj(NodeTable, "s2", "b"), obj(NodeTable, "s1", "a")}
		folder := groupTree(t, a, ft, children...)
		a.explorer.regroupAll()
		if !slices.Equal(folder.Children, children) || folder.flat != nil {
			t.Errorf("%s: children = %q, flat = %v; want the loaded list and no flat", nodeTypeName(ft), shape(folder), folder.flat)
		}
	}
}

// TestListingParent: an object under a schema group is listed by the folder
// above the group; every other node's listing parent is its parent.
func TestListingParent(t *testing.T) {
	a := newTestApp()
	a.groupBySchema = true
	folder := groupTree(t, a, NodeTables, subFolder(NodeSystemTables), obj(NodeTable, "public", "a"))
	sys, pub := folder.Children[0], folder.Children[1]
	tbl := pub.Children[0]
	root := folder.Parent
	for _, tc := range []struct {
		name    string
		n, want *explorerNode
	}{
		{"object under a group", tbl, folder},
		{"the group", pub, folder},
		{"sub-folder", sys, folder},
		{"folder", folder, root},
		{"root", root, nil},
	} {
		if got := tc.n.listingParent(); got != tc.want {
			t.Errorf("%s: listingParent = %v, want %v", tc.name, got, tc.want)
		}
	}
	a.groupBySchema = false
	a.explorer.regroupAll()
	if got := tbl.listingParent(); got != folder {
		t.Errorf("OFF: listingParent = %v, want the folder", got)
	}
}

// TestRefreshOfGroupReloadsFolder: a Refresh of a group, by F5 (Reload) or its
// menu, is the folder's: the group has no loader, so reloading it would empty
// it for good.
func TestRefreshOfGroupReloadsFolder(t *testing.T) {
	refreshes := map[string]func(a *App, g *explorerNode){
		"Reload (F5)": func(a *App, g *explorerNode) { a.explorer.Reload(g) },
		"the group's menu Refresh": func(a *App, g *explorerNode) {
			for _, it := range a.contextMenuItemsForNode(g) {
				if it.Label == "Refresh" {
					it.Action()
					return
				}
			}
			t.Fatal("the schema group's menu has no Refresh")
		},
	}
	for name, refresh := range refreshes {
		t.Run(name, func(t *testing.T) {
			a := newTestApp()
			a.groupBySchema = true
			folder := groupTree(t, a, NodeTables, obj(NodeTable, "public", "a"), obj(NodeTable, "app", "b"))
			g := folder.Children[1] // public
			refresh(a, g)
			if folder.Loaded || len(folder.Children) != 0 || folder.flat != nil || !g.Retired() {
				t.Fatalf("the folder was not reloaded: Loaded=%v children=%q flat=%d group retired=%v",
					folder.Loaded, shape(folder), len(folder.flat), g.Retired())
			}
		})
	}
}

// TestGroupingToggleKeepsSelection: toggling ON opens the group holding the
// selection, whether it is an object, a node under one or a "Loading..." row,
// and leaves the rest closed; the selection stays on the same row. Toggling
// OFF keeps an object selected, and moves a selection on a group, which is
// retired, to its folder.
func TestGroupingToggleKeepsSelection(t *testing.T) {
	selected := func(a *App) *explorerNode {
		n, _ := a.explorer.tree.SelectedOwner()
		return n
	}
	setup := func(t *testing.T) (a *App, folder, orders, cols, users *explorerNode) {
		a = newTestApp()
		orders, users = obj(NodeTable, "sales", "orders"), obj(NodeTable, "app", "users")
		folder = groupTree(t, a, NodeTables, subFolder(NodeSystemTables), orders, obj(NodeTable, "public", "a"), users)
		orders.Expanded = true
		cols = &explorerNode{label: "Columns", data: nodeData{Type: NodeColumns, DBName: "db1", Schema: "sales", Name: "orders"}}
		a.explorer.SetChildren(orders, []*explorerNode{cols})
		users.Expanded = true // unloaded: shows a "Loading..." row
		a.explorer.rebuild()
		return
	}
	group := func(t *testing.T, folder *explorerNode, schema string) *explorerNode {
		for _, c := range folder.Children {
			if c.data.Type == NodeSchemaGroup && c.data.Schema == schema {
				return c
			}
		}
		t.Fatalf("no %s group in %q", schema, shape(folder))
		return nil
	}

	for _, tc := range []struct {
		name   string
		pick   func(orders, cols, users *explorerNode) (controls.TreeNodeID, *explorerNode)
		opened string
	}{
		{"object", func(o, _, _ *explorerNode) (controls.TreeNodeID, *explorerNode) { return o.ID(), o }, "sales"},
		{"node under an object", func(_, c, _ *explorerNode) (controls.TreeNodeID, *explorerNode) { return c.ID(), c }, "sales"},
		{"Loading... row", func(_, _, u *explorerNode) (controls.TreeNodeID, *explorerNode) { return u.PlaceholderID(), u }, "app"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, folder, orders, cols, users := setup(t)
			id, want := tc.pick(orders, cols, users)
			a.explorer.view.SelectID(id)
			a.groupBySchema = true
			a.explorer.regroupAll()
			for _, g := range folder.Children {
				if g.data.Type == NodeSchemaGroup && g.Expanded != (g.data.Schema == tc.opened) {
					t.Errorf("group %s expanded = %v; want only %s open", g.label, g.Expanded, tc.opened)
				}
			}
			if tn := a.explorer.view.SelectedNode(); tn == nil || tn.ID != id || selected(a) != want {
				t.Errorf("selection moved off %s", want.label)
			}
		})
	}

	t.Run("OFF keeps an object", func(t *testing.T) {
		a, _, orders, _, _ := setup(t)
		a.explorer.view.SelectID(orders.ID())
		a.groupBySchema = true
		a.explorer.regroupAll()
		a.groupBySchema = false
		a.explorer.regroupAll()
		if selected(a) != orders {
			t.Errorf("selection = %v, want sales.orders", selected(a))
		}
	})
	t.Run("OFF moves a group's selection to its folder", func(t *testing.T) {
		a, folder, _, _, _ := setup(t)
		a.groupBySchema = true
		a.explorer.regroupAll()
		a.explorer.view.SelectID(group(t, folder, "public").ID())
		a.groupBySchema = false
		a.explorer.regroupAll()
		if selected(a) != folder {
			t.Errorf("selection = %v, want the Tables folder", selected(a))
		}
	})
}

// TestGroupingNestedFolder: a grouped folder inside a grouped folder (System
// Tables under Tables) regroups on its own; OFF restores both flat lists.
func TestGroupingNestedFolder(t *testing.T) {
	a := newTestApp()
	sys := subFolder(NodeSystemTables)
	sys.Expanded = true
	folder := groupTree(t, a, NodeTables, sys, obj(NodeTable, "public", "a"))
	a.explorer.SetChildren(sys, []*explorerNode{
		obj(NodeTable, "pg_catalog", "pg_class"), obj(NodeTable, "information_schema", "sql_parts"),
	})

	a.groupBySchema = true
	a.explorer.regroupAll()
	if got, want := shape(folder), []string{"System Tables", "public[public.a]"}; !slices.Equal(got, want) {
		t.Errorf("Tables ON = %q, want %q", got, want)
	}
	if got, want := shape(sys), []string{"information_schema[information_schema.sql_parts]", "pg_catalog[pg_catalog.pg_class]"}; !slices.Equal(got, want) {
		t.Errorf("System Tables ON = %q, want %q", got, want)
	}

	a.groupBySchema = false
	a.explorer.regroupAll()
	if got, want := shape(sys), []string{"pg_catalog.pg_class", "information_schema.sql_parts"}; !slices.Equal(got, want) {
		t.Errorf("System Tables OFF = %q, want %q", got, want)
	}
}

// Alt+G (and Alt+Shift+G) toggles Group by Schema whatever has focus,
// flipping the View menu item's check and regrouping the loaded tree. Plain
// 'g' is not it, and Ctrl+Alt+G (AltGr on many layouts) must not toggle.
func TestAltGTogglesGroupBySchema(t *testing.T) {
	a := newFrameApp(100, 30)
	folder := groupTree(t, a, NodeTables, obj(NodeTable, "sales", "orders"), obj(NodeTable, "public", "a"))
	// Built once: the item's Checked reads the state at draw time, so the
	// menu follows the toggle without a rebuild.
	menus := a.buildMenus()
	viewChecked := func() bool {
		for _, m := range menus {
			if m.Label != "View" {
				continue
			}
			for _, it := range m.Items {
				if it.Shortcut == "Alt+G" && it.Label == "Group by Schema" && it.Checked != nil {
					return it.Checked()
				}
			}
		}
		t.Fatal("no Group by Schema toggle (Alt+G) in the View menu")
		return false
	}
	check := func(step string, on bool, want []string) {
		t.Helper()
		if a.groupBySchema != on || viewChecked() != on || !slices.Equal(shape(folder), want) {
			t.Fatalf("%s: groupBySchema=%v checked=%v tree=%q; want %v %q",
				step, a.groupBySchema, viewChecked(), shape(folder), on, want)
		}
	}
	flat := []string{"sales.orders", "public.a"}
	grouped := []string{"public[public.a]", "sales[sales.orders]"}

	check("startup", false, flat)
	a.handleEvent(tcell.NewEventKey(tcell.KeyRune, "g", tcell.ModAlt))
	check("Alt+G", true, grouped)
	for _, ev := range []*tcell.EventKey{
		tcell.NewEventKey(tcell.KeyRune, "g", tcell.ModNone),
		tcell.NewEventKey(tcell.KeyRune, "g", tcell.ModAlt|tcell.ModCtrl),
	} {
		a.handleEvent(ev)
		check(ev.Name(), true, grouped)
	}
	a.handleEvent(tcell.NewEventKey(tcell.KeyRune, "G", tcell.ModAlt|tcell.ModShift))
	check("Alt+Shift+G", false, flat)
	if a.statusText != "Group by Schema: off" {
		t.Errorf("status = %q, want the toggle's state", a.statusText)
	}
}

// TestGroupBySchemaTitleButton: the "[⋮]"/"[Σ]" on the Object Explorer's top
// border is the mouse surface of Alt+G. A click toggles once per press and
// leaves the selection where it was; the button shows the state.
func TestGroupBySchemaTitleButton(t *testing.T) {
	a := newFrameApp(100, 30)
	folder := groupTree(t, a, NodeTables, obj(NodeTable, "sales", "t1"))
	t1 := folder.Children[0]
	a.explorer.tree.Select(t1)
	click := func(step, button string, wantOn bool) {
		t.Helper()
		a.draw()
		x, y, ok := screenOf(a).Find(button)
		if !ok || y != 1 {
			t.Fatalf("%s: %q at (%d,%d) found %v; want it on the explorer's top border", step, button, x, y, ok)
		}
		a.handleMouse(tcell.NewEventMouse(x+1, y, tcell.Button1, tcell.ModNone))
		a.handleMouse(tcell.NewEventMouse(x+1, y, tcell.Button1, tcell.ModNone)) // a resend of the hold
		a.handleMouse(tcell.NewEventMouse(x+1, y, tcell.ButtonNone, tcell.ModNone))
		if a.groupBySchema != wantOn {
			t.Fatalf("%s: groupBySchema = %v, want %v", step, a.groupBySchema, wantOn)
		}
		if a.explorer.Selected() != t1 {
			t.Fatalf("%s: selection = %v, want the table", step, a.explorer.Selected())
		}
	}
	click("first click", "[⋮]", true)
	if want := []string{"sales[sales.t1]"}; !slices.Equal(shape(folder), want) {
		t.Errorf("tree after click = %q, want %q", shape(folder), want)
	}
	click("second click", "[Σ]", false)
	if want := []string{"sales.t1"}; !slices.Equal(shape(folder), want) {
		t.Errorf("tree after second click = %q, want %q", shape(folder), want)
	}
}

// A NodeSchemaGroup is a folder drawn with the schema glyph, with no loader:
// its children come from regrouping its folder's.
func TestSchemaGroupNode(t *testing.T) {
	if !isContainerNode(NodeSchemaGroup) {
		t.Error("NodeSchemaGroup is not a folder")
	}
	if _, ok := childLoaders[NodeSchemaGroup]; ok {
		t.Error("NodeSchemaGroup has a childLoaders entry; its children come from regrouping")
	}
	for _, style := range []config.IconStyle{config.IconStyleEmoji, config.IconStyleSymbols, config.IconStylePortable} {
		for _, expanded := range []bool{false, true} {
			got := nodeIcon(nodeData{Type: NodeSchemaGroup}, style, expanded)
			if want := objectIcon(NodeSchema, style); got != want {
				t.Errorf("nodeIcon(NodeSchemaGroup, %v, expanded=%v) = %q, want the schema glyph %q", style, expanded, got, want)
			}
		}
	}
}
