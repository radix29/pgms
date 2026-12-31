package tui

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/activity"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/core"
)

// The Waits tab's tests are gossms's (782af898 and its three fixes), on
// sessions counted by wait event instead of wait types' milliseconds.

const (
	waitsXact  = "Lock: transactionid"
	waitsRead  = "IO: DataFileRead"
	waitsCPU   = "CPU"
	waitsQuery = "UPDATE public.orders\nSET    status = 1;"
)

// waitsProc is a working client session on wait, whose query began ago before
// the reading at amBase.
func waitsProc(pid int, wait string, ago time.Duration, blockedBy ...int) *pgmo.Session {
	k := waitEventKey(wait)
	return &pgmo.Session{PID: pid, State: "active", WaitEventType: k.typ, WaitEvent: k.name, BlockedBy: blockedBy,
		QueryStart: amBase.Add(-ago), BackendType: "client backend", Role: "bob", Database: "app", Query: waitsQuery}
}

// waitsSample is a sample sec seconds after amBase, counted from procs.
func waitsSample(sec int, procs ...*pgmo.Session) activity.Sample {
	s := activity.Sample{At: amBase.Add(time.Duration(sec) * time.Second), Interval: 2 * time.Second, Processes: procs}
	s.WaitEvents, _ = activity.CountWaits(procs, false)
	for _, e := range s.WaitEvents {
		s.Waits[e.Category] += float64(e.Sessions)
	}
	return s
}

func newWaitsMonitor(t *testing.T) (*App, *ActivityMonitor) {
	t.Helper()
	a, _ := newStatusTestApp(t, 150, 50)
	am := NewActivityMonitor(a, &db.ServerConn{Opts: config.Connection{Host: "pgdemo01"}})
	t.Cleanup(am.Close)
	a.panels.SetActiveIndex(a.panels.AddPanel(am))
	a.focusPanels()
	am.setTab(amTabWaits)
	idle := waitsProc(64, "Client: ClientRead", time.Hour)
	idle.State = "idle in transaction"
	am.applySample(waitsSample(0, idle,
		waitsProc(57, waitsRead, 4*time.Second),
		waitsProc(71, waitsXact, 90*time.Second, 64),
		waitsProc(72, waitsXact, 30*time.Second, 71)))
	am.SetBounds(0, 0, 150, 50)
	amRender(am, 150, 50)
	return a, am
}

func waitsEventRow(t *testing.T, p *amWaitsPane, name string) int {
	t.Helper()
	for i := range p.events.Data().Rows.Len() {
		if p.events.Row(i)[0] == name {
			return i
		}
	}
	t.Fatalf("no row for %s", name)
	return -1
}

func clickWaitsEvent(t *testing.T, am *ActivityMonitor, name string) {
	t.Helper()
	g := am.waitsPane.events
	b := g.Bounds()
	amClick(am, b.X+3, b.Y+2+waitsEventRow(t, am.waitsPane, name)-g.ScrollRow())
}

func waitsPIDs(p *amWaitsPane) []string {
	var out []string
	for i := range p.sessions.Data().Rows.Len() {
		out = append(out, p.sessions.Row(i)[0])
	}
	return out
}

// The idle blocker is not working, so it is no row; the longest query is first.
func TestWaitsClickFiltersAndClickingAgainClears(t *testing.T) {
	_, am := newWaitsMonitor(t)
	p := am.waitsPane
	all := []string{"71", "72", "57"}
	if got := waitsPIDs(p); !slices.Equal(got, all) {
		t.Fatalf("unfiltered sessions = %q", got)
	}
	for range 2 {
		clickWaitsEvent(t, am, waitsXact)
		if got := waitsPIDs(p); p.selected != waitsXact || !slices.Equal(got, all[:2]) {
			t.Fatalf("a click filters to %s: %q", p.selected, got)
		}
		clickWaitsEvent(t, am, waitsXact)
		if got := waitsPIDs(p); len(got) != 3 || p.events.SelectedRow() != waitsEventRow(t, p, waitsAllEvents) {
			t.Fatalf("a second click left %s on row %d: %q", p.selected, p.events.SelectedRow(), got)
		}
	}
	// Enter is the keyboard's second click.
	clickWaitsEvent(t, am, waitsRead)
	if !amKey(am, tcell.KeyEnter) || p.selected != waitsAllEvents {
		t.Fatalf("Enter left the filter on %s", p.selected)
	}
}

// The filter is kept by name: the ranking moves under it, and its event may
// leave the ranking altogether.
func TestWaitsFilterSurvivesNewRankings(t *testing.T) {
	_, am := newWaitsMonitor(t)
	p := am.waitsPane
	clickWaitsEvent(t, am, waitsXact)
	var readers []*pgmo.Session
	for pid := range 5 {
		readers = append(readers, waitsProc(100+pid, waitsRead, time.Second))
	}
	am.applySample(waitsSample(2, readers...))
	if got := p.events.Row(p.events.SelectedRow())[0]; got != waitsXact || waitsEventRow(t, p, waitsRead) > p.events.SelectedRow() {
		t.Fatalf("the highlight is on %s, want %s below %s", got, waitsXact, waitsRead)
	}
	am.store.Reset()
	am.applySample(waitsSample(4, readers...))
	if got := p.events.Row(p.events.SelectedRow()); got[0] != waitsXact || got[1] != "0" || p.selected != waitsXact {
		t.Fatalf("an event without sessions shows %q, filter %s", got, p.selected)
	}
}

// Every sample counts once, whatever its interval; the total row adds the events
// and counts the samples with anything working.
func TestWaitsRanking(t *testing.T) {
	_, am := newWaitsMonitor(t)
	long := waitsSample(60, waitsProc(71, waitsXact, 0), waitsProc(80, waitsCPU, 0))
	long.Interval = time.Minute
	am.applySample(long)
	am.applySample(waitsSample(62))
	am.applySample(waitsSample(64, waitsProc(71, waitsXact, 0)))
	p := am.waitsPane
	for name, want := range map[string][]string{
		waitsAllEvents: {waitsAllEvents, "1", "1.50", "100.0", "0.7x", "75.0"},
		waitsXact:      {waitsXact, "1", "1.00", "66.7", "1.0x", "75.0"},
		waitsRead:      {waitsRead, "0", "0.25", "16.7", "0.0x", "25.0"},
		waitsCPU:       {waitsCPU, "0", "0.25", "16.7", "0.0x", "25.0"},
	} {
		if got := p.events.Row(waitsEventRow(t, p, name)); !slices.Equal(got[:6], want) {
			t.Errorf("%s = %q, want %q", name, got[:6], want)
		}
	}
	if got := p.eventsTitle(); got != "TOP WAIT EVENTS BY SESSIONS SAMPLED - LAST 1 MIN, 4 SAMPLES" {
		t.Errorf("title = %q", got)
	}
	// A sample with nothing working has no CPU share, rather than 0%.
	if cpu := am.waits.CPU[0].Values; cpu[1] != 50 || !math.IsNaN(cpu[2]) || cpu[3] != 0 {
		t.Errorf("CPU %% = %v", cpu)
	}
}

// Two events trading places keep their colours.
func TestWaitsTopEventsKeepTheirColour(t *testing.T) {
	_, am := newWaitsMonitor(t)
	before := am.waits.TopEvents
	am.applySample(waitsSample(2, waitsProc(1, waitsRead, 0), waitsProc(2, waitsRead, 0), waitsProc(3, waitsRead, 0),
		waitsProc(4, "IPC: BtreePage", 0)))
	after := am.waits.TopEvents
	if len(after) != len(before)+1 {
		t.Fatalf("%d series, want one more than %d", len(after), len(before))
	}
	for i, s := range before[:len(before)-1] {
		if after[i].Label != s.Label || after[i].Color != s.Color {
			t.Errorf("series %d went from %s to %s", i, s.Label, after[i].Label)
		}
	}
	// Past the named ones, the rest is summed.
	var many []*pgmo.Session
	for i, n := range "ABCDEFGHI" {
		many = append(many, waitsProc(i+1, "IPC: "+string(n), 0))
	}
	am.store.Reset()
	am.applySample(waitsSample(4, many...))
	if n := len(am.waits.TopEvents); n != waitTopEvents+1 || am.waits.TopEvents[n-1].Values[0] != 2 {
		t.Errorf("series = %+v, want %d and two events in the last", am.waits.TopEvents, waitTopEvents)
	}
}

func TestWaitsSessionCells(t *testing.T) {
	_, am := newWaitsMonitor(t)
	p := am.waitsPane
	if got := p.sessions.Row(0); !slices.Equal(got[:5], []string{"71", "Lock", "transactionid", "64", "00:01:30"}) {
		t.Errorf("cells = %q", got)
	}
	// The hint names the blocker and its state, though it is no row here.
	tip := sessionWaitHints(p.shown, p.view.all, nil).CellTooltip(0, 2)
	if !strings.Contains(tip, "Blocked by PID 64 (idle in transaction).") {
		t.Errorf("hint = %q", tip)
	}
	// Sorted, the menu still acts on the process shown.
	p.sessions.SortByColumn(0)
	for i := range 3 {
		p.sessions.SetSelectedRow(i)
		if pid, s, ok := p.selectedProcess(); !ok || s.PID != pid || waitSessionRow(s, amBase)[0] != p.sessions.Row(i)[0] {
			t.Errorf("sorted row %d shows %s but is process %d, %v", i, p.sessions.Row(i)[0], pid, ok)
		}
	}
}

func TestWaitsSortsAgesAndRatiosAsNumbers(t *testing.T) {
	age := waitSessionCompare(slices.Index(waitSessionColumns, colQueryAge))
	ratio := waitEventCompare(slices.Index(waitEventColumns, waitsRatioCol))
	if age("23:59:59", "1d 00:00:00") >= 0 || age("9d 00:00:00", "10d 00:00:00") >= 0 || age("00:00:02", "00:00:10") >= 0 {
		t.Error("the ages are out of order")
	}
	if ratio("9.0x", "10.0x") >= 0 {
		t.Error("9.0x sorts after 10.0x")
	}
}

// A refresh would close the hover or menu and drop a block being copied, so the
// rows wait until the grid is let go.
func TestWaitsGridInUseKeepsItsRows(t *testing.T) {
	_, am := newWaitsMonitor(t)
	p := am.waitsPane
	b := p.sessions.Bounds()
	key := func(k tcell.Key, mod tcell.ModMask) { p.HandleKey(tcell.NewEventKey(k, "", mod)) }
	hover := func(x, y int) { am.HandleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, 0)) }
	at := amBase.Format("15:04:05")
	for _, tc := range []struct {
		name       string
		hold, free func()
	}{
		{"hover", func() { hover(b.X+15, b.Y+2) }, func() { hover(b.X+1, b.Y) }},
		{"menu", func() {
			am.HandleMouse(tcell.NewEventMouse(b.X+3, b.Y+2, tcell.Button2, 0))
			hover(b.X+3, b.Y+2)
		}, func() { key(tcell.KeyEscape, 0) }},
		{"block", func() { p.Select(waitsFocusSessions); key(tcell.KeyRight, tcell.ModShift) }, func() { key(tcell.KeyLeft, 0) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p.setSessions(waitsSample(0, waitsProc(71, waitsXact, 0)))
			amRender(am, 150, 50)
			if tc.name == "hover" {
				// On the wait_event cell, which always has a hint.
				x := b.X
				for ; x < b.Right() && !p.sessions.CellTooltipShown(); x++ {
					hover(x, b.Y+2)
				}
			} else {
				tc.hold()
			}
			p.setSessions(waitsSample(2, waitsProc(99, waitsXact, 0)))
			amRender(am, 150, 50)
			// The status is the shown rows' time, not the newer reading's.
			if got := waitsPIDs(p); !slices.Equal(got, []string{"71"}) || p.sessions.Status() != "1 working at "+at+waitsHeld {
				t.Fatalf("while in use the grid shows %q, status %q", got, p.sessions.Status())
			}
			tc.free()
			amRender(am, 150, 50)
			if got := waitsPIDs(p); !slices.Equal(got, []string{"99"}) || p.sessions.Status() != "1 working at 15:32:02" {
				t.Fatalf("once let go the grid shows %q, status %q", got, p.sessions.Status())
			}
		})
	}
}

func TestWaitsQueryOpensInEditor(t *testing.T) {
	a, am := newWaitsMonitor(t)
	g := am.waitsPane.sessions
	col := len(waitSessionColumns) - 1
	if !g.OnShowValue(col, colQuery, g.Row(0)[col]) {
		t.Fatal("the query did not open")
	}
	qp, ok := a.panels.PanelAt(a.panels.ActiveIndex()).(*QueryPanel)
	if !ok || strings.TrimSpace(qp.editor.Text()) != waitsQuery {
		t.Fatal("the active panel is not an editor holding the query")
	}
}

// Tab stays with the Activity Monitor's tabs, so F6 is the pane key.
func TestWaitsKeys(t *testing.T) {
	_, am := newWaitsMonitor(t)
	for _, want := range []waitsFocus{waitsFocusEvents, waitsFocusSessions, waitsFocusCharts} {
		if !amKey(am, tcell.KeyF6) || am.waitsPane.Selected() != want {
			t.Fatalf("F6 selected pane %d, want %d", am.waitsPane.Selected(), want)
		}
	}
	if !amRune(am, 'p') || !am.act.paused {
		t.Error("P did not pause the collector")
	}
	if !amKey(am, tcell.KeyTab) || am.tab != amTabProcesses {
		t.Fatalf("Tab left the panel on tab %d, want Processes", am.tab)
	}
}

func TestWaitsMenuKeyKeepsTheFilter(t *testing.T) {
	_, am := newWaitsMonitor(t)
	clickWaitsEvent(t, am, waitsRead)
	if !am.HandleKey(tcell.NewEventKey(tcell.KeyRune, " ", tcell.ModCtrl)) || !am.waitsPane.events.OverlayActive() || am.waitsPane.selected != waitsRead {
		t.Fatalf("Ctrl+Space: menu %v, filter %s", am.waitsPane.events.OverlayActive(), am.waitsPane.selected)
	}
}

// The tab's Terminate Session asks about the selected process as it is now, and
// the read after the signal is the collector's.
func TestWaitsSignalsTheSelectedProcess(t *testing.T) {
	_, am := newWaitsMonitor(t)
	p := am.waitsPane
	p.sessions.SetSelectedRow(0)
	if items := p.sessions.OnMenuItems(); len(items) != 3 || items[0].Enabled() || items[0].Note != "no process" {
		t.Fatalf("menu without a connection = %+v", items)
	}
	conn, _ := newAMProcServer(t, []pgmo.Session{*waitsProc(71, waitsXact, 0)})
	am.feedConn = conn
	runner := &waitsRunner{}
	am.act.runner = runner
	items := p.sessions.OnMenuItems()
	if items[1].Label != "Terminate Session..." || items[1].Action == nil {
		t.Fatalf("menu = %+v", items)
	}
	p.signals.confirmSignal(71, procTerminate, waitsProc(71, waitsXact, 0), nil)
	if d := am.app.confirmDialog(); !d.Visible() || !strings.Contains(d.Message(), "Terminate process 71?") {
		t.Fatalf("confirmation = %q", d.Message())
	}
	p.signals.refresh()
	if runner.triggers != 1 {
		t.Errorf("%d samples asked for, want 1", runner.triggers)
	}
}

type waitsRunner struct {
	amRunner
	triggers int
}

func (r *waitsRunner) Trigger() { r.triggers++ }
func (r *waitsRunner) Stop()    {}

// The store keeps the counts for the ranking, never the statements.
func TestWaitsStatementsAreNotKept(t *testing.T) {
	_, am := newWaitsMonitor(t)
	if latest, _ := am.store.Latest(); latest.Processes != nil || len(latest.WaitEvents) != 2 {
		t.Error("the store keeps the processes, or lost the wait events")
	}
	am.Close()
	p := am.waitsPane
	if p.read.all != nil || p.view.all != nil || p.shown.sessions != nil || p.sessions.Data().Rows.Len() != 0 || p.stats != nil {
		t.Fatal("a closed monitor keeps the sessions' statements")
	}
}

// Both dividers follow the mouse through the redraw each motion brings.
func TestWaitsDividersDrag(t *testing.T) {
	_, am := newWaitsMonitor(t)
	p := am.waitsPane
	for name, g := range map[string]interface{ Bounds() core.Rect }{"events": p.events, "sessions": p.sessions} {
		top := g.Bounds().Y
		bar := top - 2 // the section title is between
		if name == "sessions" {
			bar = top - 3 // and the advice line
		}
		am.HandleMouse(tcell.NewEventMouse(20, bar, tcell.Button1, 0))
		for step := 1; step <= 3; step++ {
			amRender(am, 150, 50)
			am.HandleMouse(tcell.NewEventMouse(20, bar-step, tcell.Button1, 0))
		}
		am.HandleMouse(tcell.NewEventMouse(20, bar-3, tcell.ButtonNone, 0))
		amRender(am, 150, 50)
		if got := g.Bounds().Y; got != top-3 {
			t.Errorf("dragging the bar over %s up 3 rows moved it from %d to %d", name, top, got)
		}
	}
}

// The ranking that arrives while the grid is held may lack the event then
// clicked.
func TestWaitsFilterOnAnEventGoneFromTheHeldRanking(t *testing.T) {
	_, am := newWaitsMonitor(t)
	p := am.waitsPane
	b := p.events.Bounds()
	y := b.Y + 2 + waitsEventRow(t, p, waitsRead)
	am.HandleMouse(tcell.NewEventMouse(b.X+3, y, tcell.Button2, 0)) // opens the menu, and selects the event
	am.HandleMouse(tcell.NewEventMouse(b.X+3, y, tcell.ButtonNone, 0))
	p.selected = waitsAllEvents // as if chosen only after the ranking below
	am.store.Reset()
	am.applySample(waitsSample(2))
	if got := p.events.Status(); got != "2 wait event(s)"+waitsHeld {
		t.Fatalf("status = %q", got)
	}
	p.selectEvent(p.events.SelectedRow())
	p.HandleKey(tcell.NewEventKey(tcell.KeyEscape, "", 0))
	amRender(am, 150, 50)
	if got := p.events.Row(p.events.SelectedRow())[0]; got != waitsRead || p.selected != waitsRead || p.eventsDirty {
		t.Fatalf("the highlight is on %s, the filter on %s", got, p.selected)
	}
}

// The collector replaces the rows every few seconds: a scrolled grid stays.
func TestWaitsRefreshKeepsTheScroll(t *testing.T) {
	_, am := newWaitsMonitor(t)
	var many []*pgmo.Session
	for i := range 40 {
		many = append(many, waitsProc(i+1, "IPC: "+string(rune('A'+i)), 0))
	}
	am.applySample(waitsSample(2, many...))
	amRender(am, 150, 50)
	g := am.waitsPane.events
	am.HandleMouse(tcell.NewEventMouse(g.Bounds().X+3, g.Bounds().Y+3, tcell.WheelDown, 0))
	at := g.ScrollRow()
	am.applySample(waitsSample(4, many...))
	if at == 0 || g.ScrollRow() != at {
		t.Fatalf("a refresh scrolled the wait events from row %d to %d", at, g.ScrollRow())
	}
}

// Beside Object Explorer the advice is wider than the pane: it wraps.
func TestWaitsAdviceWrapsInANarrowPane(t *testing.T) {
	_, am := newWaitsMonitor(t)
	p := am.waitsPane
	clickWaitsEvent(t, am, waitsRead)
	am.SetBounds(0, 0, 70, 50)
	s := amRender(am, 70, 50)
	want := waitAdvice(waitsRead, nil)
	b := p.sessions.Bounds()
	var got []string
	for y := b.Y - p.adviceRows(70) + 1; y < b.Y; y++ {
		got = append(got, strings.TrimSpace(s[y]))
	}
	if text := strings.Join(got, " "); len(got) < 2 || text != want {
		t.Fatalf("the advice reads %q, want %q", text, want)
	}
}

// On an 80x24 terminal the panel is 20 rows high: both grids still show rows,
// and the status, all a short pane has, names the filter.
func TestWaitsShortPaneShowsRows(t *testing.T) {
	_, am := newWaitsMonitor(t)
	p := am.waitsPane
	am.app.cfg.MaxCellLength = config.DefaultMaxCellLength
	p.describe()
	for h := 20; h <= 50; h++ {
		am.SetBounds(0, 0, 58, h)
		screen := strings.Join(amRender(am, 58, h), "\n")
		for _, want := range []string{waitsAllEvents, waitsXact, "71"} {
			if !strings.Contains(screen, want) {
				t.Fatalf("%d rows high, no %q:\n%s", h, want, screen)
			}
		}
		if p.charts.Bounds().H < waitsChartMinRows {
			t.Fatalf("%d rows high, the charts have %d", h, p.charts.Bounds().H)
		}
	}
	// A bar the user moved stays where it was put.
	p.Focus(true)
	p.HandleKey(tcell.NewEventKey(tcell.KeyUp, "", tcell.ModCtrl))
	moved := p.split.Ratio()
	am.SetBounds(0, 0, 58, 24)
	amRender(am, 58, 24)
	if p.split.Ratio() != moved {
		t.Fatalf("a resize moved the bar from %v to %v", moved, p.split.Ratio())
	}
	p.events.SetSelectedRow(waitsEventRow(t, p, waitsRead))
	p.selectEvent(p.events.SelectedRow())
	if got := p.sessions.Status(); got != "1 working on "+waitsRead+" at 15:32:00" {
		t.Fatalf("status = %q", got)
	}
}

// The meaning and advice come from the lock texts, the server's descriptions
// (17+), then the type.
func TestWaitMeaningAndAdvice(t *testing.T) {
	descs := waitDescs{{"IO", "DataFileRead"}: "Waiting for a read from a relation data file."}
	for _, tc := range []struct{ name, label, meaning, advice string }{
		{"cpu", waitsCPU, "Running, or waiting for something not reported", "Top Queries"},
		{"lock", waitsXact, "Waiting for another transaction to end", "The Blocking tab"},
		{"described", waitsRead, "Waiting for a read from a relation data file", "slow storage"},
		{"type only", "IO: WalSync", "Waiting for an I/O operation to finish", "slow storage"},
		{"unknown", "Novel: Thing", "", "Nothing is known"},
	} {
		if got := waitMeaning(tc.label, descs); got != tc.meaning {
			t.Errorf("%s: meaning %q, want %q", tc.name, got, tc.meaning)
		}
		if got := waitAdvice(tc.label, descs); !strings.Contains(got, tc.advice) {
			t.Errorf("%s: advice %q lacks %q", tc.name, got, tc.advice)
		}
	}
}

// The tab reads the descriptions itself, once, where no grid tab has.
func TestWaitsReadsTheDescriptionsOnce(t *testing.T) {
	am := hostedActivityMonitor(t, 150, 50)
	conn, srv := newAMProcServer(t, nil)
	srv.waitEvents = [][]any{{"IO", "DataFileRead", "Waiting for a described read"}}
	am.feedConn = conn
	am.applySample(waitsSample(0, waitsProc(57, waitsRead, 0)))
	if am.waitDescsBusy {
		t.Error("a hidden Waits tab read the descriptions")
	}
	am.setTab(amTabWaits)
	drainUntil(t, am.app, func() bool { return am.waitDescsOf == conn.Server }, "the descriptions")
	p := am.waitsPane
	if row := p.events.Row(waitsEventRow(t, p, waitsRead)); row[len(row)-1] != "Waiting for a described read" {
		t.Errorf("row = %q", row)
	}
	am.applySample(waitsSample(2))
	if n := srv.descReads.Load(); n != 1 || am.waitDescsBusy {
		t.Errorf("%d reads, want 1", n)
	}
}
