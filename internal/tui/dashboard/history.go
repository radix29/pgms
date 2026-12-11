package dashboard

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/charts"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/theme"
)

// Fixed scales for the History panels. Most panels auto-scale since data varies
// by orders of magnitude between servers; these are meaningful only against a
// known range (a hit ratio is a percentage; a latency chart rescaling to its
// worst sample hides the difference between fast and slow storage).
var (
	cacheHitScale = charts.Scale{Min: 0, Max: 100}
	latencyScale  = charts.Scale{Min: 0, Max: 50} // milliseconds
)

// IOTimingOffNote is what the latency panels say when track_io_timing is off.
const IOTimingOffNote = "track_io_timing is off"

// DrawHistory renders the History dashboard into r, top to bottom: server
// activity, waits, data I/O, checkpoints and WAL. Each section is a title bar
// plus a row of panels; waits is full width since wait patterns need
// horizontal history.
//
// r is normally HistoryCanvasW × HistoryCanvasH. A smaller rect loses the
// sections and panels that don't fit, which is why the caller scrolls a viewport
// rather than shrinking the rect. The returned hits give each chart's plot area
// and what it plotted, so a click maps to a sample; they are in r's coordinates,
// so a caller drawing off-screen must translate them as it does the pixels.
func DrawHistory(s tcell.Screen, r core.Rect, v HistoryView) []charts.PlotHit {
	if r.W <= 0 || r.H <= 0 {
		return nil
	}
	DrawHeader(s, core.Rect{X: r.X, Y: r.Y, W: r.W, H: historyHeaderH}, v.Header)

	hits := make([]charts.PlotHit, 0, 12)
	y := r.Y + historyHeaderH
	y = historyActivity(s, r, y, v, &hits)
	y = historyWaits(s, r, y, v, &hits)
	y = historyIO(s, r, y, v, &hits)
	historyCheckpoints(s, r, y, v, &hits)
	return hits
}

// drawChart draws one overlaid history panel and records where its plot
// landed.
func drawChart(s tcell.Screen, panel core.Rect, title string, c charts.HistoryChart, hits *[]charts.PlotHit) {
	inner := charts.DrawPanelTitle(s, panel, title)
	plot, timeRow := c.DrawFrame(s, inner)
	addHit(hits, title, plot, timeRow, c.Series)
}

// drawStackedChart draws one stacked history panel and records where its
// plot landed.
func drawStackedChart(s tcell.Screen, panel core.Rect, title string, c charts.StackedHistoryChart, hits *[]charts.PlotHit) {
	inner := charts.DrawPanelTitle(s, panel, title)
	plot, timeRow := c.DrawFrame(s, inner)
	addHit(hits, title, plot, timeRow, c.Series)
}

// drawNote draws a titled panel holding one centred line instead of a chart:
// a figure the server does not collect, said rather than drawn as zero.
func drawNote(s tcell.Screen, panel core.Rect, title, note string) {
	inner := charts.DrawPanelTitle(s, panel, title)
	if inner.W <= 0 || inner.H <= 0 {
		return
	}
	w := min(core.DisplayWidth(note), inner.W)
	core.DrawTextClipped(s, inner.X+(inner.W-w)/2, inner.Y+inner.H/2, w,
		theme.StylePanel().Foreground(theme.Active().TextDim), note)
}

// section draws one section's bar and returns the body rect under it plus
// the row the next section starts on. A body past the bottom of r comes back
// zero-sized, so panels drawn into it clip to nothing.
func section(s tcell.Screen, r core.Rect, y, bodyH int, title string, kpis []charts.KPI) (core.Rect, int) {
	if y < r.Bottom() {
		// Guarded, not left to the helpers' clipping: a section bar is a filled
		// row, so one past the bottom of r would stripe whatever lies below.
		charts.DrawSectionBar(s, core.Rect{X: r.X, Y: y, W: r.W, H: sectionBarH}, title, kpis)
	}
	body := core.Rect{X: r.X, Y: y + sectionBarH, W: r.W, H: bodyH}
	if body.Bottom() > r.Bottom() {
		body.H = max(r.Bottom()-body.Y, 0)
	}
	return body, y + sectionBarH + bodyH
}

func historyActivity(s tcell.Screen, r core.Rect, y int, v HistoryView, hits *[]charts.PlotHit) int {
	body, next := section(s, r, y, historyBodyH, "SERVER ACTIVITY", v.ActivityKPIs)
	cols := splitColumns(body, 5)

	// Stacked: the column height is every client session, the split how
	// many are working.
	// Two legend rows: four states do not fit one at this width.
	drawStackedChart(s, cols[0], "SESSIONS", charts.StackedHistoryChart{
		Series:     v.Sessions,
		TimeLabel:  v.Header.SampleTime,
		Interval:   v.Interval,
		LegendRows: 2,
	}, hits)
	if len(cols) > 1 {
		drawStackedChart(s, cols[1], "TRANSACTIONS/SEC", charts.StackedHistoryChart{
			Series:    v.Transactions,
			TimeLabel: v.Header.SampleTime,
			Interval:  v.Interval,
		}, hits)
	}
	if len(cols) > 2 {
		drawChart(s, cols[2], "CACHE HIT %", charts.HistoryChart{
			Series:    v.CacheHit,
			Scale:     cacheHitScale,
			TimeLabel: v.Header.SampleTime,
			Interval:  v.Interval,
		}, hits)
	}
	if len(cols) > 3 {
		drawChart(s, cols[3], "TUPLES/SEC", charts.HistoryChart{
			Series:    v.Tuples,
			TimeLabel: v.Header.SampleTime,
			Interval:  v.Interval,
		}, hits)
	}
	if len(cols) > 4 {
		drawChart(s, cols[4], "TEMP FILES MB/SEC", charts.HistoryChart{
			Series:    v.TempFiles,
			TimeLabel: v.Header.SampleTime,
			Interval:  v.Interval,
		}, hits)
	}
	return next
}

func historyWaits(s tcell.Screen, r core.Rect, y int, v HistoryView, hits *[]charts.PlotHit) int {
	body, next := section(s, r, y, historyBodyH, "WAITS", v.WaitsKPIs)
	drawStackedChart(s, body, "ACTIVE SESSIONS BY WAIT TYPE", charts.StackedHistoryChart{
		Series:     v.Waits,
		TimeLabel:  v.Header.SampleTime,
		Interval:   v.Interval,
		LegendRows: 1,
	}, hits)
	return next
}

func historyIO(s tcell.Screen, r core.Rect, y int, v HistoryView, hits *[]charts.PlotHit) int {
	body, next := section(s, r, y, historyBodyH, "DATA I/O", v.IOKPIs)
	cols := splitColumns(body, 3)

	drawChart(s, cols[0], "THROUGHPUT MB/SEC", charts.HistoryChart{
		Series:    v.IOThroughput,
		TimeLabel: v.Header.SampleTime,
		Interval:  v.Interval,
	}, hits)
	if len(cols) > 1 {
		if v.IOTimingOff {
			drawNote(s, cols[1], "LATENCY MS", IOTimingOffNote)
		} else {
			drawChart(s, cols[1], "LATENCY MS", charts.HistoryChart{
				Series:    v.IOLatency,
				Scale:     latencyScale,
				TimeLabel: v.Header.SampleTime,
				Interval:  v.Interval,
			}, hits)
		}
	}
	if len(cols) > 2 {
		drawChart(s, cols[2], "BLOCK LOOKUPS/SEC", charts.HistoryChart{
			Series:    v.BlockLookups,
			TimeLabel: v.Header.SampleTime,
			Interval:  v.Interval,
		}, hits)
	}
	return next
}

func historyCheckpoints(s tcell.Screen, r core.Rect, y int, v HistoryView, hits *[]charts.PlotHit) int {
	body, next := section(s, r, y, historyBodyH, "CHECKPOINTS / WAL", v.CheckpointKPIs)
	cols := splitColumns(body, 3)

	// Stacked: the height is every buffer written out, the split who wrote
	// it; backends writing their own means neither writer kept up.
	drawStackedChart(s, cols[0], "BUFFERS WRITTEN/SEC", charts.StackedHistoryChart{
		Series:    v.BuffersWritten,
		TimeLabel: v.Header.SampleTime,
		Interval:  v.Interval,
	}, hits)
	if len(cols) > 1 {
		drawChart(s, cols[1], "WAL MB/SEC", charts.HistoryChart{
			Series:    v.WAL,
			TimeLabel: v.Header.SampleTime,
			Interval:  v.Interval,
		}, hits)
	}
	if len(cols) > 2 {
		drawChart(s, cols[2], "WAL WRITES / SYNCS", charts.HistoryChart{
			Series:    v.WALWrites,
			TimeLabel: v.Header.SampleTime,
			Interval:  v.Interval,
		}, hits)
	}
	return next
}
