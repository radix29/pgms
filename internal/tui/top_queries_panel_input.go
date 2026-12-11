package tui

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
)

// top_queries_panel_input.go is the Top Queries panel's keyboard and mouse
// handling (gossms's query_store_panel_input.go, ARCHITECTURE.md § The
// mouseDragging idiom), and how the app opens the panel.

// HandleKey routes a key to the focused grid after the panel's own
// bindings, returning false for what it did not act on so App's own
// bindings (Tab out, Escape, the menus) still work.
func (p *TopQueriesPanel) HandleKey(ev *tcell.EventKey) bool {
	if g := p.overlayGrid(); g != nil {
		return g.HandleKey(ev)
	}
	// F5 through the Refresh cell's gate: a key must not do what a dimmed
	// button refuses.
	if ev.Key() == tcell.KeyF5 {
		p.sel.RunCell(tqToolRefresh)
		return true
	}
	// Tab: the ranking -> the details -> out of the panel (false, so App
	// moves focus on).
	if ev.Key() == tcell.KeyTab {
		if p.focus == tqFocusReport {
			p.setFocus(tqFocusDetails)
			return true
		}
		p.setFocus(tqFocusReport)
		return false
	}
	if p.chartSplit.HandleKey(ev) || p.detailSplit.HandleKey(ev) {
		p.layoutChildren()
		return true
	}
	return p.focusedGrid().HandleKey(ev)
}

// overlayGrid is the grid with a value popup or cell menu open, nil when
// neither has.
func (p *TopQueriesPanel) overlayGrid() *controls.DataGrid {
	switch {
	case p.grid.OverlayActive():
		return p.grid
	case p.details.OverlayActive():
		return p.details
	}
	return nil
}

// OverlayActive implements layout.OverlayPanel.
func (p *TopQueriesPanel) OverlayActive() bool { return p.overlayGrid() != nil }

// focusedGrid is the grid the keyboard is on.
func (p *TopQueriesPanel) focusedGrid() *controls.DataGrid {
	if p.focus == tqFocusDetails {
		return p.details
	}
	return p.grid
}

// setFocus moves the keyboard between the two grids.
func (p *TopQueriesPanel) setFocus(f tqFocus) {
	p.focus = f
	p.applyFocus()
}

// HandleMouse routes a mouse event to the sub-region that owns it: a press
// claims the gesture until its release (dragZone), and a release reaches
// every latch-bearing child wherever the pointer ended.
func (p *TopQueriesPanel) HandleMouse(ev *tcell.EventMouse) bool {
	if g := p.overlayGrid(); g != nil {
		return g.HandleMouse(ev)
	}
	mx, my := ev.Position()
	if ev.Buttons() == tcell.ButtonNone {
		handled := false
		if p.chartSplit.HandleMouse(ev) || p.detailSplit.HandleMouse(ev) {
			p.layoutChildren()
			handled = true
		}
		if p.grid.HandleMouse(ev) {
			handled = true
		}
		if p.details.HandleMouse(ev) {
			handled = true
		}
		p.dragZone.Release()
		return handled
	}
	if p.dragZone.Route(ev, p.routeDrag) {
		return true
	}
	if mx < p.rect.X || mx >= p.rect.X+p.rect.W {
		return false
	}
	if p.chartSplit.HandleMouse(ev) {
		p.layoutChildren()
		p.dragZone.Arm(ev, tqZoneChartSplit)
		return true
	}
	if p.detailSplit.HandleMouse(ev) {
		p.layoutChildren()
		p.dragZone.Arm(ev, tqZoneDetailSplit)
		return true
	}
	if ev.Buttons() == tcell.Button1 && p.handleToolbarPress(mx, my) {
		p.dragZone.Arm(ev, tqZoneToolbar)
		return true
	}
	if ev.Buttons() == tcell.Button1 || ev.Buttons() == tcell.Button2 {
		if p.details.HandleMouse(ev) {
			p.dragZone.Arm(ev, tqZoneDetails)
			p.setFocus(tqFocusDetails)
			return true
		}
		if p.grid.HandleMouse(ev) {
			p.dragZone.Arm(ev, tqZoneGrid)
			p.setFocus(tqFocusReport)
			return true
		}
		p.dragZone.Arm(ev, tqZoneUnclaimed)
		return false
	}
	if p.details.HandleMouse(ev) {
		return true
	}
	return p.grid.HandleMouse(ev)
}

// handleToolbarPress runs the toolbar cell under the pointer through its
// row's gate, reporting whether the press was on a toolbar row.
func (p *TopQueriesPanel) handleToolbarPress(mx, my int) bool {
	for _, t := range []struct {
		r   core.Rect
		row *controls.ToolRow
	}{{p.selRect, &p.sel}, {p.actRect, &p.acts}} {
		if t.row.Press(t.r, mx, my, p.app.contextMenu, p.rect) {
			return true
		}
	}
	return false
}

// routeDrag delivers a held-button event to the sub-region that armed the
// gesture; the toolbar and an unclaimed press swallow it.
func (p *TopQueriesPanel) routeDrag(ev *tcell.EventMouse, zone tqDragZone) {
	switch zone {
	case tqZoneChartSplit:
		if p.chartSplit.HandleMouse(ev) {
			p.layoutChildren()
		}
	case tqZoneDetailSplit:
		if p.detailSplit.HandleMouse(ev) {
			p.layoutChildren()
		}
	case tqZoneGrid:
		p.grid.HandleMouse(ev)
	case tqZoneDetails:
		p.details.HandleMouse(ev)
	}
}

// FocusedClipboardTarget implements core.ClipboardHost: the focused grid
// while it holds a selection, else nothing (as Object Explorer Details).
func (p *TopQueriesPanel) FocusedClipboardTarget() core.ClipboardTarget {
	if g := p.focusedGrid(); g.HasSelection() {
		return g
	}
	return nil
}

// showTopQueries runs Tools > Top Queries: on the selected node's database,
// narrowed to it, or else on the connection's own database, listing every
// database's statements.
func (a *App) showTopQueries() {
	sc, dbName := a.selectedConnTarget()
	if sc == nil {
		a.setStatus(notConnectedMessage)
		return
	}
	a.showTopQueriesFor(sc, dbName)
}

// showTopQueriesFor opens Top Queries on dbName of sc — "" for the
// connection's own database, then listing every database's statements, as
// from the server's node. One panel per (connection, database), like
// gossms's showQueryStorePanelFor: asking again raises it.
func (a *App) showTopQueriesFor(sc *db.ServerConn, dbName string) {
	if !a.requireConn(sc) {
		return
	}
	allDBs := dbName == ""
	if allDBs {
		dbName = sc.Server.CurrentDatabase()
	}
	idx := a.panels.FindIndex(func(lp layout.Panel) bool {
		p, ok := lp.(*TopQueriesPanel)
		return ok && p.conn == sc && p.dbName == dbName
	})
	if idx < 0 {
		p := NewTopQueriesPanel(a, sc, dbName, allDBs)
		idx = a.panels.AddPanel(p)
		p.Load()
	}
	a.panels.SetActiveIndex(idx)
	a.focusPanels()
}
