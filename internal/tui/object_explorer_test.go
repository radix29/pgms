package tui

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
)

// selectionTree is a loaded tree with no background loads: a server root,
// its Roles folder, Login Roles under it and three login roles, every level
// expanded. Loads are landed by hand (reload), as loadChildren's callback
// lands them.
type selectionTree struct {
	a                  *App
	sc                 *db.ServerConn
	root, roles, login *explorerNode
	alice, bob, carol  *explorerNode
	// selects is every node the tree reported selected (OnSelect and
	// OnReselect alike), in order.
	selects []*explorerNode
}

func testRole(sc *db.ServerConn, name string) *explorerNode {
	return &explorerNode{label: name, data: nodeData{Type: NodeLoginRole, Name: name, conn: sc}}
}

func testFolder(sc *db.ServerConn, t NodeType) *explorerNode {
	return &explorerNode{label: nodeTypeName(t), data: nodeData{Type: t, conn: sc}}
}

// addTestConn adds a root for a connection with no server behind it, as a
// connect does.
func addTestConn(a *App, host string) *db.ServerConn {
	sc := &db.ServerConn{Opts: config.Connection{Host: host}}
	a.connections = append(a.connections, sc)
	a.explorer.AddRoot(sc)
	return sc
}

func newSelectionTree(t *testing.T) *selectionTree {
	t.Helper()
	st := &selectionTree{a: newTestApp()}
	st.sc = addTestConn(st.a, "srv")
	oe := st.a.explorer
	st.root = oe.tree.Roots()[0]
	st.roles, st.login = testFolder(st.sc, NodeRoles), testFolder(st.sc, NodeLoginRoles)
	st.alice, st.bob, st.carol = testRole(st.sc, "alice"), testRole(st.sc, "bob"), testRole(st.sc, "carol")
	for _, n := range []*explorerNode{st.root, st.roles, st.login} {
		n.Expanded = true
	}
	oe.SetChildren(st.root, []*explorerNode{st.roles})
	oe.SetChildren(st.roles, []*explorerNode{st.login})
	oe.SetChildren(st.login, []*explorerNode{st.alice, st.bob, st.carol})
	// Loads are the test's to land: a real one would answer "not connected"
	// at once, there being no server behind sc.
	oe.tree.Load = func(*explorerNode) {}
	record := func(n *explorerNode) { st.selects = append(st.selects, n) }
	oe.tree.OnSelect = func(n *explorerNode) { record(n); oe.handleSelect(n) }
	oe.tree.OnReselect = func(from, n *explorerNode) { record(n); oe.handleReselect(from, n) }
	return st
}

// selectNode selects n as a click would, then forgets the report.
func (st *selectionTree) selectNode(t *testing.T, n *explorerNode) {
	t.Helper()
	st.a.explorer.tree.Select(n)
	if st.a.explorer.Selected() != n {
		t.Fatalf("setup: could not select %q", n.label)
	}
	st.selects = nil
}

// reload is a Refresh of n whose load brings back children.
func (st *selectionTree) reload(n *explorerNode, children ...*explorerNode) {
	st.a.explorer.Reload(n)
	st.a.explorer.SetChildren(n, children)
}

// A Refresh re-creates every child, so the selected node is replaced by a
// new one for the same role — which the selection must follow, and report.
func TestExplorerSelectionFollowsRecreatedNode(t *testing.T) {
	st := newSelectionTree(t)
	st.selectNode(t, st.bob)

	st.reload(st.login, testRole(st.sc, "aaron"), testRole(st.sc, "alice"),
		testRole(st.sc, "bob"), testRole(st.sc, "carol"))

	got := st.a.explorer.Selected()
	if got == nil || got == st.bob || got.data.Name != "bob" {
		t.Fatalf("Selected() after a refresh = %v, want the re-created bob", got)
	}
	if len(st.selects) != 1 || st.selects[0] != got {
		t.Errorf("selection reported %v, want exactly the re-created bob", st.selects)
	}
}

// Overloads share a schema and name; their argument types tell them apart.
// Matched by name alone, a Refresh moved the selection from the second
// overload to the first, and the next action went to the wrong function.
func TestExplorerSelectionTellsOverloadsApart(t *testing.T) {
	st := newSelectionTree(t)
	fn := func(args string) *explorerNode {
		return &explorerNode{label: "public.f(" + args + ")",
			data: nodeData{Type: NodeFunction, Schema: "public", Name: "f", Args: args, DBName: "app", conn: st.sc}}
	}
	second := fn("text")
	st.reload(st.login, fn("integer"), second)
	st.selectNode(t, second)

	st.reload(st.login, fn("integer"), fn("text"))

	got := st.a.explorer.Selected()
	if got == nil || got == second || got.data.Args != "text" {
		t.Fatalf("Selected() after a refresh = %+v, want the re-created f(text)", got)
	}
}

// A dropped object's selection goes to its folder, and the status bar
// follows it there while it still described the dropped node.
func TestExplorerSelectionMovesToParentWhenNodeRemoved(t *testing.T) {
	st := newSelectionTree(t)
	st.selectNode(t, st.bob)
	st.a.statusText = st.a.nodePath(st.bob)

	st.reload(st.login, testRole(st.sc, "alice"), testRole(st.sc, "carol"))

	if got := st.a.explorer.Selected(); got != st.login {
		t.Fatalf("Selected() after the selected role was dropped = %v, want Login Roles", got)
	}
	if want := st.a.nodePath(st.login); st.a.statusText != want {
		t.Errorf("status = %q, want %q", st.a.statusText, want)
	}
}

// A write's own message is not replaced by the reload that follows it.
func TestExplorerReselectionKeepsWriteStatus(t *testing.T) {
	st := newSelectionTree(t)
	st.selectNode(t, st.bob)
	st.a.statusText = `"bob" dropped`

	st.reload(st.login, testRole(st.sc, "alice"))

	if st.a.statusText != `"bob" dropped` {
		t.Errorf("status = %q, want the write's message kept", st.a.statusText)
	}
}

// A Refresh releases the replaced subtree: every Refresh of a large folder
// otherwise left its old nodes registered for the life of the connection.
func TestReloadReleasesReplacedSubtree(t *testing.T) {
	st := newSelectionTree(t)
	oe := st.a.explorer
	before := oe.tree.Len()

	st.reload(st.roles, testFolder(st.sc, NodeLoginRoles))

	if got, want := oe.tree.Len(), before-3; got != want {
		t.Errorf("registered nodes after a Refresh = %d, want %d (the three roles released)", got, want)
	}
	for _, n := range []*explorerNode{st.login, st.alice, st.bob, st.carol} {
		if !n.Retired() {
			t.Errorf("replaced node %q is not retired", n.label)
		}
	}
}

// A replaced node's own load is cancelled at once, and a result arriving
// anyway is refused rather than registered under a node no longer shown.
func TestReloadCancelsReplacedNodesLoad(t *testing.T) {
	st := newSelectionTree(t)
	oe := st.a.explorer
	ctx, seq := st.bob.load.BeginTimeout(context.Background(), time.Minute)

	oe.Reload(st.login)

	if ctx.Err() != context.Canceled {
		t.Errorf("replaced node's load context: err = %v, want Canceled", ctx.Err())
	}
	if st.bob.load.Done(seq) {
		t.Error("the replaced node's fetch reported itself current")
	}
	before := oe.tree.Len()
	oe.SetChildren(st.bob, []*explorerNode{testRole(st.sc, "orphan")})
	if got := oe.tree.Len(); got != before {
		t.Errorf("SetChildren on a replaced node registered %d nodes", got-before)
	}
}

// Disconnect removes the server's whole root; the selection moves to the
// root left, and File > Disconnect then names it.
func TestDisconnectRemovesTheRoot(t *testing.T) {
	st := newSelectionTree(t)
	other := addTestConn(st.a, "other")
	st.selectNode(t, st.bob)

	st.a.disconnect(st.sc)

	if len(st.a.explorer.tree.Roots()) != 1 || st.a.explorer.tree.Roots()[0].data.conn != other {
		t.Fatalf("roots after disconnect = %v, want only other's", st.a.explorer.tree.Roots())
	}
	if got := st.a.selectedServerConn(); got != other {
		t.Errorf("selectedServerConn() = %v, want other", got)
	}
	if st.sc.IsOpen() {
		t.Error("the disconnected connection is still open")
	}
}

// A node with no connection above it reads as "not connected" rather than
// panicking: loadChildren roots its read in the connection's lifetime.
func TestLoadChildrenWithoutAConnectionShowsNotConnected(t *testing.T) {
	a := newTestApp()
	addTestConn(a, "srv")
	node := a.explorer.Selected()
	node.data.conn = nil

	a.loadChildren(node)
	if len(node.Children) != 1 || node.Children[0].label != errNotConnected.Error() {
		t.Fatalf("children = %v, want the one %q error node", node.Children, errNotConnected)
	}
}

// Every node of an open connection leads with New Query; the server's menu
// offers Disconnect and New Database, every node Refresh
// (a filterable folder the Filter pair too, TestFilterMenuItems; a folder
// its New item, TestNewObjectMenuItems); the Refresh item reloads the node
// it was opened on.
func TestContextMenuItems(t *testing.T) {
	st := newSelectionTree(t)
	labels := func(n *explorerNode) []string {
		var out []string
		for _, it := range st.a.contextMenuItemsForNode(n) {
			if !it.Divider {
				out = append(out, it.Label)
			}
		}
		return out
	}
	if got, want := labels(st.root), []string{"New Query", "Disconnect", "New Database...", "Activity Monitor", "Top Queries", "Server Log", "Refresh"}; !slices.Equal(got, want) {
		t.Errorf("server menu = %v, want %v", got, want)
	}
	if got, want := labels(st.roles), []string{"New Query", "New Role...", "Refresh"}; !slices.Equal(got, want) {
		t.Errorf("folder menu = %v, want %v", got, want)
	}
	if got := labels(st.login); len(got) != 5 || got[1] != "New Role..." || got[4] != "Refresh" {
		t.Errorf("filterable folder menu = %v, want New Role..., the Filter pair and Refresh", got)
	}
	for _, it := range st.a.contextMenuItemsForNode(st.login) {
		if it.Label == "Refresh" {
			it.Action()
		}
	}
	if st.login.Loaded {
		t.Error("the menu's Refresh did not reload the folder it was opened on")
	}
}

// The status bar path names a server saved under a profile by the profile.
func TestNodePathUsesProfileName(t *testing.T) {
	st := newSelectionTree(t)
	st.a.cfg.Connections = []config.Connection{{Host: "srv", Profile: "prod"}}
	got := st.a.nodePath(st.bob)
	if want := "prod > Roles > Login Roles > bob"; got != want {
		t.Errorf("nodePath = %q, want %q", got, want)
	}
}
