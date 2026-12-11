package tui

import (
	"time"

	"github.com/radix29/pgms/internal/tui/dashboard"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/widgets"
)

// buildTools rebuilds the shared Refresh and the active tab's controls: on a
// dashboard the rate selector and Pause (Retry once the collector stopped),
// on a process tab its switches.
func (am *ActivityMonitor) buildTools() {
	am.tools.Cells = am.tools.Cells[:0]
	refresh := &am.refreshTools.Cells[0]
	refresh.Disabled, refresh.Reason = am.connecting, ""
	if pt := am.procTab(); pt != nil {
		am.buildProcTools(pt)
		return
	}
	f := am.feed()
	am.toolPrefix = "Refresh rate:"
	if !am.connecting && !f.collecting && am.feedConn == nil {
		refresh.Disabled = true
		refresh.Reason = "Not connected"
	}
	off := f.stopped()
	for i, label := range f.rateLabels {
		am.tools.Cells = append(am.tools.Cells, controls.ToolCell{
			Label:    label,
			Selected: i == f.rateIdx,
			Disabled: off,
			Action:   func() { am.setRate(i) },
		})
	}
	if off {
		// A stopped collector leaves nothing to pause; Retry is the one
		// control that can act.
		am.tools.Cells = append(am.tools.Cells, controls.ToolCell{Label: "Retry", Action: am.restartCollector})
	} else {
		label := "Pause"
		if f.paused {
			label = "Continue"
		}
		am.tools.Cells = append(am.tools.Cells, controls.ToolCell{
			Label: label, Action: func() { am.setPaused(!f.paused) },
		})
	}
	am.layoutTools()
	am.syncLoading()
}

// buildProcTools is a process tab's row: its switches, each re-reading, so
// they wait for an in-flight read as Refresh does.
func (am *ActivityMonitor) buildProcTools(pt *amProcTab) {
	refresh := &am.refreshTools.Cells[0]
	am.toolPrefix = ""
	refresh.Disabled = refresh.Disabled || pt.busy
	if !am.connecting && am.feedConn == nil {
		refresh.Disabled = true
		refresh.Reason = "Not connected"
	}
	for i := range pt.options {
		am.tools.Cells = append(am.tools.Cells, controls.ToolCell{
			// The check box alone shows the state; Selected is the rate
			// radio's look.
			Label:    pt.optionLabel(i),
			Disabled: pt.busy,
			Action:   func() { pt.toggleOption(i) },
		})
	}
	am.layoutTools()
	am.syncLoading()
}

// layoutTools assigns control rects, collapsing what doesn't fit into "More ▾".
func (am *ActivityMonitor) layoutTools() {
	am.toolsEnd = am.tools.Layout(am.toolRect, am.toolPrefix)
	h := am.header()
	am.refreshRect = panelRefreshRect(am.rect, h.SampleTime != "" || !h.SampleAt.IsZero())
	am.refreshTools.Cells[0].Rect = am.refreshRect
}

// refresh is the title bar's ⟳ and R: a tick now, or a stopped collector
// restarted.
func (am *ActivityMonitor) refresh() {
	if pt := am.procTab(); pt != nil {
		pt.refresh()
	} else if f := am.feed(); f.collecting && f.runner != nil {
		f.runner.Trigger()
	} else {
		am.restartCollector()
	}
}

// initialLoading reports a collector running with no sample yet, which the
// title animates.
func (am *ActivityMonitor) initialLoading() bool {
	if pt := am.procTab(); pt != nil {
		return pt.busy && pt.sampleAt.IsZero()
	}
	f := am.feed()
	return f.collecting && f.sampleAt.IsZero() && f.status == ""
}

// syncLoading runs a redraw clock while the first load shows; data and
// failures already wake the UI.
func (am *ActivityMonitor) syncLoading() {
	loading := am.active && am.initialLoading()
	if loading == (am.loadingDone != nil) {
		return
	}
	if am.loadingDone != nil {
		close(am.loadingDone)
		am.loadingDone = nil
		return
	}
	am.loadingDone, am.loadingAt = make(chan struct{}), time.Now()
	am.app.animateUntil("loading activity monitor", widgets.SpinnerDots3.Interval(), am.loadingDone)
}

// prefixVisible reports whether the rate selector's label is drawn; "More ▾"
// replaces it on a narrow row, and they'd otherwise overlap.
func (am *ActivityMonitor) prefixVisible() bool {
	return am.tools.PrefixShown(am.toolRect)
}

// collectionText is the feed's status where the toolbar leaves room for it
// whole, else nothing.
func (am *ActivityMonitor) collectionText() string {
	if am.procTab() != nil {
		return "" // the grid's status bar carries the tab's
	}
	status := am.feed().status
	avail := am.toolRect.Right() - am.toolsEnd - 1
	if core.DisplayWidth(status) <= avail {
		return status
	}
	return ""
}

// header is both dashboards' identification strip, from the connection and
// collector state.
func (am *ActivityMonitor) header() dashboard.Header {
	f := am.feed()
	h := connectionHeader(am.app, am.conn)
	h.SampleTime, h.SampleAt, h.Status, h.Paused = f.sampleTime, f.sampleAt, f.status, f.paused
	if pt := am.procTab(); pt != nil {
		h.SampleTime, h.SampleAt, h.Status, h.Paused = "", pt.sampleAt, "", false
	}
	return h
}
