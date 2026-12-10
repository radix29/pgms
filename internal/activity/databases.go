package activity

import (
	"cmp"
	"slices"
	"strings"

	"github.com/radix29/pgmo"
)

// DatabaseActivity is one database's pg_stat_database counters between two
// reads, as rates; Backends is the gauge as read. The cluster total is
// Sample's own fields.
type DatabaseActivity struct {
	// Database is the name; the shared catalogs' row (no database) is
	// SharedCatalogs.
	Database string
	Backends float64

	CommitsSec, RollbacksSec float64
	BlocksReadSec            float64
	BlocksHitSec             float64
	// CacheHitPct is the interval's hits over hits and reads; 100 when no
	// block was looked up (nothing missed the cache).
	CacheHitPct float64

	TuplesReturnedSec, TuplesFetchedSec                   float64
	TuplesInsertedSec, TuplesUpdatedSec, TuplesDeletedSec float64

	TempFilesSec, TempMBSec float64
	DeadlocksSec            float64
	ConflictsSec            float64
	// SessionsSec are the sessions established per second.
	SessionsSec float64
}

// SharedCatalogs labels pg_stat_database's row for the shared catalogs
// (datid 0), whose I/O and tuples count but which has no sessions.
const SharedCatalogs = "(shared catalogs)"

// TransactionsSec is commits and rollbacks per second: PostgreSQL's TPS.
func (d DatabaseActivity) TransactionsSec() float64 { return d.CommitsSec + d.RollbacksSec }

// add sums o into d, rates and gauges alike; CacheHitPct is recomputed by
// the caller from the summed blocks.
func (d *DatabaseActivity) add(o DatabaseActivity) {
	d.Backends += o.Backends
	d.CommitsSec += o.CommitsSec
	d.RollbacksSec += o.RollbacksSec
	d.BlocksReadSec += o.BlocksReadSec
	d.BlocksHitSec += o.BlocksHitSec
	d.TuplesReturnedSec += o.TuplesReturnedSec
	d.TuplesFetchedSec += o.TuplesFetchedSec
	d.TuplesInsertedSec += o.TuplesInsertedSec
	d.TuplesUpdatedSec += o.TuplesUpdatedSec
	d.TuplesDeletedSec += o.TuplesDeletedSec
	d.TempFilesSec += o.TempFilesSec
	d.TempMBSec += o.TempMBSec
	d.DeadlocksSec += o.DeadlocksSec
	d.ConflictsSec += o.ConflictsSec
	d.SessionsSec += o.SessionsSec
}

// cacheHitPct is hits over lookups as a percentage, 100 for no lookups.
func cacheHitPct(hits, reads float64) float64 {
	if hits+reads <= 0 {
		return 100
	}
	return hits / (hits + reads) * 100
}

// databaseDeltas turns two reads of pg_stat_database into per-database rates
// and their cluster total. A database absent from prev (created since, or the
// first read) has only its Backends gauge; so has one whose counters were
// reset in between. perDB is in name order, the shared catalogs last.
func databaseDeltas(prev, cur []*pgmo.DatabaseStats) (perDB []DatabaseActivity, total DatabaseActivity) {
	old := make(map[pgmo.OID]*pgmo.DatabaseStats, len(prev))
	for _, p := range prev {
		old[p.DatabaseOID] = p
	}
	perDB = make([]DatabaseActivity, 0, len(cur))
	// The interval's block counts, summed before the ratio: the total's hit
	// percentage weighs each database by its lookups.
	var hits, reads float64
	for _, c := range cur {
		d := DatabaseActivity{Database: c.Database, Backends: float64(c.Backends)}
		if c.DatabaseOID == 0 {
			d.Database = SharedCatalogs
		}
		var dh, dr float64
		if p, ok := old[c.DatabaseOID]; ok && sameEpoch(p.StatsReset, c.StatsReset) {
			if secs := elapsed(p.SampledAt, c.SampledAt); secs > 0 {
				rate := func(a, b int64) float64 { return delta(a, b) / secs }
				d.CommitsSec = rate(p.XactCommit, c.XactCommit)
				d.RollbacksSec = rate(p.XactRollback, c.XactRollback)
				dh, dr = delta(p.BlocksHit, c.BlocksHit), delta(p.BlocksRead, c.BlocksRead)
				d.BlocksHitSec, d.BlocksReadSec = dh/secs, dr/secs
				d.TuplesReturnedSec = rate(p.TuplesReturned, c.TuplesReturned)
				d.TuplesFetchedSec = rate(p.TuplesFetched, c.TuplesFetched)
				d.TuplesInsertedSec = rate(p.TuplesInserted, c.TuplesInserted)
				d.TuplesUpdatedSec = rate(p.TuplesUpdated, c.TuplesUpdated)
				d.TuplesDeletedSec = rate(p.TuplesDeleted, c.TuplesDeleted)
				d.TempFilesSec = rate(p.TempFiles, c.TempFiles)
				d.TempMBSec = rate(p.TempBytes, c.TempBytes) / bytesPerMB
				d.DeadlocksSec = rate(p.Deadlocks, c.Deadlocks)
				d.ConflictsSec = rate(p.Conflicts, c.Conflicts)
				d.SessionsSec = rate(p.Sessions, c.Sessions)
			}
		}
		d.CacheHitPct = cacheHitPct(dh, dr)
		hits += dh
		reads += dr
		perDB = append(perDB, d)
		total.add(d)
	}
	slices.SortFunc(perDB, compareDatabaseActivity)
	total.Database = "Total"
	total.CacheHitPct = cacheHitPct(hits, reads)
	return perDB, total
}

// compareDatabaseActivity orders by name, the shared catalogs last: a total
// order over databaseDeltas's rows, for a stable display.
func compareDatabaseActivity(a, b DatabaseActivity) int {
	return cmp.Or(compareBool(a.Database == SharedCatalogs, b.Database == SharedCatalogs),
		strings.Compare(a.Database, b.Database))
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case !a:
		return -1
	}
	return 1
}
