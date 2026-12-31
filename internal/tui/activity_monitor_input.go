package tui

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/core"
)

// hScrollStep is one horizontal scroll step; one column is too slow across a
// 150-column canvas.
const hScrollStep = 4

// amRefreshID names the shared Refresh cell, for R and F5.
const amRefreshID = "refresh"

// amFilterID names a session tab's Filter cell, for /.
const amFilterID = "filter"

// HandleKey routes keys for the active tab: the group first (Tab cycles
// the tabs, an open grid popup takes everything, the page its own keys),
// then F5 and the panel's letter shortcuts. Unhandled keys return false, including
// a scroll key at its boundary, so the keyboard can always leave.
func (am *ActivityMonitor) HandleKey(ev *tcell.EventKey) bool {
	// An open filter takes every key, the tabs' and the shortcuts' too.
	if pt := am.procTab(); pt != nil && pt.filterEditing {
		pt.handleFilterKey(ev)
		return true
	}
	if am.tabBar().HandleKey(ev) {
		return true
	}
	switch ev.Key() {
	case tcell.KeyF5:
		// Claimed even while Refresh is greyed, so the app never sees it. An
		// open cell menu or popup has already taken it: the group gives it
		// every key.
		am.refreshTools.RunID(amRefreshID)
		return true
	case tcell.KeyEscape:
		if pt := am.procTab(); pt != nil && pt.view.filter != "" {
			pt.setFilter("")
			return true
		}
	case tcell.KeyRune:
		if ev.Modifiers()&(tcell.ModCtrl|tcell.ModAlt) == 0 {
			return am.handleRune(core.EvRune(ev))
		}
	}
	return false
}

// handleRune routes Refresh, the dashboards' Pause and rate keys, and a
// process tab's switches; Refresh, Pause and the switches run their toolbar
// cell, so a key can't do what a greyed cell refuses.
func (am *ActivityMonitor) handleRune(r rune) bool {
	if pt := am.procTab(); pt != nil {
		if i := pt.optionByKey(r); i >= 0 {
			am.tools.RunID(pt.optionID(i))
			return true
		}
		if r == '/' && pt.sessionList() {
			am.tools.RunID(amFilterID)
			return true
		}
	}
	switch r {
	case 'p', 'P':
		if !am.tab.dashboardTab() {
			return false
		}
		// Through the toolbar's Pause, so a stopped collector's Retry-only
		// toolbar leaves the key nothing to pause.
		am.tools.RunID("pause")
		return true
	case 'r', 'R':
		am.refreshTools.RunID(amRefreshID)
		return true
	case '+', '=':
		// Faster: a shorter interval, earlier in the list.
		return am.tab.dashboardTab() && am.rateEnabled() && am.setRate(am.feed().rateIdx-1)
	case '-', '_':
		return am.tab.dashboardTab() && am.rateEnabled() && am.setRate(am.feed().rateIdx+1)
	}
	return false
}

// HandleMouse delegates the header's refresh button, the strip, the tool
// row, the page and captured gestures to the group.
func (am *ActivityMonitor) HandleMouse(ev *tcell.EventMouse) bool {
	bar := am.tabBar()
	// A press outside an open filter applies it, as Enter, and does what it
	// does; a selection dragged out of the field is still the field's.
	if pt := am.procTab(); pt != nil && pt.filterEditing && !bar.MouseCaptured() &&
		ev.Buttons()&(tcell.Button1|tcell.Button2) != 0 && !pt.filter.Bounds().Contains(ev.Position()) {
		pt.closeFilter()
	}
	return bar.HandleMouse(ev)
}
