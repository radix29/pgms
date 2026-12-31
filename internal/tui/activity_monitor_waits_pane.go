package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/activity"
	"github.com/radix29/pgms/internal/format"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/tuikit/charts"
	"github.com/radix29/tuikit/containers"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
	"github.com/radix29/tuikit/theme"
)

// waitsFocus names the Waits tab's panes, in F6 order.
type waitsFocus int

const (
	waitsFocusCharts waitsFocus = iota
	waitsFocusEvents
	waitsFocusSessions
	waitsFocusCount
)

// waitsAllEvents is the wait-event grid's total row: no filter on the sessions.
const waitsAllEvents = "(All)"

// waitsRatioCol is the wait-event grid's sessions now as a multiple of their
// average.
const waitsRatioCol = "now/avg"

// waitEventColumns are the ranking's columns, all figures counts of sessions.
var waitEventColumns = []string{"wait event", "now", "avg", "% total", waitsRatioCol, "% samples", "what it means"}

// waitSessionColumns are the working sessions' columns, pg_stat_activity's
// names as on Processes.
var waitSessionColumns = []string{colPID, colWaitType, colWaitEvent, colBlockedBy, colQueryAge, colXactAge,
	colDatabase, colRole, colApplication, colBackendType, colQuery}

// amWaitsPane is the Waits tab (gossms 782af898): the chart canvas over the
// ranked wait events over the sessions working now. The highlighted wait event
// filters the sessions; choosing it again goes back to the total row, which
// filters nothing.
//
// Both grids refresh on a timer, which would close an open menu or hover and
// drop a selection being copied, so a grid in use keeps its rows until it is let
// go (held, sync).
type amWaitsPane struct {
	*containers.ReportRegions[waitsFocus]
	am       *ActivityMonitor
	signals  *processSignaller
	charts   *amWaitsCharts
	events   *controls.DataGrid
	sessions *controls.DataGrid

	// selected is the filtering wait event, waitsAllEvents for none. Kept by
	// name: the ranking moves under the highlight as samples arrive.
	selected string
	// stats and all are the newest ranking, over samples samples spanning span;
	// read is the newest sample's processes. The dirty flags say a grid does not
	// show its own yet. view is the reading the session grid shows, older than
	// read while it is held, and shown the grid's rows of it.
	stats                      []*waitEventStat
	all                        *waitEventStat
	samples                    int
	span                       string
	read, view                 waitsReading
	eventsDirty, sessionsDirty bool
	shown                      procRows

	// split is the bar under the charts, and autoRatio where SetBounds last put
	// it: at another ratio the user has moved it.
	split     *layout.Splitter
	autoRatio float64

	// chartEvents are the wait events the top-events chart plots, by colour
	// (topWaitSeries).
	chartEvents [waitTopEvents]string
}

// waitsReading is one sample's processes, and those of them working.
type waitsReading struct {
	at           time.Time
	all, working []*pgmo.Session
}

func newAMWaitsPane(am *ActivityMonitor) *amWaitsPane {
	p := &amWaitsPane{am: am, selected: waitsAllEvents,
		charts: &amWaitsCharts{ChartCanvas: am.canvasFor(amTabWaits)}}
	p.signals = am.newDashboardSignaller()
	p.events, p.sessions = am.newLiveGrid(), am.newLiveGrid()
	p.events.SetRowSelect(true)
	p.events.OnSelectRow = p.selectEvent
	p.events.OnSelectedRowClick = func(int) { p.clearFilter() }
	p.sessions.OnMenuItems = func() []controls.MenuItem { return p.signals.menuItems(p.selectedProcess()) }

	p.split = layout.NewStackSplitter("")
	chartNode := &containers.ReportNode{Child: p.charts}
	eventNode := &containers.ReportNode{Child: p.events, Title: p.eventsTitle, Compact: true, TitleMinRows: 6}
	sessionNode := &containers.ReportNode{Child: p.sessions}
	p.ReportRegions = containers.NewReportRegions(&containers.ReportNode{
		Splitter: p.split, First: chartNode,
		Second: &containers.ReportNode{
			Splitter: layout.NewStackSplitter(""), First: eventNode,
			Second: &containers.ReportNode{
				Measure: p.adviceRows, MinRows: 2, MaxShare: 0.4, ShowAbove: 6,
				First:  &containers.ReportNode{Title: p.sessionsTitle, TitleMinRows: 2, Paint: p.drawAdvice},
				Second: sessionNode,
			},
		},
	},
		containers.ReportStop[waitsFocus]{ID: waitsFocusCharts, Node: chartNode},
		containers.ReportStop[waitsFocus]{ID: waitsFocusEvents, Node: eventNode},
		containers.ReportStop[waitsFocus]{ID: waitsFocusSessions, Node: sessionNode})
	return p
}

// waitsChartRatio is the charts' share of the tab: the first chart row whole on a
// 50-row terminal.
const waitsChartRatio = 0.42

// waitsGridRows is the height both grids and the bar between them get before the
// charts take their share, and waitsChartMinRows what stays for the charts.
const (
	waitsGridRows     = 14
	waitsChartMinRows = 4
)

// SetBounds places the bar under the charts until the user moves it. By share
// alone the grids had no room for a row on an 80x24 terminal, only headers and
// status; the charts scroll.
func (p *amWaitsPane) SetBounds(x, y, w, h int) {
	if h > 0 && (p.autoRatio == 0 || p.split.Ratio() == p.autoRatio) {
		ratio := waitsChartRatio
		if at := max(waitsChartMinRows, h-waitsGridRows-1); at < int(float64(h)*ratio) {
			ratio = (float64(at) + 0.5) / float64(h) // the cell's middle, as a drag sets it
		}
		p.split.SetRatio(ratio)
		p.autoRatio = p.split.Ratio()
	}
	p.ReportRegions.SetBounds(x, y, w, h)
}

// newLiveGrid builds a grid the collector refreshes, with the grid tabs'
// behaviour (amProcTab.newGrid): cell cursor, hover, clipboard, and a query
// opening in its own SQL editor.
func (am *ActivityMonitor) newLiveGrid() *controls.DataGrid {
	g := controls.NewDataGrid()
	g.SetCellCursor(true)
	g.SetCellTooltips(true)
	g.SetFrameEdges(true, true)
	g.SetFrameBottom(true)
	g.SetStatusStyle(theme.StyleGridStatus)
	g.OnCopyRequest = am.app.copyWithStatus
	g.OnShowValue = func(_ int, column, value string) bool {
		if column == colQuery && strings.TrimSpace(value) != "" {
			return am.app.openValuePanel(column, format.LangSQL, value)
		}
		return am.app.openCellValuePanel(query.KindText, column, value)
	}
	return g
}

// HandleKey keeps Tab for the Activity Monitor's tabs, as on its other pages,
// moves between the panes with F6, and lets Enter or Space drop the filter as a
// second click does.
func (p *amWaitsPane) HandleKey(ev *tcell.EventKey) bool {
	if !p.OverlayActive() {
		if core.TabDirection(ev) != 0 {
			return false
		}
		if ev.Key() == tcell.KeyF6 {
			p.Select((p.Selected() + 1) % waitsFocusCount)
			return true
		}
		if p.Selected() == waitsFocusEvents && (ev.Key() == tcell.KeyEnter || core.EvRune(ev) == ' ') &&
			!core.IsContextMenuKey(ev) { // Ctrl+Space opens the grid's menu
			p.clearFilter()
			return true
		}
	}
	return p.ReportRegions.HandleKey(ev)
}

// release drops the readings, which hold statement texts.
func (p *amWaitsPane) release() {
	p.stats, p.all, p.shown = nil, nil, procRows{}
	p.read, p.view = waitsReading{}, waitsReading{}
	p.eventsDirty, p.sessionsDirty = false, false
	p.events.SetView(controls.GridData{})
	p.sessions.SetView(controls.GridData{})
}

// Focus passes on losing the focus once. The tab group repeats it on every draw
// of an unfocused panel, and each time would close the hover being read.
func (p *amWaitsPane) Focus(on bool) {
	if on || p.Focused() {
		p.ReportRegions.Focus(on)
	}
}

// DrawContent installs what arrived while a grid was held, then draws.
func (p *amWaitsPane) DrawContent(s tcell.Screen) {
	p.sync()
	p.ReportRegions.DrawContent(s)
}

// setEvents takes the newest ranking, over samples samples spanning span.
func (p *amWaitsPane) setEvents(stats []*waitEventStat, all *waitEventStat, samples int, span string) {
	p.stats, p.all, p.samples, p.span, p.eventsDirty = stats, all, samples, span, true
	p.sync()
}

// setSessions takes a sample's processes, longest-running query first.
func (p *amWaitsPane) setSessions(s activity.Sample) {
	working := activity.Working(s.Processes)
	slices.SortStableFunc(working, func(a, b *pgmo.Session) int {
		if a.QueryStart.IsZero() != b.QueryStart.IsZero() {
			if a.QueryStart.IsZero() {
				return 1
			}
			return -1
		}
		return cmp.Or(a.QueryStart.Compare(b.QueryStart), cmp.Compare(a.PID, b.PID))
	})
	p.read, p.sessionsDirty = waitsReading{at: s.At, all: s.Processes, working: working}, true
	p.sync()
}

// describe shows the wait events' descriptions once they are read.
func (p *amWaitsPane) describe() {
	p.eventsDirty = p.all != nil
	p.sessionsDirty = !p.read.at.IsZero()
	p.sync()
}

// rankEvents is the ranking's rows under the total. A selected event gone from
// the samples stays, rather than leave the filter without its row; so it is
// ranked when shown, by the selection of that moment.
func (p *amWaitsPane) rankEvents() [][]string {
	stats := p.stats
	if p.selected != waitsAllEvents &&
		!slices.ContainsFunc(stats, func(st *waitEventStat) bool { return st.name == p.selected }) {
		stats = append(slices.Clone(stats), &waitEventStat{name: p.selected})
	}
	rows := [][]string{p.all.row("Every working session, idle ones left out", p.all.sessions, p.samples)}
	for _, st := range stats {
		rows = append(rows, st.row(waitMeaning(st.name, p.am.waitDescs), p.all.sessions, p.samples))
	}
	return rows
}

// held reports whether replacing g's rows would take something from the user: a
// menu, a hover, a drag, or a selection of several cells.
func (p *amWaitsPane) held(g *controls.DataGrid) bool {
	_, c0, _, c1 := g.SelectionBounds()
	return p.InteractionBusy() || g.CellTooltipShown() || g.SelectedRowCount() > 1 ||
		(g == p.sessions && c0 != c1) // the events grid always selects a row whole
}

// sync shows the newest readings in the grids that are not held.
func (p *amWaitsPane) sync() {
	if p.eventsDirty && !p.held(p.events) {
		p.showEvents()
	}
	if p.sessionsDirty && !p.held(p.sessions) {
		p.showSessions()
	}
	p.events.SetStatus(p.eventsStatus())
	p.sessions.SetStatus(p.sessionsStatus())
}

func (p *amWaitsPane) showEvents() {
	set := newRows(waitEventColumns, waitEventColumns[1:len(waitEventColumns)-1]...)
	rows := p.rankEvents()
	set.set.Rows = rows
	p.events.SetMaxCellWidth(p.am.app.cfg.MaxCellLength + 2)
	p.events.SetView(controls.GridData{
		Columns: waitEventColumns, Rows: set.set, RowKey: func(i int) any { return rows[i][0] },
		Sortable: true, FillLastColumn: true, Compare: waitEventCompare,
	})
	p.events.SetColumnAlignments(set.aligns)
	p.eventsDirty = false
}

// selectEvent filters the working sessions to the wait event on row.
func (p *amWaitsPane) selectEvent(row int) {
	cells := p.events.Row(row)
	if len(cells) == 0 || cells[0] == p.selected {
		return
	}
	p.selected = cells[0]
	p.showSessions()
	p.sessions.SetStatus(p.sessionsStatus())
}

// clearFilter highlights the total row, which filters nothing.
func (p *amWaitsPane) clearFilter() {
	if p.selected == waitsAllEvents {
		return
	}
	for i := range p.events.Data().Rows.Len() {
		if p.events.Row(i)[0] == waitsAllEvents {
			p.events.SetSelectedRow(i)
			p.selectEvent(i)
			return
		}
	}
}

// showSessions puts the newest reading's sessions on the selected event in the
// grid, each wait's hint on its wait_event cell.
func (p *amWaitsPane) showSessions() {
	p.view = p.read
	at := readTime(p.view.all, p.view.at)
	r := newRows(waitSessionColumns, colPID, colQueryAge, colXactAge)
	for _, s := range p.view.working {
		if p.selected == waitsAllEvents || activity.WaitEventOf(s).Label() == p.selected {
			r.addRow(waitSessionRow(s, at), s, s.PID)
		}
	}
	p.shown = r
	p.sessions.SetMaxCellWidth(p.am.app.cfg.MaxCellLength + 2)
	p.sessions.SetView(controls.GridData{
		Columns: waitSessionColumns, Rows: sessionWaitHints(r, p.view.all, p.am.waitDescs),
		Sortable: true, FillLastColumn: true, Compare: waitSessionCompare,
		RowKey: func(i int) any { return r.pids[i] },
	})
	p.sessions.SetColumnAlignments(r.aligns)
	p.sessionsDirty = false
}

// waitSessionRow is s in waitSessionColumns, "" for a NULL.
func waitSessionRow(s *pgmo.Session, at time.Time) []string {
	return []string{strconv.Itoa(s.PID), s.WaitEventType, s.WaitEvent, pidList(s.BlockedBy),
		age(at, s.QueryStart), age(at, s.XactStart), s.Database, s.Role, s.ApplicationName, s.BackendType,
		strings.TrimSpace(s.Query)}
}

// selectedProcess is the process of the session grid's sole selected row.
func (p *amWaitsPane) selectedProcess() (int, *pgmo.Session, bool) {
	rows := p.sessions.SelectedRows()
	if len(rows) != 1 {
		return 0, nil, false
	}
	i := p.sessions.SourceRow(rows[0])
	if i < 0 || i >= len(p.shown.pids) {
		return 0, nil, false
	}
	return p.shown.pids[i], p.shown.sessions[i], true
}

// waitEventCompare orders the now/avg column, whose "10.0x" is no number to the
// grid's own order.
func waitEventCompare(col int) func(a, b string) int {
	if waitEventColumns[col] != waitsRatioCol {
		return nil
	}
	ratio := func(s string) float64 {
		v, _ := strconv.ParseFloat(strings.TrimSuffix(s, "x"), 64)
		return v
	}
	return func(a, b string) int { return cmp.Compare(ratio(a), ratio(b)) }
}

// waitSessionCompare orders the ages (age's "[Nd ]hh:mm:ss"): the longer text is
// the longer time, and of one length they compare as text.
func waitSessionCompare(col int) func(a, b string) int {
	if c := waitSessionColumns[col]; c != colQueryAge && c != colXactAge {
		return nil
	}
	return func(a, b string) int { return cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b)) }
}

// waitsHeld is what a grid's status adds while newer rows wait for it.
const waitsHeld = " (held while in use)"

func (p *amWaitsPane) eventsStatus() string {
	if p.all == nil {
		return ""
	}
	status := fmt.Sprintf("%d wait event(s)", max(p.events.Data().Rows.Len()-1, 0))
	if p.eventsDirty {
		status += waitsHeld
	}
	return status
}

// sessionsStatus is the session grid's status: how many work and when that was
// read. A failed read is the collector's, reported above the tabs' content.
func (p *amWaitsPane) sessionsStatus() string {
	if p.view.at.IsZero() {
		return "Not read yet"
	}
	status := fmt.Sprintf("%d working", len(p.shown.pids))
	if len(p.shown.pids) == 0 {
		status = "No session is working"
	}
	// Also with rows: a short pane has no title to say they are filtered.
	if p.selected != waitsAllEvents {
		status += " on " + p.selected
	}
	status += " at " + p.view.at.Format("15:04:05")
	if p.sessionsDirty {
		status += waitsHeld
	}
	return status
}

func (p *amWaitsPane) eventsTitle() string {
	const title = "TOP WAIT EVENTS BY SESSIONS SAMPLED"
	if p.samples < 2 {
		return title
	}
	return fmt.Sprintf("%s - LAST %s, %d SAMPLES", title, strings.ToUpper(p.span), p.samples)
}

func (p *amWaitsPane) sessionsTitle() string {
	if p.selected == waitsAllEvents {
		return "WORKING NOW"
	}
	return fmt.Sprintf("WORKING NOW - %s (%d of %d)", p.selected, len(p.shown.pids), len(p.view.working))
}

// advice says what the selected wait event means and what to look at.
func (p *amWaitsPane) advice() string {
	if p.selected == waitsAllEvents {
		return "Select a wait event above to see only its sessions and what it means; click it again to see them all."
	}
	return waitAdvice(p.selected, p.am.waitDescs)
}

// adviceRows is the height of the sessions' title and the advice under it,
// wrapped: beside Object Explorer it is wider than the pane.
func (p *amWaitsPane) adviceRows(width int) int {
	return 1 + len(core.WrapParagraphs(p.advice(), width-2))
}

func (p *amWaitsPane) drawAdvice(s tcell.Screen, r core.Rect) {
	core.FillRect(s, r, ' ', theme.StylePanel())
	for i, line := range core.WrapParagraphsLimit(p.advice(), r.W-2, r.H) {
		core.DrawTextClipped(s, r.X+1, r.Y+i, r.W-2, theme.StylePanel(), line)
	}
}

// amWaitsCharts makes the chart canvas a focus stop beside the grids.
type amWaitsCharts struct {
	*charts.ChartCanvas[amCanvasKey]
	focused bool
}

func (c *amWaitsCharts) Focus(v bool)  { c.focused = v }
func (c *amWaitsCharts) Focused() bool { return c.focused }
