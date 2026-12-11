package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/core"
)

// tqSetupTypes are pgmo's pg_stat_statements setup read's column types.
var tqSetupTypes = []uint32{pgtype.BoolOID, pgtype.TextOID, pgtype.TextOID, pgtype.BoolOID, pgtype.TextOID,
	pgtype.TextOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.TextOID, pgtype.OIDOID, pgtype.BoolOID}

// tqTopTypes are pgmo's Top select list's column types.
func tqTopTypes() []uint32 {
	i8, f8 := uint32(pgtype.Int8OID), uint32(pgtype.Float8OID)
	t := []uint32{pgtype.OIDOID, pgtype.TextOID, pgtype.OIDOID, pgtype.TextOID, pgtype.BoolOID, i8, pgtype.TextOID, pgtype.BoolOID,
		i8, f8, f8, f8, f8, f8, // plans
		i8, f8, f8, f8, f8, f8, i8} // calls … rows
	for range 10 { // shared, local, temp blocks
		t = append(t, i8)
	}
	for range 6 { // block times
		t = append(t, f8)
	}
	t = append(t, i8, i8, i8, i8) // WAL
	for range 5 {                 // JIT
		t = append(t, i8, f8)
	}
	return append(t, i8, i8, pgtype.TimestamptzOID, pgtype.TimestamptzOID, pgtype.TimestamptzOID)
}

// tqTopRow is one Top row: role, database, query id and text, calls and
// total execution milliseconds; every other counter zero.
func tqTopRow(role, dbName string, id int64, query string, calls int64, totalMs float64) []any {
	hidden := id == 0
	r := []any{uint32(10), role, uint32(5), dbName, true, id, query, hidden,
		int64(0), 0.0, 0.0, 0.0, 0.0, 0.0,
		calls, totalMs, 0.0, 0.0, totalMs / float64(max(calls, 1)), 0.0, calls}
	for range 10 {
		r = append(r, int64(0))
	}
	for range 6 {
		r = append(r, 0.0)
	}
	r = append(r, int64(0), int64(0), int64(0), int64(0))
	for range 5 {
		r = append(r, int64(0), 0.0)
	}
	t0 := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	return append(r, int64(0), int64(0), t0, t0, t0)
}

// tqFake answers database app's setup read (extension 1.11 in public,
// CanReset as given) and its Top with a parameterised SELECT, a utility
// statement and another role's hidden one.
func tqFake(t *testing.T, version pgmo.ServerVersion, canReset bool, rows ...[]any) (*pgmotest.Fake, *pgmotest.Fake) {
	f := pgmotest.New(t)
	f.Version = version
	app := f.Database("app")
	app.On("pg_catalog.pg_extension x", tqAnswer(pgmotest.Result{Types: tqSetupTypes,
		Rows: [][]any{{true, "public", "1.11", true, "5000", "top", true, false, "auto", uint32(5), canReset}}}))
	app.On("pg_stat_statements_info", tqAnswer(pgmotest.Result{Types: []uint32{pgtype.Int8OID, pgtype.TimestamptzOID},
		Rows: [][]any{{int64(0), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}}}))
	if rows == nil {
		rows = [][]any{
			tqTopRow("alice", "app", 42, "SELECT a FROM t\nWHERE b = $1", 3, 30),
			tqTopRow("alice", "app", 43, "VACUUM t", 1, 20),
			tqTopRow("bob", "app", 0, "", 2, 10),
		}
	}
	app.On("public.pg_stat_statements($1)", tqAnswer(pgmotest.Result{Types: tqTopTypes(), Rows: rows}))
	return f, app
}

// tqAnswer answers every matching statement with r.
func tqAnswer(r pgmotest.Result) pgmotest.Responder {
	return func(pgmotest.Query) pgmotest.Result { return r }
}

// hostedTopQueries is a panel on app, hosted and laid out, its first read
// landed.
func hostedTopQueries(t *testing.T, f *pgmotest.Fake) *TopQueriesPanel {
	t.Helper()
	a := newTestApp()
	p := NewTopQueriesPanel(a, &db.ServerConn{Server: f.Server()}, "app", false)
	a.panels.AddPanel(p)
	p.SetBounds(0, 0, 160, 40)
	p.Load()
	drainUntil(t, a, func() bool { return !p.busy }, "the read")
	return p
}

// The read goes through the panel's database, narrowed to it by the OID the
// setup read returned; the grid, chart and details follow the rows, and a
// hidden statement shows no text or query id.
func TestTopQueriesReadsAndShows(t *testing.T) {
	f, app := tqFake(t, 160004, true)
	p := hostedTopQueries(t, f)
	if len(p.rows) != 3 {
		t.Fatalf("%d rows; status %q", len(p.rows), p.grid.Status())
	}
	q := app.Queries()[len(app.Queries())-1]
	if !strings.Contains(q.Text, "AND s.dbid = $2") || fmt.Sprint(q.Arg(1)) != "5" || !strings.Contains(q.Text, "LIMIT $3") {
		t.Errorf("Top sent %q %v", q.Text, q.Args)
	}
	if s := p.grid.Status(); !strings.HasPrefix(s, "3 statements of database app by total time") || !strings.Contains(s, "track = top") {
		t.Errorf("summary %q", s)
	}
	rows := tqRows(p.rows)
	if rows[0][0] != "42" || rows[0][len(rows[0])-1] != "SELECT a FROM t WHERE b = $1" || rows[2][0] != "—" ||
		rows[2][len(rows[2])-1] != tqHiddenText {
		t.Errorf("rows %q", rows)
	}
	if bars := tqBars(nil, p.rows, p.order(), 0); len(bars) != 3 || bars[0].Value != 30 || bars[0].Short != "1" {
		t.Errorf("bars %+v", bars)
	}
	c := core.NewBuffer(160, 40)
	p.Draw(c)
	if !strings.Contains(strings.Join(c.Rows(), "\n"), "Order: Total time ▾") {
		t.Errorf("no Order selector:\n%s", strings.Join(c.Rows(), "\n"))
	}
	if d := tqDetailRows(p.rows[0]); d[0][1] != "42" || d[4][1] != "3" {
		t.Errorf("details %q", d[:5])
	}

	// All databases drops the filter.
	p.allDBs = true
	p.Load()
	drainUntil(t, p.app, func() bool { return !p.busy }, "the second read")
	if q := app.Queries()[len(app.Queries())-1]; strings.Contains(q.Text, "AND s.dbid") {
		t.Errorf("All databases still filters: %q", q.Text)
	}
}

// Show Plan is gated on what EXPLAIN can take: not a utility statement, not
// a hidden one, and a parameterised one only from 16 (GENERIC_PLAN). Reset
// follows the role's EXECUTE on the reset function, and Reset Statement is
// refused for a hidden statement, whose zero query id would reset all.
func TestTopQueriesActionGates(t *testing.T) {
	f16, _ := tqFake(t, 160004, true)
	p := hostedTopQueries(t, f16)
	at := func(row int) { p.grid.SetSelectedRow(row) }

	at(0)
	if p.actDisabled(tqActShowPlan) || p.actDisabled(tqActOpen) || p.actDisabled(tqActReset) || p.actDisabled(tqActResetAll) {
		t.Errorf("16, a SELECT: show %v open %v reset %v all %v", p.actDisabled(tqActShowPlan), p.actDisabled(tqActOpen),
			p.actDisabled(tqActReset), p.actDisabled(tqActResetAll))
	}
	at(1)
	if !p.actDisabled(tqActShowPlan) || !strings.Contains(p.actReason(tqActShowPlan), "this is VACUUM") {
		t.Errorf("VACUUM: %q", p.actReason(tqActShowPlan))
	}
	p.rows[1].Query = "CREATE TABLE t (id int)"
	if !p.actDisabled(tqActShowPlan) || !strings.Contains(p.actReason(tqActShowPlan), "this is CREATE") {
		t.Errorf("CREATE without AS: %q", p.actReason(tqActShowPlan))
	}
	p.rows[1].Query = "CREATE TABLE t2 AS SELECT * FROM t"
	if p.actDisabled(tqActShowPlan) {
		t.Errorf("CREATE TABLE AS: %q", p.actReason(tqActShowPlan))
	}
	at(2)
	if !p.actDisabled(tqActShowPlan) || !p.actDisabled(tqActOpen) || !p.actDisabled(tqActReset) || p.actDisabled(tqActResetAll) {
		t.Error("a hidden statement is actionable")
	}

	f15, _ := tqFake(t, 150010, false)
	p = hostedTopQueries(t, f15)
	p.grid.SetSelectedRow(0)
	if !p.actDisabled(tqActShowPlan) || !strings.Contains(p.actReason(tqActShowPlan), "GENERIC_PLAN") {
		t.Errorf("15, parameters: %q", p.actReason(tqActShowPlan))
	}
	if !p.actDisabled(tqActResetAll) || !strings.Contains(p.actReason(tqActResetAll), "EXECUTE on public.pg_stat_statements_reset") {
		t.Errorf("no EXECUTE: %q", p.actReason(tqActResetAll))
	}
}

// Show Plan EXPLAINs the text in the statement's database, generic only
// for a parameterised one, and opens the server's JSON in a panel.
func TestTopQueriesShowPlan(t *testing.T) {
	f, app := tqFake(t, 160004, true, tqTopRow("alice", "app", 44, "SELECT 1", 1, 1))
	app.On("EXPLAIN", pgmotest.Rows([]any{`[{"Plan": {"Node Type": "Result", "Startup Cost": 0.00, "Total Cost": 0.01, "Plan Rows": 1, "Plan Width": 4}}]`}))
	p := hostedTopQueries(t, f)
	p.grid.SetSelectedRow(0)
	n := p.app.panels.Count()
	p.acts.RunCell(tqActShowPlan)
	drainUntil(t, p.app, func() bool {
		return p.app.panels.Count() == n+1 || strings.HasPrefix(p.grid.Status(), "Show Plan failed")
	}, "the plan's panel")
	qp, ok := p.app.panels.ActivePanel().(*QueryPanel)
	if !ok || qp.Title() != "Plan 44.json" || !strings.Contains(qp.editor.Text(), `"Node Type": "Result"`) {
		t.Fatalf("panel %T %q", p.app.panels.ActivePanel(), p.app.panels.ActivePanel().Title())
	}
	var sent string
	for _, q := range app.Queries() {
		if strings.HasPrefix(q.Text, "EXPLAIN") {
			sent = q.Text
		}
	}
	if !strings.HasSuffix(sent, ")\nSELECT 1") || strings.Contains(sent, "GENERIC_PLAN") {
		t.Errorf("sent %q", sent)
	}
}

func TestTQFirstKeyword(t *testing.T) {
	for in, want := range map[string]string{
		"select 1":                    "SELECT",
		"-- note\n  /* x */ with a":   "WITH",
		"(select 1) union select 2":   "(",
		"create_x":                    "CREATE_X",
		"":                            "",
		"  vacuum analyze t":          "VACUUM",
		"insert into t values ($1)":   "INSERT",
		"'lit'":                       "",
		"EXECUTE p($1)":               "EXECUTE",
		"\tDECLARE c CURSOR FOR …":    "DECLARE",
		"merge into t using s on …":   "MERGE",
		"table t":                     "TABLE",
		"values ($1), ($2)":           "VALUES",
		"refresh materialized view x": "REFRESH",
	} {
		if got := tqFirstKeyword(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if !tqHasWord("CREATE TABLE x as select 1", "AS") || tqHasWord("CREATE TABLE t (\"as\" int, b text) -- as", "AS") ||
		tqHasWord("create table alias (a int)", "AS") {
		t.Error("tqHasWord")
	}
	if !tqHasParams("select $1") || tqHasParams("select '$1'") || tqHasParams("select 1 -- $1") {
		t.Error("tqHasParams")
	}
}

// Every details label shows whole: the grid clips the Property column.
func TestTopQueriesDetailLabelsFit(t *testing.T) {
	st := &pgmo.StatementStats{MinMaxStatsSince: time.Now()}
	for _, r := range tqDetailRows(st) {
		if w := core.DisplayWidth(r[0]); w > tqDetailLabelWidth {
			t.Errorf("%q is %d columns, over %d", r[0], w, tqDetailLabelWidth)
		}
	}
}

// A database without the extension says where to go instead of an empty
// ranking, and reads nothing more.
func TestTopQueriesNotInstalled(t *testing.T) {
	f := pgmotest.New(t)
	app := f.Database("app")
	app.On("pg_catalog.pg_extension x", tqAnswer(pgmotest.Result{Types: tqSetupTypes,
		Rows: [][]any{{false, "", "", true, "5000", "top", true, false, "auto", uint32(5), false}}}))
	p := hostedTopQueries(t, f)
	if s := p.grid.Status(); !strings.HasPrefix(s, "pg_stat_statements is not installed in app") {
		t.Errorf("status %q", s)
	}
	if n := len(app.Queries()); n != 1 || len(p.rows) != 0 || !p.actDisabled(tqActResetAll) {
		t.Errorf("%d statements, %d rows", n, len(p.rows))
	}
}
