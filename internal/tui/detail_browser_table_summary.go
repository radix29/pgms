package tui

import (
	"context"
	"strconv"
	"time"

	"github.com/radix29/pgmo/pgsql"
	dbconn "github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/core"
)

// detail_browser_table_summary.go is what the composite Table Details shows
// beside its folders (gossms's detail_browser_table_summary.go at
// 1613e24866d7, 7a4eea0): the table's metrics as Property/Value rows. SQL
// Server's reserved/unused pages and Fabric's health metrics have no
// PostgreSQL counterpart; a table's are its column count, the statistics
// system's live and dead row estimates and last maintenance, and its sizes
// on disk.

// tableSummaryRows is node's metrics. Never fails: a read that does not
// answer shows N/A in its rows, and a table that cannot be read at all
// says why in a Status row. Called off the UI goroutine with a snapshot.
func tableSummaryRows(ctx context.Context, sc *dbconn.ServerConn, node *explorerNode) [][]string {
	n := node.data
	rows := [][]string{{"Name", n.Name}, {"Schema", n.Schema}}
	t, err := sc.Server.DatabaseRef(n.DBName).TableByName(ctx, n.Schema, n.Name)
	if err != nil {
		return append(rows, []string{"Status", displayError(err).Error()})
	}
	rows = append(rows, []string{"Owner", t.Owner})
	columns := unavailableValue
	if cols, err := t.Columns(ctx); err == nil {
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
			[]string{"Rows (est.)", partitionedValue}, []string{"Total Size", partitionedValue})
	}

	live, dead, vacuumed, analyzed := unavailableValue, unavailableValue, unavailableValue, unavailableValue
	if st, err := t.Stats(ctx); err == nil {
		live, dead = core.FormatThousands(st.LiveTuples), core.FormatThousands(st.DeadTuples)
		vacuumed, analyzed = lastRun(st.LastVacuum, st.LastAutovacuum), lastRun(st.LastAnalyze, st.LastAutoanalyze)
	}
	rows = append(rows, []string{"Rows (est.)", live}, []string{"Dead Rows (est.)", dead})
	size, err := t.Size(ctx)
	for i, label := range tableSizeColumns {
		value := unavailableValue
		if err == nil {
			value = core.FormatBytes([]int64{size.Data, size.Indexes, size.Total}[i])
		}
		rows = append(rows, []string{label, value})
	}
	return append(rows, []string{"Last Vacuum", vacuumed}, []string{"Last Analyze", analyzed})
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
