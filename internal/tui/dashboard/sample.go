package dashboard

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/charts"
	"github.com/radix29/tuikit/core"
)

// DrawSample renders the Sample dashboard into r: History's four sections
// showing the current sample. Numbers better read as figures sit in the
// section bars as KPIs.
//
// r is normally a canvas of SampleCanvasW × SampleCanvasH. It returns no hits:
// every bar carries its value, so a click has nothing to add.
func DrawSample(s tcell.Screen, r core.Rect, v SampleView) []charts.PlotHit {
	if r.W <= 0 || r.H <= 0 {
		return nil
	}
	DrawHeader(s, core.Rect{X: r.X, Y: r.Y, W: r.W, H: sampleHeaderH}, v.Header)

	y := r.Y + sampleHeaderH
	y = sampleActivity(s, r, y, v)
	y = sampleWaits(s, r, y, v)
	y = sampleIO(s, r, y, v)
	sampleCheckpoints(s, r, y, v)
	return nil
}

func sampleActivity(s tcell.Screen, r core.Rect, y int, v SampleView) int {
	kpis := []charts.KPI{
		kpi("Sessions", v.Sessions),
		kpi("Blocked", v.Blocked),
	}
	if v.Hidden != "" {
		kpis = append(kpis, kpi("Hidden", v.Hidden))
	}
	kpis = append(kpis, kpi("TPS", v.TPS), kpi("Temp MB/sec", v.TempMB))
	body, next := section(s, r, y, sampleActivityBodyH, "SERVER ACTIVITY", kpis)
	cols := splitColumns(body, 4)

	drawBarPanel(s, cols[0], "SESSIONS", v.SessionStates)
	if len(cols) > 1 {
		drawBarPanel(s, cols[1], "TRANSACTIONS/SEC", v.Transactions)
	}
	if len(cols) > 2 {
		hit := v.CacheHit
		if hit.Scale.IsZero() {
			hit.Scale = cacheHitScale
		}
		drawBarPanel(s, cols[2], "CACHE HIT %", hit)
	}
	if len(cols) > 3 {
		drawBarPanel(s, cols[3], "TUPLES/SEC", v.Tuples)
	}
	return next
}

func sampleWaits(s tcell.Screen, r core.Rect, y int, v SampleView) int {
	body, next := section(s, r, y, sampleWaitsBodyH, "WAITS", []charts.KPI{
		kpi("Active Sessions", v.Load),
		kpi("CPU % of Active", v.CPUPct),
	})
	cols := splitColumns(body, 2)

	// One labelled column per category: the categories are fixed, so the
	// panel keeps its shape whatever the server is doing.
	charts.VBarChart{Bars: v.Waits.Bars, Scale: v.Waits.Scale, ShowLabels: true}.
		Draw(s, charts.DrawPanelTitle(s, cols[0], "ACTIVE SESSIONS BY WAIT TYPE"))
	if len(cols) > 1 {
		charts.BarChart{Bars: v.WaitEvents.Bars, Scale: v.WaitEvents.Scale, ShowValues: true}.
			Draw(s, charts.DrawPanelTitle(s, cols[1], "TOP WAIT EVENTS"))
	}
	return next
}

func sampleIO(s tcell.Screen, r core.Rect, y int, v SampleView) int {
	body, next := section(s, r, y, sampleBodyH, "DATA I/O", []charts.KPI{
		kpi("Read MB/sec", v.ReadMB),
		kpi("Write MB/sec", v.WriteMB),
	})
	cols := splitColumns(body, 3)

	drawBarPanel(s, cols[0], "THROUGHPUT MB/SEC", v.IOThroughput)
	if len(cols) > 1 {
		if v.IOTimingOff {
			drawNote(s, cols[1], "LATENCY MS", IOTimingOffNote)
		} else {
			lat := v.IOLatency
			if lat.Scale.IsZero() {
				lat.Scale = latencyScale
			}
			drawBarPanel(s, cols[1], "LATENCY MS", lat)
		}
	}
	if len(cols) > 2 {
		charts.BarChart{Bars: v.DatabaseReads.Bars, Scale: v.DatabaseReads.Scale, ShowValues: true}.
			Draw(s, charts.DrawPanelTitle(s, cols[2], "BLOCKS READ/SEC BY DATABASE"))
	}
	return next
}

func sampleCheckpoints(s tcell.Screen, r core.Rect, y int, v SampleView) int {
	body, next := section(s, r, y, sampleBodyH, "CHECKPOINTS / WAL", []charts.KPI{
		kpi("Timed Checkpoints", v.TimedCheckpoints),
		kpi("Requested", v.RequestedCheckpoints),
		kpi("WAL MB/sec", v.WALMB),
	})
	cols := splitColumns(body, 3)

	drawBarPanel(s, cols[0], "BUFFERS WRITTEN/SEC", v.BuffersWritten)
	if len(cols) > 1 {
		drawBarPanel(s, cols[1], "WAL RECORDS/SEC", v.WAL)
	}
	if len(cols) > 2 {
		drawBarPanel(s, cols[2], "WAL WRITES / SYNCS", v.WALWrites)
	}
	return next
}

// drawBarPanel draws one titled horizontal-bar panel with its legend.
func drawBarPanel(s tcell.Screen, panel core.Rect, title string, p BarPanel) {
	charts.BarChart{Bars: p.Bars, Scale: p.Scale, ShowValues: true, LabelWidth: -1}.
		Draw(s, withLegend(s, panel, title, p.Bars))
}

// withLegend draws the title, reserves the last row for a legend naming the
// bars, and returns the rest for the chart. A bar chart with LabelWidth -1 has
// no row labels, so this legend identifies its colours.
func withLegend(s tcell.Screen, panel core.Rect, title string, bars []charts.Bar) core.Rect {
	r := charts.DrawPanelTitle(s, panel, title)
	if r.H <= 1 || len(bars) == 0 {
		return r
	}
	charts.DrawLegend(s, core.Rect{X: r.X, Y: r.Bottom() - 1, W: r.W, H: 1}, charts.BarLegendItems(bars))
	return core.Rect{X: r.X, Y: r.Y, W: r.W, H: r.H - 1}
}
