package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/tuikit/theme"
)

// newQueryApp is a frame App with one query panel open and focused.
func newQueryApp(t *testing.T) (*App, *QueryPanel) {
	t.Helper()
	a := newFrameApp(120, 40)
	qp := a.openQueryWithText(nil, "", "")
	a.layoutAll()
	return a, qp
}

// fakeSession makes qp look connected to host's database "app": an open
// ServerConn (a bare one reads open) and a session nothing runs on.
func fakeSession(qp *QueryPanel, tx query.TxStatus) {
	qp.conn = &db.ServerConn{Opts: config.Connection{Host: "srv", User: "alice"}}
	qp.session = &query.Session{}
	qp.database, qp.pid, qp.tx = "app", 4242, tx
}

// The connection bar says where the panel runs and in what transaction
// state its session is, a failed one with the way on.
func TestQueryConnInfoText(t *testing.T) {
	_, qp := newQueryApp(t)
	if got := qp.connInfoText(); got != "(not connected)" {
		t.Errorf("unconnected: %q", got)
	}
	qp.connectingTo, qp.connectingDB = "srv", "app"
	if got := qp.connInfoText(); got != "Connecting to srv | app..." {
		t.Errorf("connecting: %q", got)
	}
	qp.connectingTo, qp.connectingDB = "", ""
	for tx, want := range map[query.TxStatus]string{
		query.TxIdle:   "srv | alice (4242) | app | idle",
		query.TxActive: "srv | alice (4242) | app | in transaction",
		query.TxFailed: "srv | alice (4242) | app | in failed transaction — ROLLBACK to continue",
	} {
		fakeSession(qp, tx)
		if got := qp.connInfoText(); got != want {
			t.Errorf("%v: %q, want %q", tx, got, want)
		}
	}
	qp.conn.Close()
	if got := qp.connInfoText(); !strings.HasSuffix(got, "(disconnected)") {
		t.Errorf("closed: %q", got)
	}
}

// F5 with nothing to run says so; on an unconnected panel it opens the
// Connect dialog for that panel.
func TestQueryExecuteRefusals(t *testing.T) {
	a, qp := newQueryApp(t)
	a.handleEvent(key(tcell.KeyF5))
	if qp.resultsNotice != "No query to execute" || !qp.resultsShown {
		t.Fatalf("empty: notice %q shown %v", qp.resultsNotice, qp.resultsShown)
	}
	qp.editor.SetText("SELECT 1")
	a.handleEvent(key(tcell.KeyF5))
	if qp.resultsNotice != notConnectedMessage {
		t.Errorf("unconnected: %q", qp.resultsNotice)
	}
	d := a.connectDialog()
	if a.modals.Top() != Dialog(d) || d.target != qp || d.targetThen == nil {
		t.Fatalf("Connect dialog not opened for the panel: top %T", a.modals.Top())
	}
	d.Hide()
	if d.target != nil {
		t.Error("Hide kept the target")
	}
}

// testResult is a run's result with one set, a tag and an error pointing
// at editor line 3.
func testResult() *query.Result {
	set := query.ResultSet{Columns: []string{"n", "t"}, ColumnOIDs: []uint32{23, 25}, Rows: [][]string{{"1", "a"}, {"2", "NULL"}}}
	set.MarkNull(1, 1)
	return &query.Result{
		Sets: []query.ResultSet{set},
		Messages: []query.Message{
			{Text: "SELECT 2", Tag: "SELECT 2"},
			{Text: "WARNING:  w", Notice: &pgconn.Notice{Severity: "WARNING"}},
			{Text: "NOTICE:  n\nHINT:  h", Notice: &pgconn.Notice{Severity: "NOTICE"}},
			{Text: "ERROR:  42601: syntax error\nLINE 3: SELEC\n          ^", IsError: true, Line: 3, Col: 2,
				Err: &pgconn.PgError{Severity: "ERROR", Code: "42601"}},
		},
		Statements: 2,
	}
}

// A result with an error opens on Messages, its lines coloured by severity
// and tied to the error's editor line and column; Enter there takes the
// caret to that character.
func TestQuerySetResult(t *testing.T) {
	a, qp := newQueryApp(t)
	qp.editor.SetText("SELECT 1;\nSELECT 2;\nSELEC")
	qp.setResult(testResult(), false)
	if got := qp.resultTabs(); !slices.Equal(got, []string{"Results", "Messages"}) {
		t.Fatalf("tabs %v", got)
	}
	if !qp.onMessagesTab() {
		t.Fatal("an error run should open on Messages")
	}
	if !slices.Equal(qp.messageErrorLines, []bool{false, false, false, false, true, true, true}) ||
		!slices.Equal(qp.messageLines, []int{0, 0, 0, 0, 3, 3, 3}) ||
		!slices.Equal(qp.messageCols, []int{0, 0, 0, 0, 2, 2, 2}) {
		t.Fatalf("error lines %v, lines %v, cols %v", qp.messageErrorLines, qp.messageLines, qp.messageCols)
	}
	pal := theme.Active()
	doc := qp.messages.Document()
	for idx, want := range []struct {
		len int
		fg  tcell.Color
	}{{0, 0}, {11, pal.Warning}, {7, pal.Info}, {0, 0}, {27, pal.Error}} {
		runs := qp.messagesHighlighter(doc, idx)
		if want.len == 0 {
			if len(runs) != 0 {
				t.Errorf("line %d coloured: %+v", idx, runs)
			}
			continue
		}
		if len(runs) != 1 || runs[0].Len != want.len || runs[0].Style.GetForeground() != want.fg {
			t.Errorf("line %d runs %+v, want len %d", idx, runs, want.len)
		}
	}
	if !strings.Contains(a.statusText, "with errors") {
		t.Errorf("status %q", a.statusText)
	}
	if qp.goToMessageLine(0) {
		t.Error("a tag line went somewhere")
	}
	qp.setResultsFocused(true)
	if qp.goToMessageLine(1) {
		t.Error("a warning line went somewhere")
	}
	if !qp.goToMessageLine(5) || qp.resultsFocused {
		t.Fatal("the error line did not take focus to the editor")
	}
	if row, col := qp.editor.CursorPos(); row != 2 || col != 2 || qp.editor.HasSelection() {
		t.Errorf("caret at %d,%d, want 2,2 without a selection", row, col)
	}
	// Ctrl+PgUp to the grid: numeric columns right-aligned, NULLs marked.
	qp.setActiveTab(0)
	if set, ok := qp.activeResultSet(); !ok || !set.IsNull(1, 1) {
		t.Fatal("grid tab has no set")
	}
	if got := resultColumnAligns(qp.result.Sets[0]); got[0] == got[1] {
		t.Errorf("aligns %v: int4 and text alike", got)
	}
}

// Closing a panel whose session holds a transaction asks first; Cancel
// keeps it, and a failed transaction is offered only the rollback.
func TestQueryCloseAsksAboutTheTransaction(t *testing.T) {
	a, qp := newQueryApp(t)
	fakeSession(qp, query.TxActive)
	a.closeActivePanel()
	a.modals.Sync()
	cd := a.confirmDialog()
	if a.modals.Top() != Dialog(cd) || !strings.Contains(cd.Message(), "uncommitted transaction") {
		t.Fatalf("no prompt: top %T", a.modals.Top())
	}
	cd.Hide()
	if !a.panelHosted(qp) {
		t.Fatal("the panel closed without an answer")
	}
	qp.tx = query.TxFailed
	a.closeActivePanel()
	if !strings.Contains(cd.Message(), "can only be rolled back") {
		t.Errorf("failed-transaction prompt: %q", cd.Message())
	}
	cd.Hide()
	// Idle: closes outright.
	qp.tx = query.TxIdle
	a.closeActivePanel()
	if a.panelHosted(qp) {
		t.Error("an idle panel did not close")
	}
}

// Quitting asks about each panel holding a transaction, and quits outright
// when none does.
func TestQueryQuitAsksAboutTheTransaction(t *testing.T) {
	a, qp := newQueryApp(t)
	fakeSession(qp, query.TxActive)
	if a.requestQuit() || a.wake.Closed() {
		t.Fatal("quit without asking")
	}
	a.modals.Sync()
	if a.modals.Top() != Dialog(a.confirmDialog()) {
		t.Fatal("no prompt")
	}
	a.confirmDialog().Hide()
	qp.tx = query.TxIdle
	if !a.requestQuit() {
		t.Error("an idle panel held the quit")
	}
}

// The footer follows the run: Execute, ExecuteSelection with a selection,
// Stop while running.
func TestQueryStatusActions(t *testing.T) {
	a, qp := newQueryApp(t)
	a.focusPanels()
	want := []string{"Help", "New", "Execute", "Close", "Reconnect", "ObjectExplorerDetails", "Quit"}
	if got := statusLabels(a); !slices.Equal(got, want) {
		t.Fatalf("idle: %v, want %v", got, want)
	}
	qp.editor.SetText("SELECT 1")
	qp.editor.SelectAll()
	if got := statusLabels(a); got[2] != "ExecuteSelection" {
		t.Errorf("selection: %v", got)
	}
	qp.executing = true
	if got := statusLabels(a); got[2] != "Stop" {
		t.Errorf("running: %v", got)
	}
}

// Ctrl+Tab stops on the results once there are some.
func TestQueryCycleFocus(t *testing.T) {
	a, qp := newQueryApp(t)
	a.focusExplorer()
	a.cycleFocus()
	if a.focus != focusOnPanels || qp.resultsFocused {
		t.Fatal("explorer -> editor")
	}
	a.cycleFocus()
	if a.focus != focusOnExplorer {
		t.Fatal("no results yet: editor -> explorer")
	}
	qp.setResult(testResult(), false)
	a.cycleFocus()
	a.cycleFocus()
	if a.focus != focusOnPanels || !qp.resultsFocused {
		t.Fatal("editor -> results")
	}
	a.cycleFocusReverse()
	if qp.resultsFocused {
		t.Error("reverse: results -> editor")
	}
}

// Any text is unsaved until File > Save exists (P9.7): EmergencySave keeps it.
func TestQueryDirty(t *testing.T) {
	_, qp := newQueryApp(t)
	if qp.Dirty() {
		t.Error("an empty panel is dirty")
	}
	qp.editor.SetText("SELECT 1\nSELECT 2")
	if !qp.Dirty() || qp.Text() != "SELECT 1\nSELECT 2" {
		t.Error("text not dirty")
	}
	var _ recoverablePanel = qp
}

// A node dropped on the editor is inserted there; elsewhere in the panel
// the status says where to drop.
func TestQueryDropInsertsTheName(t *testing.T) {
	a, qp := newQueryApp(t)
	n := &explorerNode{data: nodeData{Type: NodeTable, Schema: "app", Name: "Orders"}}
	r := qp.editor.Bounds()
	a.dropExplorerNode(n, r.X+2, r.Y)
	if got := qp.editor.Text(); got != `app."Orders"` {
		t.Errorf("editor %q", got)
	}
	a.dropExplorerNode(n, r.X+2, qp.rect.Y) // the connection bar
	if !strings.HasPrefix(a.statusText, "Drop into the query editor") {
		t.Errorf("status %q", a.statusText)
	}
}

// Cancel says what it did.
func TestQueryCancelWording(t *testing.T) {
	a, qp := newQueryApp(t)
	qp.CancelExecution()
	if a.statusText != "No query is currently executing" {
		t.Errorf("%q", a.statusText)
	}
	cancelled := false
	qp.executing, qp.cancel = true, func() { cancelled = true }
	if !qp.cancellable() {
		t.Fatal("not cancellable")
	}
	qp.CancelExecution()
	if !cancelled {
		t.Error("cancel not called")
	}
	qp.ending = "Committing"
	if qp.cancellable() {
		t.Error("a COMMIT is cancellable")
	}
	qp.CancelExecution()
	if !strings.Contains(a.statusText, "cannot be stopped") {
		t.Errorf("%q", a.statusText)
	}
}
