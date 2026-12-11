package tui

import (
	"fmt"

	"github.com/radix29/tuikit/controls"
)

// log_viewer_toolbar.go is the viewer's toolbar: what each cell says, when it
// is disabled and why, and the labels naming the file(s) on screen (shared with
// the summary line).

// Toolbar cell indexes, in buildTools' layout order. popMenu anchors a
// selector's list under its cell, and HandleKey runs the Refresh cell for F5
// and the Follow cell for F.
const (
	logToolFormat = iota
	logToolFile
	logToolRefresh
	logToolFollow
	logToolRotate
	logToolExport
)

// buildTools defines the toolbar: the two selectors, then the buttons, in
// logTool* order. refreshToolLabels rebuilds labels every draw.
func (lv *LogViewer) buildTools() {
	lv.tools.Cells = []controls.ToolCell{
		{Action: lv.showFormatMenu},
		{Action: lv.showLogFileMenu},
		{Label: "Refresh", Action: lv.Refresh},
		{Action: func() { lv.setFollow(!lv.follow) }},
		{Label: "Rotate...", Action: lv.rotate},
		{Label: "Export...", Action: lv.export},
	}
	lv.tools.Disabled, lv.tools.Reason, lv.tools.Status = lv.toolDisabled, lv.toolReason, lv.setStatus
	lv.refreshToolLabels()
	// The filter box on the same row re-filters on every edit, a paste or cut
	// included (InputField.OnChange); SetValue does not fire it.
	lv.filter.OnChange = func(string) { lv.applyFilter() }
}

// toolsEnabled reports whether the toolbar's actions are available at all:
// one answer behind drawToolbar's dimming, the click path, F5 and F, so a
// dimmed cell can never act on a click and start a second read mid-read.
func (lv *LogViewer) toolsEnabled() bool { return !lv.busy }

// rotateDenied reports the role refused pg_rotate_logfile, as the last read
// found (ServerLog.CanRotate): a superuser, or EXECUTE granted on it. Before
// a read it is not known, and the cell stays live (the server decides).
func (lv *LogViewer) rotateDenied() bool { return lv.info != nil && !lv.info.CanRotate }

// toolDisabled reports whether cell i is inert now: the whole toolbar is, or
// this cell alone is withheld.
func (lv *LogViewer) toolDisabled(i int) bool {
	return !lv.toolsEnabled() || (i == logToolRotate && lv.rotateDenied())
}

// toolReason is what to tell the user about cell i while withheld, or "" when
// the grey speaks for itself. The busy check comes first: during a read every
// cell is grey for that reason.
func (lv *LogViewer) toolReason(i int) string {
	if !lv.toolsEnabled() {
		return ""
	}
	if i == logToolRotate && lv.rotateDenied() {
		return "requires SUPERUSER or EXECUTE on pg_rotate_logfile"
	}
	return ""
}

// refreshToolLabels updates the selectors' labels from the current selection
// and the Follow cell's from its state.
func (lv *LogViewer) refreshToolLabels() {
	lv.tools.Cells[logToolFormat].Label = "Format: " + lv.formatLabel() + " ▾"
	lv.tools.Cells[logToolFile].Label = "File: " + lv.selectionLabel() + " ▾"
	follow := "Follow: Off"
	if lv.follow {
		follow = "Follow: On"
	}
	lv.tools.Cells[logToolFollow].Label = follow
}

// formatLabel names the format on screen, "…" before the first read chose
// one.
func (lv *LogViewer) formatLabel() string {
	if !lv.formatSet {
		return "…"
	}
	return lv.format.String()
}

// multiFile reports whether more than one file is merged into the grid: what
// the File column and plural labels turn on.
func (lv *LogViewer) multiFile() bool { return len(lv.sel) > 1 }

// scopeLabel names what the grid shows, for the status line and reading
// message.
func (lv *LogViewer) scopeLabel() string {
	if !lv.formatSet {
		return "the server log"
	}
	return fmt.Sprintf("%s log %s", lv.format, lv.selectionLabel())
}

// selectionLabel names what is on screen for the file selector and status
// line: the file itself, "current" before a read resolved it, or the count
// when several.
func (lv *LogViewer) selectionLabel() string {
	switch {
	case lv.multiFile():
		return fmt.Sprintf("%d files", len(lv.sel))
	case len(lv.sel) == 0:
		return "current"
	}
	return lv.sel[0]
}
