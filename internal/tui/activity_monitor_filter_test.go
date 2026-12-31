package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/gokit/slicex"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/activity"
	"github.com/radix29/tuikit/core"
)

// amSessionTab is a hosted panel showing tab after its first read of
// amSessions.
func amSessionTab(t *testing.T, tab amTab) (*ActivityMonitor, *amProcTab, *amProcServer) {
	t.Helper()
	am := hostedActivityMonitor(t, 160, 30)
	conn, srv := newAMProcServer(t, amSessions())
	am.feedConn = conn
	am.SetActive(true)
	am.setTab(tab)
	pt := am.procTab()
	drainUntil(t, am.app, func() bool { return !pt.sampleAt.IsZero() }, "the first read")
	return am, pt, srv
}

func amPress(am *ActivityMonitor, k tcell.Key, s string) bool {
	return am.HandleKey(tcell.NewEventKey(k, s, tcell.ModNone))
}

// Ages sort by length ("1d 01:00:02" over "00:01:00"), text in any case, a
// NULL last in either direction.
func TestProcessRowsSort(t *testing.T) {
	ss := amSessions()
	ss[1].Role = "Bob"
	ss[4].PID = 1000 // idle: a PID that sorts first as text
	for _, tc := range []struct {
		col  string
		desc bool
		want []int
	}{
		{"", false, []int{100, 101, 102, 103, 1000, 250}},
		{colPID, true, []int{1000, 250, 103, 102, 101, 100}},
		{colStateAge, true, []int{103, 1000, 100, 101, 102, 250}},
		{colStateAge, false, []int{102, 101, 100, 1000, 103, 250}},
		{colXactAge, true, []int{100, 101, 102, 103, 1000, 250}},
		{colRole, true, []int{250, 1000, 103, 101, 102, 100}},
		{colBlockedBy, true, []int{103, 101, 102, 100, 1000, 250}},
	} {
		r := processRows(ptrs(ss), true, procView{col: tc.col, desc: tc.desc}, amT0)
		if !slices.Equal(r.pids, tc.want) {
			t.Errorf("%q desc %v: %v, want %v", tc.col, tc.desc, r.pids, tc.want)
		}
	}
}

// Every term has to match; column:value looks in one column, and a colon
// after anything else is part of the term.
func TestProcessRowsFilter(t *testing.T) {
	for _, tc := range []struct {
		filter string
		want   []int
	}{
		{"BOB", []int{101, 102}},
		{"bob lock", []int{101, 102}},
		{"bob query:lock", []int{102}},
		{"state:idle", []int{100}},
		{"10.0.0.7:501", []int{100}},
		{"pid:25", []int{250}},
		{"null", nil},
		{"  ", []int{100, 101, 102, 103, 250}},
	} {
		r := processRows(ptrs(amSessions()), false, procView{filter: tc.filter}, amT0)
		if !slices.Equal(r.pids, tc.want) || r.matched != len(tc.want) || r.total != 5 {
			t.Errorf("%q: %v (%d of %d), want %v", tc.filter, r.pids, r.matched, r.total, tc.want)
		}
	}
}

// The tree stays a tree: a sort orders siblings, its lines redrawn, and a
// filter keeps the blockers above what it finds.
func TestBlockingRowsSortAndFilterKeepTheTree(t *testing.T) {
	tree := func(v procView) ([]string, procRows) {
		r := blockingRows(ptrs(amSessions()), v, amT0)
		return slicex.Map(r.set.Rows, func(row []string) string { return row[0] }), r
	}
	if got, _ := tree(procView{col: colBlockTree, desc: true}); !slices.Equal(got, []string{"100", "├─ 102", "│  └─ 103", "└─ 101"}) {
		t.Errorf("sorted %q", got)
	}
	got, r := tree(procView{filter: "carol"})
	if !slices.Equal(got, []string{"100", "└─ 102", "   └─ 103"}) || r.matched != 1 || r.total != 4 {
		t.Errorf("filtered %q, %d of %d", got, r.matched, r.total)
	}
	// A blocker the read did not return is found by its PID, and sorts last.
	unread := ptrs([]pgmo.Session{{PID: 7, BlockedBy: []int{5}}, {PID: 9, BlockedBy: []int{8}}, {PID: 8, Role: "x"}})
	if r := blockingRows(unread, procView{col: colRole}, amT0); !slices.Equal(r.pids, []int{8, 9, 5, 7}) {
		t.Errorf("an unread blocker sorted %v", r.pids)
	}
	if r := blockingRows(unread, procView{filter: "pid:5"}, amT0); !slices.Equal(r.pids, []int{5}) {
		t.Errorf("an unread blocker filtered %v", r.pids)
	}
}

// The order, the filter and the cursor's process outlive a refresh, and the
// menu acts on the row shown.
func TestSessionTabKeepsItsViewAcrossReads(t *testing.T) {
	am, pt, srv := amSessionTab(t, amTabProcesses)
	pt.grid.SetSelectedRow(1) // 101
	pt.grid.SortByColumn(0)
	pt.grid.SortByColumn(0)
	if want := []int{250, 103, 102, 101, 100}; !slices.Equal(pt.rows.pids, want) {
		t.Fatalf("sorted %v, want %v", pt.rows.pids, want)
	}
	if pid, _, _ := pt.selectedProcess(); pid != 101 {
		t.Errorf("the cursor went to %d in the sort", pid)
	}
	pt.setFilter("app lock")
	amRune(am, 'r')
	drainUntil(t, am.app, func() bool { return srv.reads.Load() == 2 && !pt.busy }, "the refresh")
	if want := []int{103, 102, 101}; !slices.Equal(pt.rows.pids, want) {
		t.Errorf("after a refresh %v, want %v", pt.rows.pids, want)
	}
	if pid, _, _ := pt.selectedProcess(); pid != 101 {
		t.Errorf("the cursor went to %d in the refresh", pid)
	}
	if col, desc := pt.grid.SortIndicator(); col != 0 || !desc {
		t.Errorf("sort indicator %d, %v", col, desc)
	}
	if !strings.HasPrefix(pt.status, `3 of 5 process(es) match "app lock"`) {
		t.Errorf("status %q", pt.status)
	}
}

// "/" opens the field on the last row; it takes the tab's letters and Tab;
// Enter keeps the filter, Esc in it brings the last one back, Esc in the
// grid clears it.
func TestSessionTabFilterField(t *testing.T) {
	am, pt, srv := amSessionTab(t, amTabProcesses)
	amPress(am, tcell.KeyRune, "/")
	for _, r := range "alis" {
		amPress(am, tcell.KeyRune, string(r))
	}
	amPress(am, tcell.KeyBackspace2, "")
	amPress(am, tcell.KeyTab, "")
	if pt.view.filter != "ali" || !slices.Equal(pt.rows.pids, []int{100}) || am.tab != amTabProcesses || srv.reads.Load() != 1 {
		t.Fatalf("filter %q, rows %v, tab %d, %d reads", pt.view.filter, pt.rows.pids, am.tab, srv.reads.Load())
	}
	rows := amRender(am, 160, 30)
	if last := rows[pt.rect.Bottom()-1]; !strings.Contains(last, "Filter: [ali") || !strings.Contains(last, topologyFilterHint) {
		t.Errorf("last row %q", last)
	}
	if pt.grid.Focused() || !pt.filter.Focused() || am.FocusedClipboardTarget() != core.ClipboardTarget(pt.filter) {
		t.Error("the open filter does not have the focus")
	}
	amPress(am, tcell.KeyEnter, "")
	if pt.filterEditing || pt.view.filter != "ali" || !pt.grid.Focused() {
		t.Errorf("after Enter: editing %v, filter %q", pt.filterEditing, pt.view.filter)
	}
	amPress(am, tcell.KeyRune, "/")
	amPress(am, tcell.KeyRune, "zzz")
	amPress(am, tcell.KeyEscape, "")
	if pt.filterEditing || pt.view.filter != "ali" || len(pt.rows.pids) != 1 {
		t.Errorf("after Esc: editing %v, filter %q", pt.filterEditing, pt.view.filter)
	}
	if !amPress(am, tcell.KeyEscape, "") || pt.view.filter != "" || len(pt.rows.pids) != 5 {
		t.Errorf("Esc in the grid left filter %q", pt.view.filter)
	}
	// A press outside applies it; leaving the tab closes it.
	amPress(am, tcell.KeyRune, "/")
	am.HandleMouse(tcell.NewEventMouse(pt.rect.X+8, pt.rect.Y+2, tcell.Button1, 0))
	am.HandleMouse(tcell.NewEventMouse(pt.rect.X+8, pt.rect.Y+2, tcell.ButtonNone, 0))
	if pt.filterEditing {
		t.Error("a press in the grid left the filter open")
	}
	amPress(am, tcell.KeyRune, "/")
	am.setTab(amTabLocks)
	if pt.filterEditing {
		t.Error("leaving the tab left the filter open")
	}
	if amPress(am, tcell.KeyRune, "/"); am.locks.filterEditing {
		t.Error("Locks opened a filter it does not have")
	}
	// The read the Locks tab started must not outlive the test.
	drainUntil(t, am.app, func() bool { return !am.locks.sampleAt.IsZero() }, "the locks' read")
}

// Auto Refresh is off at first; on, a dashboard sample re-reads the tab. A
// menu opened while that read ran keeps its rows.
func TestSessionTabsAutoRefresh(t *testing.T) {
	for _, tab := range []amTab{amTabProcesses, amTabBlocking} {
		am, pt, srv := amSessionTab(t, tab)
		sample := func() { am.applySample(activity.Sample{At: time.Now()}) }
		sample()
		if pt.busy {
			t.Fatalf("%s: re-read with Auto Refresh off", amTabLabels[tab])
		}
		amRune(am, 'a')
		drainUntil(t, am.app, func() bool { return srv.reads.Load() == 2 && !pt.busy }, "the switch's read")
		sample()
		if !pt.busy || !pt.autoRead {
			t.Fatalf("%s: no read on a sample", amTabLabels[tab])
		}
		drainUntil(t, am.app, func() bool { return srv.reads.Load() == 3 && !pt.busy }, "the sample's read")

		shown := pt.sampleAt
		sample()
		pt.grid.SetCursorCell(0, pt.grid.ColumnIndex(colRole))
		pt.grid.ShowValue()
		drainUntil(t, am.app, func() bool { return !pt.busy }, "the read under a popup")
		if !pt.grid.OverlayActive() || pt.sampleAt != shown || strings.HasPrefix(pt.status, "Reading") {
			t.Errorf("%s: a popup lost to Auto Refresh, or status %q", amTabLabels[tab], pt.status)
		}
	}
}

// Open in Query Window is withheld from a row with no statement to open.
func TestOpenSessionQueryItem(t *testing.T) {
	am, pt, _ := amSessionTab(t, amTabProcesses)
	for _, tc := range []struct {
		s    *pgmo.Session
		note string
	}{
		{nil, "no process"},
		{&pgmo.Session{Database: "app", DetailsHidden: true}, "statement withheld from this role"},
		{&pgmo.Session{Database: "app"}, "no statement"},
		{&pgmo.Session{Query: "SELECT 1"}, "no database"},
	} {
		if it := pt.signals.openQueryItem(tc.s); it.Note != tc.note || it.Enabled() {
			t.Errorf("note %q, want %q", it.Note, tc.note)
		}
	}
	am.conn = am.feedConn
	it := pt.signals.openQueryItem(&pgmo.Session{Database: "app", Query: "SELECT 1"})
	if it.Enabled != nil && !it.Enabled() {
		t.Fatal("a statement cannot be opened")
	}
	it.Action()
	if qp := am.app.activeQueryPanel(); qp == nil || strings.TrimSpace(qp.editor.Text()) != "SELECT 1" {
		t.Error("the statement did not open in a query window")
	}
}
