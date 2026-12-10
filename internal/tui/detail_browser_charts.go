package tui

import (
	"fmt"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/tuikit/charts"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/theme"
)

// detail_browser_charts.go is the chart strip under a database's record in
// Object Explorer Details (P8.4c2), gossms's detail_browser_charts.go at
// 765e0891e2a3 with PostgreSQL's two bars: SPACE BY KIND
// (pgmo.Database.SpaceByKind) and ROWS (pgmo.Database.TupleCounts) in place
// of SQL Server's data-file and log-file usage.

// detailChart is one composition bar shown under the detail grid: a title
// and the series it stacks. A node type whose loader produces none — every
// one but NodeDatabase today — leaves the grid the whole panel.
type detailChart struct {
	Title  string
	Series []charts.Series

	// Format renders one segment's value for the tooltip. The bar's legend
	// has room for the names only, so the figures exist nowhere else on
	// screen. nil formats with charts.FormatValue.
	Format func(float64) string
}

// detailTooltip is the readout a click on a chart pins: every segment of one
// bar, named, coloured and valued.
//
// Nothing moves under it — the strip is drawn at a fixed place from data that
// only a refetch replaces — so the rows are read once, at the click, and the
// pin is dropped outright by anything that could stale them (setCharts) or
// move them (layout).
type detailTooltip struct {
	title string
	rows  []charts.ReadoutRow
	// x and y are the screen position of the click, which the box is placed
	// against.
	x, y int
}

// Chart-strip geometry. The strip is a section bar like a dashboard's, then
// one row of panels: a heading, the bar itself, and two rows of legend,
// which is what a four-segment legend needs at the width half a detail
// panel gives it.
const (
	detailChartSectionH = charts.SectionBarHeight
	detailChartTitleH   = charts.PanelTitleHeight
	detailChartBarH     = 2
	detailChartLegendH  = 2
	detailChartsH       = detailChartSectionH + detailChartTitleH + detailChartBarH + detailChartLegendH

	// detailChartMinGridH is how many rows the grid keeps for itself — a
	// header and a few rows. Below that the strip is dropped entirely: the
	// properties are what the panel is for, and a chart that squeezes them
	// to one row costs more than it shows.
	detailChartMinGridH = 6

	// detailChartMinPanelW is the narrowest a single chart panel is worth
	// drawing at. Two of them below this share the strip's width only by
	// making both unreadable, so the second is dropped instead.
	detailChartMinPanelW = 24

	detailChartGutter = 1
)

// detailChartSection is the strip's section bar title.
const detailChartSection = "DATABASE USAGE"

// chartsRect is the bottom strip of the panel the charts occupy, or the zero
// Rect when there are none or the panel is too small to give them room
// without crowding the grid out. layout() is the only caller: the grid's
// bounds and this rect are two halves of one split and must not be able to
// disagree.
func (db *DetailBrowser) chartsRect() core.Rect {
	if len(db.charts) == 0 {
		return core.Rect{}
	}
	body := db.bodyRect()
	if body.H < detailChartsH+detailChartMinGridH || body.W < detailChartMinPanelW {
		return core.Rect{}
	}
	return core.Rect{X: body.X, Y: body.Bottom() - detailChartsH, W: body.W, H: detailChartsH}
}

// layout splits the panel between the title bar, the grid and the chart
// strip. Called by SetBounds and by setCharts, since whether there is a
// strip at all is what decides the grid's height.
func (db *DetailBrowser) layout() {
	// The pin is anchored to the spot clicked, and both callers move the
	// charts out from under it: a resize, and setCharts replacing the
	// numbers it reports.
	db.tooltip = nil
	body := db.bodyRect()
	if db.objectPane != nil {
		db.objectPane.layout(body)
		return
	}
	strip := db.chartsRect()
	if !strip.IsZero() {
		body.H -= strip.H
	}
	// The frame's bottom is the next row down unless the chart strip, which
	// opens with a text section bar, is.
	db.grid.SetFrameBottom(strip.IsZero())
	db.grid.SetBounds(body.X, body.Y, body.W, body.H)
}

// bodyRect is the panel under its title bar, or the whole of an embedded
// one, which has none; never negative.
func (db *DetailBrowser) bodyRect() core.Rect {
	r := db.rect
	if !db.embedded {
		r.Y++
		r.H--
	}
	r.W, r.H = max(r.W, 0), max(r.H, 0)
	return r
}

// pinChartTooltip is the readout for a click at (mx, my), or nil when the
// click missed every chart panel. The whole panel answers, not just the bar:
// the segments of a composition bar are as small as one column each, and a
// click that lands on the wrong side of a boundary would open nothing at
// all.
func (db *DetailBrowser) pinChartTooltip(mx, my int) *detailTooltip {
	r := db.chartsRect()
	if r.IsZero() {
		return nil
	}
	_, panels := detailChartPanels(r, len(db.charts))
	for i, panel := range panels {
		if !panel.Contains(mx, my) {
			continue
		}
		return &detailTooltip{title: db.charts[i].Title, rows: db.charts[i].tooltipRows(), x: mx, y: my}
	}
	return nil
}

// tooltipRows is one row per segment, in the order the bar stacks them, each
// carrying the segment's own value and its share of the bar — the share is
// what the bar shows and the value is what it cannot.
//
// Segments the bar drops are dropped here too: StackedBar plots only
// positive values, and a row for one it never drew names a colour that is
// not in the picture.
func (c detailChart) tooltipRows() []charts.ReadoutRow {
	format := c.Format
	if format == nil {
		format = charts.FormatValue
	}
	total := 0.0
	for _, ser := range c.Series {
		if v := ser.At(0); v > 0 {
			total += v
		}
	}
	rows := make([]charts.ReadoutRow, 0, len(c.Series))
	for _, ser := range c.Series {
		v := ser.At(0)
		if v <= 0 {
			continue
		}
		value := format(v)
		if total > 0 {
			value = fmt.Sprintf("%s  %.1f%%", value, v/total*100)
		}
		rows = append(rows, charts.ReadoutRow{Label: ser.Label, Value: value, Color: ser.Color})
	}
	return rows
}

// drawChartTooltip renders the pinned readout over the strip. The whole
// panel is the placement view, not the strip: the box is taller than the
// rows the strip has and belongs over the grid above it.
func (db *DetailBrowser) drawChartTooltip(s tcell.Screen) {
	if db.tooltip == nil {
		return
	}
	w, h := charts.ReadoutSize(db.tooltip.title, db.tooltip.rows)
	if w > db.rect.W || h > db.rect.H {
		return // no room to show it honestly
	}
	charts.DrawReadout(s, charts.PlaceReadout(w, h, db.tooltip.x, db.tooltip.y, db.rect, -1),
		db.tooltip.title, db.tooltip.rows)
}

// drawCharts renders the chart strip. Two panels share the width side by
// side; a strip too narrow for both draws only the first, the space — the
// half a database's record is normally read for.
func (db *DetailBrowser) drawCharts(s tcell.Screen) {
	r := db.chartsRect()
	if r.IsZero() {
		return
	}
	charts.DrawSectionBar(s, core.Rect{X: r.X, Y: r.Y, W: r.W, H: detailChartSectionH}, detailChartSection, nil)

	body, panels := detailChartPanels(r, len(db.charts))
	// The panel ground first: the gutter and the bars' margins are never
	// drawn, and would otherwise show the screen's ground.
	core.FillRect(s, body, ' ', theme.StylePanel())
	for i, panel := range panels {
		c := db.charts[i]
		charts.StackedBar{
			Series:     c.Series,
			Rows:       detailChartBarH,
			LegendRows: detailChartLegendH,
			ShowTotal:  true,
		}.Draw(s, charts.DrawPanelTitle(s, panel, c.Title))
	}
}

// detailChartPanels is the chart strip r's geometry below its section bar:
// the body, and the body divided between n charts side by side, dropping the
// ones that would not fit rather than shrinking every panel below what its
// legend can be read at. Drawing and the click hit-test (pinChartTooltip)
// both take it from here, so a click always lands on the panel drawn under
// it.
func detailChartPanels(r core.Rect, n int) (body core.Rect, panels []core.Rect) {
	body = core.Rect{X: r.X, Y: r.Y + detailChartSectionH, W: r.W, H: r.H - detailChartSectionH}
	return body, core.SplitColumns(body, n, detailChartGutter, detailChartMinPanelW)
}

// chartColors are the theme's chart colours, resolved at the call so a theme
// switch reaches the next chart built (gossms's, in its
// activity_monitor_history.go; it moves there with the Activity Monitor).
func chartColors() (cyan, green, yellow, blue, red, purple, neutral tcell.Color) {
	p := theme.Active()
	return p.ChartCyan, p.ChartGreen, p.ChartYellow, p.ChartBlue, p.ChartRed, p.ChartPurple, p.ChartNeutral
}

// mib is a byte count in MiB, the unit the space bar plots: its total is
// drawn by charts.FormatValue, whose K/M/G are decimal, so bytes would read
// "24.8M" beside a tooltip's "23.7 MB".
const mib = 1 << 20

// formatMiB renders a MiB figure as core.FormatBytes renders its bytes, for
// the space bar's tooltip.
func formatMiB(v float64) string { return core.FormatBytes(int64(v*mib + 0.5)) }

// formatCount renders a row count with its thousands grouped.
func formatCount(v float64) string { return core.FormatThousands(int64(v + 0.5)) }

// databaseCharts are a database record's two bars: its size split by what
// holds it, and its tables' live rows against the dead ones VACUUM has yet
// to reclaim. A bar whose read failed is left out (nil sp or rows); the
// strip shows what answered.
func databaseCharts(sp *pgmo.DatabaseSpace, rows *pgmo.TupleCounts) []detailChart {
	cyan, green, _, blue, red, purple, neutral := chartColors()
	var cs []detailChart
	if sp != nil {
		in := func(b int64) []float64 { return []float64{float64(b) / mib} }
		cs = append(cs, detailChart{Title: "SPACE BY KIND (MB)", Format: formatMiB, Series: []charts.Series{
			{Label: "Tables", Short: "Tbl", Color: blue, Values: in(sp.Tables)},
			{Label: "Indexes", Short: "Idx", Color: purple, Values: in(sp.Indexes)},
			{Label: "TOAST", Short: "Tst", Color: cyan, Values: in(sp.TOAST)},
			{Label: "Other", Short: "Oth", Color: neutral, Values: in(sp.Other())},
		}})
	}
	if rows != nil {
		cs = append(cs, detailChart{Title: "ROWS", Format: formatCount, Series: []charts.Series{
			{Label: "Live", Color: green, Values: []float64{float64(rows.Live)}},
			{Label: "Dead", Color: red, Values: []float64{float64(rows.Dead)}},
		}})
	}
	return cs
}
