package tui

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/gokit/slicex"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/tuikit/controls/editor"
	"github.com/radix29/tuikit/propsheet"
	"github.com/radix29/tuikit/theme"
	"github.com/radix29/tuikit/widgets"
)

// OptionsDialog is the application's Options dialog, reachable from Tools >
// Options: a property sheet with a page per group of settings (gossms 82f0aac5).
// gossms's, without its SQL Format Style (pgms has one SQL style, docs/decisions.md
// § Saved connections) and Extended Events page (no counterpart), with a Client
// Tools page of pgMS's own: the directory pg_dump, pg_restore and pg_dumpall are
// run from (P13.1).
type OptionsDialog struct {
	*propsheet.PropertySheet
	app *App

	// The rows and the page forms holding them, rebuilt from the config by
	// buildPages. All pages are built together: apply reads every row, whether or
	// not its page was visited.
	forms          []*propsheet.Form
	ddTheme        *propsheet.SelectRow
	ddTreeStyle    treeStyleRow         // config.AllTreeStyles, in that order; ddTheme's theme's
	ddIconStyle    *propsheet.SelectRow // config.AllIconStyles, in that order
	fMaxCellLen    *propsheet.TextRow
	fMaxTextLen    *propsheet.TextRow
	fIndentWidth   *propsheet.TextRow
	fScriptFolder  *propsheet.TextRow // config.SQLScriptFolder
	btnFolder      *widgets.Button
	fMaxFetchRows  *propsheet.TextRow
	cbIntelliSense *propsheet.CheckRow
	cbUnknown      *propsheet.CheckRow
	cbDestructive  *propsheet.CheckRow
	cbBuiltInFiles *propsheet.CheckRow
	cbNeutralize   *propsheet.CheckRow
	cbReconnect    *propsheet.CheckRow
	fToolsDir      *propsheet.TextRow // config.ClientToolsDir

	// treeStyles is each theme's tree style as edited so far: ddTreeStyle shows
	// the one for ddTheme's selection, and apply saves them all. buildPages fills
	// it from the config.
	treeStyles map[config.ColorTheme]config.TreeStyle

	// showing counts the Shows. The rows can't tell one from the next, as Apply
	// rebuilds them too.
	showing int
}

// optionsPages is the page list; the optionsPage constants index it.
var optionsPages = []string{"Appearance", "Query Editor", "Results", "Client Tools"}

const (
	optionsPageAppearance = iota
	optionsPageEditor
	optionsPageResults
	optionsPageTools
)

// optionsHints is the sheet's default hint line without F5 Refresh: the pages
// come from the config in memory, so there is nothing to re-read.
const optionsHints = "Tab Move focus  ↑↓ Navigate  Ctrl+Z Revert  Ctrl+C Copy  Esc Cancel"

// optionsPathWidth is a folder field's; a longer path scrolls.
const optionsPathWidth = 45

// treeStyleRow is the Tree style row. It edits one style per theme but shows
// only the selected theme's, so Dirty and Revert cover the hidden ones too.
type treeStyleRow struct {
	*propsheet.SelectRow
	d *OptionsDialog
}

func (r treeStyleRow) Dirty() bool {
	for t, ts := range r.d.treeStyles {
		if ts != r.d.app.cfg.TreeStyleFor(t) {
			return true
		}
	}
	return false
}

// Revert runs after the theme row's, which is above it on the page.
func (r treeStyleRow) Revert() {
	r.d.loadTreeStyles()
	r.d.showTreeStyle()
}

// NewOptionsDialog creates the Options dialog.
func NewOptionsDialog(app *App) *OptionsDialog {
	d := &OptionsDialog{app: app, PropertySheet: propsheet.NewPropertySheet("Options")}
	d.SetScriptChanges(false)
	d.SetHints(optionsHints)
	d.SetHeader("Application settings", "")
	// F5 lands here too and gets the same form back, edits kept.
	d.OnLoadPage = func(page, seq int) { d.SetPageForm(page, seq, d.forms[page]) }
	d.OnOK = func() {
		if d.commit() {
			d.Dismiss()
		}
	}
	d.OnApply = func() {
		if d.commit() {
			d.buildPages()
			d.InvalidateAll()
		}
	}
	return d
}

// Show opens the dialog on its first page, pre-filling every control from the
// current config.
func (d *OptionsDialog) Show() {
	d.showing++
	d.buildPages()
	d.SetPages(optionsPages)
	d.PropertySheet.Show()
}

// buildPages builds every page's rows from the current config.
func (d *OptionsDialog) buildPages() {
	cfg := d.app.cfg

	themes := config.AllColorThemes()
	d.ddTheme = propsheet.Select("Color theme", slicex.Map(themes, config.ColorThemeName), max(slices.Index(themes, cfg.Theme), 0))
	d.ddTheme.SetOnChange(func(string) { d.showTreeStyle() })

	treeStyles := config.AllTreeStyles()
	d.ddTreeStyle = treeStyleRow{propsheet.Select("Tree style", slicex.Map(treeStyles, config.TreeStyleName), 0), d}
	d.ddTreeStyle.SetOnChange(func(string) {
		if t, ok := d.selectedTheme(); ok {
			d.treeStyles[t] = treeStyles[d.ddTreeStyle.Selected()]
		}
	})
	d.loadTreeStyles()
	d.showTreeStyle()

	icons := config.AllIconStyles()
	d.ddIconStyle = propsheet.Select("Object Explorer icons", slicex.Map(icons, config.IconStyleName), max(slices.Index(icons, cfg.IconStyle), 0))

	// The number rows' ranges are not enforced: apply turns an out-of-range value
	// into the setting's default.
	number := func(label string, value int, unit string) *propsheet.TextRow {
		return propsheet.Int(label, int64(value), 0, math.MaxInt32, unit)
	}
	d.fIndentWidth = number("Indent size", cfg.IndentWidth, "spaces")
	d.cbIntelliSense = propsheet.Check("Enable IntelliSense (autocomplete)", !cfg.IntelliSenseDisabled)
	d.cbUnknown = propsheet.Check("Underline unknown table names", cfg.MarkUnknownTables)
	d.cbDestructive = propsheet.Check("Confirm destructive statements", cfg.ConfirmDestructive)
	d.fScriptFolder = propsheet.Text("SQL script folder", cfg.SQLScriptFolder, optionsPathWidth)
	d.btnFolder = widgets.NewButton("Browse...", d.browseScriptFolder)
	d.cbBuiltInFiles = propsheet.Check("Always use the built-in file dialog", cfg.BuiltInFileDialog)

	d.fMaxCellLen = number("Max default cell length", cfg.MaxCellLength, "")
	d.fMaxTextLen = number("Max column characters (text)", cfg.MaxTextColumnLength, "")
	d.fMaxFetchRows = number("Max fetch rows (0 = unlimited)", max(cfg.MaxFetchRows, 0), "")
	d.cbNeutralize = propsheet.Check("Neutralize spreadsheet formulas on export", !cfg.ExportKeepFormulas)
	d.cbReconnect = propsheet.Check("Reconnect when the connection is lost", cfg.AutoReconnect)

	d.fToolsDir = propsheet.Text("Directory (blank uses PATH)", cfg.ClientToolsDir, optionsPathWidth)

	d.forms = make([]*propsheet.Form, len(optionsPages))
	d.forms[optionsPageAppearance] = propsheet.NewForm(d.ddTheme, d.ddTreeStyle, d.ddIconStyle, d.cbBuiltInFiles)
	d.forms[optionsPageEditor] = propsheet.NewForm(
		d.fIndentWidth, d.cbIntelliSense, d.cbUnknown, d.cbDestructive,
		propsheet.Note(""), // a blank line sets off every group but a page's first
		propsheet.Section("Files (blank uses the working directory)"),
		d.fScriptFolder,
		propsheet.Buttons(d.btnFolder),
	)
	d.forms[optionsPageResults] = propsheet.NewForm(d.fMaxCellLen, d.fMaxTextLen, d.fMaxFetchRows, d.cbNeutralize, d.cbReconnect)
	d.forms[optionsPageTools] = propsheet.NewForm(
		d.fToolsDir,
		propsheet.Note("Where pg_dump, pg_restore and pg_dumpall are run from."),
	)
}

// selectedTheme is ddTheme's selection.
func (d *OptionsDialog) selectedTheme() (config.ColorTheme, bool) {
	themes := config.AllColorThemes()
	if i := d.ddTheme.Selected(); i >= 0 && i < len(themes) {
		return themes[i], true
	}
	return 0, false
}

// loadTreeStyles resets every theme's tree style to the config's.
func (d *OptionsDialog) loadTreeStyles() {
	d.treeStyles = make(map[config.ColorTheme]config.TreeStyle)
	for _, t := range config.AllColorThemes() {
		d.treeStyles[t] = d.app.cfg.TreeStyleFor(t)
	}
}

// showTreeStyle points ddTreeStyle at the selected theme's tree style.
func (d *OptionsDialog) showTreeStyle() {
	if t, ok := d.selectedTheme(); ok {
		d.ddTreeStyle.SetSelected(slices.Index(config.AllTreeStyles(), d.treeStyles[t]))
	}
}

// commit is what OK and Apply share: it applies and saves every page, or shows
// why it can't and reports false.
func (d *OptionsDialog) commit() bool {
	folder, ok := scriptFolderPath(d.fScriptFolder.Value())
	// A saved folder since deleted stays as it is (Open and Save fall back to
	// the working directory): it must not block the other settings' OK.
	if strings.TrimSpace(d.fScriptFolder.Value()) == d.app.cfg.SQLScriptFolder {
		folder, ok = d.app.cfg.SQLScriptFolder, true
	}
	if !ok {
		d.SelectPage(optionsPageEditor)
		d.SetMessage("SQL script folder must be an existing directory.", true)
		return false
	}
	d.app.cfg.SQLScriptFolder = folder
	d.apply()
	return true
}

// scriptFolderPath resolves an SQL script folder setting: "" (the working
// directory) or an existing directory, made absolute.
func scriptFolderPath(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", true
	}
	path, err := filepath.Abs(value)
	if err != nil {
		return "", false
	}
	info, err := os.Stat(path)
	return path, err == nil && info.IsDir()
}

// browseScriptFolder picks the SQL script folder, starting in the one typed.
func (d *OptionsDialog) browseScriptFolder() {
	dir, valid := scriptFolderPath(d.fScriptFolder.Value())
	if !valid || dir == "" {
		dir, _ = os.Getwd()
	}
	// A desktop picker can outlive the showing that asked: its folder would land
	// in the next one, for OK to save.
	showing := d.showing
	d.app.chooseFolder("SQL Script Folder", dir, func(path string) {
		d.fScriptFolder.Edit(path)
		d.SetMessage("", false)
	}, func() bool { return d.Visible() && d.showing == showing })
}

// editorIndentHost is a dialog holding Editors that Options' indent size has to
// reach while open: every propsheet.PropertySheet-based dialog, by promotion.
// Matched structurally rather than by naming the concrete dialogs, since which
// sheets host a writable EditorRow changes with the pages.
type editorIndentHost interface{ SetEditorIndentWidth(n int) }

// apply commits every setting to the config and persists it. The theme goes
// through setColorTheme: every style is read from the palette at draw time. The
// icon style is read by Object Explorer's rows, rebuilt here so the change
// shows at once; so is each theme's tree style, which the rebuild switches
// once the theme is set.
//
// The indent size needs one step the others don't: the rest are read from
// cfg where used, but the width lives in each Editor, so it is pushed into
// the open property sheets and query panels (and the default new editors
// are seeded from) here.
func (d *OptionsDialog) apply() {
	styles := config.AllIconStyles()
	if i := d.ddIconStyle.Selected(); i >= 0 && i < len(styles) {
		d.app.cfg.IconStyle = styles[i]
	}
	if t, ok := d.selectedTheme(); ok {
		d.app.setColorTheme(t)
	}
	for t, ts := range d.treeStyles {
		d.app.cfg.SetTreeStyle(t, ts)
	}
	d.app.explorer.rebuild()
	if n, err := strconv.Atoi(d.fMaxCellLen.Value()); err == nil && n > 0 {
		d.app.cfg.MaxCellLength = n
	} else {
		d.app.cfg.MaxCellLength = config.DefaultMaxCellLength
	}
	if n, err := strconv.Atoi(d.fMaxTextLen.Value()); err == nil && n > 0 {
		d.app.cfg.MaxTextColumnLength = n
	} else {
		d.app.cfg.MaxTextColumnLength = config.DefaultMaxTextColumnLength
	}
	n := config.DefaultIndentWidth
	if v, err := strconv.Atoi(d.fIndentWidth.Value()); err == nil && v >= 1 && v <= config.MaxIndentWidth {
		n = v
	}
	d.app.cfg.IndentWidth = n
	editor.SetDefaultIndentWidth(n)
	for _, dlg := range d.app.modals.Registered() {
		if h, ok := dlg.(editorIndentHost); ok {
			h.SetEditorIndentWidth(n)
		}
	}
	for i := range d.app.panels.Count() {
		if qp, ok := d.app.panels.PanelAt(i).(*QueryPanel); ok {
			qp.editor.SetIndentWidth(n)
		}
	}
	// A run reads it when it starts; one in flight keeps its cap. Anything but a
	// positive number (0, negative, not a number) is the default, unlimited.
	if n, err := strconv.Atoi(d.fMaxFetchRows.Value()); err == nil && n > 0 {
		d.app.cfg.MaxFetchRows = n
	} else {
		d.app.cfg.MaxFetchRows = 0
	}
	d.app.cfg.IntelliSenseDisabled = !d.cbIntelliSense.Checked()
	d.app.cfg.MarkUnknownTables = d.cbUnknown.Checked()
	// Read when a query window starts a run.
	d.app.cfg.ConfirmDestructive = d.cbDestructive.Checked()
	d.app.cfg.BuiltInFileDialog = d.cbBuiltInFiles.Checked()
	// Read when an export or a Results To File run starts.
	d.app.cfg.ExportKeepFormulas = !d.cbNeutralize.Checked()
	// Read when a run, or the Query menu's Commit/Rollback, finds the session lost.
	d.app.cfg.AutoReconnect = d.cbReconnect.Checked()
	// Read when a dialog looks for a tool (dump.Find).
	d.app.cfg.ClientToolsDir = strings.TrimSpace(d.fToolsDir.Value())
	d.app.saveConfig(func(err error) {
		if err != nil {
			d.app.logStatus("save config: %v", err)
		}
	})
}

// setColorTheme switches the running app to t: the config, the palette, and the
// open query panels' state that follows the palette. The caller rebuilds the
// Object Explorer and saves the config.
func (a *App) setColorTheme(t config.ColorTheme) {
	a.cfg.Theme = t
	applyColorTheme(a.screen, t)
	for i := range a.panels.Count() {
		if qp, ok := a.panels.PanelAt(i).(*QueryPanel); ok {
			qp.syncMessagesGutter()
		}
	}
}

// applyColorTheme makes t's palette the active one, and s's default style its
// ground: a cell drawn without a background (a chart canvas's gaps) takes the
// screen style, which core.Init set from whatever palette was active then. The
// Sync repaints every cell: tcell resolves the screen style only when it emits a
// cell, and one whose content and style are unchanged is never re-emitted, so it
// would keep the old ground. s may be nil (an App a test builds).
func applyColorTheme(s tcell.Screen, t config.ColorTheme) {
	switch t {
	case config.ThemeLight:
		theme.SetPalette(theme.Light)
	case config.ThemeClassic:
		theme.SetPalette(theme.Classic)
	case config.ThemeMC:
		theme.SetPalette(theme.MC)
	case config.ThemeMCRetro:
		theme.SetPalette(theme.MCRetro)
	case config.ThemeNorton:
		theme.SetPalette(theme.Norton)
	default:
		theme.SetPalette(theme.Default)
	}
	if s != nil {
		s.SetStyle(theme.StyleDefault())
		s.Sync()
	}
}
