package tui

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/tui/sqledit"
	"github.com/radix29/tuikit/core"
)

// HandleKey routes keys to F5 (execute), Ctrl+Enter (select the statement
// at the cursor), Ctrl+R (reload IntelliSense), Ctrl+PgUp/PgDn (result
// tabs), the splitter's Ctrl+Up/Down while the results hold focus, or the
// sub-region holding focus.
func (p *QueryPanel) HandleKey(ev *tcell.EventKey) bool {
	// The grid's context menu or Show Value popup gets every key: both are
	// centred on the screen, whatever holds focus.
	if p.gridTabActive() && p.results.OverlayActive() {
		return p.results.HandleKey(ev)
	}
	// So does the editor's completion popup.
	if p.editor.OverlayActive() {
		return p.editor.HandleKey(ev)
	}
	if ev.Key() == tcell.KeyF5 {
		p.Execute()
		return true
	}
	if ev.Key() == tcell.KeyCtrlR && !p.resultsFocused {
		p.refreshCompletionCache()
		return true
	}
	// Ctrl+Enter selects the statement at the cursor for F5 to run; both
	// encodings, the modern protocol's and VTE's bare LF (core.IsCtrlEnter).
	if core.IsCtrlEnter(ev) {
		sqledit.SelectStatementAtCursor(p.editor)
		return true
	}
	// Ctrl+PgUp/PgDn cycle the result tabs, where the terminal reports Ctrl.
	if p.result != nil && ev.Modifiers()&tcell.ModCtrl != 0 {
		switch ev.Key() {
		case tcell.KeyPgUp:
			p.setActiveTab(p.activeTab - 1)
			return true
		case tcell.KeyPgDn:
			p.setActiveTab(p.activeTab + 1)
			return true
		}
	}
	if !p.resultsFocused {
		return p.editor.HandleKey(ev)
	}
	if p.splitter.HandleKey(ev) {
		p.layoutChildren()
		return true
	}
	if p.textTabActive() {
		if p.resultsText.HandleKey(ev) {
			return true
		}
	} else if p.onMessagesTab() {
		if ev.Key() == tcell.KeyEnter && ev.Modifiers() == tcell.ModNone {
			if row, _ := p.messages.CursorPos(); p.goToMessageLine(row) {
				return true
			}
		}
		if p.messages.HandleKey(ev) {
			return true
		}
	} else if p.results.HandleKey(ev) {
		return true
	}
	if ev.Key() == tcell.KeyEscape {
		p.setResultsFocused(false)
		return true
	}
	return false
}

// OverlayActive implements layout.OverlayPanel: the grid's popup or the
// editor's completion is open.
func (p *QueryPanel) OverlayActive() bool {
	return (p.gridTabActive() && p.results.OverlayActive()) || p.editor.OverlayActive()
}

// HandleMouse routes mouse events to the splitter, the result tabs, the
// editor or the results area.
func (p *QueryPanel) HandleMouse(ev *tcell.EventMouse) bool {
	// An open popup gets every event, as in HandleKey.
	if p.gridTabActive() && p.results.OverlayActive() {
		p.setResultsFocused(true)
		return p.results.HandleMouse(ev)
	}
	if p.editor.OverlayActive() {
		return p.editor.HandleMouse(ev)
	}
	mx, my := ev.Position()
	// A release goes to every latch owner wherever it lands, so a drag that
	// left its widget still ends.
	if ev.Buttons() == tcell.ButtonNone {
		handled := false
		if p.splitter.HandleMouse(ev) {
			p.layoutChildren()
			handled = true
		}
		if p.editor.HandleMouse(ev) {
			handled = true
		}
		if p.messages.HandleMouse(ev) {
			handled = true
		}
		if p.resultsText.HandleMouse(ev) {
			handled = true
		}
		if p.results.HandleMouse(ev) {
			handled = true
		}
		p.dragZone.Release()
		return handled
	}
	// From the arming press to its release, events belong to the sub-region
	// that claimed it, wherever the pointer drifts.
	if p.dragZone.Route(ev, p.routeDrag) {
		return true
	}
	if mx < p.rect.X || mx >= p.rect.X+p.rect.W {
		return false
	}
	if p.resultsShown && p.splitter.HandleMouse(ev) {
		p.layoutChildren()
		p.dragZone.Arm(ev, qZoneSplitter)
		return true
	}
	// The toolbar acts on the press; qZoneTools swallows the drag.
	if ev.Buttons() == tcell.Button1 && p.sessionTools.Press(p.toolRect, mx, my, p.app.contextMenu, p.rect) {
		p.dragZone.Arm(ev, qZoneTools)
		return true
	}
	if p.tabRect.H == 1 && my == p.tabRect.Y && ev.Buttons() == tcell.Button1 {
		p.dragZone.Arm(ev, qZoneTabs)
		p.tabBar().HandleMouse(ev)
		return true
	}
	// A left or right click decides which sub-region has the keyboard.
	if ev.Buttons() == tcell.Button1 || ev.Buttons() == tcell.Button2 {
		if p.editor.HandleMouse(ev) {
			p.dragZone.Arm(ev, qZoneEditor)
			p.setResultsFocused(false)
			return true
		}
		p.wentToLine = false
		if p.resultsShown && p.resultsHandleMouse(ev) {
			p.dragZone.Arm(ev, qZoneResults)
			// Except a double-click on an error that sent the caret to its line.
			p.setResultsFocused(!p.wentToLine)
			return true
		}
		p.dragZone.Arm(ev, qZoneUnclaimed)
		return false
	}
	if p.editor.HandleMouse(ev) {
		return true
	}
	return p.resultsShown && p.resultsHandleMouse(ev)
}

// resultsHandleMouse dispatches to the results widget showing.
func (p *QueryPanel) resultsHandleMouse(ev *tcell.EventMouse) bool {
	switch {
	case p.onMessagesTab():
		return p.messages.HandleMouse(ev)
	case p.textTabActive():
		return p.resultsText.HandleMouse(ev)
	}
	return p.results.HandleMouse(ev)
}

// routeDrag delivers a held-Button1 event to the sub-region that armed the
// gesture; the tab bar and an unclaimed press swallow it.
func (p *QueryPanel) routeDrag(ev *tcell.EventMouse, zone queryDragZone) {
	switch zone {
	case qZoneSplitter:
		if p.splitter.HandleMouse(ev) {
			p.layoutChildren()
		}
	case qZoneEditor:
		p.editor.HandleMouse(ev)
	case qZoneResults:
		p.resultsHandleMouse(ev)
	}
}
