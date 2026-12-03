package tui

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo/pgmotest"
	dbconn "github.com/radix29/pgms/internal/db"
)

// ---- backfillRows (gossms's detail_browser_backfill_test.go) ----

// backfillApp is an App with a Details pane whose run for node is current
// at seq 1, as a fetch's fill finds it.
func backfillApp() (*App, *DetailBrowser, *explorerNode) {
	a := newTestApp()
	a.detailBrowser = a.newDetailBrowser()
	db := a.detailBrowser
	node := &explorerNode{label: "Databases"}
	latestAt(&db.run.latest, 1)
	db.run.pending[node] = 1
	return a, db, node
}

// Every row's fetch runs and its posted closure is queued by the time
// backfillRows returns, so a cacheOnly posted afterwards drains last and
// sees a fully filled slice.
func TestBackfillRowsFillsEveryRow(t *testing.T) {
	a, db, node := backfillApp()
	rows := [][]string{{"a", "…"}, {"b", "…"}, {"c", "…"}}

	db.backfillRows(a, context.Background(), 1, len(rows), "test backfill",
		func(_ context.Context, i int) func() {
			return func() { rows[i][1] = strings.Repeat("x", i+1) }
		},
		func(i int) { rows[i][1] = "N/A" })
	db.cacheOnly(a, node, 1, &detailResult{cols: []string{"Name", "Size"}, rows: rows})
	a.drainPending()

	cached, ok := db.cache[node]
	if !ok {
		t.Fatal("cacheOnly stored nothing")
	}
	for i, want := range []string{"x", "xx", "xxx"} {
		if got := cached.rows[i][1]; got != want {
			t.Errorf("cached row %d = %q, want %q", i, got, want)
		}
	}
}

// A panic in one row's fetch is recovered per item inside fanOut, and its
// markFailed is queued before fanOut returns: without it the row is cached
// still showing "…", permanently, as reselecting the node is a cache hit
// that never refetches. The other rows are unaffected.
func TestBackfillRowsMarksAPanickingRowFailed(t *testing.T) {
	a, db, node := backfillApp()
	rows := [][]string{{"a", "…"}, {"b", "…"}, {"c", "…"}}

	db.backfillRows(a, context.Background(), 1, len(rows), "test backfill",
		func(_ context.Context, i int) func() {
			if i == 1 {
				panic(errors.New("driver blew up on row 1"))
			}
			return func() { rows[i][1] = "ok" }
		},
		func(i int) { rows[i][1] = "N/A" })
	db.cacheOnly(a, node, 1, &detailResult{cols: []string{"Name", "Size"}, rows: rows})
	a.drainPending()

	cached, ok := db.cache[node]
	if !ok {
		t.Fatal("cacheOnly stored nothing")
	}
	for i, want := range []string{"ok", "N/A", "ok"} {
		if got := cached.rows[i][1]; got != want {
			t.Errorf("cached row %d = %q, want %q", i, got, want)
		}
	}
	if !strings.Contains(a.statusText, "test backfill") {
		t.Errorf("status = %q, want the panic reported naming the work", a.statusText)
	}
}

// The fan-out is a fixed pool of workers, not one goroutine per row: a
// folder with hundreds of entries must not park hundreds of goroutines.
func TestBackfillRowsGoroutinesAreBounded(t *testing.T) {
	a, db, _ := backfillApp()
	const n = 400
	rows := make([][]string, n)
	for i := range rows {
		rows[i] = []string{"r", "…"}
	}
	base := runtime.NumGoroutine()
	var mu sync.Mutex
	peak := 0
	db.backfillRows(a, context.Background(), 1, n, "test backfill",
		func(_ context.Context, i int) func() {
			mu.Lock()
			peak = max(peak, runtime.NumGoroutine()-base)
			mu.Unlock()
			time.Sleep(time.Millisecond)
			return func() { rows[i][1] = "ok" }
		},
		func(i int) { rows[i][1] = "N/A" })
	a.drainPending()

	if limit := maxRowFetchConcurrency + 20; peak > limit {
		t.Errorf("peak goroutines during backfill = %d over baseline, want <= %d for %d rows", peak, limit, n)
	}
	for i, r := range rows {
		if r[1] != "ok" {
			t.Fatalf("row %d = %q, want every row fetched", i, r[1])
		}
	}
}

// A cancelled fetch starts no further rows: nothing it still produces is
// shown or cached.
func TestBackfillRowsSkipsRowsOnceCancelled(t *testing.T) {
	a, db, _ := backfillApp()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ran := false
	db.backfillRows(a, ctx, 1, 3, "test backfill",
		func(context.Context, int) func() { ran = true; return func() {} },
		func(int) {})
	if ran {
		t.Error("a row's fetch ran after its fetch was cancelled")
	}
}

// ---- the size columns, through the pane ----

// sizeOf answers Database.Size by the bound name: bytes from sizes, a
// permission refusal for a name it has none for.
func sizeOf(sizes map[string]int64) pgmotest.Responder {
	return func(q pgmotest.Query) pgmotest.Result {
		name, _ := q.Arg(0).(string)
		n, ok := sizes[name]
		if !ok {
			return pgmotest.Result{Err: &pgconn.PgError{Code: "42501", Message: "permission denied for database " + name}}
		}
		return pgmotest.Result{Types: []uint32{pgtype.Int8OID}, Rows: [][]any{{n}}}
	}
}

// detailsApp is an App whose Details pane shows nodes on f's connection.
func detailsApp(f *pgmotest.Fake) (*App, *DetailBrowser, *dbconn.ServerConn) {
	a := newTestApp()
	a.detailBrowser = a.newDetailBrowser()
	return a, a.detailBrowser, &dbconn.ServerConn{Server: f.Server()}
}

// column is the cells of the column named col on screen, by row.
func column(db *DetailBrowser, col string) []string {
	c := slices.Index(db.base.cols, col)
	var out []string
	for i := range db.perm {
		out = append(out, db.grid.Row(i)[c])
	}
	return out
}

// The Databases folder shows its rows at once with Size "…", fills each
// database's as its own read lands — one refused reading N/A, the Template
// Databases row left blank — and caches the rows only once every size is
// in.
func TestDatabasesFolderBackfillsSizes(t *testing.T) {
	f := pgmotest.New(t)
	gate := make(chan struct{})
	held := sizeOf(map[string]int64{"app": 2048})
	f.On("pg_database_size", func(q pgmotest.Query) pgmotest.Result {
		if q.Arg(0) == "app" {
			<-gate
		}
		return held(q)
	})
	f.On("FROM pg_catalog.pg_database d", rowsOf(databaseTypes,
		databaseRow("app", false, true, -1),
		databaseRow("closed", false, true, -1)))
	a, db, sc := detailsApp(f)
	folder := &explorerNode{label: "Databases", data: nodeData{Type: NodeDatabases, conn: sc}}

	db.ShowNodeDetails(a, folder)
	drainUntil(t, a, func() bool { return len(db.perm) == 3 && db.grid.Row(2)[len(db.base.cols)-1] == "N/A" },
		"the rows, and the refused size")
	if got := column(db, "Size"); !slices.Equal(got, []string{"", "…", "N/A"}) {
		t.Errorf("Size while app's read is held = %q, want blank, …, N/A", got)
	}
	if _, ok := db.cache[folder]; ok {
		t.Error("the rows were cached before every size had landed")
	}

	close(gate)
	drainUntil(t, a, func() bool { _, ok := db.cache[folder]; return ok }, "the filled rows to be cached")
	if got := column(db, "Size"); !slices.Equal(got, []string{"", "2.0 KB", "N/A"}) {
		t.Errorf("Size = %q, want blank, 2.0 KB, N/A", got)
	}
	if got := db.cache[folder].rows[1][len(db.base.cols)-1]; got != "2.0 KB" {
		t.Errorf("cached app size = %q, want the landed figure", got)
	}
}

// The Tables folder's three size columns come from one TableSizes read for
// the whole folder, under the folder's own filter and System half; a table
// the read did not return reads N/A, as does every row when the read fails.
func TestTablesFolderFillsFromOneRead(t *testing.T) {
	for name, sizes := range map[string]pgmotest.Responder{
		"answered": rowsOf([]uint32{pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID, pgtype.Int8OID, pgtype.Int8OID, pgtype.Int8OID},
			[]any{uint32(1), "app", "orders", int64(8192), int64(16384), int64(24576)}),
		"refused": pgmotest.Fail(errors.New("connection reset")),
	} {
		t.Run(name, func(t *testing.T) {
			f := pgmotest.New(t)
			f.On("pg_total_relation_size", sizes)
			f.On(tablesListMatch, rowsOf(tableTypes,
				tableRow("app", "orders", "", false),
				tableRow("app", "lines", "", false)))
			a, db, sc := detailsApp(f)
			folder := &explorerNode{label: "Tables", data: nodeData{Type: NodeTables, DBName: pgmotest.DefaultDatabase, conn: sc,
				Filter: &nodeFilter{criteria: []filterCriterion{{prop: filterProps(NodeTables)[0], op: opEquals, value: "orders"}}}}}

			db.ShowNodeDetails(a, folder)
			drainUntil(t, a, func() bool { _, ok := db.cache[folder]; return ok }, "the filled rows to be cached")

			want := map[string][]string{
				"answered": {"", "8.0 KB", "N/A"},
				"refused":  {"", "N/A", "N/A"},
			}[name]
			if got := column(db, "Data Size"); !slices.Equal(got, want) {
				t.Errorf("Data Size = %q, want %q", got, want)
			}
			if name == "answered" {
				if got := column(db, "Total Size"); got[1] != "24.0 KB" {
					t.Errorf("orders' Total Size = %q, want 24.0 KB", got[1])
				}
			}
			// The read narrows as the listing does: the same terms after the
			// kinds, the same arguments.
			var reads, listings []pgmotest.Query
			for _, q := range f.Queries() {
				if strings.Contains(q.Text, "pg_total_relation_size") {
					reads = append(reads, q)
				} else if strings.Contains(q.Text, tablesListMatch) {
					listings = append(listings, q)
				}
			}
			if len(reads) != 1 || len(listings) == 0 {
				t.Fatalf("%d TableSizes reads and %d listings, want one read for the folder", len(reads), len(listings))
			}
			where := func(q pgmotest.Query) string {
				_, after, _ := strings.Cut(q.Text, "WHERE c.relkind IN ('r', 'p')")
				return after
			}
			if got, want := where(reads[0]), where(listings[0]); got != want || !strings.Contains(got, "pg_catalog") ||
				!slices.Equal(reads[0].Args, listings[0].Args) || !slices.Contains(reads[0].Args, any("orders")) {
				t.Errorf("TableSizes narrows by %q %v, want the listing's %q %v", got, reads[0].Args, want, listings[0].Args)
			}
		})
	}
}

// A view sorted by a size column is re-sorted once the figures land: sorted
// while they read "…", it would keep the placeholders' order.
func TestFilledViewResortsWhenItsFiguresLand(t *testing.T) {
	f := pgmotest.New(t)
	f.On("pg_database_size", sizeOf(map[string]int64{"a_small": 1024, "b_big": 1 << 20}))
	f.On("FROM pg_catalog.pg_database d", rowsOf(databaseTypes,
		databaseRow("a_small", false, true, -1),
		databaseRow("b_big", false, true, -1)))
	a, db, sc := detailsApp(f)
	folder := &explorerNode{label: "Databases", data: nodeData{Type: NodeDatabases, conn: sc}}
	db.sorts[sortKeyOf(folder)] = detailSort{col: "Size", desc: true}

	db.ShowNodeDetails(a, folder)
	drainUntil(t, a, func() bool { _, ok := db.cache[folder]; return ok }, "the filled rows to be cached")
	if got := column(db, "Name"); !slices.Equal(got, []string{"b_big", "a_small", "Template Databases"}) {
		t.Errorf("rows by Size, descending = %q, want b_big, a_small, then the blank", got)
	}
	if o := db.rowObjs; len(o) != 3 || o[0].Name != "b_big" {
		t.Errorf("row objects = %+v, want them re-sorted with the rows", o)
	}
}

// A fill the user moved on from stops reading, and nothing it produces is
// cached.
func TestASupersededFillIsNotCached(t *testing.T) {
	f := pgmotest.New(t)
	gate := make(chan struct{})
	f.On("pg_database_size", pgmotest.Hold(gate, sizeOf(map[string]int64{"app": 1})))
	f.On("FROM pg_catalog.pg_database d", rowsOf(databaseTypes, databaseRow("app", false, true, -1)))
	a, db, sc := detailsApp(f)
	folder := &explorerNode{label: "Databases", data: nodeData{Type: NodeDatabases, conn: sc}}
	leaf, _ := newConnectedNode("my_col")

	db.ShowNodeDetails(a, folder)
	drainUntil(t, a, func() bool { _, ok := readContext(f, "pg_database_size"); return ok }, "the size read to reach the server")
	ctx, _ := readContext(f, "pg_database_size")
	db.ShowNodeDetails(a, leaf)
	if ctx.Err() == nil {
		t.Error("the superseded size read is still running")
	}
	close(gate)
	settleDetails(a)
	if _, ok := db.cache[folder]; ok {
		t.Error("the superseded fill's rows were cached")
	}
}

// ---- a database's record ----

// databaseRecord is the Details record of database app on f's connection.
func databaseRecord(t *testing.T, f *pgmotest.Fake) *detailResult {
	t.Helper()
	f.On("FROM pg_catalog.pg_database d", rowsOf(databaseTypes, databaseRow("app", false, true, -1)))
	l := loaderCtx{ctx: context.Background(), sc: &dbconn.ServerConn{Server: f.Server()}}
	folder := l.folder(NodeDatabases, "")
	node := l.node("app", NodeDatabase, "", "app", "app")
	node.Parent = folder
	r := fetchNodeDetails(l.ctx, l.sc, node.snapshot(), detailListing(node))
	if r.err != nil {
		t.Fatal(r.err)
	}
	return r
}

// recordValue is the record's value for prop, "" for none.
func recordValue(r *detailResult, prop string) string {
	for _, row := range r.rows {
		if row[0] == prop {
			return row[1]
		}
	}
	return ""
}

// chartTitles are r's charts' titles, in order.
func chartTitles(r *detailResult) []string {
	var out []string
	for _, c := range r.charts {
		out = append(out, c.Title)
	}
	return out
}

// A database's record adds its size and the two bars, read in its own
// database; a database its pool cannot reach (template0) takes its size
// from Database.Size on this connection and shows no space bar; with
// neither, N/A and no strip.
func TestDatabaseRecordAddsSizeAndCharts(t *testing.T) {
	i8 := []uint32{pgtype.Int8OID, pgtype.Int8OID, pgtype.Int8OID, pgtype.Int8OID}
	refused := pgmotest.Fail(&pgconn.PgError{Code: "55000", Message: `database "app" is not currently accepting connections`})

	f := pgmotest.New(t)
	other := f.Database("app")
	other.On("'main'", rowsOf(i8, []any{int64(3 << 20), int64(1 << 20), int64(1 << 20), int64(0)}))
	other.On("n_live_tup", rowsOf(i8[:2], []any{int64(9), int64(1)}))
	r := databaseRecord(t, f)
	if got := recordValue(r, "Size"); got != "3.0 MB" {
		t.Errorf("Size = %q, want the space read's total", got)
	}
	if got := chartTitles(r); !slices.Equal(got, []string{"SPACE BY KIND (MB)", "ROWS"}) {
		t.Errorf("charts = %q, want both bars", got)
	}

	f = pgmotest.New(t)
	other = f.Database("app")
	other.On("'main'", refused)
	other.On("n_live_tup", refused)
	f.On("pg_database_size", sizeOf(map[string]int64{"app": 7 << 20}))
	r = databaseRecord(t, f)
	if got := recordValue(r, "Size"); got != "7.0 MB" {
		t.Errorf("unreachable: Size = %q, want Database.Size's", got)
	}
	if len(r.charts) != 0 {
		t.Errorf("unreachable: charts = %q, want none", chartTitles(r))
	}

	f = pgmotest.New(t)
	other = f.Database("app")
	other.On("'main'", refused)
	other.On("n_live_tup", rowsOf(i8[:2], []any{int64(9), int64(1)}))
	f.On("pg_database_size", sizeOf(nil))
	r = databaseRecord(t, f)
	if got := recordValue(r, "Size"); got != "N/A" {
		t.Errorf("no size read: Size = %q, want N/A", got)
	}
	if got := chartTitles(r); !slices.Equal(got, []string{"ROWS"}) {
		t.Errorf("no space read: charts = %q, want ROWS alone", got)
	}
}
