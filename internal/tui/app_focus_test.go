package tui

import (
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/tuikittest"
)

// activePanel is a panel that records what syncActivePanelFocus tells it.
type activePanel struct {
	fakeQueryPanel
	active bool
}

func (p *activePanel) SetActive(v bool) { p.active = v }

// addActivePanel adds a panel after the ones open (Object Explorer Details
// is always the first) and makes it the active one.
func addActivePanel(a *App, title string) *activePanel {
	p := &activePanel{fakeQueryPanel: fakeQueryPanel{title: title}}
	a.panels.SetActiveIndex(a.panels.AddPanel(p))
	return p
}

// Tab moves focus from Explorer to the panels; from a panel that refuses Tab
// it falls back to Explorer.
func TestTabTogglesExplorerAndPanels(t *testing.T) {
	a := newFrameApp(100, 30)
	p := addActivePanel(a, "Query 1")
	a.focusExplorer()

	a.handleKey(key(tcell.KeyTab))
	if a.focus != focusOnPanels || !p.active {
		t.Fatalf("Tab from Explorer: focus %v, panel active %v", a.focus, p.active)
	}
	a.handleKey(key(tcell.KeyTab))
	if a.focus != focusOnExplorer || p.active {
		t.Fatalf("Tab from a refusing panel: focus %v, panel active %v", a.focus, p.active)
	}
}

// Ctrl+Tab and Ctrl+Shift+Tab toggle Explorer and the panels (gossms's cycle
// without a query panel's middle stop).
func TestCycleFocusTwoWay(t *testing.T) {
	a := newFrameApp(100, 30)
	addActivePanel(a, "Query 1")
	for _, mod := range []tcell.ModMask{tcell.ModCtrl, tcell.ModCtrl | tcell.ModShift} {
		a.focusExplorer()
		a.handleKey(key(tcell.KeyTab, mod))
		if a.focus != focusOnPanels {
			t.Fatalf("mod %v: first step left focus on %v", mod, a.focus)
		}
		a.handleKey(key(tcell.KeyTab, mod))
		if a.focus != focusOnExplorer {
			t.Fatalf("mod %v: second step left focus on %v", mod, a.focus)
		}
	}
}

// The [x] hides the explorer and hands the panels the whole width; neither
// the focus cycle nor the Tab fallback reopens it, and View > Object
// Explorer does.
func TestHiddenExplorerStaysHiddenUntilAskedFor(t *testing.T) {
	a := newFrameApp(100, 30)
	a.hideExplorer()
	if !a.explorerHidden() || a.focus != focusOnPanels {
		t.Fatal("hideExplorer did not hide it and focus the panels")
	}
	if r := a.panels.Bounds(); r.X != 0 || r.W != 100 {
		t.Errorf("panels at %+v with the explorer hidden, want the full width", r)
	}
	a.handleKey(key(tcell.KeyTab))
	a.cycleFocus()
	a.cycleFocusReverse()
	if !a.explorerHidden() || a.focus != focusOnPanels {
		t.Fatal("Tab or the focus cycle reopened the hidden explorer")
	}
	a.focusExplorer()
	if a.explorerHidden() || a.focus != focusOnExplorer {
		t.Fatal("View > Object Explorer did not show and focus it")
	}
}

// Next/Prev Panel while Explorer has focus must not show the new panel as
// focused; while a panel has focus, the new one is. Panel 0 is Object
// Explorer Details.
func TestNextPrevPanelSyncActiveFocus(t *testing.T) {
	a := newFrameApp(100, 30)
	p1, p2 := addActivePanel(a, "Query 1"), addActivePanel(a, "Query 2")
	a.jumpToPanel(1)

	a.focusExplorer()
	a.nextPanel()
	if a.panels.ActiveIndex() != 2 || p2.active || a.focus != focusOnExplorer {
		t.Fatalf("nextPanel from Explorer: index %d, p2.active %v, focus %v",
			a.panels.ActiveIndex(), p2.active, a.focus)
	}
	a.prevPanel()
	if a.panels.ActiveIndex() != 1 || p1.active {
		t.Fatalf("prevPanel from Explorer: index %d, p1.active %v", a.panels.ActiveIndex(), p1.active)
	}

	a.focusPanels()
	a.handleKey(key(tcell.KeyRight, tcell.ModCtrl|tcell.ModShift))
	if a.panels.ActiveIndex() != 2 || !p2.active {
		t.Fatalf("Ctrl+Shift+Right from the panels: index %d, p2.active %v", a.panels.ActiveIndex(), p2.active)
	}
}

// Ctrl+0..9 jumps to that index from the left, only while a panel has focus;
// out of range is a no-op. Ctrl+0 is Object Explorer Details.
func TestJumpToPanelByDigit(t *testing.T) {
	a := newFrameApp(100, 30)
	addActivePanel(a, "Query 1")
	p2 := addActivePanel(a, "Query 2")
	a.jumpToPanel(0)

	a.focusExplorer()
	a.handleKey(tuikittest.Rune('2', tcell.ModCtrl))
	if a.panels.ActiveIndex() != 0 {
		t.Fatal("Ctrl+2 switched panels while Explorer had focus")
	}
	a.focusPanels()
	a.handleKey(tuikittest.Rune('2', tcell.ModCtrl))
	if a.panels.ActiveIndex() != 2 || !p2.active {
		t.Fatalf("Ctrl+2: index %d, p2.active %v", a.panels.ActiveIndex(), p2.active)
	}
	a.handleKey(tuikittest.Rune('9', tcell.ModCtrl))
	if a.panels.ActiveIndex() != 2 {
		t.Fatalf("Ctrl+9 with three panels moved to %d", a.panels.ActiveIndex())
	}
	a.handleKey(tuikittest.Rune('0', tcell.ModCtrl))
	if a.panels.ActivePanel() != a.detailBrowser || !a.detailBrowser.active {
		t.Fatalf("Ctrl+0: active %v, want Object Explorer Details shown focused", a.panels.ActivePanel())
	}
}

// Ctrl+W closes the active panel; one that reports itself not Closable
// stays, Object Explorer Details among them.
func TestCtrlWClosesTheActivePanel(t *testing.T) {
	a := newFrameApp(100, 30)
	addActivePanel(a, "Query 1")
	a.panels.AddPanel(&pinnedPanel{fakeQueryPanel{title: "Pinned"}})
	a.focusPanels()

	for _, i := range []int{2, 0} {
		a.jumpToPanel(i)
		a.handleKey(key(tcell.KeyCtrlW))
		if a.panels.Count() != 3 {
			t.Fatalf("Ctrl+W closed panel %d, not closable: %d left", i, a.panels.Count())
		}
	}
	a.jumpToPanel(1)
	a.handleKey(key(tcell.KeyCtrlW))
	if a.panels.Count() != 2 || a.panels.PanelAt(1).Title() != "Pinned" {
		t.Fatalf("Ctrl+W on Query 1: %d left", a.panels.Count())
	}
}

type pinnedPanel struct{ fakeQueryPanel }

func (*pinnedPanel) Closable() bool { return false }
