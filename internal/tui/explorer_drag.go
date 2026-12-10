package tui

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/tuikit/theme"
)

// explorer_drag.go is the Object Explorer node drag toward a query editor
// (gossms's explorer_drag.go at 765e0891e2a3): which nodes drag, the text a
// drop inserts, the drop, and the ghost drawn under the pointer. The gesture
// itself is tuikit's core.Drag in App.drag, armed in handleMouse and dropped
// in routeRelease.
//
// A drop on the active query panel's editor inserts the name at the drop
// point (P9.4, gossms's activeQueryPanel arm of dropExplorerNode).

// isDraggableNode reports whether t is an object that can be dragged into a
// query editor: every node except folders, the server root (no name of its
// own to drop) and the Loading/Error notes. A Group by Schema node is the
// one folder that drags: it stands for its schema, which has a name.
func isDraggableNode(t NodeType) bool {
	if t == NodeSchemaGroup {
		return true
	}
	if isContainerNode(t) {
		return false
	}
	switch t {
	case NodeServer, NodeLoading, NodeError:
		return false
	}
	return true
}

// explorerDragText is the text a drop of n inserts: its name as a statement
// writes it, quoted only when needed (D14, pgsql.QuoteIdent: Orders and
// order are quoted, orders is not).
//
// Schema objects get schema.name (pgsql.QualifiedName) — never left to the
// session's search_path. That includes an index and a statistics object,
// which PostgreSQL addresses by schema (DROP INDEX app.orders_pkey), unlike
// gossms's: an index's Schema is its table's, which is its own, and a
// statistics object's Schema is its own (explorer_relations.go). A routine
// drops its name without arguments: what follows it in a query is the
// caller's to write. A relation's other parts (a column, constraint,
// trigger, policy, rule) are named only on their relation and drop bare, as
// do the objects with no schema (a database, schema, role, tablespace,
// extension, event trigger, foreign data wrapper). A setting drops its name
// unquoted, as SET and SHOW take it: its name is matched in any case, and a
// custom one's dot (cron.database_name) is part of it.
func explorerDragText(n *explorerNode) string {
	d := n.data
	switch d.Type {
	case NodeTable, NodeView, NodeMaterializedView, NodeForeignTable,
		NodeFunction, NodeProcedure, NodeAggregate, NodeSequence,
		NodeDataType, NodeDomain, NodeIndex, NodeStatistic:
		return pgsql.QualifiedName(d.Schema, d.Name)
	case NodeSchemaGroup:
		// A group's name is its schema; Name is empty.
		return pgsql.QuoteIdent(d.Schema)
	case NodeSetting:
		return d.Name
	}
	return pgsql.QuoteIdent(d.Name)
}

// dropExplorerNode finishes a started drag of n at (mx, my): over the
// active query panel's editor, the name is inserted where it was dropped. A
// release back over Object Explorer is a cancelled drag, silent like a
// click that never moved; anywhere else gets a status message saying why
// nothing happened.
func (a *App) dropExplorerNode(n *explorerNode, mx, my int) {
	if mx < a.explorerSplit.FirstRect().Right() {
		return
	}
	text := explorerDragText(n)
	qp := a.activeQueryPanel()
	if qp == nil {
		a.setStatus("Drop target must be a query window to insert " + text)
		return
	}
	if !qp.editor.Bounds().Contains(mx, my) {
		a.setStatus("Drop into the query editor to insert " + text)
		return
	}
	qp.editor.SetCursorFromScreen(mx, my)
	qp.editor.Paste(text)
	a.focusPanels()
	qp.setResultsFocused(false)
	a.setStatus("Inserted " + text)
}

// drawDragGhost renders the dragged node's text next to the pointer while a
// drag is in progress, so the object's name looks picked up and carried
// toward the drop target.
func (a *App) drawDragGhost(s tcell.Screen, screenW int) {
	if n, ok := a.drag.Payload(); ok && a.drag.Active() {
		a.drag.DrawGhost(s, explorerDragText(n), theme.StyleSelected(), screenW)
	}
}
