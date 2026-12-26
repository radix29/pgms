package tui

import (
	"context"
	"strings"

	dbconn "github.com/radix29/pgms/internal/db"
)

// detail_browser_drill.go is SSMS's double-click in Object Explorer Details
// (gossms's detail_browser_drill.go at 765e0891e2a3):
// a row standing for one of the shown node's children selects that child in
// the tree, so the pane navigates into it. A row that stands for no child (a
// Property/Value record, a history or report line) shows its cell's value
// instead, as right-click > Show Value.
//
// The child may not be loaded yet: the pane lists a folder by its own query,
// and the tree loads the folder's children only on its first expand. The
// navigation then expands the folder and waits for that load (drillHint).

// drillHint is a Details double-click waiting for parent's children to load.
type drillHint struct {
	parent *explorerNode
	match  func(*explorerNode) bool
	// next, when set, takes the child found in place of selecting it: an
	// embedded grid's drill, which first finds its folder (drillIntoRow).
	next func(*explorerNode)
	// miss, when set, is told that parent's children hold no such child
	// (explorer_reveal.go); without it the drill just ends.
	miss func()
	// source is the pane the drill came from, sourceRow and sourceRevision
	// its cursor and rows then, and panelsFocused where the keys went: a drill
	// that lands after any of them changed was superseded (landDrill).
	source         *DetailBrowser
	sourceRow      int
	sourceRevision uint64
	panelsFocused  bool
}

// detailParent is the tree node above the one Details shows, nil at a
// server root, for a node the tree no longer holds, or off a live
// connection.
func (a *App) detailParent(db *DetailBrowser) *explorerNode {
	node := db.currentNode
	if node == nil || node.Parent == nil || !a.treeNodeLive(node) || !a.treeNodeLive(node.Parent) {
		return nil
	}
	return node.Parent
}

// treeNodeLive reports whether n is still the tree's node, not a retired
// copy or a pane's own folder node, and its connection is open.
func (a *App) treeNodeLive(n *explorerNode) bool {
	if n == nil || n.Retired() {
		return false
	}
	current, ok := a.explorer.tree.ByID(n.ID())
	return ok && current == n && isConnected(resolveConn(n))
}

// enterDetailRow is drillIntoRow for a key or a double-click: only while the
// node the pane shows (an embedded folder's object) is the tree's own.
func (a *App) enterDetailRow(db *DetailBrowser, row int) bool {
	target := db.currentNode
	if target != nil && db.embedded {
		target = target.Parent
	}
	return a.treeNodeLive(target) && a.drillIntoRow(db, row)
}

// drillIntoRow navigates the tree into the child Details row row stands for,
// and reports whether row stands for one.
func (a *App) drillIntoRow(db *DetailBrowser, row int) bool {
	match := db.drillMatch(row)
	if match == nil {
		return false
	}
	// Wherever the drill waits, it waits for this pane's row.
	sourced := func() {
		if h := a.explorer.drill; h != nil {
			h.source, h.sourceRow, h.sourceRevision = db, db.grid.SelectedRow(), db.rowRevision
		}
	}
	defer sourced()
	if !db.embedded {
		a.explorer.DrillInto(db.currentNode, match)
		return true
	}
	// A composite's folder node is the pane's own, not the tree's: the
	// drill finds the tree's folder under the live object, then the child
	// in it (gossms 7a4eea0).
	folder := db.currentNode
	if !a.treeNodeLive(folder.Parent) {
		return false
	}
	key := folder.data.key()
	a.explorer.drillInto(folder.Parent,
		func(n *explorerNode) bool { return n.data.key() == key },
		func(real *explorerNode) {
			a.explorer.DrillInto(real, match)
			sourced()
		}, nil)
	return true
}

// drillMatch recognises the tree child Details row row describes: by its
// object's nodeKey where the view has row objects, else by the row's first
// cell against the child's label (a generic folder lists its children by
// label, and Group by Schema's schema rows name their groups). In a
// Property/Value record only a childFolderRows row qualifies; any other names
// a field, never a child. nil when the row describes no child, and on a
// schema's tab, which has no folder in the tree under it to drill through
// (gossms).
func (db *DetailBrowser) drillMatch(row int) func(*explorerNode) bool {
	parent := db.currentNode
	if parent == nil || parent.Retired() || isSchemaDetailFolder(parent) {
		return nil
	}
	cells := db.grid.Row(row)
	if len(cells) == 0 {
		return nil
	}
	label := cells[0]
	if isPropertyValueColumns(db.base.cols) {
		if len(cells) < 2 || cells[1] != detailFolderValue {
			return nil
		}
		// The tree may one day decorate a folder's label with its state, as
		// gossms's Agent node's " (Stopped)"; the row carries the loader's
		// plain label.
		return func(c *explorerNode) bool {
			return c.label == label || strings.HasPrefix(c.label, label+" (")
		}
	}
	var key *nodeKey
	if obj, ok := db.rowObject(row); ok && db.rowObjsNode == parent {
		key = new(obj.key())
	}
	return func(c *explorerNode) bool {
		// A named object is its key alone: another's label may read the same.
		if key != nil {
			return c.data.key() == *key && (key.Name != "" || c.label == label)
		}
		return c.label == label
	}
}

// DrillInto selects the child of parent that match picks, expanding parent
// (and the schema group holding the child) on the way. When parent's children
// aren't loaded it starts the load and selects the child once it lands
// (SetChildren); a selection the user makes meanwhile, or collapsing parent
// or a node above it, cancels that. No child matching leaves the selection on
// parent.
func (oe *ObjectExplorer) DrillInto(parent *explorerNode, match func(*explorerNode) bool) {
	oe.drillInto(parent, match, nil, nil)
}

// drillInto is DrillInto, handing the child found to next, when set, in
// place of selecting it, and calling miss, when set, if there is none.
func (oe *ObjectExplorer) drillInto(parent *explorerNode, match func(*explorerNode) bool, next func(*explorerNode), miss func()) {
	oe.drill = nil
	if parent.detailsStale {
		// The pane lists what the tree has not read yet.
		parent.detailsStale = false
		parent.load.Abandon()
		oe.tree.Reload(parent)
	}
	if parent.Loaded {
		oe.selectDrillChild(parent, match, next, miss)
		return
	}
	oe.drill = &drillHint{parent: parent, match: match, next: next, miss: miss, panelsFocused: oe.app.panels.Focused()}
	if !parent.Expanded {
		oe.tree.Expand(parent)
	}
	// Already expanded and not loaded: its load is in flight, and SetChildren
	// finishes the drill when it lands.
}

// landDrill finishes a pending DrillInto once n's children are in the tree,
// unless the user moved on meanwhile: the focus went to the other half (gossms
// 5b38094), a dialog, menu or popup opened (7fa6e0a), or the row it came from
// is no longer the pane's cursor over the same rows (cc9674c). The children
// stay loaded.
func (oe *ObjectExplorer) landDrill(n *explorerNode) {
	h := oe.drill
	if h == nil || h.parent != n {
		return
	}
	oe.drill = nil
	oe.app.modals.Sync()
	if oe.app.panels.Focused() != h.panelsFocused || oe.app.overlaySnapshot() != (overlayStack{}) {
		return
	}
	if h.source != nil && (h.source.grid.SelectedRow() != h.sourceRow || h.source.rowRevision != h.sourceRevision) {
		return
	}
	oe.selectDrillChild(n, h.match, h.next, h.miss)
}

func (oe *ObjectExplorer) selectDrillChild(parent *explorerNode, match func(*explorerNode) bool, next func(*explorerNode), miss func()) {
	c := drillChild(parent, match)
	if c == nil {
		if miss != nil {
			miss()
		}
		return
	}
	parent.Expanded = true
	c.Parent.Expanded = true // the schema group under a grouped folder
	oe.rebuild()
	if next != nil {
		next(c)
		return
	}
	oe.tree.Select(c)
}

// drillChild is the first of parent's children match picks, looking inside
// schema groups too: under Group by Schema a folder's objects are its groups'
// children. A group is itself a candidate, for the schema rows a grouped
// folder's Details lists.
func drillChild(parent *explorerNode, match func(*explorerNode) bool) *explorerNode {
	for _, c := range parent.Children {
		if c.Retired() {
			continue
		}
		if match(c) {
			return c
		}
		if c.data.Type == NodeSchemaGroup {
			for _, gc := range c.Children {
				if !gc.Retired() && match(gc) {
					return gc
				}
			}
		}
	}
	return nil
}

// detailFolderValue is the Value cell of a childFolderRows row: what tells a
// child folder from a property in a Property/Value record.
const detailFolderValue = "Folder"

// childFolderRows is node's child folders as Property/Value rows, from the
// tree's own loader so the two panes list the same folders. node is a snapshot
// (this runs off the UI goroutine). A loader error or a note in place of the
// folders (an offline or inaccessible database) lists none: the properties
// below still show.
func childFolderRows(ctx context.Context, sc *dbconn.ServerConn, node *explorerNode) [][]string {
	load, ok := childLoaders[node.data.Type]
	if !ok {
		return nil
	}
	children, err := load(loaderCtx{ctx: ctx, sc: sc}, node)
	if err != nil {
		return nil
	}
	var rows [][]string
	for _, c := range children {
		// Folders only: a leaf among them (pg_cron's Job History) is no
		// folder, and the tree reaches it.
		if isContainerNode(c.data.Type) {
			rows = append(rows, []string{c.label, detailFolderValue})
		}
	}
	return rows
}
