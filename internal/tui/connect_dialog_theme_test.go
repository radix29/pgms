package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/tuikit/theme"
	"github.com/radix29/tuikit/tuikittest"
)

// The Theme dropdown on Connect switches the app's theme as Options does:
// opening the dialog changes nothing, and each pick sets and saves the theme
// and repaints, Object Explorer's tree style included.
func TestConnectThemePickAppliesAndSavesTheTheme(t *testing.T) {
	scratchConfigHome(t)
	saved := *theme.Active()
	t.Cleanup(func() { theme.SetPalette(saved) })

	a := newSelectionTree(t).a
	a.cfg.Theme = config.ThemeLight
	applyColorTheme(a.screen, a.cfg.Theme)
	a.explorer.rebuild()
	s := tuikittest.NewScreen(40, 30)
	a.explorer.SetBounds(0, 0, 40, 30)
	tree := func() string { a.explorer.Draw(s); return s.Snapshot() }

	ds := tuikittest.NewScreen(120, 30)
	d := withScreen(NewConnectDialog(a), ds)
	d.Show()
	if d.ddTheme.Value() != config.ColorThemeName(config.ThemeLight) || a.cfg.Theme != config.ThemeLight {
		t.Fatalf("Show: dropdown %q, theme %v", d.ddTheme.Value(), a.cfg.Theme)
	}

	press := func(k tcell.Key) { d.HandleKey(key(k)) }
	d.focusWidget(d.ddTheme)
	press(tcell.KeyEnter)
	press(tcell.KeyUp) // Light -> Dark: palette and tree style
	if a.cfg.Theme != config.ThemeDark || *theme.Active() != theme.Default || !strings.Contains(tree(), "[-]") {
		t.Fatalf("Up: theme %v, Dark palette active %v, tree\n%s", a.cfg.Theme, *theme.Active() == theme.Default, tree())
	}
	for range 3 {
		press(tcell.KeyDown) // Light, Classic, MC
	}
	press(tcell.KeyEnter)
	if a.cfg.Theme != config.ThemeMC || !strings.Contains(tree(), "├") {
		t.Fatalf("MC: theme %v, tree\n%s", a.cfg.Theme, tree())
	}

	// Below Custom Properties the open list spills past the button row: a
	// click on a drawn item picks it rather than pressing what is beneath.
	click := func(x, y int) {
		d.HandleMouse(tcell.NewEventMouse(x, y, tcell.Button1, tcell.ModNone))
		d.HandleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, tcell.ModNone))
	}
	b := d.ddTheme.Bounds()
	click(b.Right()-2, b.Y)
	d.Draw(ds)
	x := b.Right() - d.ddTheme.Width() - 1
	row := -1
	for y := range 30 {
		if y != b.Y && strings.TrimSpace(screenRow(ds, y, x, x+d.ddTheme.Width())) == config.ColorThemeName(config.ThemeLight) {
			row = y
		}
	}
	if !d.ddTheme.OverlayActive() || row < 0 {
		t.Fatalf("a click did not open the list (open %v, Light on row %d)", d.ddTheme.OverlayActive(), row)
	}
	click(x+1, row)
	if a.cfg.Theme != config.ThemeLight || d.ddTheme.OverlayActive() || !d.Visible() {
		t.Fatalf("click on Light: theme %v, open %v, visible %v", a.cfg.Theme, d.ddTheme.OverlayActive(), d.Visible())
	}

	// An open list takes right-clicks from the form's clipboard route: on a
	// short terminal it opens upward over the fields.
	press(tcell.KeyEnter)
	if !d.ddTheme.OverlayActive() || d.FocusClipboardTargetAt(d.fHost.InputX()+1, d.fHost.Bounds().Y) {
		t.Fatalf("open list %v: a right-click focused the field beneath it", d.ddTheme.OverlayActive())
	}
	press(tcell.KeyEscape)

	waitForSaves(t, a)
	if got := config.Load().Theme; got != config.ThemeLight {
		t.Fatalf("saved theme %v, want Light", got)
	}
}

// Theme stays in the ring under Microsoft Entra, which has no Custom
// Properties.
func TestConnectThemeReachableUnderEntra(t *testing.T) {
	a, d := newConnectApp(t)
	d.Show()
	d.setAuthentication(config.AuthEntraMFA)
	d.focusWidget(d.fRootCert)
	a.modals.Sync()
	a.modals.HandleKey(key(tcell.KeyTab))
	if d.focusedWidget() != focusable(d.ddTheme) {
		t.Fatalf("Tab from the last Entra field reached %T, want Theme", d.focusedWidget())
	}
}

// A right-click on an item of the open Theme list does not reach the
// Connection String editor it is drawn over.
func TestConnectThemeOverlayBlocksConnStrMenu(t *testing.T) {
	a, d := newConnectApp(t)
	s := screenOf(a)
	s.SetSize(80, 14)
	d.Show()
	a.modals.Sync()
	d.setTab(connectTabString)
	d.focusWidget(d.ddTheme)
	a.modals.HandleKey(key(tcell.KeyF4))
	a.modals.Draw(s)

	under, field := d.fConnStr.Bounds(), d.ddTheme.Bounds()
	x, row := field.Right()-d.ddTheme.Width()-1, -1
	for y := under.Y; y < d.extraPropsLabelY; y++ {
		if strings.Contains(screenRow(s, y, x, x+d.ddTheme.Width()), "Classic") {
			row = y
			break
		}
	}
	if !d.ddTheme.OverlayActive() || row < 0 || !under.Contains(x+1, row) {
		t.Fatalf("fixture: Theme list open %v, item row %d, editor %+v", d.ddTheme.OverlayActive(), row, under)
	}
	rightClick := func() {
		a.handleMouse(tcell.NewEventMouse(x+1, row, tcell.Button2, tcell.ModNone))
		a.handleMouse(tcell.NewEventMouse(x+1, row, tcell.ButtonNone, tcell.ModNone))
	}
	rightClick()
	if a.contextMenu.OverlayActive() || !d.ddTheme.OverlayActive() {
		t.Fatal("a right-click on a Theme item reached the editor underneath")
	}
	a.modals.HandleKey(key(tcell.KeyEscape))
	rightClick()
	if !a.contextMenu.OverlayActive() {
		t.Fatal("a right-click did not open the editor's menu once the list closed")
	}
}

// Under Norton, Connect to Server, a container, is grounded in NC's menu cyan
// with its text boxes in the editor's blue; Connection Profile, opened from
// it, stays a grey dialog.
func TestConnectDialogNortonGround(t *testing.T) {
	saved := *theme.Active()
	t.Cleanup(func() { theme.SetPalette(saved) })
	a, d := newConnectApp(t)
	theme.SetPalette(theme.Norton)
	s := tuikittest.NewScreen(140, 40)
	ground := func(x, y int) tcell.Color { return s.StyleAt(x, y).GetBackground() }
	d.Show()
	a.modals.Sync()
	a.modals.Draw(s)
	in := d.InnerRect()
	if got := ground(in.X, in.Y+1); got != theme.Norton.ContainerDialogBg {
		t.Errorf("Connect ground = %v, want %v", got, theme.Norton.ContainerDialogBg)
	}
	if x, y, ok := s.Find("Connect to Server"); !ok {
		t.Error("Connect title not drawn")
	} else if st := s.StyleAt(x, y); st.GetForeground() != theme.Norton.ContainerDialogBg || st.GetBackground() != theme.Norton.ContainerDialogTitleBg {
		t.Errorf("Connect title = %v on %v, want %v on %v", st.GetForeground(), st.GetBackground(),
			theme.Norton.ContainerDialogBg, theme.Norton.ContainerDialogTitleBg)
	}
	if r := d.fExtraProps.Bounds(); ground(r.X, r.Y) != theme.Norton.EditorBg {
		t.Errorf("Custom Properties ground = %v, want %v", ground(r.X, r.Y), theme.Norton.EditorBg)
	}
	p := a.profileDialog()
	p.ShowProfile(config.Connection{Host: "x"}, func(string, config.AllowClass) error { return nil })
	a.modals.Sync()
	a.modals.Draw(s)
	if pin := p.InnerRect(); ground(pin.X, pin.Y) != theme.Norton.DialogBg {
		t.Errorf("Connection Profile ground = %v, want %v", ground(pin.X, pin.Y), theme.Norton.DialogBg)
	}
}

// The dialogs that open others over themselves are containers; one that opens
// none is not.
func TestDialogsHostingOthersAreContainers(t *testing.T) {
	a := newFrameApp(140, 40)
	for name, c := range map[string]struct{ got, want bool }{
		"Connect":         {a.connectDialog().Container(), true},
		"Back Up":         {a.backupDialog().Container(), true},
		"Back Up Globals": {a.globalsDialog().Container(), true},
		"Restore":         {a.restoreDialog().Container(), true},
		"Import Data":     {a.importDataDialog().Container(), true},
		"What-If Index":   {a.whatIfDialog().Container(), false},
	} {
		if c.got != c.want {
			t.Errorf("%s: container %v, want %v", name, c.got, c.want)
		}
	}
}
