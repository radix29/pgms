package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/gokit/fileutil"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/maintenance"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/layout"
)

// log_viewer_files.go is how a file is chosen (format menu, file menu, the
// multi-file checklist), plus Export and the App-level entry points.

// showFormatMenu pops the format selector under its toolbar cell: the
// formats the directory holds files of, or the collector writes.
func (lv *LogViewer) showFormatMenu() {
	formats := lv.offeredFormats()
	if len(formats) == 0 {
		lv.popMenu(logToolFormat, []controls.MenuItem{
			{Label: "(log list not loaded — Refresh)", Action: lv.Refresh},
		})
		return
	}
	lv.popMenu(logToolFormat, controls.ChoiceItems(formats, lv.format, pgmo.LogFormat.String,
		func(f pgmo.LogFormat) {
			if f != lv.format {
				lv.ShowFormat(f)
			}
		}))
}

// offeredFormats are the formats with a listed file or a current one, in
// logFormats order.
func (lv *LogViewer) offeredFormats() []pgmo.LogFormat {
	var out []pgmo.LogFormat
	for _, f := range logFormats {
		if slices.ContainsFunc(lv.files, func(lf *pgmo.LogFile) bool { return lf.Format == f }) ||
			(lv.info != nil && lv.info.Current[f] != "") {
			out = append(out, f)
		}
	}
	return out
}

// formatFiles are the listed files of the format on screen, newest first.
func (lv *LogViewer) formatFiles() []*pgmo.LogFile {
	var out []*pgmo.LogFile
	for _, f := range lv.files {
		if f.Format == lv.format {
			out = append(out, f)
		}
	}
	return out
}

// showLogFileMenu pops the file selector for the format on screen. With
// nothing listed it offers Refresh rather than an empty menu that looks like
// a server with no log. Picking a file here always narrows to that one file;
// merging is the checklist reached from the last entry.
func (lv *LogViewer) showLogFileMenu() {
	files := lv.formatFiles()
	if len(files) == 0 {
		lv.popMenu(logToolFile, []controls.MenuItem{
			{Label: "(log list not loaded — Refresh)", Action: lv.Refresh},
		})
		return
	}
	items := make([]controls.MenuItem, 0, len(files)+2)
	for _, f := range files {
		name := f.Name
		label := lv.logFileLabel(f)
		// Every selected file is bulleted: with three merged, one bullet would
		// misdescribe the grid.
		if slices.Contains(lv.sel, name) {
			label = controls.ChoiceMark + label
		}
		items = append(items, controls.MenuItem{Label: label, Action: func() { lv.ShowFiles([]string{name}) }})
	}
	items = append(items,
		controls.MenuItem{Divider: true},
		controls.MenuItem{Label: "Select Files...", Action: func() {
			// Seeded here, not in logFileChecklist, which every tick's refresh
			// re-enters: seeding there would undo the tick that called it.
			lv.pending = slices.Clone(lv.sel)
			lv.showLogFileChecklist()
		}})
	lv.popMenu(logToolFile, items)
}

// logFileLabel names a file in the selector and checklist: its name, size,
// last write and whether the collector writes it now.
func (lv *LogViewer) logFileLabel(f *pgmo.LogFile) string {
	label := f.Name
	if !f.Modified.IsZero() {
		label += "  " + maintenance.Size(f.Size) + ", " + formatTime(f.Modified)
	}
	if lv.info != nil && isCurrentLogFile(lv.info, f) {
		label += "  (current)"
	}
	return label
}

// showLogFileChecklist pops the multi-file picker: one tickable row per file
// of the format, then Select All / Clear, then the entry that reads the
// ticked set. Toggles edit pending, so dismissing the menu leaves the grid
// describing the files it actually holds.
func (lv *LogViewer) showLogFileChecklist() {
	lv.popMenu(logToolFile, lv.logFileChecklist())
	lv.app.contextMenu.SetRefresh(lv.logFileChecklist)
}

// logFileChecklist builds showLogFileChecklist's rows from pending, as each
// tick's refresh rebuilds them.
func (lv *LogViewer) logFileChecklist() []controls.MenuItem {
	files := lv.formatFiles()
	if len(files) == 0 {
		return []controls.MenuItem{{Label: "(log list not loaded — Refresh)", Action: lv.Refresh}}
	}
	all := make([]string, 0, len(files))
	for _, f := range files {
		all = append(all, f.Name)
	}
	items := controls.CheckItems(files,
		func(f *pgmo.LogFile) bool { return slices.Contains(lv.pending, f.Name) },
		lv.logFileLabel,
		func(f *pgmo.LogFile) {
			if j := slices.Index(lv.pending, f.Name); j >= 0 {
				lv.pending = slices.Delete(lv.pending, j, j+1)
			} else {
				lv.pending = append(lv.pending, f.Name)
			}
		})
	return append(items,
		controls.MenuItem{Divider: true},
		controls.MenuItem{Label: "Select All", KeepOpen: true, Action: func() { lv.pending = all }},
		controls.MenuItem{Label: "Clear", KeepOpen: true, Action: func() { lv.pending = nil }},
		controls.MenuItem{Divider: true},
		controls.MenuItem{
			Label:   lv.checklistApplyLabel(),
			Enabled: func() bool { return len(lv.pending) > 0 },
			Note:    "tick at least one file",
			Action:  func() { lv.ShowFiles(lv.pending) },
		})
}

// checklistApplyLabel names what the checklist's last entry will read, so the
// count is visible before the menu closes.
func (lv *LogViewer) checklistApplyLabel() string {
	if len(lv.pending) == 1 {
		return "Read " + lv.pending[0]
	}
	return fmt.Sprintf("Read %d files", len(lv.pending))
}

// popMenu shows items under tool i, or at the panel's top-left if that cell
// didn't fit.
func (lv *LogViewer) popMenu(i int, items []controls.MenuItem) {
	x, y := lv.tools.MenuAnchor(i, lv.rect)
	lv.app.contextMenu.Show(x, y, items)
}

// export writes the entries currently shown (the filtered set, not the whole
// file) to a tab-separated file.
func (lv *LogViewer) export() {
	if len(lv.shown) == 0 {
		lv.app.setStatus("Nothing to export")
		return
	}
	name := "server-log.txt"
	switch {
	case lv.multiFile():
		name = fmt.Sprintf("server-log-%dfiles.txt", len(lv.sel))
	case len(lv.sel) == 1:
		name = strings.TrimSuffix(lv.sel[0], "."+logFileExt(lv.sel[0])) + ".txt"
	}
	lv.app.fileDialog().ShowSave("Export Log", name, func(path string) {
		// Rendered on the UI goroutine, with only the write off it: filterShown
		// reuses shown's backing array.
		text := lv.exportText()
		n := len(lv.shown)
		lv.app.safego("exporting the server log", func() {
			err := fileutil.WriteAtomic(path, []byte(text), 0o644)
			lv.app.postAndWake(func() {
				if err != nil {
					lv.app.setStatus(fmt.Sprintf("Export failed: %v", err))
					return
				}
				lv.app.setStatus(fmt.Sprintf("Exported %d entries to %s", n, path))
			})
		})
		lv.app.setStatus(fmt.Sprintf("Exporting %d entries to %s...", n, path))
	})
}

// logFileExt is a file name's extension without the dot.
func logFileExt(name string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return name[i+1:]
	}
	return ""
}

// exportText renders the shown entries as the tab-separated file's contents.
func (lv *LogViewer) exportText() string {
	cols := lv.columns()
	var b strings.Builder
	b.WriteString(strings.Join(logHeaders(cols, true), "\t"))
	b.WriteString("\n")
	for _, r := range lv.shown {
		b.WriteString(strings.Join(logCells(cols, r), "\t"))
		b.WriteString("\n")
	}
	return b.String()
}

// showServerLog runs Tools > Server Log: on the selected node's connection.
func (a *App) showServerLog() {
	sc, _ := a.selectedConnTarget()
	if sc == nil {
		a.setStatus(notConnectedMessage)
		return
	}
	a.showLogViewerFor(sc)
}

// showLogViewerFor opens the Server Log viewer on sc: one panel per
// connection, like gossms's showLogViewerFor; asking again raises it.
func (a *App) showLogViewerFor(sc *db.ServerConn) {
	if !a.requireConn(sc) {
		return
	}
	idx := a.panels.FindIndex(func(p layout.Panel) bool {
		lv, ok := p.(*LogViewer)
		return ok && lv.conn == sc
	})
	if idx < 0 {
		lv := NewLogViewer(a, sc)
		idx = a.panels.AddPanel(lv)
		lv.Load()
	}
	a.panels.SetActiveIndex(idx)
	a.focusPanels()
}
