package maintenance

// progress.go words what pg_stat_progress_* says of a run's command as one
// sentence for a progress dialog: what is being done, to which relation,
// the phase, and how far through the phase's work it is where the view
// counts it — and that the command is waiting for a lock, which no view
// counts but which is the usual reason a maintenance command seems stuck.

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
)

// Doing is the op as the progress dialog first words it, before any
// progress is read: "Vacuuming app.t...", `Reindexing database "app"...`.
func Doing(o Op) string {
	return doingVerb(o) + " " + targetWords(o) + "..."
}

// doingVerb is the op's -ing verb.
func doingVerb(o Op) string {
	switch o.Command {
	case Vacuum:
		if o.Full {
			return "Vacuuming (full)"
		}
		return "Vacuuming"
	case Analyze:
		return "Analyzing"
	case Reindex:
		return "Reindexing"
	case Cluster:
		return "Clustering"
	case Refresh:
		return "Refreshing"
	}
	return "Running"
}

// targetWords is the op's target as a sentence names it: CLUSTER rewrites
// the relation, so it is named, on its index.
func targetWords(o Op) string {
	t := o.Target
	switch {
	case t.Scope == ScopeDatabase:
		return "database " + t.Object()
	case t.Scope == ScopeIndex && o.Command == Cluster:
		return pgsql.QualifiedName(t.Schema, t.Relation) + " on index " + pgsql.QuoteIdent(t.Index)
	case t.Scope == ScopeIndex:
		return "index " + t.Object()
	}
	return t.Object()
}

// Describe is the run's progress as one sentence: Doing's verb, the
// relation the command is on now (a database-wide command moves from one
// to the next), the phase and its counts, and a lock wait. p is the
// progress read, s the run's session (nil when unread); pid picks the
// run's rows. Never empty: with no row (REFRESH has no view; a command
// between phases) it is Doing's sentence, with the lock wait if any.
func Describe(o Op, p *pgmo.Progress, s *pgmo.Session, pid int) string {
	var detail string
	if p != nil {
		detail = rowDetail(o, p, pid)
	}
	msg := doingVerb(o) + " " + targetWords(o)
	if detail != "" {
		msg += ": " + detail
	} else {
		msg += "..."
	}
	if s != nil && s.WaitEventType == "Lock" {
		msg += " — waiting for a lock"
		if len(s.BlockedBy) > 0 {
			pids := make([]string, len(s.BlockedBy))
			for i, b := range s.BlockedBy {
				pids[i] = strconv.Itoa(b)
			}
			msg += " held by PID " + strings.Join(pids, ", ")
		}
	}
	return msg
}

// rowDetail is the phase and counts of pid's row in p, "" for none. A
// CLUSTER or VACUUM FULL reports in the cluster view, rebuilding its
// indexes in the create-index one; a VACUUM (ANALYZE) in the vacuum view,
// then the analyze one. At most one row is the run's at a time.
func rowDetail(o Op, p *pgmo.Progress, pid int) string {
	for _, r := range p.Cluster {
		if r.PID == pid {
			return withRelation(o, r.ProgressTarget, clusterDetail(r))
		}
	}
	for _, r := range p.CreateIndex {
		if r.PID == pid {
			return withRelation(o, r.ProgressTarget, createIndexDetail(o, r))
		}
	}
	for _, r := range p.Vacuum {
		if r.PID == pid {
			return withRelation(o, r.ProgressTarget, vacuumDetail(r))
		}
	}
	for _, r := range p.Analyze {
		if r.PID == pid {
			return withRelation(o, r.ProgressTarget, analyzeDetail(r))
		}
	}
	return ""
}

// withRelation puts the row's relation in front of detail when the target
// does not already name it: a database-wide command's current relation, or
// a partition a partitioned table's command has reached.
func withRelation(o Op, t pgmo.ProgressTarget, detail string) string {
	if t.RelationName == "" {
		return detail
	}
	rel := pgsql.QualifiedName(t.RelationSchema, t.RelationName)
	if o.Target.Scope != ScopeDatabase && t.RelationSchema == o.Target.Schema && t.RelationName == o.Target.Relation {
		return detail
	}
	if detail == "" {
		return rel
	}
	return rel + ", " + detail
}

// vacuumDetail words a pg_stat_progress_vacuum row: the heap phases count
// blocks, the index phases (17 and later) indexes.
func vacuumDetail(r *pgmo.VacuumProgress) string {
	switch r.Phase {
	case "scanning heap":
		return r.Phase + ", " + ofBlocks(r.HeapBlocksScanned, r.HeapBlocksTotal)
	case "vacuuming heap":
		return r.Phase + ", " + ofBlocks(r.HeapBlocksVacuumed, r.HeapBlocksTotal)
	case "vacuuming indexes", "cleaning up indexes":
		if r.IndexesTotal > 0 {
			return fmt.Sprintf("%s, %s of %s", r.Phase, thousands(r.IndexesProcessed), plural(r.IndexesTotal, "index", "indexes"))
		}
	}
	return r.Phase
}

// analyzeDetail words a pg_stat_progress_analyze row.
func analyzeDetail(r *pgmo.AnalyzeProgress) string {
	switch {
	case r.Phase == "acquiring sample rows" && r.SampleBlocksTotal > 0:
		return r.Phase + ", " + ofBlocks(r.SampleBlocksScanned, r.SampleBlocksTotal)
	case r.Phase == "acquiring inherited sample rows" && r.ChildTablesTotal > 0:
		return fmt.Sprintf("%s, %s of %s", r.Phase, thousands(r.ChildTablesDone), plural(r.ChildTablesTotal, "child table", "child tables"))
	case r.Phase == "computing extended statistics" && r.ExtendedStatsTotal > 0:
		return fmt.Sprintf("%s, %s of %s", r.Phase, thousands(r.ExtendedStatsComputed), plural(r.ExtendedStatsTotal, "object", "objects"))
	}
	return r.Phase
}

// createIndexDetail words a pg_stat_progress_create_index row: the index
// being built when the target is not that index, the lockers a waiting
// phase waits for, then the blocks or tuples the phase counts.
func createIndexDetail(o Op, r *pgmo.CreateIndexProgress) string {
	detail := r.Phase
	if r.IndexName != "" && !(o.Target.Scope == ScopeIndex && r.IndexName == o.Target.Index) {
		detail = pgsql.QuoteIdent(r.IndexName) + ", " + detail
	}
	switch {
	case r.LockersTotal > 0:
		detail += fmt.Sprintf(", %s of %s", thousands(r.LockersDone), plural(r.LockersTotal, "transaction", "transactions"))
		if r.CurrentLockerPID != 0 {
			detail += fmt.Sprintf(" (PID %d)", r.CurrentLockerPID)
		}
	case r.BlocksTotal > 0:
		detail += ", " + ofBlocks(r.BlocksDone, r.BlocksTotal)
	case r.TuplesTotal > 0:
		detail += fmt.Sprintf(", %s of %s rows (%s)", thousands(r.TuplesDone), thousands(r.TuplesTotal), percent(r.TuplesDone, r.TuplesTotal))
	}
	return detail
}

// clusterDetail words a pg_stat_progress_cluster row (CLUSTER, VACUUM
// FULL): a sequential scan counts blocks, writing counts rows, the index
// rebuild counts indexes.
func clusterDetail(r *pgmo.ClusterProgress) string {
	switch r.Phase {
	case "seq scanning heap":
		if r.HeapBlocksTotal > 0 {
			return r.Phase + ", " + ofBlocks(r.HeapBlocksScanned, r.HeapBlocksTotal)
		}
	case "index scanning heap", "sorting tuples":
		return r.Phase + ", " + plural(r.HeapTuplesScanned, "row", "rows") + " read"
	case "writing new heap":
		return r.Phase + ", " + plural(r.HeapTuplesWritten, "row", "rows") + " written"
	case "rebuilding index":
		return r.Phase + ", " + plural(r.IndexRebuildCount, "index", "indexes") + " done"
	}
	return r.Phase
}

// ofBlocks is "1,234 of 5,678 blocks (21%)".
func ofBlocks(done, total int64) string {
	return fmt.Sprintf("%s of %s (%s)", thousands(done), plural(total, "block", "blocks"), percent(done, total))
}

// percent is done of total, whole, capped at 100 (a relation grows while
// it is scanned).
func percent(done, total int64) string {
	if total <= 0 {
		return "0%"
	}
	return strconv.FormatInt(min(100, done*100/total), 10) + "%"
}

// plural is n and the noun for it.
func plural(n int64, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return thousands(n) + " " + many
}

// thousands is n with comma-grouped digits.
func thousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}
