package tui

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/dump"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/dialogs"
	"github.com/radix29/tuikit/propsheet"
	"github.com/radix29/tuikit/theme"
	"github.com/radix29/tuikit/tuikittest"
	"github.com/radix29/tuikit/widgets"
)

// The forms of Back Up, Restore and Back Up Globals as propsheet.FormDialogs
// (W29, gossms daa66e5): layout at 80×24, the focus ring, drags, and what a
// change of view does to a held press.

// showOn gives an open dialog a w×h screen and draws it.
func showOn[T interface {
	SetScreen(tcell.Screen)
	Relayout()
	Draw(tcell.Screen)
}](d T, w, h int) *tuikittest.Screen {
	s := tuikittest.NewScreen(w, h)
	d.SetScreen(s)
	d.Relayout()
	d.Draw(s)
	return s
}

func wantOnScreen(t *testing.T, s *tuikittest.Screen, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if _, _, ok := s.Find(text); !ok {
			t.Errorf("%q is not on the screen", text)
		}
	}
}

// Every row of each form fits an 80×24 terminal, first to last, with the
// status below: nothing is scrolled off.
func TestBackupFormsFit80x24(t *testing.T) {
	_, b, _ := backupFixture(t, nil)
	wantOnScreen(t, showOn(b, 80, 24), "Server:", "Database:", "v]  As role: [              ]", "Jobs:", "[ ] INSERTs", "Compress:", "Level:", "Destination (on",
		"[ Browse ]", "Exclude tables:", "Exclude data of:", "Comma-separated", "(--no-privileges)", "(--no-tablespaces)", "(--if-exists)", "Ready: pg_dump 99.1", "[ Start Backup ]")

	// The fullest line, beside the longest contents: nothing cut or stacked.
	b.contentsChoice.Select(dump.ContentsPostData)
	wantOnScreen(t, showOn(b, 80, 24), "[Post-data section v] Compress: [Default v] Level: [  ]")

	r := newRestoreFixture(t, pgmo.PostgreSQL18, "app").d
	wantOnScreen(t, showOn(r, 80, 24), "Server:", "Backup file or folder", "[ Browse ]", "[ History ]",
		"Target database:", "    [ ] Only those", "Jobs:", "Disable triggers", "Restore as role:", "(--no-privileges)", "(--no-tablespaces)", "Ready: pg_restore 18.7", "[ Analyze ]")

	_, g, _ := globalsFixture(t, probedConn(t, 180000))
	wantOnScreen(t, showOn(g, 80, 24), "Server:", "Contents:", "--no-role-passwords", globalsSuperuserNote,
		"--no-privileges", "--no-comments", "[ Browse ]", globalsNote, "Ready: pg_dumpall 99.1", "[ Start Backup ]")
}

// Tab walks the enabled fields and the button row as one ring, over what the
// rules have greyed, both ways.
func TestBackupFormsTabRing(t *testing.T) {
	walk := func(d interface {
		HandleKey(*tcell.EventKey) bool
		ButtonsFocused() bool
	}, form *propsheet.Form, k tcell.Key) []core.Focusable {
		var stops []core.Focusable
		for range 20 {
			d.HandleKey(key(k))
			if d.ButtonsFocused() {
				break
			}
			stops = append(stops, form.FocusedField())
		}
		return stops
	}
	check := func(name string, got []core.Focusable, want ...core.Focusable) {
		t.Helper()
		if len(got) != len(want) {
			t.Errorf("%s: %d stops, want %d", name, len(got), len(want))
			return
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%s: stop %d is %T %p, want %T %p", name, i, got[i], got[i], want[i], want[i])
			}
		}
	}

	_, b, _ := backupFixture(t, nil)
	showOn(b, 80, 24)
	check("Back Up, Jobs greyed", walk(b, b.Form, tcell.KeyTab), b.fRole, b.ddFormat, b.cbInserts, b.ddContents, b.ddCompress,
		b.fDest, b.btnBrowse, b.fSchemas, b.fExSchemas, b.fTables, b.fExTables, b.fExData, b.cbNoPriv, b.cbNoComm)
	b.formatChoice.Select(dump.FormatDirectory)
	b.compressChoice.Select(dump.CompressZstd)
	b.syncForm()
	check("Back Up, reversed", walk(b, b.Form, tcell.KeyBacktab), b.cbNoComm, b.cbNoPriv, b.fExData, b.fExTables, b.fTables, b.fExSchemas,
		b.fSchemas, b.btnBrowse, b.fDest, b.fLevel, b.ddCompress, b.ddContents, b.cbInserts, b.fJobs, b.ddFormat, b.fRole, b.ddDatabase)

	r := newRestoreFixture(t, pgmo.PostgreSQL18, "app").d
	showOn(r, 80, 24)
	check("Restore", walk(r, r.Form, tcell.KeyTab), r.btnBrowse, r.btnHistory, r.fTarget, r.ddContents, r.fRole, r.cbCreate,
		r.cbClean, r.cbSingleTx, r.fJobs, r.cbNoOwner, r.cbNoPriv, r.cbNoComm, r.cbNoTblspc)
	if r.FocusedClipboardTarget() != nil {
		t.Error("a field answers Copy/Paste while the buttons have the focus")
	}

	sc, _ := opFake(t)
	_, g, _ := globalsFixture(t, sc)
	showOn(g, 80, 24)
	check("Globals", walk(g, g.Form, tcell.KeyTab), g.cbNoPasswd, g.cbNoPriv, g.cbNoComm, g.fDest, g.btnBrowse)
}

// A pick made with the keyboard applies the format's rules at once.
func TestBackupFormatPickedByKeyAppliesItsRules(t *testing.T) {
	_, d, _ := backupFixture(t, nil)
	showOn(d, 80, 24)
	d.FocusField(d.ddFormat)
	d.HandleKey(key(tcell.KeyEnter))
	d.HandleKey(key(tcell.KeyDown))
	d.HandleKey(key(tcell.KeyEnter))
	if d.format() != dump.FormatDirectory || !d.fJobs.Enabled() || strings.HasSuffix(d.fDest.Value(), ".dump") {
		t.Errorf("format %v, jobs %v, destination %q", d.format(), d.fJobs.Enabled(), d.fDest.Value())
	}
}

// The database list arriving keeps the controls and the button focused; a
// narrower terminal and back keeps the destination and its width.
func TestBackupFormRetainsFieldsAndFooter(t *testing.T) {
	_, d, _ := backupFixture(t, nil)
	s := showOn(d, 100, 40)
	d.HandleKey(key(tcell.KeyBacktab))
	d.HandleKey(key(tcell.KeyRight))
	database := d.ddDatabase
	d.setDatabaseItems([]string{"app", "other"})
	if d.ddDatabase != database || !d.ButtonsFocused() || d.ButtonGroup().FocusedID() != "validate" {
		t.Fatal("the database list replaced a control or took the button row's focus")
	}
	d.FocusField(d.fDest)
	d.fDest.SetValue("/kept")
	wide := d.fDest.Width()
	for _, size := range [][2]int{{35, 18}, {100, 40}} {
		s.SetSize(size[0], size[1])
		d.Relayout()
		d.Draw(s)
	}
	if d.FocusedClipboardTarget() != core.ClipboardTarget(d.fDest) || d.fDest.Value() != "/kept" || d.fDest.Width() != wide {
		t.Errorf("after a resize: value %q, width %d, want %d", d.fDest.Value(), d.fDest.Width(), wide)
	}
}

// A selection drag stays with its field over the ones below, ends on a
// release outside the dialog, and is not replayed after a resize.
func TestBackupAndRestoreDragOutOfAFieldKeepsExtending(t *testing.T) {
	_, b, _ := backupFixture(t, nil)
	r := newRestoreFixture(t, pgmo.PostgreSQL18, "app").d
	for _, tt := range []struct {
		name string
		d    interface {
			dialogs.Dialog
			SetScreen(tcell.Screen)
			SetSize(w, h int)
		}
		f *widgets.InputField
	}{{"backup", b, b.fDest}, {"restore", r, r.fTarget}} {
		t.Run(tt.name, func(t *testing.T) {
			s := showOn(tt.d, 100, 40)
			tt.f.SetValue("abcdefgh")
			ix, y := tt.f.InputX(), tt.f.Bounds().Y
			if got := dragOutOf(t, tt.d, tt.f, ix+6, y+2); got != "abcde" {
				t.Errorf("SelectedText() = %q, want %q", got, "abcde")
			}
			tt.d.SetSize(restoreDialogW-10, restoreDialogH)
			tt.d.Draw(s)
			tt.d.HandleMouse(tcell.NewEventMouse(tt.f.InputX()+7, tt.f.Bounds().Y, tcell.Button1, 0))
			if got := tt.f.SelectedText(); got != "abcde" {
				t.Errorf("the resize replayed the old drag: %q", got)
			}
			tt.d.HandleMouse(tcell.NewEventMouse(0, 0, tcell.ButtonNone, 0))
			if tt.f.HandleMouse(tcell.NewEventMouse(ix+6, y+2, tcell.Button1, 0)) {
				t.Error("the field is still latched after the release")
			}
		})
	}
}

// Pressing Start Backup opens the progress view under the held button: its
// buttons, drawn where the form's were, wait for a press of their own.
func TestBackupHeldStartDoesNotPressAProgressButton(t *testing.T) {
	a, d, _ := backupFixture(t, nil)
	s := showOn(d, 80, 24)
	d.fDest.SetValue(filepath.Join(d.lastDir, "new.dump"))
	x, y, ok := s.Find("Start Backup")
	if !ok {
		t.Fatal("no Start Backup button")
	}
	d.HandleMouse(tcell.NewEventMouse(x, y, tcell.Button1, 0))
	if d.mode != backupModeProgress {
		t.Fatalf("the press did not start the backup: %q", d.status)
	}
	drainUntil(t, a, func() bool { return lastTaskDone(a) }, "the backup")
	d.Draw(s)
	r := d.Rect()
	for mx := r.X; mx < r.Right(); mx++ {
		d.HandleMouse(tcell.NewEventMouse(mx, y, tcell.Button1, 0))
	}
	if !d.Visible() {
		t.Fatal("the held Start Backup press pressed Close")
	}
	d.HandleMouse(tcell.NewEventMouse(r.X, y, tcell.ButtonNone, 0))
	if x, y, ok = s.Find("Close"); !ok {
		t.Fatal("no Close button")
	}
	d.HandleMouse(tcell.NewEventMouse(x, y, tcell.Button1, 0))
	if d.Visible() {
		t.Error("a fresh press on Close did nothing")
	}
}

// Backup Information hides the form's field from the clipboard and the focus;
// Back returns the focus to that field, or to the button row it was on.
func TestRestoreInspectKeepsTheFormsFocus(t *testing.T) {
	d := newRestoreFixture(t, pgmo.PostgreSQL18, "app").d
	s := showOn(d, 80, 24)
	d.archive = &dump.Archive{Path: d.fFile.Value(), Database: "app"}
	d.FocusField(d.fTarget)
	d.setMode(restoreModeInspect)
	if d.fTarget.Focused() || d.FocusedClipboardTarget() != nil {
		t.Fatal("the hidden form kept an active field")
	}
	d.Draw(s)
	wantOnScreen(t, s, "Dumped by", "Contents", "[ Restore ]", "[ Back ]")
	d.HandleKey(key(tcell.KeyTab))
	if d.ButtonGroup().FocusedID() != "back" {
		t.Errorf("Tab reached %s, want back", d.ButtonGroup().FocusedID())
	}
	d.HandleKey(key(tcell.KeyEnter))
	if d.mode != restoreModeForm || !d.fTarget.Focused() || d.ButtonGroup().Focused() {
		t.Fatal("Back did not return the focus to the field")
	}

	d.HandleKey(key(tcell.KeyBacktab)) // History
	for !d.ButtonsFocused() {
		d.HandleKey(key(tcell.KeyBacktab))
	}
	d.setMode(restoreModeInspect)
	d.HandleKey(key(tcell.KeyEscape))
	if !d.ButtonsFocused() || !d.ButtonGroup().Focused() || d.Form.Focused() {
		t.Error("Escape did not return the focus to the button row")
	}
}

// A long status wraps into the reserved rows, over none of the form's.
func TestBackupStatusWrapsAboveTheButtons(t *testing.T) {
	_, d, _ := backupFixture(t, nil)
	d.setStatusMsg(strings.Repeat("connection refused ", 7)+"last-word", true)
	s := showOn(d, 80, 24)
	note, last := s.RowOf("Comma-separated"), s.RowOf("last-word")
	if first := s.RowOf("connection refused"); note < 0 || first <= note || last <= first || last >= d.ButtonRowY()-1 {
		t.Errorf("the form ends on row %d, the status is on rows %d to %d, the separator on %d",
			note, first, last, d.ButtonRowY()-1)
	}
	if got := s.StyleAt(d.InnerRect().X+1, last); got != theme.StyleDialogError() {
		t.Errorf("the error is drawn as %v", got)
	}
}
