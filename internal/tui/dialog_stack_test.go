package tui

import (
	"strings"
	"testing"

	"github.com/radix29/pgms/internal/config"
)

// TestDialogStackNestingAndPruning drives modals.Sync the way Run's event
// loop does — once per tick — to verify what the stack is for: a newly shown
// dialog becomes the new top (even while another is still open, i.e.
// nesting), a dialog that closed itself is pruned on the next sync
// uncovering whatever was below it, and re-showing an already-open dialog
// never duplicates its stack entry.
func TestDialogStackNestingAndPruning(t *testing.T) {
	a := &App{cfg: &config.Config{}}
	a.buildUI()

	if got := a.modals.Top(); got != nil {
		t.Fatalf("modals.Top() before anything shown = %v, want nil", got)
	}

	a.helpDialog().Show()
	a.modals.Sync()
	if got := a.modals.Top(); got != a.helpDialog() {
		t.Errorf("modals.Top() after showing help = %v, want helpDialog", got)
	}
	if len(a.modals.Open()) != 1 {
		t.Fatalf("stack len = %d, want 1", len(a.modals.Open()))
	}

	// Nesting: a second dialog opens while help is still visible.
	a.optionsDialog().Show()
	a.modals.Sync()
	if got := a.modals.Top(); got != a.optionsDialog() {
		t.Errorf("modals.Top() after nested show = %v, want optionsDialog on top", got)
	}
	if len(a.modals.Open()) != 2 || a.modals.Open()[0] != Dialog(a.helpDialog()) {
		t.Errorf("stack = %v, want [help, options]", a.modals.Open())
	}

	// Closing the top dialog drops it on the next sync, uncovering help.
	a.optionsDialog().Hide()
	a.modals.Sync()
	if got := a.modals.Top(); got != a.helpDialog() {
		t.Errorf("modals.Top() after closing options = %v, want helpDialog uncovered", got)
	}

	// Re-showing a dialog already in the stack must not duplicate it.
	a.helpDialog().Show()
	a.modals.Sync()
	if len(a.modals.Open()) != 1 {
		t.Errorf("re-showing an already-open dialog duplicated it: stack = %v", a.modals.Open())
	}

	a.helpDialog().Hide()
	a.modals.Sync()
	if got := a.modals.Top(); got != nil {
		t.Errorf("modals.Top() after closing the last dialog = %v, want nil", got)
	}
}

// The status-bar click-to-view history dialog is built in buildUI rather
// than through dialogOf; it must be registered all the same, or modals.Sync
// would never notice it becoming visible.
func TestStatusHistoryDialogParticipatesInStack(t *testing.T) {
	a := &App{cfg: &config.Config{}}
	a.buildUI()

	a.statusHistoryDialog.Show()
	a.modals.Sync()
	if got := a.modals.Top(); got != a.statusHistoryDialog {
		t.Errorf("modals.Top() after showing statusHistoryDialog = %v, want statusHistoryDialog", got)
	}
}

// setStatus feeds the history as well as the bar.
func TestSetStatusIsRecordedInTheHistory(t *testing.T) {
	a := newFrameApp(100, 30)
	a.setStatus("first message")
	a.logStatus("logged %d", 2)
	if a.statusText != "first message" {
		t.Errorf("statusText = %q; logStatus must not replace it", a.statusText)
	}
	a.statusHistoryDialog.Show()
	a.modals.Sync()
	a.draw()
	// Read inside the dialog only: the status bar shows the first message too.
	scr, r := screenOf(a), a.statusHistoryDialog.InnerRect()
	rowOf := func(sub string) int {
		for y := r.Y; y < r.Bottom(); y++ {
			if strings.Contains(scr.Text(r.X, y, r.W), sub) {
				return y
			}
		}
		return -1
	}
	first, second := rowOf("first message"), rowOf("logged 2")
	if first < 0 || second < 0 || second > first {
		t.Errorf("history rows: %q at %d, %q at %d; want both, newest first", "first message", first, "logged 2", second)
	}
}

// A dialog is not part of the layout tree — it centres itself on the screen
// — so layoutAll's SetBounds calls reach none of them, and an open dialog
// used to keep the rect it was centred into before the resize: its right
// border and its entire button row landed off-screen while it went on
// swallowing every key.
func TestLayoutAllRefitsOpenDialogsToTheNewScreenSize(t *testing.T) {
	a := newFrameApp(100, 30)
	scr := screenOf(a)

	a.optionsDialog().Show()
	a.modals.Sync()

	scr.SetSize(44, 12)
	a.layoutAll()

	r := a.optionsDialog().Rect()
	if sw, sh := scr.Size(); r.Right() > sw || r.Bottom() > sh {
		t.Errorf("dialog rect %+v extends past the %dx%d screen after resize", r, sw, sh)
	}

	// Below layoutAll's too-small floor is exactly where an unrefitted
	// dialog is most broken, so the refit must happen before that guard.
	scr.SetSize(16, 4)
	a.layoutAll()

	r = a.optionsDialog().Rect()
	if sw, sh := scr.Size(); r.Right() > sw || r.Bottom() > sh {
		t.Errorf("dialog rect %+v extends past the %dx%d screen (below layoutAll's size floor)", r, sw, sh)
	}
}
