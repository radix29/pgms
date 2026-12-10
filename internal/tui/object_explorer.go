package tui

import (
	"slices"
	"strings"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/controls"
)

// explorerItem is the tree bookkeeping controls.TreeModel keeps in every
// explorerNode (Parent, Children, Expanded, Loaded, ID, Retired). An alias, so
// the embedded field, and a literal setting it, read explorerItem.
type explorerItem = controls.TreeItem[*explorerNode]

// explorerNode is one node of Object Explorer's tree. It owns the PostgreSQL
// data (Type, Schema, DBName, the load guard); the tree structure and its
// lazy loading are the embedded explorerItem's, run by ObjectExplorer.tree.
type explorerNode struct {
	explorerItem
	label string
	data  nodeData

	// detail is what Object Explorer Details shows of the object, filled by
	// the loader that listed it (detail_browser_rows.go); nil for a folder.
	// Read by the pane from the nodes its own re-run of the loader builds,
	// never from the tree's.
	detail *nodeDetail

	// flat and groups are a groupedFolderTypes folder's Group by Schema
	// state: flat is its loaded children in the loader's order, the source
	// children is derived from, and groups the schema nodes last built from
	// it, kept once retired so a rebuilt group comes back expanded. See
	// applyGrouping.
	flat   []*explorerNode
	groups []*explorerNode

	// load guards this node's in-flight fetch of its children (App.loadChildren):
	// a result arriving after a newer fetch started drops itself, and the
	// superseded fetch is cancelled outright. See latest.
	load latest
}

// snapshot returns a detached copy of n carrying only what a loader reads:
// its label and its nodeData, by value. Every background fetch takes one
// instead of the live node, because the UI goroutine may write n.data while
// the fetch runs (applyNodeFilter sets data.Filter), so reading it from the
// fetch would be a data race. The live node still travels alongside as the
// identity the posted callback keys off, but nothing dereferences it off the
// UI goroutine.
//
// The explorerItem (id, parent, children) is deliberately dropped: no loader
// reads it, and leaving it out stops a snapshot being used as a tree node by
// mistake.
func (n *explorerNode) snapshot() *explorerNode {
	return &explorerNode{label: n.label, data: n.data}
}

// ObjectExplorer is the left-hand pane: a tuikit controls.TreeView driven by a
// controls.TreeModel over explorerNodes. The model owns the lazy-tree
// mechanics (IDs, the "Loading..." row, retiring a replaced subtree, putting
// the selection back after a rebuild); ObjectExplorer supplies what a node
// means and how its children load (gossms's object_explorer.go at
// 765e0891e2a3; the rename follow at ffa8e8b6afc7).
type ObjectExplorer struct {
	app  *App
	view *controls.TreeView
	tree *controls.TreeModel[*explorerNode]

	// drill is an Object Explorer Details double-click waiting for its
	// folder's children to load (detail_browser_drill.go); a selection the
	// user makes meanwhile drops it.
	drill *drillHint

	// follow is a rename's or Move to Schema's forwarding address (Follow),
	// nil when none is pending.
	follow *followHint
}

// NewObjectExplorer creates the explorer pane, empty until a connection adds
// its root.
func NewObjectExplorer(app *App) *ObjectExplorer {
	oe := &ObjectExplorer{app: app, view: controls.NewTreeView()}
	// The highlight marks where the keys go: with the panels focused, the
	// footer's actions are theirs, not the tree selection's (gossms a048389).
	oe.view.SetHideInactiveSelection(true)
	// Tree text one column in from the border, roots at the first inner
	// column (gossms d5a405d).
	oe.view.SetContentLeftPadding(1)
	oe.view.SetRootContentLeftPadding(0)
	// Its right border is the explorer | panels splitter bar (newVerticalSplitter),
	// whose drag takes every press on it: the scrollbar can't live there.
	oe.view.SetInsetScrollbar(true)
	oe.tree = controls.NewTreeModel[*explorerNode](oe.view)
	oe.tree.Row = oe.row
	oe.tree.Placeholder = func(*explorerNode) controls.TreeNode {
		return controls.TreeNode{Label: "Loading...", Icon: nodeIcon(nodeData{Type: NodeLoading}, oe.app.cfg.IconStyle, false)}
	}
	oe.tree.Load = app.loadChildren
	oe.tree.Same = sameObject
	oe.tree.Redirect = oe.redirect
	oe.tree.OnSelect = oe.handleSelect
	oe.tree.OnReselect = oe.handleReselect
	// A retired node's in-flight load is cancelled at once. The release
	// cancels again: a load started since from a stale row expanded meanwhile.
	oe.tree.OnRetire = func(n *explorerNode) { n.load.Abandon() }
	// Their Details cache goes with them.
	oe.tree.OnRelease = func(ns []*explorerNode) {
		for _, n := range ns {
			n.load.Abandon()
		}
		oe.app.detailBrowser.Forget(ns)
	}
	oe.view.SetTitle("Object Explorer")
	// The mouse surface of Group by Schema (Alt+G, View menu): "[⋮]" for the
	// flat list, "[Σ]" while grouped.
	oe.view.SetTitleButton("⋮", "Σ",
		func() bool { return app.groupBySchema },
		func() { app.toggleGroupBySchema() })
	oe.view.SetTitleButtonTip("Group by Schema (Alt+G)")
	oe.view.SetCloseButton(app.hideExplorer)
	oe.view.OnRightClick = oe.handleRightClick
	return oe
}

func (oe *ObjectExplorer) SetBounds(x, y, w, h int)              { oe.view.SetBounds(x, y, w, h) }
func (oe *ObjectExplorer) Focus(v bool)                          { oe.view.Focus(v) }
func (oe *ObjectExplorer) Draw(s tcell.Screen)                   { oe.view.Draw(s) }
func (oe *ObjectExplorer) DrawOverlay(s tcell.Screen)            { oe.view.DrawOverlay(s) }
func (oe *ObjectExplorer) HandleKey(ev *tcell.EventKey) bool     { return oe.view.HandleKey(ev) }
func (oe *ObjectExplorer) HandleMouse(ev *tcell.EventMouse) bool { return oe.view.HandleMouse(ev) }

// AddRoot adds a server root node for sc and selects it
// (controls.TreeModel.AddRoot).
func (oe *ObjectExplorer) AddRoot(sc *db.ServerConn) *explorerNode {
	n := &explorerNode{label: sc.Label(), data: nodeData{Type: NodeServer, conn: sc}}
	oe.tree.AddRoot(n)
	return n
}

// rebuild projects the tree into the TreeView and puts the selection back
// (controls.TreeModel.Rebuild): after anything that changes what a row shows.
func (oe *ObjectExplorer) rebuild() { oe.tree.Rebuild() }

// ExpandNode expands n and fetches its children if not loaded: the path a
// click on the expander glyph takes. A connect uses it to open the new server
// node, as SSMS does.
func (oe *ObjectExplorer) ExpandNode(n *explorerNode) {
	if n == nil {
		return
	}
	oe.tree.Expand(n)
}

// RemoveRootByConn removes the root belonging to the given connection.
func (oe *ObjectExplorer) RemoveRootByConn(sc *db.ServerConn) {
	for _, r := range oe.tree.Roots() {
		if r.data.conn == sc {
			oe.tree.RemoveRoot(r)
			return
		}
	}
}

// Selected returns the node currently highlighted, nil on none or on a
// "Loading..." row.
func (oe *ObjectExplorer) Selected() *explorerNode {
	n, _ := oe.tree.Selected()
	return n
}

// NodeAt returns the node drawn at screen position (mx, my), or nil when that
// position isn't over one (scrollbar, border and blank space below the last
// node). Unlike Selected, it says what a press landed on, which drag-and-drop
// arming needs.
func (oe *ObjectExplorer) NodeAt(mx, my int) *explorerNode {
	n, _ := oe.tree.NodeAt(mx, my)
	return n
}

// selectedConn is the connection owning the selected node (or the node whose
// "Loading..." row is selected), or nil.
func (oe *ObjectExplorer) selectedConn() *db.ServerConn {
	n, ok := oe.tree.SelectedOwner()
	if !ok {
		return nil
	}
	return resolveConn(n)
}

// RefreshSelected forces the selected node to reload its children (F5 and
// View > Refresh). Everything a Refresh does is Reload's, so this path and
// the context menu's cannot drift apart.
func (oe *ObjectExplorer) RefreshSelected() {
	n := oe.Selected()
	if n == nil {
		oe.app.setStatus("Select an item in Object Explorer first")
		return
	}
	oe.Reload(n)
}

// Reload re-reads n's children if expanded, and n's Details. It is the one
// body behind every Refresh, so what a Refresh releases or re-reads is done
// once, here.
//
// n's children are replaced, not updated: the load makes new nodes. The old
// ones are retired and released by controls.TreeModel.Reload, or every
// Refresh leaked them.
//
// On the server node the cached capability answers are re-read too: a grant
// to the connected role takes effect on its existing sessions, so a Refresh
// that re-reads the objects must re-read what may be done with them. The
// per-database answers are dropped (and the selection's re-primed); the
// cluster-scope set is re-probed off the UI goroutine. A database created
// since the connect is known only after this.
func (oe *ObjectExplorer) Reload(n *explorerNode) {
	if n != nil && n.data.Type == NodeSchemaGroup {
		// A schema group is a regrouping of its folder's children with no
		// loader of its own: its Refresh (F5 included) is the folder's.
		n = n.Parent
	}
	if n == nil || n.Retired() {
		return
	}
	if sc := resolveConn(n); n.data.Type == NodeServer && sc != nil {
		sc.ClearCapabilityCache()
		if sel := oe.Selected(); sel != nil {
			oe.app.primeDatabasePrivileges(sel)
		}
		if sc.Server != nil {
			oe.app.safego("re-reading server capabilities", func() { sc.ProbeCapabilities(sc.Server.Context()) })
		}
	}
	n.flat = nil
	oe.tree.Reload(n)
	oe.app.detailBrowser.Invalidate(oe.app, n)
}

// ReloadFolders reloads every node of sc's tree that match accepts, without
// looking below one: the refresh after a write that changes how the tree
// lists an object (gossms ffa8e8b6afc7, object_explorer.go). The match names
// the folder by what it is (folderOf) rather than holding a node: a Refresh
// above it while the write ran retires that node, and Reload of a retired
// node does nothing. The folder, not the object's node, since the folder's
// loader decides where and how the object is listed (a role that gained LOGIN
// moves to Login Roles). A folder never loaded is not in the tree, and its
// next expand fetches the current list; but Object Explorer Details may be
// listing it in a composite (detail_browser_object_pane.go), which a miss
// refreshes instead (gossms 7a4eea0).
func (oe *ObjectExplorer) ReloadFolders(sc *db.ServerConn, match func(nodeData) bool) {
	if !oe.reloadFolders(sc, match) {
		oe.app.detailBrowser.InvalidateWhere(oe.app, func(n *explorerNode) bool {
			return resolveConn(n) == sc && match(n.data)
		})
	}
}

// reloadFolders is ReloadFolders' tree half: whether any folder was
// reloaded.
func (oe *ObjectExplorer) reloadFolders(sc *db.ServerConn, match func(nodeData) bool) bool {
	for _, r := range oe.tree.Roots() {
		if r.data.conn != sc {
			continue
		}
		if match(r.data) {
			oe.Reload(r)
			return true
		}
		var hits []*explorerNode
		var walk func(*explorerNode)
		walk = func(n *explorerNode) {
			for _, c := range n.Children {
				if match(c.data) {
					hits = append(hits, c)
					continue
				}
				walk(c)
			}
		}
		walk(r)
		for _, n := range hits {
			oe.Reload(n)
		}
		return len(hits) > 0
	}
	return false
}

// folderOf matches, for ReloadFolders, the folders of the given types that
// belong to database dbName ("" for the cluster-wide ones).
func folderOf(dbName string, types ...NodeType) func(nodeData) bool {
	return func(d nodeData) bool {
		return slices.Contains(types, d.Type) && d.DBName == dbName
	}
}

// SetChildren installs the loaded children for a node, from the
// background-load callback on the UI goroutine, and rebuilds. IDs are
// allocated there (controls.TreeModel.SetChildren), not during the fetch,
// since the allocation mutates shared state. A retired node takes nothing. A
// groupedFolderTypes folder keeps the list as its flat one and shows it
// grouped or not (applyGrouping).
func (oe *ObjectExplorer) SetChildren(n *explorerNode, children []*explorerNode) {
	if !oe.tree.SetChildren(n, children) {
		return
	}
	if groupedFolderTypes[n.data.Type] {
		n.flat = children
		oe.applyGrouping(n)
	}
	if oe.landFollow(n) {
		defer func() { oe.follow = nil }()
	}
	oe.rebuild()
	oe.landDrill(n)
}

// sameObject reports whether a and b stand for the same object, how a node a
// reload re-created is recognised (the TreeModel's Same hook, which the
// selection's survivor uses). By nodeKey, so of two overloads of one function
// the selection stays on the one the user picked. A node with no Name (a
// folder, an error note) is told apart by its label too; a changed label
// fails to match and the selection goes to the parent, the safe miss.
func sameObject(a, b *explorerNode) bool {
	if a.data.key() != b.data.key() {
		return false
	}
	return a.data.Name != "" || a.label == b.label
}

// profileOf is the profile name opts is saved under, or "" when it has none.
// Display only: the connection itself is never renamed. Nil-safe.
func (a *App) profileOf(opts config.Connection) string {
	if a == nil || a.cfg == nil {
		return ""
	}
	if saved, err := a.cfg.ProfileByName(opts.GeneratedName()); err == nil {
		return saved.Profile
	}
	return ""
}

// row is the TreeModel's Row hook: what n's row shows.
func (oe *ObjectExplorer) row(n *explorerNode, depth int) controls.TreeNode {
	label := n.label
	// A server root saved under a profile name leads with it. Display only:
	// n.label stays the connection label sameObject matches by.
	if depth == 0 && n.data.Type == NodeServer && n.data.conn != nil {
		if profile := oe.app.profileOf(n.data.conn.Opts); profile != "" {
			label = profile + " (" + label + ")"
		}
	}
	if n.data.Filter.active() {
		label += " (filtered)"
	}
	// The active query window's database is drawn emphasised (P9.8).
	current := false
	if n.data.Type == NodeDatabase && oe.app.panels != nil {
		current = activeDatabase(oe.app.activeQueryPanel(), resolveConn(n), n.data.DBName)
	}
	style := oe.app.cfg.IconStyle
	icon := nodeIcon(n.data, style, n.Expanded)
	return controls.TreeNode{
		Label:    label,
		Icon:     icon,
		IconText: nodeIconText(icon, style),
		Dim:      n.data.dimmed(),
		Emphasis: current,
		HasKids:  hasChildren(n.data.Type),
	}
}

// ---- TreeView callback adapters ----

// handleSelect is a selection the user made, which drops a pending Details
// drill-down: they moved on.
func (oe *ObjectExplorer) handleSelect(n *explorerNode) {
	oe.drill = nil
	oe.follow = nil // the user moved on; the selection is no longer the write's
	oe.app.onNodeSelected(n)
}

// handleReselect is a selection the tree moved itself, off a node a rebuild
// no longer shows. A selection a pending follow was waiting on parks where it
// went (the folder, while its reload shows "Loading...").
func (oe *ObjectExplorer) handleReselect(from, n *explorerNode) {
	if f := oe.follow; f != nil && (from == f.from || from == f.parked) {
		f.parked = n
	}
	oe.app.onNodeReselected(from, n)
}

// SelectionAnchor is the selected row's screen position, where a menu about
// it opens (Move to Schema's schema list).
func (oe *ObjectExplorer) SelectionAnchor() (x, y int, ok bool) { return oe.view.SelectionAnchor() }

// followHint is where a selection on a renamed or moved object goes when the
// folder reload the write started replaces its node: Same matches by nodeKey,
// which the new name or schema no longer satisfies, so the selection would
// fall to the folder and the next keyboard action go to it.
type followHint struct {
	from   *explorerNode // the node the write ran on, retired by the reload
	to     nodeKey       // the object's key after the write
	folder nodeKey       // the listing folder whose reload carries it
	conn   *db.ServerConn
	// parked is where the selection went when a rebuild between the Reload
	// and its load landing took it off from: still from's while untouched.
	parked *explorerNode
}

// Follow records that n's object now has key to, for the reload of n's
// listing folder the caller starts next: if the selection is still on n (or
// where a rebuild parked it) when that reload lands, it moves to the node
// standing for to. Dropped when that folder's load lands, or when the user
// selects a node.
func (oe *ObjectExplorer) Follow(n *explorerNode, to nodeKey) {
	folder := n.listingParent()
	if folder == nil {
		return
	}
	oe.follow = &followHint{from: n, to: to, folder: folder.data.key(), conn: resolveConn(n)}
}

// redirect is the TreeModel's Redirect: a selection on the followed node, or
// where it was parked, goes to the node now standing for the object's new key.
func (oe *ObjectExplorer) redirect(prev *explorerNode, shown map[*explorerNode]bool) (*explorerNode, bool) {
	f := oe.follow
	if f == nil || prev != f.from && prev != f.parked {
		return nil, false
	}
	for n := range shown {
		if n.data.key() == f.to && !n.Retired() && resolveConn(n) == f.conn {
			oe.follow = nil
			return n, true
		}
	}
	return nil, false
}

// landFollow, once the followed folder's children are in, opens the schema
// group holding the object (Move to Schema lands it in a group that may be
// collapsed, and a hidden node cannot take the selection) and ends the hint
// after the rebuild that carries it: this was the reload it waited for.
func (oe *ObjectExplorer) landFollow(n *explorerNode) (done bool) {
	f := oe.follow
	if f == nil || n.data.key() != f.folder || resolveConn(n) != f.conn {
		return false
	}
	for _, c := range n.Children {
		if c.data.Type != NodeSchemaGroup {
			continue
		}
		for _, gc := range c.Children {
			if gc.data.key() == f.to {
				c.Expanded = true
			}
		}
	}
	return true
}

func (oe *ObjectExplorer) handleRightClick(id controls.TreeNodeID, x, y int) {
	if n, ok := oe.tree.ByID(id); ok {
		oe.app.showContextMenu(n, x, y)
	}
}

// FormatNodePath returns a breadcrumb path for the node ("Server > Databases
// > db > Tables").
func FormatNodePath(n *explorerNode) string {
	if n == nil {
		return ""
	}
	parts := make([]string, 0, 8)
	for cur := n; cur != nil; cur = cur.Parent {
		parts = append(parts, cur.label)
	}
	slices.Reverse(parts)
	return strings.Join(parts, " > ")
}

// nodePath is FormatNodePath for the status bar: a server root saved under a
// profile is called by the profile name.
func (a *App) nodePath(n *explorerNode) string {
	path := FormatNodePath(n)
	if n == nil {
		return path
	}
	root := n
	for root.Parent != nil {
		root = root.Parent
	}
	if root.data.Type == NodeServer && root.data.conn != nil {
		if profile := a.profileOf(root.data.conn.Opts); profile != "" {
			return profile + path[len(root.label):]
		}
	}
	return path
}

// resolveConn walks up the explorer tree to find the owning connection. Every
// node a loader creates carries its connection; the walk matters only for
// nodes without one, such as error notes.
func resolveConn(n *explorerNode) *db.ServerConn {
	for cur := n; cur != nil; cur = cur.Parent {
		if cur.data.conn != nil {
			return cur.data.conn
		}
	}
	return nil
}
