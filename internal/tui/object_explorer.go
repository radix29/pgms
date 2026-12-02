package tui

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/controls"
)

// ObjectExplorer is the left-hand pane. P7.4 builds its frame — the titled
// tuikit TreeView, the [x] that hides it, focus — and P8 fills the tree
// (gossms's object_explorer.go: the TreeModel over explorerNode, the loaders,
// the context menus, Group by Schema's title button).
type ObjectExplorer struct {
	app  *App
	view *controls.TreeView
}

// NewObjectExplorer creates the explorer pane, empty until a connection adds
// its root.
func NewObjectExplorer(app *App) *ObjectExplorer {
	oe := &ObjectExplorer{app: app, view: controls.NewTreeView()}
	oe.view.SetTitle("Object Explorer")
	oe.view.SetCloseButton(app.hideExplorer)
	return oe
}

func (oe *ObjectExplorer) SetBounds(x, y, w, h int)              { oe.view.SetBounds(x, y, w, h) }
func (oe *ObjectExplorer) Focus(v bool)                          { oe.view.Focus(v) }
func (oe *ObjectExplorer) Draw(s tcell.Screen)                   { oe.view.Draw(s) }
func (oe *ObjectExplorer) DrawOverlay(s tcell.Screen)            { oe.view.DrawOverlay(s) }
func (oe *ObjectExplorer) HandleKey(ev *tcell.EventKey) bool     { return oe.view.HandleKey(ev) }
func (oe *ObjectExplorer) HandleMouse(ev *tcell.EventMouse) bool { return oe.view.HandleMouse(ev) }

// rebuild shows one root per Object Explorer connection, in connection
// order, keeping the selection on the connection it was on. A root has no
// children yet: P8's TreeModel replaces this with the tree.
func (oe *ObjectExplorer) rebuild() {
	sel := oe.selectedConn()
	nodes := make([]controls.TreeNode, len(oe.app.connections))
	for i, sc := range oe.app.connections {
		nodes[i] = controls.TreeNode{ID: controls.TreeNodeID(i + 1), Label: sc.Label(), Tag: sc}
	}
	oe.view.SetNodes(nodes)
	if sel != nil {
		oe.selectConn(sel)
	}
}

// selectConn selects sc's root, if it has one.
func (oe *ObjectExplorer) selectConn(sc *db.ServerConn) {
	for i, c := range oe.app.connections {
		if c == sc {
			oe.view.SelectID(controls.TreeNodeID(i + 1))
			return
		}
	}
}

// selectedConn is the connection whose root is selected, or nil.
func (oe *ObjectExplorer) selectedConn() *db.ServerConn {
	if n := oe.view.SelectedNode(); n != nil {
		if sc, ok := n.Tag.(*db.ServerConn); ok {
			return sc
		}
	}
	return nil
}
