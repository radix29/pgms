package tui

import (
	"fmt"
	"strconv"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/format"
	"github.com/radix29/tuikit/charts"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
	"github.com/radix29/tuikit/theme"
)

// top_queries_panel.go is pg_stat_statements as one panel: gossms's Query
// Store panel (query_store_panel.go at 1613e24866d7) ported, its seven
// reports one ranking here — the statements the extension counts, ordered by
// a selectable measure — over a chart, the ranking's grid, and the selected
// statement's every counter where gossms had its plans (pg_stat_statements
// keeps none). Show Plan EXPLAINs the normalised text (generic on 16+). This
// file is state, construction, layout and drawing; see
// top_queries_panel_toolbar.go, _load.go (the read and the details pane),
// _actions.go (Show Plan, Open, Reset) and _input.go.

// tqReadTimeout bounds one read or one EXPLAIN. pg_stat_statements rereads
// its query-text file on every call, which on a server keeping many long
// statements is the slow part.
const tqReadTimeout = 60 * time.Second

// tqOrder is one entry of the Order selector: pgmo's ranking, its label, and
// the value the chart plots for it.
type tqOrder struct {
	label string
	order pgmo.StatementOrder
	// value is what the ranking ranks by, as the chart's bar; unit names it.
	value func(*pgmo.StatementStats) float64
	unit  string
}

// tqOrders are the rankings the Order selector offers, pgmo's every
// StatementOrder. One table rather than parallel lists: a label that ranked
// by another measure is invisible in every unit test.
var tqOrders = []tqOrder{
	{"Total time", pgmo.StatementsByTotalTime,
		func(s *pgmo.StatementStats) float64 { return tqMillis(s.TotalExecTime + s.TotalPlanTime) }, "ms"},
	{"Mean time", pgmo.StatementsByMeanTime,
		func(s *pgmo.StatementStats) float64 { return tqMillis(s.MeanExecTime) }, "ms per call"},
	{"Calls", pgmo.StatementsByCalls,
		func(s *pgmo.StatementStats) float64 { return float64(s.Calls) }, "calls"},
	{"Rows", pgmo.StatementsByRows,
		func(s *pgmo.StatementStats) float64 { return float64(s.Rows) }, "rows"},
	{"Shared blocks", pgmo.StatementsBySharedBlocks,
		func(s *pgmo.StatementStats) float64 { return float64(s.SharedBlocksHit + s.SharedBlocksRead) }, "blocks hit or read"},
	{"Blocks read", pgmo.StatementsBySharedBlocksRead,
		func(s *pgmo.StatementStats) float64 { return float64(s.SharedBlocksRead) }, "blocks read"},
	{"Temp blocks", pgmo.StatementsByTempBlocks,
		func(s *pgmo.StatementStats) float64 { return float64(s.TempBlocksRead + s.TempBlocksWritten) }, "temp blocks"},
}

// tqTopCounts are the row caps the Top selector offers; tqDefaultTopIdx is
// 25, gossms's.
var tqTopCounts = []int{10, 25, 50, 100}

const tqDefaultTopIdx = 1

// tqFocus names which grid has the keyboard.
type tqFocus int

const (
	tqFocusReport tqFocus = iota
	tqFocusDetails
)

// TopQueriesPanel is pg_stat_statements read through one database — the one
// it was opened on, where the extension must be installed. The counters are
// the cluster's: the Database selector narrows them to that database or
// shows every database's.
//
// Reads go through the Object Explorer connection's pool for the database
// (pgmo's DatabaseRef), each a one-shot query bounded by tqReadTimeout, as
// gossms's panel read on its host connection.
type TopQueriesPanel struct {
	app    *App
	conn   *db.ServerConn
	dbName string

	rect   core.Rect
	active bool

	// What the toolbar selects: orderIdx and topIdx index tqOrders and
	// tqTopCounts; allDBs lists every database's statements; topLevel leaves
	// out those run inside a function.
	orderIdx int
	topIdx   int
	allDBs   bool
	topLevel bool

	// info is the extension's setup from the last read (nil before one, or
	// after a failed read); rows the ranking on screen, which the chart, the
	// details pane and the actions all address.
	info *pgmo.StatStatements
	rows []*pgmo.StatementStats

	grid    *controls.DataGrid
	details *controls.DataGrid
	// chartSplit divides the chart from the grids below; detailSplit the
	// ranking from the details pane below it, as gossms's planSplit.
	chartSplit  *layout.Splitter
	detailSplit *layout.Splitter

	// sel is the selector row, acts the action row; each collapses what does
	// not fit behind its own More.
	sel  controls.ToolRow
	acts controls.ToolRow

	selRect   core.Rect
	actRect   core.Rect
	chartRect core.Rect

	focus tqFocus

	// busy latches both toolbars while a read or a reset is out, released by
	// the callback the goroutine posts (hence safegoRepair).
	busy bool
	// read discards a superseded read and cancels it; plan does the same for
	// Show Plan's EXPLAIN, independent of it.
	read latest
	plan latest

	// barBuf is the chart's bar slice, reused across draws.
	barBuf []charts.Bar

	dragZone core.Gesture[tqDragZone]
}

// tqDragZone names the sub-region that owns the in-progress mouse gesture
// (gossms's qsDragZone).
type tqDragZone int

const (
	tqZoneChartSplit tqDragZone = iota
	tqZoneDetailSplit
	tqZoneGrid
	tqZoneDetails
	tqZoneToolbar
	// tqZoneUnclaimed is a press no sub-region wanted; it still owns the
	// gesture, so the repeats while the button is held land nowhere.
	tqZoneUnclaimed
)

// NewTopQueriesPanel creates the panel reading through dbName, listing every
// database's statements when allDBs. Nothing is read until Load runs.
func NewTopQueriesPanel(app *App, sc *db.ServerConn, dbName string, allDBs bool) *TopQueriesPanel {
	p := new(TopQueriesPanel{
		app:         app,
		conn:        sc,
		dbName:      dbName,
		topIdx:      tqDefaultTopIdx,
		allDBs:      allDBs,
		grid:        newTQGrid(app),
		details:     newTQGrid(app),
		chartSplit:  layout.NewStackSplitter("─── Statements ─── " + layout.ResizeHint),
		detailSplit: layout.NewStackSplitter("─── The selected statement ───"),
	})
	p.chartSplit.SetRatio(0.35)
	p.detailSplit.SetRatio(0.6)
	// The splitter bars are the next row down from both grids' last row.
	p.grid.SetFrameBottom(true)
	p.grid.SetRowNumbers(true)
	// A row change refills the details pane — never the ranking grid itself,
	// whose SetData from its own OnSelectRow would undo the move (the
	// redrawGrid rule).
	p.grid.OnSelectRow = func(int) { p.showDetails() }
	p.grid.OnShowValue = p.showValue
	p.buildTools()
	return p
}

// newTQGrid builds one of the panel's grids, flush in the panel frame
// (docs/ui-rules.md § Panels).
func newTQGrid(app *App) *controls.DataGrid {
	g := controls.NewDataGrid()
	g.SetCellCursor(true)
	g.SetFrameEdges(true, true)
	g.SetStatusStyle(theme.StyleGridStatus)
	g.SetAutoAlign(listAutoAlign)
	g.OnCopyRequest = app.copyWithStatus
	g.SetMaxCellWidth(app.cfg.MaxCellLength + 2)
	return g
}

// showValue is the ranking grid's Show Value: the Query column opens the
// statement as pg_stat_statements holds it, highlighted in a panel of its
// own, not the cell, which is flattened onto one line — where a "-- comment"
// would swallow the rest (gossms's QueryStorePanel.showValue). Every other
// cell is left to the grid's popup.
func (p *TopQueriesPanel) showValue(_ int, column, _ string) bool {
	st := p.selected()
	if column != tqQueryColumn || st == nil || st.Query == "" {
		return false
	}
	return p.app.openValuePanel("Query "+strconv.FormatInt(st.QueryID, 10), format.LangSQL, st.Query)
}

// order is the ranking selected.
func (p *TopQueriesPanel) order() tqOrder { return tqOrders[p.orderIdx] }

// Title returns the panel's tab title (Panel interface).
func (p *TopQueriesPanel) Title() string { return "Top Queries — " + p.dbName }

// SetActive marks this panel focused (Activatable interface).
func (p *TopQueriesPanel) SetActive(v bool) {
	p.active = v
	p.applyFocus()
	p.chartSplit.Focus(v)
	p.detailSplit.Focus(v)
}

// applyFocus keeps both grids' focus flags in step so only one draws a
// cursor.
func (p *TopQueriesPanel) applyFocus() {
	p.grid.Focus(p.active && p.focus == tqFocusReport)
	p.details.Focus(p.active && p.focus == tqFocusDetails)
}

// Close cancels any read or EXPLAIN still out (layout.Disposable); the
// connection is Object Explorer's.
func (p *TopQueriesPanel) Close() {
	p.read.Cancel()
	p.plan.Cancel()
}

// SetBounds positions the panel: the two toolbar rows, then the chart and
// the two grids either side of the splitters.
func (p *TopQueriesPanel) SetBounds(x, y, w, h int) {
	p.rect = core.Rect{X: x, Y: y, W: w, H: h}
	p.selRect, p.actRect = core.Rect{}, core.Rect{}
	if h >= 1 {
		p.selRect = core.Rect{X: x, Y: y, W: w, H: 1}
	}
	if h >= 2 {
		p.actRect = core.Rect{X: x, Y: y + 1, W: w, H: 1}
	}
	p.layoutToolRows()
	p.chartSplit.SetBounds(x, y+2, w, h-2)
	p.layoutChildren()
}

// layoutToolRows places both toolbar rows, collapsing what does not fit
// into each row's More.
func (p *TopQueriesPanel) layoutToolRows() {
	p.sel.Layout(p.selRect, "")
	p.acts.Layout(p.actRect, "")
}

// layoutChildren gives the chart and the grids their shares of the area
// below the toolbars, on every resize and splitter drag.
func (p *TopQueriesPanel) layoutChildren() {
	p.chartRect = p.chartSplit.FirstRect()
	lower := p.chartSplit.SecondRect()
	p.detailSplit.SetBounds(lower.X, lower.Y, lower.W, lower.H)
	g, d := p.detailSplit.FirstRect(), p.detailSplit.SecondRect()
	p.grid.SetBounds(g.X, g.Y, g.W, g.H)
	p.details.SetBounds(d.X, d.Y, d.W, d.H)
}

// Draw renders the panel (Panel interface).
func (p *TopQueriesPanel) Draw(s tcell.Screen) {
	// Every selector is labelled with what it points at, so the rows are laid
	// out again before each draw (gossms's QueryStorePanel.Draw).
	p.refreshToolLabels()
	p.layoutToolRows()
	p.sel.Draw(s, p.selRect, nil, p.busy)
	p.acts.Draw(s, p.actRect, nil, p.busy)
	p.drawChart(s)
	p.chartSplit.Draw(s)
	p.detailSplit.Draw(s)
	p.grid.Draw(s)
	p.details.Draw(s)
	// Last, over both grids: a cell menu or value popup is drawn outside the
	// grid's own rect.
	p.grid.DrawOverlay(s)
	p.details.DrawOverlay(s)
}

// drawChart plots the ranking, tallest first as read. Bars beyond the
// pane's height are dropped by BarChart itself.
func (p *TopQueriesPanel) drawChart(s tcell.Screen) {
	r := p.chartRect
	if r.W <= 0 || r.H <= 0 {
		return
	}
	pal := theme.Active()
	core.FillRect(s, r, ' ', theme.StylePanel())
	p.barBuf = tqBars(p.barBuf, p.rows, p.order(), pal.ChartCyan)
	if len(p.barBuf) == 0 {
		core.DrawTextClipped(s, r.X+1, r.Y, r.W-2, theme.StylePanel().Foreground(pal.TextDim),
			"Nothing to plot")
		return
	}
	core.DrawTextClipped(s, r.X+1, r.Y, r.W-2, theme.StyleChartAxis(),
		"Top statements by "+lowerFirst(p.order().label)+" — "+p.order().unit)
	charts.BarChart{Bars: p.barBuf, ShowValues: true}.Draw(s, core.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 1})
}

// tqBarLabelWidth caps a bar's label: its rank and the statement's start.
const tqBarLabelWidth = 28

// tqBars renders rows as chart bars under order, dropping the ones with
// nothing to plot (a zero bar still takes a chart row). buf is reused.
func tqBars(buf []charts.Bar, rows []*pgmo.StatementStats, o tqOrder, color tcell.Color) []charts.Bar {
	out := buf[:0]
	for i, st := range rows {
		v := o.value(st)
		if v <= 0 {
			continue
		}
		rank := strconv.Itoa(i + 1)
		out = append(out, charts.Bar{
			Label: core.Truncate(rank+" "+tqQueryCell(st), tqBarLabelWidth),
			Short: rank,
			Value: v,
			Color: color,
		})
	}
	return out
}

// tqMillis is d in milliseconds, pg_stat_statements' own unit.
func tqMillis(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

// tqMs formats d as milliseconds with two decimals, the grid's time unit.
func tqMs(d time.Duration) string { return strconv.FormatFloat(tqMillis(d), 'f', 2, 64) }

// tqCount formats a counter with thousands separators.
func tqCount(n int64) string { return core.FormatThousands(n) }

// lowerFirst lowercases s's first letter, for a label inside a sentence.
func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return string(s[0]|0x20) + s[1:]
}

// tqQueryID is a statement's query id, or a dash where the server withheld
// it.
func tqQueryID(st *pgmo.StatementStats) string {
	if st.DetailsHidden {
		return "—"
	}
	return strconv.FormatInt(st.QueryID, 10)
}

// tqHiddenText stands for a statement whose text the server withheld.
const tqHiddenText = "(another role's statement: needs that role's privileges or pg_read_all_stats)"

// tqQueryCell is the statement on one line, or what stands for it.
func tqQueryCell(st *pgmo.StatementStats) string {
	if st.DetailsHidden {
		return tqHiddenText
	}
	return oneLine(st.Query)
}

// tqScope names whose statements the ranking lists.
func (p *TopQueriesPanel) tqScope() string {
	if p.allDBs {
		return "every database"
	}
	return fmt.Sprintf("database %s", p.dbName)
}
