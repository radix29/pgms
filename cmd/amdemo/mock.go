package main

import (
	"fmt"
	"math"
	"time"

	"github.com/gdamore/tcell/v3"

	"github.com/radix29/pgms/internal/tui/dashboard"
	"github.com/radix29/tuikit/charts"
	"github.com/radix29/tuikit/theme"
)

// buckets is 30 minutes at 2-second resolution, the Activity Monitor's
// retention.
const buckets = 900

// mockStart is when the generated samples end. Fixed, not time.Now(), so runs
// produce byte-identical screens.
var mockStart = time.Date(2026, 12, 10, 11, 56, 23, 0, time.UTC)

// The workload is two periodic waves plus five one-off events. Waves, because
// panels show different spans (a 27-column panel ~20 samples, the waits panel
// ~140) and a single bump would leave narrow panels showing noise. Events sit
// inside the last 140 samples so every panel shows them.
const (
	workloadPeriod  = 55.0 // samples per workload wave
	reportingPeriod = 130.0
)

// event is a one-off episode: a smooth bump centred a fixed number of samples
// before the newest.
type event struct {
	ago    float64 // samples back from the newest, at the peak
	width  float64 // samples, one standard deviation
	height float64
}

var (
	ioBurst    = event{ago: 96, width: 3, height: 1.0}
	reportRun  = event{ago: 62, width: 9, height: 1.0}
	checkpoint = event{ago: 45, width: 5, height: 1.0}
	lockStorm  = event{ago: 28, width: 6, height: 1.0}
	cpuSpike   = event{ago: 8, width: 2.5, height: 1.0}
)

// at evaluates the event's contribution at bucket i.
func (e event) at(i int) float64 {
	x := float64(buckets-1-i) - e.ago
	v := e.height * math.Exp(-(x*x)/(2*e.width*e.width))
	if v < 1e-6 {
		// A gaussian's tail never reaches 0; a bar would read 6.7e-15.
		return 0
	}
	return v
}

// wave is the periodic workload rise and fall every panel sees.
func wave(i int, period float64) float64 {
	return 0.5 + 0.5*math.Sin(2*math.Pi*float64(i)/period)
}

func workload(i int) float64 { return wave(i, workloadPeriod) }

func reporting(i int) float64 { return wave(i, reportingPeriod) }

// wobble is deterministic small-scale variation: a fixed function of the bucket
// index, not random.
func wobble(i int, scale float64) float64 {
	return scale * (math.Sin(float64(i)*0.7) + 0.6*math.Sin(float64(i)*0.23+1.1))
}

// series builds a named series from a per-bucket function, clamping negatives —
// every metric here is a rate or gauge.
func series(label, short string, color tcell.Color, f func(i int) float64) charts.Series {
	vals := make([]float64, buckets)
	for i := range vals {
		vals[i] = math.Max(f(i), 0)
	}
	return charts.Series{Label: label, Short: short, Color: color, Values: vals}
}

// MockHistory builds a deterministic HistoryView covering five operational
// patterns.
func MockHistory() dashboard.HistoryView {
	pal := theme.Active()
	return dashboard.HistoryView{
		Header:   mockHeader(),
		Interval: 2 * time.Second,
		Sessions: []charts.Series{
			series("Active", "Active", pal.ChartGreen, func(i int) float64 {
				return math.Round(3 + 6*workload(i) + 14*lockStorm.at(i) + 8*cpuSpike.at(i))
			}),
			series("Idle in transaction", "In tx", pal.ChartYellow, func(i int) float64 {
				return math.Round(1 + 2*reporting(i) + 6*lockStorm.at(i))
			}),
			series("Idle in transaction (aborted)", "Abort", pal.ChartRed, func(i int) float64 {
				return math.Round(lockStorm.at(i))
			}),
			series("Idle", "Idle", pal.ChartNeutral, func(i int) float64 {
				return math.Round(40 - 6*workload(i) - 12*lockStorm.at(i))
			}),
		},
		Transactions: []charts.Series{
			series("Commits/sec", "Commit", pal.ChartGreen, func(i int) float64 {
				return 1800 + 2600*workload(i) + 1200*reportRun.at(i) + wobble(i, 200)
			}),
			series("Rollbacks/sec", "Rollback", pal.ChartRed, func(i int) float64 {
				return 4 + 300*lockStorm.at(i) + wobble(i, 2)
			}),
		},
		CacheHit: []charts.Series{
			series("Cache hit %", "Hit %", pal.ChartBlue, func(i int) float64 {
				return 99.6 - 22*ioBurst.at(i) - 9*reportRun.at(i)
			}),
		},
		Tuples: []charts.Series{
			series("Returned/sec", "Ret", pal.ChartCyan, func(i int) float64 {
				return 60000 + 50000*workload(i) + 400000*reportRun.at(i) + wobble(i, 5000)
			}),
			series("Fetched/sec", "Fetch", pal.ChartBlue, func(i int) float64 {
				return 20000 + 30000*workload(i) + wobble(i, 2000)
			}),
			series("Written/sec", "Write", pal.ChartYellow, func(i int) float64 {
				return 5000 + 9000*workload(i) + wobble(i, 800)
			}),
		},
		TempFiles: []charts.Series{
			series("Temp MB/sec", "Temp", pal.ChartPurple, func(i int) float64 {
				return 85 * reportRun.at(i)
			}),
		},
		Waits: []charts.Series{
			series("CPU", "CPU", pal.ChartGreen, func(i int) float64 {
				return 2 + 4*workload(i) + 10*cpuSpike.at(i) + wobble(i, 0.3)
			}),
			series("LWLock", "LWLock", pal.ChartPurple, func(i int) float64 {
				return 0.5*workload(i) + 2*ioBurst.at(i)
			}),
			series("Lock", "Lock", pal.ChartRed, func(i int) float64 {
				return 12 * lockStorm.at(i)
			}),
			series("IO", "IO", pal.ChartYellow, func(i int) float64 {
				return 1 + 1.5*workload(i) + 8*ioBurst.at(i) + 3*reportRun.at(i)
			}),
			series("IPC", "IPC", pal.ChartBlue, func(i int) float64 {
				return 0.4 * reporting(i)
			}),
			series("Client", "Client", pal.ChartNeutral, func(i int) float64 {
				return 0.3 + 0.2*workload(i)
			}),
		},
		IOThroughput: []charts.Series{
			series("Read MB/sec", "Read", pal.ChartCyan, func(i int) float64 {
				return 4 + 6*workload(i) + 180*ioBurst.at(i) + 60*reportRun.at(i) + wobble(i, 1)
			}),
			series("Write MB/sec", "Write", pal.ChartYellow, func(i int) float64 {
				return 2 + 3*workload(i) + 90*checkpoint.at(i) + wobble(i, 0.5)
			}),
			series("Extend MB/sec", "Extend", pal.ChartGreen, func(i int) float64 {
				return 1 + 2*workload(i)
			}),
		},
		IOLatency: []charts.Series{
			series("ms/Read", "Read", pal.ChartCyan, func(i int) float64 {
				return 0.4 + 35*ioBurst.at(i) + wobble(i, 0.1)
			}),
			series("ms/Write", "Write", pal.ChartYellow, func(i int) float64 {
				return 0.2 + 12*checkpoint.at(i) + wobble(i, 0.05)
			}),
		},
		BlockLookups: []charts.Series{
			series("Hits/sec", "Hits", pal.ChartBlue, func(i int) float64 {
				return 90000 + 70000*workload(i) + 150000*reportRun.at(i) + wobble(i, 6000)
			}),
			series("Reads/sec", "Reads", pal.ChartRed, func(i int) float64 {
				return 500 + 800*workload(i) + 23000*ioBurst.at(i) + 7000*reportRun.at(i)
			}),
		},
		BuffersWritten: []charts.Series{
			series("Checkpoints", "Ckpt", pal.ChartBlue, func(i int) float64 {
				return 2600 * checkpoint.at(i)
			}),
			series("Background writer", "BgWr", pal.ChartCyan, func(i int) float64 {
				return 80 + 120*workload(i) + wobble(i, 20)
			}),
			series("Backends", "Bknd", pal.ChartRed, func(i int) float64 {
				return 15 + 900*ioBurst.at(i)
			}),
		},
		WAL: []charts.Series{
			series("WAL MB/sec", "WAL", pal.ChartYellow, func(i int) float64 {
				return 1.5 + 3*workload(i) + 14*checkpoint.at(i) + wobble(i, 0.2)
			}),
		},
		WALWrites: []charts.Series{
			series("Writes/sec", "Writes", pal.ChartYellow, func(i int) float64 {
				return 900 + 1400*workload(i) + wobble(i, 80)
			}),
			series("Syncs/sec", "Syncs", pal.ChartRed, func(i int) float64 {
				return 850 + 1300*workload(i) + wobble(i, 70)
			}),
		},
		ActivityKPIs: []charts.KPI{
			{Label: "Sessions", Value: "47"},
			{Label: "Active", Value: "4"},
			{Label: "Blocked", Value: "0"},
			{Label: "TPS", Value: "3021"},
		},
		WaitsKPIs: []charts.KPI{
			{Label: "Active Sessions", Value: "4"},
			{Label: "CPU % of Active", Value: "75"},
		},
		IOKPIs: []charts.KPI{
			{Label: "Source", Value: "pg_stat_io"},
		},
		CheckpointKPIs: []charts.KPI{
			{Label: "Checkpoints (30 min)", Value: "6 timed, 1 requested"},
		},
	}
}

// last is series i's newest value, 0 when it has none.
func last(s []charts.Series, i int) float64 {
	if i >= len(s) || len(s[i].Values) == 0 {
		return 0
	}
	return s[i].Values[len(s[i].Values)-1]
}

// bars turns each series' newest value into a bar, so the Sample tab agrees
// with the history, as the real one shows the latest stored sample.
func bars(s []charts.Series) []charts.Bar {
	out := make([]charts.Bar, len(s))
	for i, ser := range s {
		out[i] = charts.Bar{Label: ser.Label, Short: ser.Short, Value: last(s, i), Color: ser.Color}
	}
	return out
}

// MockSample builds the Sample view from the newest history bucket.
func MockSample(h dashboard.HistoryView) dashboard.SampleView {
	pal := theme.Active()
	waits := bars(h.Waits)
	return dashboard.SampleView{
		Header:        h.Header,
		Sessions:      "47",
		Blocked:       "0",
		TPS:           fmt.Sprintf("%.0f", last(h.Transactions, 0)+last(h.Transactions, 1)),
		TempMB:        fmt.Sprintf("%.1f", last(h.TempFiles, 0)),
		SessionStates: dashboard.BarPanel{Bars: bars(h.Sessions)},
		Transactions:  dashboard.BarPanel{Bars: bars(h.Transactions)},
		CacheHit:      dashboard.BarPanel{Bars: bars(h.CacheHit)},
		Tuples: dashboard.BarPanel{Bars: []charts.Bar{
			{Label: "Returned/sec", Short: "Ret", Value: last(h.Tuples, 0), Color: pal.ChartCyan},
			{Label: "Fetched/sec", Short: "Fetch", Value: last(h.Tuples, 1), Color: pal.ChartBlue},
			{Label: "Inserted/sec", Short: "Ins", Value: 4100, Color: pal.ChartGreen},
			{Label: "Updated/sec", Short: "Upd", Value: 2900, Color: pal.ChartYellow},
			{Label: "Deleted/sec", Short: "Del", Value: 300, Color: pal.ChartRed},
		}},
		Load:   "4",
		CPUPct: "75",
		Waits:  dashboard.BarPanel{Bars: waits},
		WaitEvents: dashboard.BarPanel{Bars: []charts.Bar{
			{Label: "CPU", Value: 3, Color: pal.ChartGreen},
			{Label: "IO: DataFileRead", Value: 1, Color: pal.ChartYellow},
			{Label: "LWLock: WALWrite", Value: 1, Color: pal.ChartPurple},
		}},
		ReadMB:       fmt.Sprintf("%.1f", last(h.IOThroughput, 0)),
		WriteMB:      fmt.Sprintf("%.1f", last(h.IOThroughput, 1)),
		IOThroughput: dashboard.BarPanel{Bars: bars(h.IOThroughput)},
		IOLatency:    dashboard.BarPanel{Bars: bars(h.IOLatency)},
		DatabaseReads: dashboard.BarPanel{Bars: []charts.Bar{
			{Label: "orders", Value: 410, Color: pal.ChartCyan},
			{Label: "reporting", Value: 220, Color: pal.ChartCyan},
			{Label: "postgres", Value: 3, Color: pal.ChartCyan},
		}},
		TimedCheckpoints:     "6",
		RequestedCheckpoints: "1",
		WALMB:                fmt.Sprintf("%.1f", last(h.WAL, 0)),
		BuffersWritten:       dashboard.BarPanel{Bars: bars(h.BuffersWritten)},
		WAL: dashboard.BarPanel{Bars: []charts.Bar{
			{Label: "Records/sec", Short: "Rec", Value: 21000, Color: pal.ChartYellow},
			{Label: "Full-page images/sec", Short: "FPI", Value: 900, Color: pal.ChartRed},
		}},
		WALWrites: dashboard.BarPanel{Bars: bars(h.WALWrites)},
	}
}

func mockHeader() dashboard.Header {
	return dashboard.Header{
		Instance:   "pg18",
		Version:    "PostgreSQL 18.1",
		SampleTime: mockStart.Format("15:04:05"),
		Resolution: "2 sec",
	}
}
