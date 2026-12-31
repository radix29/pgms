package tui

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/tuikit/controls/editor"
	"github.com/radix29/tuikit/propsheet"
	"github.com/radix29/tuikit/theme"
	"github.com/radix29/tuikit/tuikittest"
)

// internal/config can't import tuikit, so it carries its own copy of the
// indent-width default and ceiling. This package imports both and is where
// they are held together.
func TestIndentWidthConstantsAgree(t *testing.T) {
	if config.DefaultIndentWidth != editor.DefaultIndentWidth {
		t.Errorf("config.DefaultIndentWidth = %d, editor.DefaultIndentWidth = %d — they must agree",
			config.DefaultIndentWidth, editor.DefaultIndentWidth)
	}
	if config.MaxIndentWidth != editor.MaxIndentWidth {
		t.Errorf("config.MaxIndentWidth = %d, editor.MaxIndentWidth = %d — they must agree",
			config.MaxIndentWidth, editor.MaxIndentWidth)
	}
}

// OK switches the palette at once, for each theme in the list's order.
func TestOptionsApplySwitchesColorTheme(t *testing.T) {
	saved := *theme.Active()
	defer theme.SetPalette(saved)
	scratchConfigHome(t)

	a := newTestApp()
	a.cfg.Theme = config.ThemeLight
	d := NewOptionsDialog(a)
	d.Show()
	if got := d.ddTheme.Selected(); got != 1 {
		t.Fatalf("Show() selected theme %d, want 1 (Light)", got)
	}
	for i, tc := range []struct {
		theme   config.ColorTheme
		palette theme.Palette
	}{{config.ThemeDark, theme.Default}, {config.ThemeLight, theme.Light}, {config.ThemeClassic, theme.Classic},
		{config.ThemeMC, theme.MC}, {config.ThemeMCRetro, theme.MCRetro}, {config.ThemeNorton, theme.Norton}} {
		d.ddTheme.SetSelected(i)
		d.apply()
		if a.cfg.Theme != tc.theme || *theme.Active() != tc.palette {
			t.Errorf("apply(%d): Theme = %v, Background = %v", i, a.cfg.Theme, theme.Active().Background)
		}
	}
}

// The Tree style dropdown follows the selected theme: each theme shows its own
// style (lines for the mc themes, [+] otherwise, until changed), an edit sticks
// to the theme it was made on, and OK saves every theme's and redraws the tree.
func TestOptionsTreeStylePerTheme(t *testing.T) {
	saved := *theme.Active()
	defer theme.SetPalette(saved)
	scratchConfigHome(t)

	a := newTestApp()
	a.cfg.Theme = config.ThemeDark
	d := withScreen(NewOptionsDialog(a), a.screen)
	d.Show()
	lines := slices.Index(config.AllTreeStyles(), config.TreeStyleLines)
	plus := slices.Index(config.AllTreeStyles(), config.TreeStylePlus)
	if got := d.ddTreeStyle.Selected(); got != plus {
		t.Fatalf("Dark shows tree style %d, want [+]", got)
	}
	// Pick lines for Dark, then visit mc (its default, lines) and set it to [+].
	d.ddTreeStyle.Edit(lines)
	if got := d.ddTreeStyle.Selected(); got != lines {
		t.Fatalf("picking lines selected %d", got)
	}
	d.ddTheme.Edit(1) // Light
	if got := d.ddTreeStyle.Selected(); got != plus {
		t.Fatalf("Light shows %d, want [+]", got)
	}
	d.ddTheme.Edit(slices.Index(config.AllColorThemes(), config.ThemeMC))
	if got := d.ddTreeStyle.Selected(); got != lines {
		t.Fatalf("mc shows %d, want lines", got)
	}
	d.ddTreeStyle.Edit(plus)
	d.ddTheme.Edit(0)
	if got := d.ddTreeStyle.Selected(); got != lines {
		t.Fatalf("back on Dark shows %d, want the lines picked for it", got)
	}
	d.apply()
	savesInFlight.Wait()
	if a.cfg.TreeStyleFor(config.ThemeDark) != config.TreeStyleLines ||
		a.cfg.TreeStyleFor(config.ThemeMC) != config.TreeStylePlus ||
		a.cfg.TreeStyleFor(config.ThemeLight) != config.TreeStylePlus ||
		a.cfg.TreeStyleFor(config.ThemeMCRetro) != config.TreeStyleLines {
		t.Fatalf("saved tree styles = %v", a.cfg.TreeStyles)
	}
	if !a.explorer.connectedBranches() {
		t.Fatalf("Dark with lines: explorer not drawing connected branches")
	}
	a.cfg.Theme = config.ThemeMC
	if a.explorer.connectedBranches() {
		t.Fatalf("mc with [+]: explorer still drawing connected branches")
	}
}

// OK reads every field back into the config, a value out of range or not a
// number falling back to its default, and the indent reaches new editors.
func TestOptionsApplyReadsEveryField(t *testing.T) {
	defer editor.SetDefaultIndentWidth(config.DefaultIndentWidth)
	scratchConfigHome(t)

	a := newTestApp()
	a.cfg.MaxCellLength, a.cfg.MaxTextColumnLength, a.cfg.IndentWidth = 10, 100, 2
	d := NewOptionsDialog(a)
	d.Show()
	if got := d.fIndentWidth.Value(); got != "2" {
		t.Fatalf("Show() indent = %q, want the config's 2", got)
	}
	d.ddIconStyle.SetSelected(2)
	d.fMaxCellLen.SetValue("40")
	d.fMaxTextLen.SetValue("x")
	d.fIndentWidth.SetValue("7")
	d.fMaxFetchRows.SetValue("500")
	d.cbIntelliSense.SetChecked(false)
	d.cbUnknown.SetChecked(true)
	d.cbDestructive.SetChecked(true)
	d.cbBuiltInFiles.SetChecked(true)
	d.cbNeutralize.SetChecked(false)
	if d.cbReconnect.Checked() {
		t.Error("a fresh config shows auto-reconnect on")
	}
	d.cbReconnect.SetChecked(true)
	d.fToolsDir.SetValue("  /usr/lib/postgresql/18/bin ")
	d.apply()

	c := a.cfg
	if c.IconStyle != config.IconStylePortable || c.MaxCellLength != 40 ||
		c.MaxTextColumnLength != config.DefaultMaxTextColumnLength || c.IndentWidth != 7 ||
		c.MaxFetchRows != 500 || !c.IntelliSenseDisabled || !c.MarkUnknownTables || !c.ConfirmDestructive || !c.BuiltInFileDialog || !c.ExportKeepFormulas || !c.AutoReconnect ||
		c.ClientToolsDir != "/usr/lib/postgresql/18/bin" {
		t.Errorf("config after OK = %+v", *c)
	}
	if got := editor.NewEditor(nil).IndentWidth(); got != 7 {
		t.Errorf("a new editor's indent = %d, want 7", got)
	}
	d.fIndentWidth.SetValue(strconv.Itoa(config.MaxIndentWidth + 1))
	d.apply()
	if c.IndentWidth != config.DefaultIndentWidth {
		t.Errorf("indent %d out of range gave %d, want the default", config.MaxIndentWidth+1, c.IndentWidth)
	}
	waitForSaves(t, a)
	if disk := config.Load(); disk.MaxFetchRows != 500 || disk.ClientToolsDir != "/usr/lib/postgresql/18/bin" {
		t.Errorf("on disk MaxFetchRows = %d, ClientToolsDir = %q", disk.MaxFetchRows, disk.ClientToolsDir)
	}
}

func TestOptionsSQLScriptFolder(t *testing.T) {
	scratchConfigHome(t)
	a := newTestApp()
	d := withScreen(NewOptionsDialog(a), a.screen)
	root := t.TempDir()
	for _, tc := range []struct {
		value, want string
		button      int
		refused     bool
	}{
		{root, "", 1, false},
		{filepath.Join(root, "missing"), "", 0, true},
		{root, root, 0, false},
		{"", "", 0, false},
	} {
		d.Show()
		if got := d.fScriptFolder.Value(); got != a.cfg.SQLScriptFolder {
			t.Fatalf("Options opened with %q, want %q", got, a.cfg.SQLScriptFolder)
		}
		d.fScriptFolder.SetValue(tc.value)
		pressOptionsButton(d, tc.button)
		waitForSaves(t, a)
		if d.Visible() != tc.refused || a.cfg.SQLScriptFolder != tc.want {
			t.Fatalf("input %q: visible=%v, configured=%q", tc.value, d.Visible(), a.cfg.SQLScriptFolder)
		}
		if saved := config.Load().SQLScriptFolder; saved != tc.want {
			t.Fatalf("saved folder = %q, want %q", saved, tc.want)
		}
	}
	// A saved folder deleted since is kept, not a reason to refuse OK.
	gone := filepath.Join(root, "gone")
	a.cfg.SQLScriptFolder = gone
	d.Show()
	pressOptionsButton(d, 0)
	if d.Visible() || a.cfg.SQLScriptFolder != gone {
		t.Fatalf("unchanged missing folder: visible=%v, configured=%q", d.Visible(), a.cfg.SQLScriptFolder)
	}
}

// Names for pressOptionsButton's buttons, in row order.
const (
	optionsOK = iota
	optionsCancel
	optionsApply
)

// pressOptionsButton presses a button of a freshly shown dialog, whose focus is
// on the page list: Backtab to the row, Left to its first button, Right along
// it, Enter.
func pressOptionsButton(d *OptionsDialog, button int) {
	d.SelectPage(0)
	key := func(k tcell.Key) { d.HandleKey(tcell.NewEventKey(k, "", tcell.ModNone)) }
	key(tcell.KeyBacktab)
	for range optionsApply {
		key(tcell.KeyLeft)
	}
	for range button {
		key(tcell.KeyRight)
	}
	key(tcell.KeyEnter)
}

// showOptions shows the dialog on a w x h screen and draws it.
func showOptions(t *testing.T, w, h int) (*OptionsDialog, *tuikittest.Screen) {
	t.Helper()
	scratchConfigHome(t)
	saved := *theme.Active()
	t.Cleanup(func() {
		theme.SetPalette(saved)
		editor.SetDefaultIndentWidth(editor.DefaultIndentWidth)
	})
	a := newTestApp() // its own screen stays nil: OK restyles it, which the fake can't
	s := tuikittest.NewScreen(w, h)
	d := withScreen(NewOptionsDialog(a), s)
	d.Show()
	d.Draw(s)
	return d, s
}

// Each group is a page, and on the smallest supported terminal every page
// shows all its rows without scrolling and no Script Changes button.
func TestOptionsPagesFitAnEightyColumnScreen(t *testing.T) {
	d, s := showOptions(t, 80, 24)
	for i, rows := range [][]string{
		{"Color theme", "Tree style", "Object Explorer icons", "Always use the built-in file dialog"},
		{"Indent size", "Enable IntelliSense", "Underline unknown", "Confirm destructive",
			"Files (blank uses the working directory)", "SQL script folder", "Browse..."},
		{"Max default cell length", "Max column characters (text)", "Max fetch rows (0 = unlimited)", "Neutralize spreadsheet formulas", "Reconnect when the connection is lost"},
		{"Directory (blank uses PATH)", "pg_dumpall"},
	} {
		if i > 0 {
			d.HandleKey(tcell.NewEventKey(tcell.KeyDown, "", tcell.ModNone))
		}
		s.Clear()
		d.Draw(s)
		if d.CurrentPage() != i {
			t.Fatalf("Down in the page list shows page %d, want %d", d.CurrentPage(), i)
		}
		for _, want := range append(rows, append([]string{"Apply", "Esc Cancel"}, optionsPages...)...) {
			if s.RowOf(want) < 0 {
				t.Errorf("%s: %q is not on screen:\n%s", optionsPages[i], want, s.Snapshot())
			}
		}
		if s.RowOf("Script Changes") >= 0 {
			t.Errorf("%s offers Script Changes", optionsPages[i])
		}
	}
}

// Tab walks page list, every control of the page, buttons, page list.
func TestOptionsKeyboardWalk(t *testing.T) {
	d, _ := showOptions(t, 100, 40)
	d.SelectPage(optionsPageEditor)
	form := d.PageForm(optionsPageEditor)
	tab := func() { d.HandleKey(tcell.NewEventKey(tcell.KeyTab, "", tcell.ModNone)) }
	for i, want := range []propsheet.Row{d.fIndentWidth, d.cbIntelliSense, d.cbUnknown, d.cbDestructive, d.fScriptFolder} {
		tab()
		if !form.Focused() || form.FocusedRow() != want {
			t.Fatalf("Tab %d focused %T, want row %d of the page", i+1, form.FocusedRow(), i)
		}
	}
	tab() // Browse...
	if !d.btnFolder.Focused() {
		t.Fatal("Tab past the folder did not reach Browse")
	}
	tab() // the button row, on OK
	if form.Focused() {
		t.Fatal("Tab past the last control stayed on the page")
	}
	d.HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	if d.Visible() {
		t.Error("Enter on OK did not close the dialog")
	}
}

// OK saves every page's edits, visited or not, and the next showing starts
// on the first page again.
func TestOptionsOKSavesEveryPage(t *testing.T) {
	d, _ := showOptions(t, 100, 40)
	d.fMaxCellLen.Edit("512")
	d.cbUnknown.Edit(!d.app.cfg.MarkUnknownTables)
	want := !d.app.cfg.MarkUnknownTables
	d.SelectPage(optionsPageTools)
	pressOptionsButton(d, optionsOK)
	if d.Visible() || d.app.cfg.MaxCellLength != 512 || d.app.cfg.MarkUnknownTables != want {
		t.Fatalf("after OK: visible=%v, MaxCellLength=%d, MarkUnknownTables=%v", d.Visible(), d.app.cfg.MaxCellLength, d.app.cfg.MarkUnknownTables)
	}
	d.Show()
	if d.CurrentPage() != 0 || d.fMaxCellLen.Value() != "512" {
		t.Errorf("reopened on page %d with cell length %s", d.CurrentPage(), d.fMaxCellLen.Value())
	}
}

// Apply saves and leaves the dialog open and clean, on the page it was on,
// with the values as stored; Cancel after it does not undo them.
func TestOptionsApplyButtonKeepsTheDialogOpen(t *testing.T) {
	d, _ := showOptions(t, 100, 40)
	d.fMaxCellLen.Edit("512")
	d.fIndentWidth.Edit("99")
	d.SelectPage(optionsPageResults)
	d.OnApply()
	waitForSaves(t, d.app)
	if !d.Visible() || d.Dirty() || d.CurrentPage() != optionsPageResults || d.PageForm(optionsPageResults) == nil {
		t.Fatalf("after Apply: visible=%v dirty=%v page=%d", d.Visible(), d.Dirty(), d.CurrentPage())
	}
	if got := d.fIndentWidth.Value(); got != fmt.Sprint(config.DefaultIndentWidth) {
		t.Errorf("Indent size shows %q after Apply, want the default stored for an invalid one", got)
	}
	d.fMaxCellLen.Edit("9")
	pressOptionsButton(d, optionsCancel)
	if d.Visible() || d.app.cfg.MaxCellLength != 512 || config.Load().MaxCellLength != 512 {
		t.Errorf("after Cancel: visible=%v, MaxCellLength=%d", d.Visible(), d.app.cfg.MaxCellLength)
	}
}

// A refused folder brings its page forward with the reason.
func TestOptionsBadFolderShowsItsPage(t *testing.T) {
	d, _ := showOptions(t, 100, 40)
	for _, button := range []int{optionsOK, optionsApply} {
		d.Show()
		d.fScriptFolder.Edit(filepath.Join(t.TempDir(), "missing"))
		pressOptionsButton(d, button)
		if !d.Visible() || d.CurrentPage() != optionsPageEditor || !strings.Contains(d.Message(), "existing directory") {
			t.Fatalf("button %d: visible=%v, page=%d, message=%q", button, d.Visible(), d.CurrentPage(), d.Message())
		}
	}
}

// Ctrl+Z on Appearance reverts the tree styles of themes not on show too; F5,
// with nothing to re-read, keeps the edits and the focus.
func TestOptionsRevertAndRefresh(t *testing.T) {
	d, _ := showOptions(t, 100, 40)
	start, tree := d.ddTheme.Selected(), d.ddTreeStyle.Selected()
	other := (start + 1) % len(config.AllColorThemes())
	d.ddTreeStyle.Edit(1 - tree)
	d.ddTheme.Edit(other)
	d.ddTreeStyle.Edit(1 - d.ddTreeStyle.Selected())
	d.ddTheme.Edit(start)

	d.HandleKey(tcell.NewEventKey(tcell.KeyTab, "", tcell.ModNone))
	d.HandleKey(tcell.NewEventKey(tcell.KeyF5, "", tcell.ModNone))
	if !d.PageForm(0).Focused() || d.ddTreeStyle.Selected() != 1-tree {
		t.Fatal("F5 dropped the edits or the focus")
	}
	d.ddTheme.Edit(other)
	d.HandleKey(tcell.NewEventKey(tcell.KeyCtrlZ, "", tcell.ModNone))
	if d.ddTheme.Selected() != start || d.ddTreeStyle.Selected() != tree || d.Dirty() {
		t.Fatalf("Ctrl+Z left theme %d, tree style %d, dirty %v", d.ddTheme.Selected(), d.ddTreeStyle.Selected(), d.Dirty())
	}
	for _, th := range config.AllColorThemes() {
		if d.treeStyles[th] != d.app.cfg.TreeStyleFor(th) {
			t.Errorf("Ctrl+Z kept %s's tree style edit", config.ColorThemeName(th))
		}
	}
}

// The box is off by default, and OK records it for the next local file prompt.
func TestOptionsBuiltInFileDialog(t *testing.T) {
	d, _ := showOptions(t, 100, 40)
	a := d.app
	if d.cbBuiltInFiles.Checked() || a.localFileDialog().NoNative {
		t.Fatal("the built-in file dialog is forced by default")
	}
	d.cbBuiltInFiles.Edit(true)
	d.OnOK()
	if !a.cfg.BuiltInFileDialog || !a.localFileDialog().NoNative {
		t.Error("checking the box did not turn the desktop's file window off")
	}
}

// The desktop's picker leaves Options usable: a folder picked for one showing
// must not land in a later one, whose OK would save it.
func TestOptionsBrowsedFolderLandsInItsOwnShowing(t *testing.T) {
	for _, tc := range []struct {
		name  string
		under func(d *OptionsDialog)
		lands bool
	}{
		{"same showing", func(*OptionsDialog) {}, true},
		{"after Apply", func(d *OptionsDialog) { d.OnApply() }, true}, // which rebuilds the rows
		{"closed", func(d *OptionsDialog) { d.Dismiss() }, false},
		{"reopened", func(d *OptionsDialog) { d.Dismiss(); d.Show() }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			z := newFakeZenity(t)
			d, _ := showOptions(t, 100, 40)
			d.browseScriptFolder()
			tc.under(d)
			folder, want := t.TempDir(), ""
			if tc.lands {
				want = folder
			}
			z.pick(t, d.app, folder)
			if got := d.fScriptFolder.Value(); got != want {
				t.Errorf("SQL script folder = %q, want %q", got, want)
			}
		})
	}
}

// The icon style list drops over the row below it; a click on one of its items
// picks the item rather than the row underneath.
func TestOptionsOpenIconListTakesTheClick(t *testing.T) {
	d, s := showOptions(t, 100, 40)
	x, y, ok := s.Find("Object Explorer icons")
	if !ok {
		t.Fatalf("no icon style row:\n%s", s.Snapshot())
	}
	x += propsheet.LabelWidth + 3
	click := func(x, y int) {
		d.HandleMouse(tcell.NewEventMouse(x, y, tcell.Button1, tcell.ModNone))
		d.HandleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, tcell.ModNone))
		d.Draw(s)
	}
	click(x, y)
	if !d.ddIconStyle.OverlayActive() {
		t.Fatal("a click on the icon style dropdown did not open it")
	}
	start, box := d.ddIconStyle.Selected(), d.cbBuiltInFiles.Checked()
	click(x, y+1) // the first item, over the file dialog checkbox
	if d.ddIconStyle.OverlayActive() || d.ddIconStyle.Selected() != 0 || d.cbBuiltInFiles.Checked() != box {
		t.Errorf("after clicking item 1: open %v, selected %d (was %d), checkbox changed %v",
			d.ddIconStyle.OverlayActive(), d.ddIconStyle.Selected(), start, d.cbBuiltInFiles.Checked() != box)
	}
}

// The number fields take digits only; a letter is swallowed.
func TestOptionsNumberFieldsTakeDigitsOnly(t *testing.T) {
	d, _ := showOptions(t, 100, 40)
	d.SelectPage(optionsPageResults)
	d.HandleKey(tcell.NewEventKey(tcell.KeyTab, "", tcell.ModNone))
	d.fMaxCellLen.Edit("")
	for _, r := range "1-a.2" {
		d.HandleKey(tcell.NewEventKey(tcell.KeyRune, string(r), tcell.ModNone))
	}
	if got := d.fMaxCellLen.Value(); got != "12" {
		t.Errorf("after typing 1-a.2 = %q, want 12", got)
	}
}
