package dashboard

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/charts"
	"github.com/radix29/tuikit/containers"
	"github.com/radix29/tuikit/core"
)

// The Waits canvas and the space given to its panel groups.
const (
	WaitsCanvasW   = 150
	WaitsCanvasH   = waitsHeaderH + 2*sectionBarH + waitsHistoryH + waitsNowH
	waitsHistoryH  = 14
	waitsNowH      = 12
	waitsHeaderH   = 1
	waitsLegendRow = 2
)

// cpuPercentScale is the fixed range of a share of the working sessions.
var cpuPercentScale = charts.Scale{Min: 0, Max: 100}

// DrawWaits draws the Waits tab's chart pane; its two grids are the host's.
// The returned hits are the plots as drawn, in r's coordinates.
func DrawWaits(s tcell.Screen, r core.Rect, v WaitsView) []charts.PlotHit {
	return waitsSections(v).Draw(s, r)
}

func waitsSections(v WaitsView) containers.ChartSections {
	stacked := func(title string, series []charts.Series) charts.Panel {
		return charts.Panel{Title: title, Plot: charts.StackedHistoryChart{
			Series: series, TimeLabel: v.Header.SampleTime, Interval: v.Interval, LegendRows: waitsLegendRow,
		}.DrawHit}
	}
	return containers.ChartSections{
		Header: headerBar(v.Header), HeaderRows: waitsHeaderH,
		Sections: []containers.ChartSection{
			{
				Title: "WORKING SESSIONS", BodyRows: waitsHistoryH, KPIs: v.LoadKPIs,
				Panels: []charts.Panel{
					stacked("SESSIONS BY WAIT TYPE", v.Types),
					stacked("SESSIONS BY TOP WAIT EVENTS", v.TopEvents),
				},
			},
			{
				Title: "CPU OR WAITING?", BodyRows: waitsNowH, KPIs: v.CPUKPIs,
				Panels: []charts.Panel{
					labelledBarPanel("SESSIONS BY WAIT TYPE (NOW)", v.Now),
					{Title: "CPU % OF WORKING SESSIONS", Plot: charts.HistoryChart{
						Series: v.CPU, Scale: cpuPercentScale, TimeLabel: v.Header.SampleTime, Interval: v.Interval,
					}.DrawHit},
				},
			},
		},
	}
}
