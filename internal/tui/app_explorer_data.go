package tui

import (
	"errors"
	"time"

	"github.com/radix29/tuikit/controls"
)

// app_explorer_data.go is the App's side of Object Explorer: loading a
// node's children in the background, what a selection does, and the context
// menu (gossms's app_explorer_data.go, the parts whose action exists).

// childFetchTimeout bounds one Object Explorer expand/refresh: enough for a
// slow server, short enough that a dead connection doesn't leave
// "Loading..." forever.
const childFetchTimeout = 30 * time.Second

// loadChildren loads an explorer node's children in the background. A load
// already in flight (double expand, Refresh during load) is cancelled by the
// node's latest, which also discards its late result.
//
// A retired node (replaced by a Reload, expanded from its stale row) isn't
// loaded; SetChildren would refuse it.
func (a *App) loadChildren(node *explorerNode) {
	if node.Retired() {
		return
	}
	sc := resolveConn(node)
	if sc == nil || sc.Server == nil {
		// What fetchChildren answers too; nothing to read, so no goroutine.
		a.explorer.SetChildren(node, []*explorerNode{errExplorerNode(errNotConnected)})
		return
	}
	ctx, seq := node.load.BeginTimeout(sc.Server.Context(), childFetchTimeout)
	// The fetch reads a snapshot; node itself is used only by the posted
	// callback on the UI goroutine.
	snap := node.snapshot()
	// safegoRepair, not safego: the node is latched at "Loading..." and only
	// SetChildren below clears it. A panic skips the posted callback, so
	// without repair the node spins silently until re-expanded.
	a.safegoRepair("loading Object Explorer children", func() { a.childFetchPanicked(node, seq) }, func() {
		children := a.fetchChildren(ctx, snap)
		a.postAndWake(func() {
			if !node.load.Done(seq) {
				return // superseded by a newer fetch for this node
			}
			a.explorer.SetChildren(node, children)
		})
	})
}

// errChildFetchPanicked is shown when a loader panicked; the stack is already
// logged (see reportPanic).
var errChildFetchPanicked = errors.New("loading failed unexpectedly — see the log for details")

// childFetchPanicked ends a panicked load, replacing "Loading..." with an
// error note like an ordinary loader failure. SetChildren marks the node
// Loaded, so Refresh retries, as with ordinary errors. Guarded by seq like the
// success path, so a newer expand's children aren't overwritten.
func (a *App) childFetchPanicked(node *explorerNode, seq int) {
	if !node.load.Done(seq) {
		return
	}
	a.explorer.SetChildren(node, []*explorerNode{errExplorerNode(errChildFetchPanicked)})
}

func (a *App) onNodeSelected(node *explorerNode) {
	a.setStatus(a.nodePath(node))
	a.primeDatabasePrivileges(node)
}

// onNodeReselected is onNodeSelected for a selection Object Explorer moved
// itself (off a node a rebuild no longer shows; controls.TreeModel.Rebuild).
// The status bar follows only while it still shows from's path, so a
// write's message isn't replaced by the reload that follows.
func (a *App) onNodeReselected(from, node *explorerNode) {
	if a.statusText == a.nodePath(from) {
		a.setStatus(a.nodePath(node))
	}
	a.primeDatabasePrivileges(node)
}

// primeDatabasePrivileges warms the connection's database-privilege cache
// off the UI goroutine when a node inside a database is selected: menu
// Enabled predicates only read the cache (CachedDatabasePrivileges), and
// selection precedes opening a menu. One read covers every database
// (db.ServerConn.DatabasePrivileges), so once it is cached this starts
// nothing.
func (a *App) primeDatabasePrivileges(node *explorerNode) {
	sc, dbName := resolveConn(node), node.data.DBName
	if sc == nil || sc.Server == nil || dbName == "" {
		return
	}
	if _, known := sc.CachedDatabasePrivileges(dbName); known {
		return
	}
	a.safego("priming database privileges", func() {
		sc.DatabasePrivileges(sc.Server.Context(), dbName)
	})
}

// refreshSelected is View > Refresh and F5 with Object Explorer focused.
func (a *App) refreshSelected() { a.explorer.RefreshSelected() }

func (a *App) showContextMenu(node *explorerNode, x, y int) {
	a.contextMenu.Show(x, y, a.contextMenuItemsForNode(node))
}

// contextMenuItemsForNode is a node's context menu. P8.1 brings Refresh on
// every node and Disconnect on the server's; New Query (P9), Properties
// (P8.5), New/Rename/Delete (P8.7), the folder filter (P8.4) and Script As
// (P10) join them in gossms's positions.
func (a *App) contextMenuItemsForNode(node *explorerNode) []controls.MenuItem {
	refresh := controls.MenuItem{Label: "Refresh", Shortcut: "F5", Action: func() { a.explorer.Reload(node) }}
	if node.data.Type == NodeServer {
		sc := node.data.conn
		return []controls.MenuItem{
			{Label: "Disconnect", Action: func() { a.disconnect(sc) }},
			{Divider: true},
			refresh,
		}
	}
	return []controls.MenuItem{refresh}
}
