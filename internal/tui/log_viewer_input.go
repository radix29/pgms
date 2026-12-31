package tui

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/core"
)

// log_viewer_input.go holds the Server Log viewer's own keys (gossms's
// log_viewer_input.go) and what a follow step waits for. Focus, Tab, the
// details pane's Alt+Up/Down, the splitter's Ctrl+Up/Down and the mouse
// routing are GridDetailView's.

// HandleKey runs the panel's bindings around the composition's, which returns
// false for what it did not act on: App only reaches its own bindings (Tab
// out, Escape, the menu keys) on a false.
func (lv *LogViewer) HandleKey(ev *tcell.EventKey) bool {
	defer lv.flushFollow() // the key may have closed the popup
	// The grid's popup is drawn over everything, so it gets first refusal.
	if lv.OverlayActive() {
		return lv.GridDetailView.HandleKey(ev)
	}
	// F5 is the Refresh cell's action through the same gate as the click path: a
	// key must not do what a dimmed button refuses.
	if ev.Key() == tcell.KeyF5 {
		lv.Tools.RunID(logIDRefresh)
		return true
	}
	if lv.FieldFocused() && ev.Key() == tcell.KeyEscape {
		// Escape with text in the box clears the filter; with an empty box it belongs
		// to App (close the panel / leave focus), so fall through rather than swallow.
		if lv.filter.Value() == "" {
			return false
		}
		lv.filter.SetValue("")
		lv.applyFilter()
		return true
	}
	if lv.GridDetailView.HandleKey(ev) {
		return true
	}
	// F toggles Follow, D the deadlocks alone and A the audit records alone
	// through their cells' gate, as F5 refreshes; the grid had first refusal.
	if !lv.FieldFocused() && ev.Key() == tcell.KeyRune && ev.Modifiers()&(tcell.ModCtrl|tcell.ModAlt) == 0 {
		switch core.EvRune(ev) {
		case 'f', 'F':
			lv.Tools.RunID(lv.followID())
			return true
		case 'd', 'D':
			lv.Tools.RunID(lv.deadlocksID())
			return true
		case 'a', 'A':
			lv.Tools.RunID(lv.auditID())
			return true
		}
	}
	return false
}

// HandleMouse routes a mouse event through the composition, then installs a
// follow step that waited for the gesture or popup it ended.
func (lv *LogViewer) HandleMouse(ev *tcell.EventMouse) bool {
	lv.held = ev.Buttons()&(tcell.Button1|tcell.Button2|tcell.Button3) != 0
	defer lv.flushFollow()
	return lv.GridDetailView.HandleMouse(ev)
}
