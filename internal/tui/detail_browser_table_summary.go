package tui

import (
	"context"
	"strconv"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	dbconn "github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/core"
)

// detail_browser_table_summary.go is what the composite Table Details shows
// above its folder tabs (gossms's detail_browser_table_summary.go at
// 1613e24866d7, 7a4eea0): the table's metrics as Property/Value rows. SQL
// Server's reserved/unused pages and Fabric's health metrics have no
// PostgreSQL counterpart; a table's are its column count, the statistics
// system's live and dead row estimates and last maintenance, its sizes on
// disk, and from 19 its place in autovacuum's queue.

// tableSummaryRows is node's metrics. A read that does not answer shows N/A
// in its rows, and a table that cannot be read at all says why in a Status
// row; the error returned is the transient one among them, if any, which
// keeps the rows out of the cache. Called off the UI goroutine with a
// snapshot.
func tableSummaryRows(ctx context.Context, sc *dbconn.ServerConn, node *explorerNode) ([][]string, error) {
	n := node.data
	rows := [][]string{{"Name", n.Name}, {"Schema", n.Schema}}
	t, err := sc.Server.DatabaseRef(n.DBName).TableByName(ctx, n.Schema, n.Name)
	if err != nil {
		return append(rows, []string{"Status", displayError(err).Error()}), err
	}
	var transient error
	failed := func(err error) bool {
		if summaryRetryable(err) {
			transient = err
		}
		return err != nil
	}
	rows = append(rows, []string{"Owner", t.Owner})
	columns := unavailableValue
	if cols, err := t.Columns(ctx); !failed(err) {
		columns = strconv.Itoa(len(cols))
	}
	rows = append(rows, []string{"Columns", columns})
	if t.IsPartition && len(t.Parents) > 0 {
		rows = append(rows, []string{"Partition Of", pgsql.QualifiedName(t.Parents[0].Schema, t.Parents[0].Name)},
			[]string{"Partition Bound", t.PartitionBound})
	}
	if t.IsPartitioned() {
		// Its own counts and sizes are nothing: its rows are its partitions'.
		return append(rows, []string{"Partition Key", t.PartitionKey},
			[]string{"Rows (est.)", partitionedValue}, []string{"Total Size", partitionedValue}), transient
	}

	live, dead, vacuumed, analyzed := unavailableValue, unavailableValue, unavailableValue, unavailableValue
	if st, err := t.Stats(ctx); !failed(err) {
		live, dead = core.FormatThousands(st.LiveTuples), core.FormatThousands(st.DeadTuples)
		vacuumed, analyzed = lastRun(st.LastVacuum, st.LastAutovacuum), lastRun(st.LastAnalyze, st.LastAutoanalyze)
	}
	rows = append(rows, []string{"Rows (est.)", live}, []string{"Dead Rows (est.)", dead})
	size, err := t.Size(ctx)
	unsized := failed(err)
	for i, label := range tableSizeColumns {
		value := unavailableValue
		if !unsized {
			value = core.FormatBytes([]int64{size.Data, size.Indexes, size.Total}[i])
		}
		rows = append(rows, []string{label, value})
	}
	rows = append(rows, []string{"Last Vacuum", vacuumed}, []string{"Last Analyze", analyzed})
	if sc.Server.Version() >= pgmo.PostgreSQL19 {
		priority := unavailableValue
		if s, err := t.AutovacuumScore(ctx); !failed(err) {
			priority = autovacuumPriority(s)
		}
		rows = append(rows, []string{"Autovacuum Priority", priority})
	}
	return rows, transient
}

// autovacuumPriority is s in words: its score, which orders a worker's tables
// and is above 1 past a threshold (at the default weights), the component it
// comes from, and what autovacuum is due to do.
func autovacuumPriority(s *pgmo.AutovacuumScore) string {
	text := strconv.FormatFloat(s.Score, 'f', 2, 64)
	for _, c := range []struct {
		score float64
		of    string
	}{
		{s.XID, "transaction ID age"}, {s.MultiXactID, "multixact age"},
		{s.Vacuum, "dead rows"}, {s.VacuumInsert, "inserted rows"}, {s.Analyze, "modified rows"},
	} {
		if text != "0.00" && c.score == s.Score {
			text += " (" + c.of + ")"
			break
		}
	}
	due := "nothing due"
	switch {
	case s.NeedsVacuum && s.NeedsAnalyze:
		due = "vacuum and analyze due"
	case s.NeedsVacuum:
		due = "vacuum due"
	case s.NeedsAnalyze:
		due = "analyze due"
	}
	if s.ForWraparound {
		due += ", to prevent wraparound"
	}
	return text + ": " + due
}

// unavailableValue is a metric whose read did not answer.
const unavailableValue = "N/A"

// partitionedValue is a partitioned table's own rows and size.
const partitionedValue = "N/A (in its partitions)"

// lastRun is the later of a manual and an automatic run, "Never" for
// neither.
func lastRun(manual, auto time.Time) string {
	if auto.After(manual) {
		manual = auto
	}
	if manual.IsZero() {
		return "Never"
	}
	return formatTime(manual)
}
