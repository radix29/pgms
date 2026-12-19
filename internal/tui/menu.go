package tui

import (
	"runtime"
	"strings"

	pgmoversion "github.com/radix29/pgmo/version"
	"github.com/radix29/pgms/internal/tui/sqledit"
	"github.com/radix29/pgms/internal/version"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/controls/editor"
	"github.com/radix29/tuikit/dialogs"
	"github.com/radix29/tuikit/layout"
)

// buildMenus assembles the top-level menu bar. It is the single place the
// structure is defined; MenuBar (tuikit/controls) knows nothing about pgms and
// just renders and navigates what it is given.
//
// gossms's menus, holding the items whose action exists in pgms; each further
// item lands with its action, in gossms's position (docs/open-threads.md
// § P7.4). The Query menu is app_query_actions.go's queryMenu.
func (a *App) buildMenus() []controls.Menu {
	return []controls.Menu{
		{Label: "File", Items: []controls.MenuItem{
			{Label: "Connect...", Shortcut: "F9", Action: func() { a.connectDialog().Show() }},
			{Label: "Disconnect", Action: func() { a.disconnectActive() },
				Enabled: func() bool { return a.selectedServerConn() != nil }},
			{Divider: true},
			{Label: "Open", Shortcut: "Ctrl+O", Action: func() { a.openQueryFile() }},
			{Label: "Close", Shortcut: "Ctrl+W", Action: func() { a.closeActivePanel() },
				Enabled: func() bool {
					p := a.panels.ActivePanel()
					return p != nil && layout.PanelClosable(p)
				}},
			{Divider: true},
			{Label: "Save", Shortcut: "Ctrl+S", Action: func() { a.saveQuery(false) },
				Enabled: a.canSaveActivePanel},
			{Label: "Save As...", Action: func() { a.saveQuery(true) },
				Enabled: a.canSaveActivePanel},
			{Label: "Save Execution Plan As...", Action: a.saveExecutionPlanAs,
				Enabled: func() bool { return a.activePlan() != nil }},
			exportResultsMenu(a.activeQueryPanel),
			{Divider: true},
			{Label: "Exit", Shortcut: "Ctrl+Q", Action: func() { a.requestQuit() }},
		}},
		{Label: "Edit", Items: []controls.MenuItem{
			{Label: "Undo", Shortcut: "Ctrl+Z", Action: func() { a.editorUndo() },
				Enabled: func() bool { _, ok := a.activeClipboardTarget().(*editor.Editor); return ok }},
			{Label: "Redo", Shortcut: "Ctrl+Y", Action: func() { a.editorRedo() },
				Enabled: func() bool { _, ok := a.activeClipboardTarget().(*editor.Editor); return ok }},
			{Divider: true},
			{Label: "Cut", Shortcut: "Ctrl+X", Action: func() { a.cutSelection() },
				Enabled: func() bool { t := a.activeClipboardTarget(); return t != nil && t.HasSelection() }},
			{Label: "Copy", Shortcut: "Ctrl+C", Action: func() { a.copySelection() },
				Enabled: func() bool { t := a.activeClipboardTarget(); return t != nil && t.HasSelection() }},
			{Label: "Paste", Shortcut: "Ctrl+V", Action: func() { a.pasteFromClipboard() },
				Enabled: func() bool { return a.activeClipboardTarget() != nil }},
			{Divider: true},
			{Label: "Select All", Shortcut: "Ctrl+A", Action: func() { a.selectAllInTarget() },
				Enabled: func() bool { return a.activeClipboardTarget() != nil }},
			{Divider: true},
			{Label: "Format Document", Shortcut: "Alt+Shift+F", Action: func() { a.formatActiveDocument() },
				Enabled: a.canFormatActiveDocument},
		}},
		{Label: "View", Items: []controls.MenuItem{
			{Label: "Object Explorer", Action: func() { a.focusExplorer() }},
			{Label: "Object Explorer Details", Action: func() { a.showObjectExplorerDetails() }},
			{Label: "Next Panel", Shortcut: "Ctrl+Shift+Right", Action: func() { a.nextPanel() },
				Enabled: func() bool { return a.panels.Count() > 1 }},
			{Label: "Prev Panel", Shortcut: "Ctrl+Shift+Left", Action: func() { a.prevPanel() },
				Enabled: func() bool { return a.panels.Count() > 1 }},
			{Divider: true},
			{Label: "Group by Schema", Shortcut: "Alt+G", Action: func() { a.toggleGroupBySchema() },
				Checked: func() bool { return a.groupBySchema }},
			{Divider: true},
			{Label: "Refresh", Shortcut: "F5", Action: func() { a.refreshSelected() },
				// Greyed while hidden: it would refresh a tree nobody sees.
				// Group by Schema stays live — a view setting its ✓ shows.
				Enabled: func() bool { return !a.explorerHidden() && a.explorer.Selected() != nil }},
		}},
		a.queryMenu(),
		{Label: "Tools", Items: []controls.MenuItem{
			{Label: "Replication Topology...", Action: a.showTopologyDashboard, Enabled: func() bool {
				for _, sc := range a.connections {
					if sc != nil && sc.IsOpen() {
						return true
					}
				}
				return false
			}},
			{Divider: true},
			{Label: "Activity Monitor", Action: a.showActivityMonitor, Enabled: a.activityMonitorEnabled},
			{Label: "Top Queries", Action: a.showTopQueries, Enabled: a.activityMonitorEnabled},
			{Label: "Server Log", Action: a.showServerLog, Enabled: a.activityMonitorEnabled},
			{Divider: true},
			{Label: "Background Tasks", Action: func() { a.tasksDialog().Show() }},
			{Divider: true},
			{Label: "Options", Action: func() { a.optionsDialog().Show() }},
		}},
		a.helpMenu(),
	}
}

// helpMenu is the Help menu. Check for Updates is left out of a Microsoft
// Store install, whose updates the Store owns (Store policy 10.2, gossms
// docs/release/windows_store.md § 7; P15.2.5).
func (a *App) helpMenu() controls.Menu {
	items := []controls.MenuItem{
		{Label: "Help", Shortcut: "F1", Action: func() { a.helpDialog().Show() }},
		{Label: "Key Diagnostics", Action: func() { a.keyDiagDialog().Show() }},
		{Divider: true},
	}
	if version.InstallChannel() != version.ChannelStore {
		items = append(items, controls.MenuItem{Label: "Check for Updates", Action: func() { a.checkForUpdates() }})
	}
	items = append(items, controls.MenuItem{Label: "About pgMS", Action: func() { a.showAbout() }})
	return controls.Menu{Label: "Help", Items: items}
}

// selectStatementAtCursor runs Query > Execute at Cursor on the active
// query panel's editor: it selects the statement for F5 to run.
func (a *App) selectStatementAtCursor() {
	a.withQueryPanel(func(qp *QueryPanel) { sqledit.SelectStatementAtCursor(qp.editor) })
}

// editorUndo and editorRedo act on whichever *editor.Editor Cut/Copy/Paste
// would act on (a dialog's Connection String or Custom Properties editor).
// InputField keeps no undo history, so a focused one has no effect here.
func (a *App) editorUndo() {
	if e, ok := a.activeClipboardTarget().(*editor.Editor); ok {
		e.Undo()
	}
}

func (a *App) editorRedo() {
	if e, ok := a.activeClipboardTarget().(*editor.Editor); ok {
		e.Redo()
	}
}

// showAbout displays the About pgMS properties dialog. pgmo's Commit/Built
// rows appear only when pgmo recorded them for this binary (pgmo/version): a
// plain semver dependency or a local `replace ... => ../pgmo` checkout carries
// no decodable commit info, so they stay omitted rather than show "unknown".
func (a *App) showAbout() {
	rows := []dialogs.PropertyRow{
		dialogs.PropertySection("Application"),
		{Key: "Name", Value: version.Name},
		{Key: "Description", Value: "PostgreSQL Management Studio TUI"},
		{Key: "Version", Value: version.Version},
		{Key: "Commit", Value: version.Commit},
		{Key: "Built", Value: version.Date},
		{Key: "Author", Value: "Radu Colceriu"},
		{Key: "Repository", Value: "github.com/radix29/pgms"},

		dialogs.PropertySection("Contributors"),
		{Key: "Jovan Popovic", Value: "https://github.com/jovanpop-msft"},
		{Key: "Claudio Ferrari", Value: "https://github.com/cferr72"},

		dialogs.PropertySection("License"),
		{Key: "License", Value: version.License},
		{Key: "Copyright", Value: version.Copyright},
		{Key: "Source", Value: "https://github.com/radix29/pgms"},

		dialogs.PropertySection("Runtime"),
		{Key: "Platform", Value: version.Runtime()},
		{Key: "Go Version", Value: strings.TrimPrefix(runtime.Version(), "go")},

		dialogs.PropertySection("Components"),
		{Key: "DB Framework", Value: "github.com/radix29/pgmo " + pgmoversion.Version},
	}
	if pgmoversion.Commit != "unknown" {
		rows = append(rows, dialogs.PropertyRow{Key: "DB Framework Commit", Value: pgmoversion.Commit})
	}
	if pgmoversion.Date != "unknown" {
		rows = append(rows, dialogs.PropertyRow{Key: "DB Framework Built", Value: pgmoversion.Date})
	}
	rows = append(rows,
		dialogs.PropertyRow{Key: "TUI Library", Value: strings.TrimSpace("github.com/radix29/tuikit " + version.Dependency("github.com/radix29/tuikit"))},
		dialogs.PropertyRow{Key: "TUI Backend", Value: "github.com/gdamore/tcell/v3"},
	)
	// Sized to the whole list so the box doesn't open scrolled on a normal
	// terminal; the dialog clamps it on a small one.
	a.propsDialog().ShowPropertiesSized("About pgMS", rows, 82, len(rows)+7)
}
