package dashboard

import (
	"math"
	"testing"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/charts"
	"github.com/radix29/tuikit/core"
)

// benchHistory is a History view at the store's full 30 minutes at the
// fastest rate — 900 samples, the worst case the panel ever draws.
func benchHistory() HistoryView {
	const n = 900
	series := func(labels ...string) []charts.Series {
		out := make([]charts.Series, len(labels))
		for i, label := range labels {
			vals := make([]float64, n)
			for j := range vals {
				vals[j] = 50 + 40*math.Sin(float64(j)/17+float64(i))
			}
			out[i] = charts.Series{Label: label, Color: tcell.NewRGBColor(9, 99, 199), Values: vals}
		}
		return out
	}
	return HistoryView{
		Header:         Header{Instance: "pg18", SampleTime: "11:56:23", Resolution: "2 sec"},
		Interval:       2 * time.Second,
		Sessions:       series("Active", "Idle in transaction", "Aborted", "Idle"),
		Transactions:   series("Commits/sec", "Rollbacks/sec"),
		CacheHit:       series("Cache hit %"),
		Tuples:         series("Returned/sec", "Fetched/sec", "Written/sec"),
		TempFiles:      series("Temp MB/sec"),
		Waits:          series("CPU", "LWLock", "Lock", "IO", "IPC", "BufferPin", "Client", "Timeout", "Extension", "Other"),
		IOThroughput:   series("Read MB/sec", "Write MB/sec", "Extend MB/sec"),
		IOLatency:      series("ms/Read", "ms/Write"),
		BlockLookups:   series("Hits/sec", "Reads/sec"),
		BuffersWritten: series("Checkpoints", "Background writer", "Backends"),
		WAL:            series("WAL MB/sec"),
		WALWrites:      series("Writes/sec", "Syncs/sec"),
	}
}

// BenchmarkDrawHistory is one full render of the History dashboard onto a
// fresh canvas — the panel's per-frame cost whenever its cache misses.
func BenchmarkDrawHistory(b *testing.B) {
	v := benchHistory()
	for b.Loop() {
		c := core.NewBuffer(HistoryCanvasW, HistoryCanvasH)
		DrawHistory(c, c.Rect(), v)
	}
}
