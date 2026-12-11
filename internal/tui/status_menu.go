package tui

import (
	"slices"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
)

// status_menu.go is the footer's bottom row: ten numbered buttons whose
// actions follow the focused pane, Midnight Commander's function-key bar
// (gossms a048389, ae7c604, 10f5be3, 12a99d6, b8b09e4). Every action is an
// existing command with its existing gate; the row only lays them out and
// routes clicks and Alt+digit to them.

// statusAction is one footer button: the command, a stable key the click
// and Alt+digit paths find it by again, and its shorter labels.
type statusAction struct {
	controls.MenuItem
	key string
	// shorts are progressively shorter labels, the last at most four
	// columns, a footer too narrow for Label falls back to before More.
	shorts []string
}

// statusContext is what the row was built for. A click or Alt+digit acts only
// if it still holds when it lands: an overflow menu opened over one selection
// must not run its Properties on the next.
type statusContext struct {
	focus        appFocus
	panel        layout.Panel
	node         *explorerNode
	propertyKey  nodeKey
	propertyConn *db.ServerConn
	detailSource *DetailBrowser
	detailRow    int
}

func (a *App) currentStatusContext() statusContext {
	c := statusContext{focus: a.focus}
	if a.focus == focusOnExplorer {
		c.node = a.explorer.Selected()
	} else {
		c.panel = a.panels.ActivePanel()
		if d, ok := c.panel.(*DetailBrowser); ok {
			c.node = d.currentNode
			c.detailSource, c.detailRow = statusDetailsSource(d)
			if target := statusDetailsPropertyTarget(d); target != nil {
				c.propertyKey, c.propertyConn = target.data.key(), resolveConn(target)
			}
		}
	}
	return c
}

// statusSlotCount is the footer's fixed button count, Midnight Commander's
// function-key bar: Help is always 1, Quit always 10, and the focused pane's
// actions fill the slots between, the rest drawn as blank buttons.
const statusSlotCount = 10

// statusSlots maps each footer slot to its index in actions, -1 for a blank
// slot: blanks pad the row ahead of the last action (Quit).
func statusSlots(actions []statusAction) []int {
	slots := make([]int, 0, max(statusSlotCount, len(actions)))
	for i := range len(actions) - 1 {
		slots = append(slots, i)
	}
	for len(slots) < statusSlotCount-1 {
		slots = append(slots, -1)
	}
	return append(slots, len(actions)-1)
}

// drawStatusMenu builds the row for the current context, lays it out and
// draws it, keeping it in a.statusMenu for the click and Alt+digit paths.
func (a *App) drawStatusMenu(s tcell.Screen) {
	context := a.currentStatusContext()
	actions := a.statusActions()
	slots := statusSlots(actions)
	// A fresh row per frame: an open overflow menu holds the row it was
	// opened from, not the next frame's reordered cells.
	row := &controls.ToolRow{Numbered: true, KeepFirst: true, OverflowAbove: true, Uniform: true, Status: a.setStatus}
	for _, slot := range slots {
		if slot < 0 {
			row.Cells = append(row.Cells, controls.ToolCell{})
			continue
		}
		action := actions[slot]
		key := action.key
		reason := action.Note
		if action.NoteWhen != nil && !action.NoteWhen() {
			reason = ""
		}
		row.Cells = append(row.Cells, controls.ToolCell{
			Label: action.Label, KeepVisible: key == "help",
			Disabled: action.Enabled != nil && !action.Enabled(),
			Selected: action.Checked != nil && action.Checked(),
			Reason:   reason,
			Action:   func() { a.runStatusAction(context, key) },
		})
	}
	layoutStatusRow(row, a.statusMenuRect, actions, slots)
	row.DrawStatus(s, a.statusMenuRect, nil)
	// From here on (a click, Alt+digit, the More menu) the gate is asked
	// again, against the context in force then.
	row.Disabled = func(i int) bool {
		if slots[i] < 0 {
			return false
		}
		action, ok := a.currentStatusAction(context, actions[slots[i]].key)
		return !ok || (action.Enabled != nil && !action.Enabled())
	}
	a.statusMenu = row
}

// currentStatusAction is the action key names, rebuilt now, provided the
// context the row was drawn for still holds.
func (a *App) currentStatusAction(context statusContext, key string) (statusAction, bool) {
	if context != a.currentStatusContext() {
		return statusAction{}, false
	}
	for _, action := range a.statusActions() {
		if action.key == key {
			return action, true
		}
	}
	return statusAction{}, false
}

// runStatusAction runs key's action if it is still offered and enabled; a
// refused one says why on the status line, as its menu item would.
func (a *App) runStatusAction(context statusContext, key string) {
	action, ok := a.currentStatusAction(context, key)
	if !ok {
		return
	}
	if action.Enabled != nil && !action.Enabled() {
		if action.Note != "" && (action.NoteWhen == nil || action.NoteWhen()) {
			a.setStatus(action.Label + ": " + action.Note)
		}
		return
	}
	if action.Action != nil {
		action.Action()
	}
}

// abbreviated sets the shorter labels a narrow footer falls back to, longest
// first; the last must be at most four columns.
func (s statusAction) abbreviated(shorts ...string) statusAction {
	s.shorts = shorts
	return s
}

// labelWithin is the longest of the action's labels at most limit columns
// wide, else its shortest.
func (s statusAction) labelWithin(limit int) string {
	label := s.Label
	for _, short := range s.shorts {
		if core.DisplayWidth(label) <= limit {
			break
		}
		label = short
	}
	return label
}

// layoutStatusRow shortens labels before anything goes behind More. The ten
// uniform slots get every cell's shorter forms, each slot drawing the longest
// that fits it. Failing the slots, it lowers a column limit through every
// label width, each cell's Short being its longest label within the limit,
// and keeps the first limit at which the packed row hides nothing, so its
// labels shrink together. Label stays the full name throughout, which is
// what a refusal and More name.
func layoutStatusRow(row *controls.ToolRow, r core.Rect, actions []statusAction, slots []int) {
	for i, slot := range slots {
		if slot >= 0 {
			row.Cells[i].Shorts = actions[slot].shorts
		}
	}
	if row.Layout(r, ""); row.Uniformed() {
		return
	}
	var limits []int
	for _, action := range actions {
		for _, label := range append([]string{action.Label}, action.shorts...) {
			limits = append(limits, core.DisplayWidth(label))
		}
	}
	slices.Sort(limits)
	limits = slices.Compact(limits)
	slices.Reverse(limits)
	for _, limit := range limits {
		for i, slot := range slots {
			if slot >= 0 {
				row.Cells[i].Shorts = []string{actions[slot].labelWithin(limit)}
			}
		}
		if row.Layout(r, ""); len(row.Hidden) == 0 {
			return
		}
	}
}

func statusCommand(key, label string, action func(), enabled func() bool) statusAction {
	return statusAction{
		key:      key,
		MenuItem: controls.MenuItem{Label: label, Action: action, Enabled: enabled},
	}
}

// statusActions is the row for the focused pane: Help first, the pane's
// actions, the navigation tail (ObjectExplorerDetails or ObjectExplorer),
// Quit last. Labels are CamelCase without spaces (docs/ui-rules.md § Footer).
//
// The query panel's EstPlan/ActPlan (P12) and Save (P9.7), and the report
// panels' actions join as those land; until then the numbers after them sit
// lower than gossms's.
func (a *App) statusActions() []statusAction {
	var actions []statusAction
	if a.focus == focusOnExplorer {
		actions = a.explorerStatusActions()
	} else {
		switch p := a.panels.ActivePanel().(type) {
		case *DetailBrowser:
			actions = a.detailsStatusActions(p)
		case *QueryPanel:
			actions = a.queryStatusActions(p)
		case nil:
		default:
			actions = a.reportStatusActions(p)
		}
	}
	if a.explorerHidden() {
		actions = append(actions, statusCommand("explorer", "ObjectExplorer", a.focusExplorer, nil).abbreviated("Explorer", "Expl"))
	} else if _, showingDetails := a.panels.ActivePanel().(*DetailBrowser); !showingDetails {
		n := a.explorer.Selected()
		details := statusCommand("details", "ObjectExplorerDetails", a.showObjectExplorerDetails,
			func() bool { return a.statusNodeLive(n) })
		actions = append(actions, details.abbreviated("OEDetails", "Details", "Dtls"))
	}
	actions = append(actions, statusCommand("quit", "Quit", func() { a.requestQuit() }, nil))
	return append([]statusAction{statusCommand("help", "Help", func() { a.helpDialog().Show() }, nil)}, actions...)
}

// statusNodeLive reports whether n is still the tree's node, not a retired
// copy, and its connection is open.
func (a *App) statusNodeLive(n *explorerNode) bool {
	if n == nil || n.Retired() {
		return false
	}
	current, ok := a.explorer.tree.ByID(n.ID())
	return ok && current == n && isConnected(resolveConn(n))
}

// statusProperties is n's Properties, the context menu's item, when n has a
// sheet (propertiesAction).
func (a *App) statusProperties(n *explorerNode) (statusAction, bool) {
	if n == nil || n.Retired() || resolveConn(n) == nil {
		return statusAction{}, false
	}
	show := a.propertiesAction(n)
	if show == nil {
		return statusAction{}, false
	}
	return statusCommand("properties", "Properties", show, nil).abbreviated("Props", "Prop"), true
}

func (a *App) statusConnect() statusAction {
	return statusCommand("connect", "Connect", func() { a.connectDialog().Show() }, nil).abbreviated("Conn")
}

// statusDisconnect disconnects sc, enabled while sc is one of Object
// Explorer's connections and open.
func (a *App) statusDisconnect(sc *db.ServerConn) statusAction {
	return statusCommand("disconnect", "Disconnect", func() { a.disconnect(sc) }, func() bool {
		return slices.Contains(a.connections, sc) && isConnected(sc)
	}).abbreviated("Discon", "Disc")
}

// explorerStatusActions keeps the common actions first and in place
// whatever is selected; Properties, which only some nodes have, follows.
func (a *App) explorerStatusActions() []statusAction {
	n := a.explorer.Selected()
	live := func() bool { return a.statusNodeLive(n) }
	actions := []statusAction{
		a.statusConnect(),
		statusCommand("new", "NewQuery", a.newQueryPanel, nil).abbreviated("New"),
		a.statusDisconnect(resolveConn(n)),
		statusCommand("refresh", "Refresh", func() { a.explorer.Reload(n) }, live).abbreviated("Refr"),
	}
	if sc := resolveConn(n); sc != nil && live() {
		actions = append(actions, statusAction{key: "activity", shorts: []string{"Mon"},
			MenuItem: controls.MenuItem{Label: "Monitor", Action: func() { a.showActivityMonitorFor(sc) }}})
	}
	if live() {
		if props, ok := a.statusProperties(n); ok {
			actions = append(actions, props)
		}
	}
	return actions
}

// detailsStatusActions: Enter (the selected row's child, as double-click
// opens it), Up at any level below a server, Refresh, then Properties of
// the row's object or, with no row, of the node shown.
func (a *App) detailsStatusActions(d *DetailBrowser) []statusAction {
	n := d.currentNode
	live := func() bool { return a.statusNodeLive(n) }
	actions := []statusAction{
		statusCommand("enter", "Enter", func() {
			if source, row := statusDetailsSource(d); source != nil {
				a.drillIntoRow(source, row)
			}
		}, func() bool {
			source, row := statusDetailsSource(d)
			return live() && source != nil && row >= 0 && source.grid.SelectedRowCount() <= 1 &&
				source.drillMatch(row) != nil
		}).abbreviated("Entr"),
	}
	if a.detailParent(d) != nil {
		actions = append(actions,
			statusCommand("up", "Up", func() {
				if parent := a.detailParent(d); parent != nil {
					a.explorer.tree.Select(parent)
				}
			}, func() bool { return a.detailParent(d) != nil }),
		)
	}
	actions = append(actions, statusCommand("refresh", "Refresh", func() { d.RefreshCurrent(a) }, live).abbreviated("Refr"))
	if live() {
		if target := statusDetailsPropertyTarget(d); target != nil {
			if props, ok := a.statusProperties(target); ok {
				actions = append(actions, props)
			}
		}
	}
	return actions
}

// detailParent is the tree node above the one Details shows, nil at a
// server root, for a node the tree no longer holds, or off a live
// connection.
func (a *App) detailParent(d *DetailBrowser) *explorerNode {
	node := d.currentNode
	if node == nil || node.Retired() || node.Parent == nil || node.Parent.Retired() ||
		!isConnected(resolveConn(node)) {
		return nil
	}
	if current, ok := a.explorer.tree.ByID(node.ID()); !ok || current != node {
		return nil
	}
	parent, ok := a.explorer.tree.ByID(node.Parent.ID())
	if !ok || parent != node.Parent {
		return nil
	}
	return parent
}

// statusDetailsSource is the grid Details' keys go to and its selected row:
// the composite's child grid while it has the focus, -1 for the row while the
// definition or the selector has it (neither names a row's object).
func statusDetailsSource(d *DetailBrowser) (*DetailBrowser, int) {
	source := d
	p := d.objectPane
	if p != nil && p.child != nil && p.focused == objectChild {
		source = p.child
	}
	row, _ := source.grid.SelectedCell()
	if p != nil && source == d {
		row = -1
	}
	return source, row
}

// statusDetailsPropertyTarget is the node Properties opens from Details:
// the selected row's object, else the node shown. nil when more than one
// row is selected, or the row is a placeholder or a folder the tree has not
// loaded.
func statusDetailsPropertyTarget(d *DetailBrowser) *explorerNode {
	source, row := statusDetailsSource(d)
	if source.grid.SelectedRowCount() > 1 {
		return nil
	}
	if row < 0 || row >= len(source.base.rows) {
		return d.currentNode
	}
	if len(source.rowObjs) > 0 {
		if source.rowObjsNode != source.currentNode || row >= len(source.rowObjs) {
			return nil
		}
		data := source.rowObjs[row]
		if data.Type == NodeLoading || data.Type == NodeError {
			return nil
		}
		// A row can name an object the tree has not expanded to yet.
		return &explorerNode{data: data, label: data.Name, Parent: source.currentNode}
	}
	if match := source.drillMatch(row); match != nil {
		return drillChild(source.currentNode, match)
	}
	return d.currentNode
}

// queryStatusActions: New, then Execute — Stop while a run is in flight,
// ExecuteSelection while there is a selection — Close and Reconnect
// (gossms's, less what later phases bring).
func (a *App) queryStatusActions(qp *QueryPanel) []statusAction {
	run := statusCommand("execute", "Execute", qp.Execute, nil).abbreviated("Exec")
	switch {
	case qp.executing:
		run.key = "stop"
		run.Label, run.Action, run.Enabled, run.shorts = "Stop", qp.CancelExecution, qp.cancellable, nil
	case qp.editor.HasSelection():
		run.key = "execute-selection"
		run.Label, run.Action, run.shorts = "ExecuteSelection", qp.ExecuteSelection, []string{"ExecSel", "ExSl"}
	}
	return []statusAction{
		statusCommand("new", "New", a.newQueryPanel, nil),
		run,
		statusCommand("close", "Close", a.closeActivePanel, nil),
		statusCommand("reconnect", "Reconnect", qp.Reconnect, func() bool {
			return queryReconnectable(qp)
		}).abbreviated("Reconn", "Rcon"),
	}
}

// reportStatusActions is any other panel's: Close where its tab has a close
// button.
func (a *App) reportStatusActions(panel layout.Panel) []statusAction {
	var actions []statusAction
	if layout.PanelClosable(panel) {
		actions = append(actions, statusCommand("close", "Close", a.closeActivePanel, nil))
	}
	if p, ok := panel.(*ActivityMonitor); ok {
		actions = append(actions, statusCommand("refresh", "Refresh", func() { p.refreshTools.RunCell(0) }, func() bool {
			return len(p.refreshTools.Cells) > 0 && !p.refreshTools.Cells[0].Disabled
		}).abbreviated("Refr"))
	}
	return actions
}
