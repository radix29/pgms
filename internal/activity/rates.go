package activity

import (
	"time"

	"github.com/radix29/pgmo"
)

// Sample is one interval's activity: gauges as read, cumulative counters as
// per-second rates against the previous snapshot. History plots a series of
// Samples; a dashboard's current figures draw the newest.
type Sample struct {
	At       time.Time
	Interval time.Duration

	// Sessions by state at the read.
	Sessions SessionStats

	// Waits are the sessions working at the read by what they wait on
	// (CPU: on nothing); their sum is the active load (Load).
	Waits [waitCategoryCount]float64

	// Databases is pg_stat_database's cluster total: transactions, cache
	// hits, tuples, temporary files. Its Database is "Total".
	Databases DatabaseActivity

	// IO is the data I/O total: pg_stat_io's every object but WAL on 16 and
	// later, pg_stat_database's and pg_stat_bgwriter's blocks on 15
	// (ioFromCounters), where IOFromBlocks is set.
	IO           IOActivity
	IOFromBlocks bool
	// IOTiming is the monitoring session setting, not global timing coverage.
	IOTiming bool

	Checkpoints CheckpointActivity
	WAL         WALActivity

	// WaitEvents are the working sessions by wait event, most first: Waits in
	// full, kept for the whole window, for the Waits tab ranks them over it.
	WaitEvents []WaitEvent

	// Processes are every process as read, with their statements, for the
	// Waits tab's list of who works now. Store never keeps them.
	Processes []*pgmo.Session

	// Detail holds data too large to keep for the whole retention window:
	// per-database rates and I/O by process kind. Store
	// drops it from all but the newest samples, so whole-window charts must
	// use the fields above.
	Detail *SampleDetail
}

// Load is the working sessions at the read: the waits' sum.
func (s Sample) Load() float64 {
	var n float64
	for _, w := range s.Waits {
		n += w
	}
	return n
}

// SampleDetail is the full-fidelity part of a Sample; see Sample.Detail.
type SampleDetail struct {
	// PerDatabase is in name order, the shared catalogs last.
	PerDatabase []DatabaseActivity
	// IOByProcess is pg_stat_io by process kind and object (16+; nil on 15).
	IOByProcess []IOActivity
}

// Derive turns two consecutive snapshots into a Sample. prev may be nil (first
// tick): only gauges are set and every rate is zero.
func Derive(prev, cur *Snapshot) Sample {
	s := Sample{At: cur.At, Sessions: cur.Sessions, Waits: cur.Waits.byCategory(), IOTiming: cur.IOTiming,
		WaitEvents: cur.Waits.events(), Processes: cur.Processes}
	if prev == nil {
		// Differencing against nothing leaves every rate zero and keeps
		// the gauges: one code path for both cases.
		prev = &Snapshot{Version: cur.Version, BlockSize: cur.BlockSize}
	} else {
		s.Interval = cur.At.Sub(prev.At)
	}
	d := &SampleDetail{}
	d.PerDatabase, s.Databases = databaseDeltas(prev.Databases, cur.Databases)

	var walWrites, walSyncs, backendSec float64
	if cur.Version >= pgmo.PostgreSQL16 {
		d.IOByProcess, s.IO, walWrites, walSyncs = ioDeltas(prev.IO, cur.IO)

		backendSec = backendWritesSec(prev.IO, cur.IO, cur.BlockSize)
	} else {
		s.IO, s.IOFromBlocks = ioFromCounters(prev, cur), true
	}
	s.Checkpoints = checkpointDeltas(prev, cur, backendSec)
	s.WAL = walDeltas(prev, cur, walWrites, walSyncs)
	s.Detail = d
	return s
}
