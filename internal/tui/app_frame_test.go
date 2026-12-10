package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/dialogs"
	"github.com/radix29/tuikit/theme"
	"github.com/radix29/tuikit/tuikittest"
)

// newFrameApp is an App as Run leaves it before the first event: buildUI and
// layoutAll over a w×h test screen.
func newFrameApp(w, h int) *App {
	a := &App{cfg: &config.Config{}, focus: focusOnExplorer, statusText: readyStatus}
	a.setScreen(frameScreen{tuikittest.NewScreen(w, h)})
	a.buildUI()
	a.layoutAll()
	return a
}

// frameScreen lets App.draw, quit and applyColorTheme run against a
// tuikittest.Screen, which draws but has no terminal to present to, sync or
// finalise.
type frameScreen struct{ *tuikittest.Screen }

func (frameScreen) Show()                {}
func (frameScreen) Sync()                {}
func (frameScreen) Fini()                {}
func (frameScreen) SetStyle(tcell.Style) {}

// EventQ is a nil channel: a background post's wake (loop.Poster.Wake) sends
// without blocking and finds nobody, and the test drains by hand.
func (frameScreen) EventQ() chan tcell.Event { return nil }

// screenOf is the test screen under a newFrameApp.
func screenOf(a *App) *tuikittest.Screen { return a.screen.(frameScreen).Screen }

func key(k tcell.Key, mod ...tcell.ModMask) *tcell.EventKey { return tuikittest.Key(k, mod...) }

// testClickAt drives handleMouse as Run's loop does, with modals.Sync
// between events, so a dialog opened on the press is on the stack when the
// release arrives.
func (a *App) testClickAt(x, y int) {
	a.handleMouse(tcell.NewEventMouse(x, y, tcell.Button1, tcell.ModNone))
	a.modals.Sync()
	a.handleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, tcell.ModNone))
	a.modals.Sync()
}

// The frame draws its regions where layoutAll put them: menu labels on row
// 0, the explorer's titled border below, the Object Explorer Details panel, and
// the status message on the last row.
func TestFrameDrawsEveryRegion(t *testing.T) {
	a := newFrameApp(100, 30)
	a.draw()
	scr := screenOf(a)
	for _, want := range []string{"File", "Edit", "View", "Tools", "Help"} {
		if x, y, ok := scr.Find(want); !ok || y != 0 {
			t.Errorf("menu %q at (%d,%d), found %v; want row 0", want, x, y, ok)
		}
	}
	if y := scr.RowOf("Object Explorer"); y != 1 {
		t.Errorf("Object Explorer title on row %d, want 1", y)
	}
	if x, y, ok := scr.Find("Object Explorer Details"); !ok || y < 1 || y >= 29 || x < 30 {
		t.Errorf("Object Explorer Details at (%d,%d), found %v; want in the panel area", x, y, ok)
	}
	if y := scr.RowOf("Ready"); y != 28 {
		t.Errorf("status message on row %d, want 28 (above the button row)", y)
	}
	if y := scr.RowOf("10Quit"); y != 29 {
		t.Errorf("footer buttons on row %d, want 29 (the last)", y)
	}
}

// The panels share one frame (PanelManager.SetFramed), whose left edge is the
// splitter bar it shares with Object Explorer's (SetJoinedFrames): ┬/┴ drawn
// active, since it belongs to whichever side has focus. The rest of the
// frame follows the real focus, in every built-in theme and size, and with
// no panel open; a hidden explorer leaves the panels a frame of their own at
// column 0.
func TestWorkspaceFrameTracksLayoutAndFocus(t *testing.T) {
	saved := *theme.Active()
	t.Cleanup(func() { theme.SetPalette(saved) })
	a := newFrameApp(100, 30)
	s := screenOf(a)
	check := func(focused bool) {
		t.Helper()
		a.draw()
		r := a.panels.Bounds()
		if r != a.explorerSplit.SecondRect() {
			t.Fatalf("panels at %v, want the splitter's second rect %v", r, a.explorerSplit.SecondRect())
		}
		style := theme.StyleBorder()
		if focused {
			style = theme.StyleActiveBorder()
		}
		type point struct {
			x, y  int
			ch    rune
			style tcell.Style
		}
		left := []point{{r.X, r.Y, '┬', theme.StyleActiveBorder()}, {r.X, r.Bottom() - 1, '┴', theme.StyleActiveBorder()}}
		if a.explorerHidden() {
			left = []point{{r.X, r.Y, '┌', style}, {r.X, r.Bottom() - 1, '└', style}}
		}
		for _, p := range append(left,
			point{r.Right() - 1, r.Y, '┐', style}, point{r.Right() - 1, r.Bottom() - 1, '┘', style},
			point{r.X + r.W/2, r.Bottom() - 1, '─', style},
		) {
			if s.RuneAt(p.x, p.y) != p.ch || s.StyleAt(p.x, p.y) != p.style {
				t.Fatalf("(%d,%d) = %q, want %q in the right style; panels %v", p.x, p.y, s.RuneAt(p.x, p.y), p.ch, r)
			}
		}
	}
	for _, palette := range []theme.Palette{theme.Default, theme.Light, theme.MC, theme.MCRetro} {
		theme.SetPalette(palette)
		for _, size := range []core.Rect{{W: 100, H: 30}, {W: 60, H: 18}, {W: 20, H: 5}} {
			s.SetSize(size.W, size.H)
			a.layoutAll()
			a.focusExplorer()
			check(false)
			a.focusPanels()
			check(true)
			a.hideExplorer()
			check(true)
			if x := a.panels.Bounds().X; x != 0 {
				t.Fatalf("hidden explorer: panels start at column %d, want 0", x)
			}
			a.showExplorer()
			check(true)
		}
	}
	a.panels.RemovePanel(0)
	s.SetSize(100, 30)
	a.layoutAll()
	a.focusExplorer()
	check(false)
	a.focusPanels()
	check(true)
}

// F1 opens Help, F10 opens the menu bar, and a click on the status row opens
// Status History — the frame's three always-there entry points.
func TestGlobalKeysOpenTheirOverlays(t *testing.T) {
	a := newFrameApp(100, 30)
	a.handleEvent(key(tcell.KeyF1))
	if a.modals.Top() != Dialog(a.helpDialog()) {
		t.Fatalf("F1: top dialog = %T, want Help", a.modals.Top())
	}
	a.handleEvent(key(tcell.KeyEscape))
	if a.modals.Top() != nil {
		t.Fatalf("Escape left %T open", a.modals.Top())
	}

	a.handleEvent(key(tcell.KeyF10))
	if !a.menuBar.OverlayActive() {
		t.Fatal("F10 did not open the menu bar")
	}
	a.handleEvent(key(tcell.KeyF10))
	if a.menuBar.OverlayActive() {
		t.Fatal("a second F10 did not close the menu bar")
	}

	a.testClickAt(10, 28)
	if a.modals.Top() != Dialog(a.statusHistoryDialog) {
		t.Fatalf("status-row click: top dialog = %T, want Status History", a.modals.Top())
	}
}

// Ctrl+Q quits at once: nothing open can lose work before the query panel's
// prompts (P9).
func TestCtrlQQuits(t *testing.T) {
	a := newFrameApp(100, 30)
	if quit, _ := a.handleEvent(key(tcell.KeyCtrlQ)); !quit || !a.wake.Closed() {
		t.Errorf("Ctrl+Q: quit = %v, closed = %v; want both true", quit, a.wake.Closed())
	}
}

// Tools > Options opens from the keyboard, through the menu bar: F10, Right
// to Tools, Enter on its first item.
func TestToolsOptionsOpensFromTheMenu(t *testing.T) {
	a := newFrameApp(100, 30)
	a.handleEvent(key(tcell.KeyF10))
	for range 4 { // File -> Edit -> View -> Query -> Tools
		a.handleEvent(key(tcell.KeyRight))
	}
	a.handleEvent(key(tcell.KeyDown)) // Background Tasks -> (divider) Options
	a.handleEvent(key(tcell.KeyEnter))
	if a.modals.Top() != Dialog(a.optionsDialog()) {
		t.Fatalf("top dialog = %T, want Options", a.modals.Top())
	}
}

// Help > About pgMS names the application and pgmo.
func TestAboutNamesTheComponents(t *testing.T) {
	a := newFrameApp(100, 40)
	a.showAbout()
	a.modals.Sync()
	a.draw()
	snap := screenOf(a).Snapshot()
	for _, want := range []string{"About pgMS", "pgms", "github.com/radix29/pgmo", "github.com/radix29/tuikit"} {
		if !strings.Contains(snap, want) {
			t.Errorf("About does not show %q", want)
		}
	}
}

// A dialog-opening toolbar button must not leave Toolbar latched, or the next
// click reads as a resend and does nothing.
func TestToolbarClickWorksAfterDialogOpeningClick(t *testing.T) {
	a := newFrameApp(100, 30)
	fired := 0
	a.toolbar.SetButtons([]controls.ToolbarButton{
		{Icon: "X", Tooltip: "Opens a dialog", Action: func() {
			fired++
			a.helpDialog().Show()
		}},
	})
	a.layoutAll()

	// One button (icon width 1 plus a pad column each side), right-aligned in
	// 100 columns: columns 97..99.
	const buttonX = 98

	a.testClickAt(buttonX, 0)
	if fired != 1 {
		t.Fatalf("first click fired the action %d times, want 1", fired)
	}
	a.helpDialog().Hide()
	a.modals.Sync()

	a.testClickAt(buttonX, 0)
	if fired != 2 {
		t.Errorf("click after a dialog-opening one fired the action %d times, want 2 "+
			"(Toolbar.mouseDragging left latched by the swallowed release)", fired)
	}
}

// Same latch on the menu bar: a dialog-opening item must not stop the next
// header click opening its dropdown.
func TestMenuBarOpensAfterDialogOpeningItem(t *testing.T) {
	a := newFrameApp(100, 30)
	a.menuBar.SetMenus([]controls.Menu{{
		Label: "File",
		Items: []controls.MenuItem{{Label: "Thing", Action: func() { a.helpDialog().Show() }}},
	}})
	a.menuBar.OnBeforeOpen = nil
	a.layoutAll()

	a.testClickAt(2, 0) // open the File menu
	if !a.menuBar.OverlayActive() {
		t.Fatal("File menu did not open on the first click")
	}
	a.testClickAt(2, 2) // activate "Thing", which opens Help
	if !a.helpDialog().Visible() {
		t.Fatal("the menu item's action did not open the dialog")
	}
	a.helpDialog().Hide()
	a.modals.Sync()

	a.testClickAt(2, 0)
	if !a.menuBar.OverlayActive() {
		t.Error("menu header click after a dialog-opening menu item did not open the menu " +
			"(MenuBar.mouseDragging left latched by the swallowed release)")
	}
}

// releaseCountingDialog records the releases it is handed.
type releaseCountingDialog struct {
	dialogs.ModalDialog
	releases int
}

func (d *releaseCountingDialog) Draw(tcell.Screen)              {}
func (d *releaseCountingDialog) HandleKey(*tcell.EventKey) bool { return true }
func (d *releaseCountingDialog) HandleMouse(ev *tcell.EventMouse) bool {
	if ev.Buttons() == tcell.ButtonNone {
		d.releases++
	}
	return true
}

// A release reaches every open dialog, not only the front one. A dialog that
// opens a nested one from a button press never sees the release while the
// child is up, so its ModalDialog button latch stayed set and the next press
// was refused as a continuation of the click that opened the child.
func TestReleaseReachesEveryOpenDialog(t *testing.T) {
	a := newFrameApp(100, 30)
	bottom, top := &releaseCountingDialog{}, &releaseCountingDialog{}
	a.modals = dialogs.Stack{}
	a.modals.SetScreen(a.screen)
	for _, d := range []*releaseCountingDialog{bottom, top} {
		d.InitModal("t", 20, 10)
		a.modals.Register(d)
		d.Show()
	}
	a.modals.Sync()

	a.handleMouse(tcell.NewEventMouse(1, 1, tcell.ButtonNone, tcell.ModNone))

	if bottom.releases != 1 {
		t.Errorf("the buried dialog got %d releases, want 1", bottom.releases)
	}
	if top.releases != 1 {
		t.Errorf("the front dialog got %d releases, want 1", top.releases)
	}
}

// A right-click on a dialog's text field opens Cut/Copy/Paste there, and Copy
// takes the field's selection (Options' number fields are the first).
func TestRightClickOnADialogFieldOpensTheClipboardMenu(t *testing.T) {
	a := newFrameApp(100, 30)
	d := a.optionsDialog()
	d.Show()
	a.modals.Sync()
	a.draw()
	scr := screenOf(a)
	if _, _, ok := scr.Find("Indent size (spaces):"); !ok {
		t.Fatal("Options did not draw its indent field")
	}
	// The label is padded to the shared column: click inside the box itself.
	fx, y := d.fIndentWidth.InputX()+1, d.fIndentWidth.Bounds().Y
	a.handleMouse(tcell.NewEventMouse(fx, y, tcell.Button2, tcell.ModNone))
	a.handleMouse(tcell.NewEventMouse(fx, y, tcell.ButtonNone, tcell.ModNone))
	if !a.contextMenu.OverlayActive() {
		t.Fatal("right-click on the field opened no menu")
	}
	if got := a.activeClipboardTarget(); got != d.fIndentWidth {
		t.Errorf("clipboard target = %T, want the indent field the click focused", got)
	}
}
