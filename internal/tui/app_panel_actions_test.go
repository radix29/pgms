package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/dialogs"
)

// A file named on the command line opens in a disconnected query panel
// before the Connect dialog, and the first server connected dials it once.
func TestStartupFileOpensDisconnectedAndConnectsOnFirstConnect(t *testing.T) {
	path := filepath.Join(t.TempDir(), "script.sql")
	if err := os.WriteFile(path, []byte("select 1;\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := newTestApp()
	a.OpenAtStartup(path)
	a.openStartupFile()
	qp := a.activeQueryPanel()
	if qp == nil || qp != a.startupPanel {
		t.Fatalf("active query panel %p, startupPanel %p: want the startup file's panel", qp, a.startupPanel)
	}
	if qp.filePath != path || qp.editor.Text() != "select 1;\n" || qp.conn != nil || qp.Dirty() || qp.Title() != "script.sql" {
		t.Errorf("panel: filePath %q, text %q, conn %v, dirty %v, title %q", qp.filePath, qp.editor.Text(), qp.conn, qp.Dirty(), qp.Title())
	}

	// Refused at once: only the dial's start is checked.
	sc := &db.ServerConn{Opts: config.Connection{Host: "127.0.0.1", Port: 1}}
	a.connectStartupPanel(sc)
	if qp.connectingTo == "" {
		t.Error("the first connect did not dial the startup panel")
	}
	if a.startupPanel != nil {
		t.Error("startupPanel kept after the first connect; a second would dial again")
	}
}

// Save writes the file back in the shape it was opened in: a UTF-16 file
// with CRLF line ends stays one.
func TestSaveKeepsTheFilesEncodingAndLineEnds(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "q.sql")
	// UTF-16LE with a BOM: "a\r\nb\r\n".
	src := []byte{0xFF, 0xFE, 'a', 0, '\r', 0, '\n', 0, 'b', 0, '\r', 0, '\n', 0}
	if err := os.WriteFile(path, src, 0o644); err != nil {
		t.Fatal(err)
	}
	a := newTestApp()
	qp := a.openPath(path)
	if qp == nil || qp.editor.Text() != "a\nb\n" {
		t.Fatalf("opened %v", qp)
	}
	qp.editor.SetText("a\nc\n")
	if !qp.Dirty() {
		t.Fatal("an edit left the panel clean")
	}
	a.saveQuery(false)
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0xFF, 0xFE, 'a', 0, '\r', 0, '\n', 0, 'c', 0, '\r', 0, '\n', 0}
	if string(got) != string(want) || qp.Dirty() {
		t.Errorf("saved % x (dirty %v), want % x", got, qp.Dirty(), want)
	}
}

// A picture file opens in the Picture Viewer by its bytes, whatever its
// extension.
func TestOpenPathSniffsAPicture(t *testing.T) {
	path := filepath.Join(t.TempDir(), "image.sql")
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR")
	if err := os.WriteFile(path, png, 0o644); err != nil {
		t.Fatal(err)
	}
	a := newTestApp()
	if qp := a.openPath(path); qp != nil {
		t.Fatal("a PNG opened as a query")
	}
	pp, ok := a.panels.ActivePanel().(*PicturePanel)
	if !ok || pp.filePath != path {
		t.Fatalf("active panel %T, want a picture panel on %s", a.panels.ActivePanel(), path)
	}
	drainUntil(t, a, func() bool { return !pp.loading }, "the decode")
}

// Closing an unsaved panel asks Save / Don't Save / Cancel: Cancel keeps it,
// No closes it unsaved, Yes saves first.
func TestCloseAsksToSaveUnsavedText(t *testing.T) {
	a, qp := newQueryApp(t)
	installDialog(a, dialogs.NewFileDialog())
	qp.editor.SetText("select 1")
	answer := func(tabs int) {
		t.Helper()
		a.closeActivePanel()
		cd := a.confirmDialog()
		if !cd.Visible() || !strings.Contains(cd.Message(), "unsaved changes") {
			t.Fatalf("no save prompt: %q", cd.Message())
		}
		for range tabs {
			cd.HandleKey(tcell.NewEventKey(tcell.KeyTab, "", tcell.ModNone))
		}
		cd.HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	}
	answer(2) // Cancel
	if !a.panelHosted(qp) {
		t.Fatal("Cancel closed the panel")
	}
	answer(0) // Yes: the Save dialog, then the write closes it
	path := filepath.Join(t.TempDir(), "kept.sql")
	a.fileDialog().OnChoose(path)
	if got, err := os.ReadFile(path); err != nil || string(got) != "select 1" || a.panelHosted(qp) {
		t.Fatalf("Yes: file %q (%v), panel hosted %v", got, err, a.panelHosted(qp))
	}

	qp = a.openQueryWithText(nil, "", "select 2")
	answer(1) // No
	if a.panelHosted(qp) {
		t.Error("No kept the panel")
	}
}

// Quitting asks about unsaved text too, and quits once it is answered.
func TestQuitAsksToSaveUnsavedText(t *testing.T) {
	a, qp := newQueryApp(t)
	qp.editor.SetText("select 1")
	if a.requestQuit() || a.wake.Closed() {
		t.Fatal("quit without asking")
	}
	cd := a.confirmDialog()
	if !cd.Visible() || !strings.Contains(cd.Message(), "Save before exiting") {
		t.Fatalf("prompt %q", cd.Message())
	}
	cd.HandleKey(tcell.NewEventKey(tcell.KeyTab, "", tcell.ModNone))
	cd.HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone)) // No
	if !a.wake.Closed() {
		t.Error("answering No did not quit")
	}
}
