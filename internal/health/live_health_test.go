//go:build livedb

package health

import (
	"context"
	"flag"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
)

// livedb is a libpq connection string naming a lab cluster by service
// (docs/verification.md § Credentials in tests): -livedb 'service=pg18'.
var livedb = flag.String("livedb", "", "libpq connection string of a live cluster (service=NAME)")

// liveHealth is a throwaway database with a connection to it.
type liveHealth struct {
	t           *testing.T
	ctx         context.Context
	db          string
	admin, conn *pgx.Conn
	srv         *pgmo.Server
}

func newLiveHealth(t *testing.T) *liveHealth {
	t.Helper()
	if *livedb == "" {
		t.Skip("no -livedb")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	l := &liveHealth{t: t, ctx: ctx, db: fmt.Sprintf("pgms_live_health_%d", time.Now().UnixNano())}
	l.admin = l.connect("postgres")
	l.exec(l.admin, "CREATE DATABASE "+l.db)
	t.Cleanup(func() { l.cleanup("DROP DATABASE " + l.db + " WITH (FORCE)") })
	l.conn = l.connect(l.db)
	l.srv = l.server("")
	return l
}

func (l *liveHealth) connect(db string) *pgx.Conn {
	l.t.Helper()
	cfg, err := pgx.ParseConfig(*livedb)
	if err != nil {
		l.t.Fatal(err)
	}
	cfg.Database = db
	c, err := pgx.ConnectConfig(l.ctx, cfg)
	if err != nil {
		l.t.Fatal(err)
	}
	l.t.Cleanup(func() { c.Close(context.Background()) })
	return c
}

// server is a pgmo Server on the database, as role when one is named.
func (l *liveHealth) server(role string) *pgmo.Server {
	l.t.Helper()
	dsn := *livedb
	if role != "" {
		dsn += " options='-c role=" + role + "'"
	}
	s, err := pgmo.Connect(l.ctx, pgmo.ConnectionOptions{ConnString: dsn, Database: l.db, ApplicationName: "pgms - live health"})
	if err != nil {
		l.t.Fatal(err)
	}
	l.t.Cleanup(s.Close)
	return s
}

func (l *liveHealth) cleanup(stmt string) {
	if _, err := l.admin.Exec(context.Background(), stmt); err != nil {
		l.t.Errorf("%s: %v", stmt, err)
	}
}

func (l *liveHealth) exec(c *pgx.Conn, stmts ...string) {
	l.t.Helper()
	for _, s := range stmts {
		if _, err := c.Exec(l.ctx, s); err != nil {
			l.t.Fatalf("%s: %v", s, err)
		}
	}
}

func (l *liveHealth) run(srv *pgmo.Server, lim Limits, checks ...string) map[string]Result {
	l.t.Helper()
	rep, err := Run(l.ctx, srv, l.db, Options{Checks: checks, Limits: lim})
	if err != nil {
		l.t.Fatal(err)
	}
	out := map[string]Result{}
	for _, r := range rep.Results {
		out[r.Check.ID] = r
	}
	return out
}

// names are what r's findings are about.
func names(r Result) []string {
	var out []string
	for _, f := range r.Findings {
		out = append(out, f.Object.String())
	}
	slices.Sort(out)
	return out
}

// allIDs is every check's, the OnRequest ones too.
func allIDs() []string {
	var ids []string
	for _, c := range Checks {
		ids = append(ids, c.ID)
	}
	return ids
}

// TestLiveHealthDatabase holds each check of a database to a condition it
// must find, beside its near misses, and to a sound database it must not;
// then runs every fix offered and looks again.
func TestLiveHealthDatabase(t *testing.T) {
	l := newLiveHealth(t)
	v19 := l.srv.Version() >= pgmo.PostgreSQL19

	// A sound database: everything passes.
	l.exec(l.conn, `CREATE EXTENSION pgstattuple`,
		`CREATE TABLE sound (id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, up bigint REFERENCES sound, t text)`,
		`CREATE INDEX ON sound (up)`,
		`INSERT INTO sound (t) SELECT 'x' FROM generate_series(1, 100)`)
	sound := l.run(l.srv, Limits{}, allIDs()...)
	for _, c := range Checks {
		if c.Scope != ScopeDatabase {
			continue
		}
		want := Passed
		if c.MinVersion > l.srv.Version() {
			want = NotChecked
		}
		if r := sound[c.ID]; r.Status != want || (want == NotChecked) != (r.Reason != "") {
			t.Errorf("sound database: %s is %s (%s) with %v, want %s", c.ID, r.Status, r.Reason, names(r), want)
		}
	}

	l.exec(l.conn,
		// Indexes. big has the rows; every index on it is unused.
		`CREATE TABLE big (id integer PRIMARY KEY, a integer, b text, u integer)`,
		`INSERT INTO big SELECT g, g, g::text, g FROM generate_series(1, 5000) g`,
		`CREATE INDEX big_a ON big (a)`, `CREATE INDEX big_a_again ON big (a)`, `CREATE INDEX big_a_desc ON big (a DESC)`,
		`CREATE UNIQUE INDEX big_u ON big (u)`, `CREATE INDEX big_u_plain ON big (u)`,
		`CREATE UNIQUE INDEX big_u_nnd ON big (u) NULLS NOT DISTINCT`,
		`CREATE INDEX big_id_plain ON big (id)`,
		`CREATE INDEX "Odd ""name" ON big (b)`,
		`CREATE TABLE dup (x integer PRIMARY KEY, y integer)`, `INSERT INTO dup VALUES (1, 1), (2, 1)`,
		`CREATE TABLE used (id integer PRIMARY KEY, k integer)`, `INSERT INTO used SELECT g, g FROM generate_series(1, 5000) g`,
		`CREATE INDEX used_k ON used (k)`, `ANALYZE used`,
		`SET enable_seqscan = off`, `SELECT count(*) FROM used WHERE k = 5`, `RESET enable_seqscan`,

		// Foreign keys: one bare, one on a partitioned table with an index on
		// one partition only, one with an index on each.
		`CREATE TABLE ref (id integer PRIMARY KEY, big_id integer REFERENCES big)`,
		`CREATE TABLE half (id integer PRIMARY KEY, big_id integer REFERENCES big) PARTITION BY RANGE (id)`,
		`CREATE TABLE half1 PARTITION OF half FOR VALUES FROM (1) TO (10)`, `CREATE TABLE half2 PARTITION OF half FOR VALUES FROM (10) TO (20)`,
		`CREATE INDEX ON half1 (big_id)`,
		`CREATE TABLE each (id integer PRIMARY KEY, big_id integer REFERENCES big) PARTITION BY RANGE (id)`,
		`CREATE TABLE each1 PARTITION OF each FOR VALUES FROM (1) TO (10)`, `CREATE INDEX ON each1 (big_id)`,
		// A key that references a partitioned table has copies on ref2 itself.
		`CREATE TABLE ref2 (id integer PRIMARY KEY, half_id integer REFERENCES half)`,

		// No primary key; a partition's is its parent's to have.
		`CREATE TABLE nopk (a integer)`,
		`CREATE TABLE pnopk (a integer) PARTITION BY RANGE (a)`, `CREATE TABLE pnopk1 PARTITION OF pnopk FOR VALUES FROM (1) TO (10)`,

		// Rows nothing vacuums.
		`CREATE TABLE stale (id integer PRIMARY KEY, pad text) WITH (autovacuum_enabled = off)`,
		`INSERT INTO stale SELECT g, repeat('x', 200) FROM generate_series(1, 20000) g`,
		`ANALYZE stale`, `DELETE FROM stale WHERE id > 2000`,

		// Sequences: by its column, by itself, one that goes round.
		`CREATE TABLE ser (id serial PRIMARY KEY)`, `SELECT setval('ser_id_seq', 2000000000)`,
		`CREATE TABLE idn (id integer GENERATED ALWAYS AS IDENTITY PRIMARY KEY)`, `SELECT setval('idn_id_seq', 1700000000)`,
		`CREATE SEQUENCE short MAXVALUE 100`, `SELECT setval('short', 80)`,
		`CREATE SEQUENCE down INCREMENT -1 MINVALUE -100`, `SELECT setval('down', -95)`,
		`CREATE SEQUENCE round MAXVALUE 100 CYCLE`, `SELECT setval('round', 99)`,
		`CREATE TABLE cyc (id integer PRIMARY KEY)`, `CREATE SEQUENCE roundint AS integer CYCLE OWNED BY cyc.id`, `SELECT setval('roundint', 2147483000)`,
		`CREATE SEQUENCE plenty MAXVALUE 100`, `SELECT setval('plenty', 50)`,

		`CREATE SCHEMA open`, `GRANT CREATE ON SCHEMA open TO PUBLIC`, `CREATE SCHEMA shut`, `GRANT USAGE ON SCHEMA shut TO PUBLIC`,

		// Sorts that spill.
		`SET work_mem = '64kB'`, `SELECT count(*) FROM (SELECT g FROM generate_series(1, 200000) g ORDER BY -g OFFSET 0) x`, `RESET work_mem`,
		`CREATE TABLE queue (id integer PRIMARY KEY) WITH (autovacuum_vacuum_threshold = 1, autovacuum_vacuum_scale_factor = 0)`,
		`INSERT INTO queue SELECT generate_series(1, 1000)`, `DELETE FROM queue`,
		`SELECT pg_stat_force_next_flush()`, `SELECT 1`)
	if _, err := l.conn.Exec(l.ctx, `CREATE UNIQUE INDEX CONCURRENTLY dup_y ON dup (y)`); err == nil {
		t.Fatal("a unique index was built over duplicates")
	}

	lim := DefaultLimits
	lim.UnusedIndexBytes, lim.BloatBytes, lim.TempBytesPerDay = 1, mib, 1000
	lim.CacheBlocks, lim.CacheHit = 1, 1.01
	lim.FreezeOverdue = 1e-12
	ill := l.run(l.srv, lim, allIDs()...)
	public := func(names ...string) []string {
		for i := range names {
			names[i] = "public." + names[i]
		}
		slices.Sort(names)
		return names
	}
	for id, want := range map[string][]string{
		"invalid-indexes":        public("dup_y"),
		"duplicate-indexes":      public("big_a_again", "big_u_plain", "big_u", "big_id_plain"),
		"unindexed-foreign-keys": public("ref", "half", "ref2"),
		"no-primary-key":         public("nopk", "pnopk"),
		"sequence-limit":         public("ser_id_seq", "idn_id_seq", "short", "down"),
		"public-create":          {"open"},
		"cache-hit":              {l.db},
		"temp-files":             {l.db},
		"bloat":                  public("stale"),
	} {
		if r := ill[id]; r.Status != Found || !slices.Equal(names(r), want) {
			t.Errorf("%s is %s (%s) with\n %v, want\n %v", id, r.Status, r.Reason, names(r), want)
		}
	}
	has := func(id, name string) bool { return slices.Contains(names(ill[id]), name) }
	if !has("vacuum-overdue", "public.stale") || has("vacuum-overdue", "public.sound") {
		t.Errorf("vacuum-overdue: %v", names(ill["vacuum-overdue"]))
	}
	if !has("table-age", "public.big") || !has("database-age", l.db) {
		t.Errorf("ages: %v, %v", names(ill["table-age"]), names(ill["database-age"]))
	}
	if v19 != has("autovacuum-score", "public.queue") {
		t.Errorf("autovacuum-score: %s (%s) %v", ill["autovacuum-score"].Status, ill["autovacuum-score"].Reason, names(ill["autovacuum-score"]))
	}
	for name, want := range map[string]bool{"public.big_a": true, `public."Odd ""name"`: true, "public.big_u": false, "public.big_pkey": false,
		"public.used_k": false, "public.dup_y": false} {
		if has("unused-indexes", name) != want {
			t.Errorf("unused-indexes has %s: %v, want %v, in %v", name, !want, want, names(ill["unused-indexes"]))
		}
	}
	for _, f := range ill["sequence-limit"].Findings {
		if want := map[string]Severity{"ser_id_seq": Critical, "idn_id_seq": Warning, "short": Warning, "down": Critical}[f.Object.Name]; f.Severity != want {
			t.Errorf("%s is %s: %s", f.Object.Name, f.Severity, f.Evidence)
		}
	}

	// Every fix is SQL the server takes, and puts right what it is for.
	l.exec(l.conn, `DELETE FROM dup WHERE x = 2`)
	for _, id := range []string{"invalid-indexes", "duplicate-indexes", "unindexed-foreign-keys", "vacuum-overdue", "sequence-limit", "public-create"} {
		for _, f := range ill[id].Findings {
			l.runScript(f.Fix)
		}
	}
	l.exec(l.conn, `SELECT pg_stat_force_next_flush()`, `SELECT 1`)
	healed := l.run(l.srv, Limits{})
	for _, id := range []string{"invalid-indexes", "duplicate-indexes", "unindexed-foreign-keys", "sequence-limit", "public-create", "table-age", "database-age"} {
		if r := healed[id]; r.Status != Passed {
			t.Errorf("after its fixes %s is %s (%s) with %v", id, r.Status, r.Reason, names(r))
		}
	}
	if slices.Contains(names(healed["vacuum-overdue"]), "public.stale") {
		t.Error("stale is still overdue after its fix")
	}
	if _, asked := healed["bloat"]; asked {
		t.Error("bloat ran without being asked for")
	}
	for _, f := range ill["unused-indexes"].Findings {
		if f.Object.Name == `Odd "name` {
			l.runScript(f.Fix)
		}
	}
	for _, f := range ill["table-age"].Findings {
		l.runScript(f.Fix)
	}
}

// runScript runs a fix statement by statement: CONCURRENTLY takes no other.
func (l *liveHealth) runScript(script string) {
	l.t.Helper()
	ran := false
	for _, stmt := range strings.Split(script, ";\n") {
		var code []string
		for _, line := range strings.Split(stmt, "\n") {
			if !strings.HasPrefix(line, "--") && line != "" {
				code = append(code, line)
			}
		}
		if len(code) > 0 {
			ran = true
			l.exec(l.conn, strings.Join(code, "\n"))
		}
	}
	if !ran {
		l.t.Errorf("a fix that runs nothing:\n%s", script)
	}
}

// TestLiveHealthServer is TestLiveHealthDatabase for the server's checks,
// with what a role without privileges is told.
func TestLiveHealthServer(t *testing.T) {
	l := newLiveHealth(t)
	plain, super, md5 := l.db+"_plain", l.db+"_super", l.db+"_md5"
	slot := fmt.Sprintf("pgms_health_%d", time.Now().UnixNano())
	for _, role := range []string{plain, super, md5} {
		l.exec(l.admin, "CREATE ROLE "+role)
		t.Cleanup(func() { l.cleanup("DROP ROLE " + role) })
	}
	l.exec(l.admin, "ALTER ROLE "+super+" SUPERUSER LOGIN",
		"ALTER ROLE "+md5+" LOGIN PASSWORD 'md50123456789abcdef0123456789abcdef'")
	if _, err := l.admin.Exec(l.ctx, "SELECT pg_create_physical_replication_slot($1, true)", slot); err != nil {
		t.Fatal(err)
	}
	dropped := false
	t.Cleanup(func() {
		if !dropped {
			l.cleanup("SELECT pg_drop_replication_slot(" + pgsql.QuoteLiteral(slot) + ")")
		}
	})
	idler := l.connect(l.db)
	l.exec(idler, "BEGIN", "SELECT 1")
	pid := fmt.Sprint(idler.PgConn().PID())
	time.Sleep(1100 * time.Millisecond)

	ids := []string{"old-transactions", "replication-slots", "hba-rules", "md5-passwords", "superuser-logins"}
	lim := DefaultLimits
	lim.IdleInTransaction = time.Second
	ill := l.run(l.srv, lim, ids...)
	for id, name := range map[string]string{"old-transactions": pid, "replication-slots": slot, "md5-passwords": md5, "superuser-logins": super} {
		if r := ill[id]; !slices.Contains(names(r), name) || r.Reason != "" {
			t.Errorf("%s is %s (%s) with %v, want %s among them", id, r.Status, r.Reason, names(r), name)
		}
	}
	// A session outside a transaction is nobody's concern, however old.
	if r := ill["old-transactions"]; slices.Contains(names(r), fmt.Sprint(l.conn.PgConn().PID())) {
		t.Errorf("an idle session is a finding: %v", names(r))
	}
	if r := ill["hba-rules"]; r.Status != Passed {
		t.Errorf("hba-rules is %s (%s) with %v; the lab has no trust line", r.Status, r.Reason, names(r))
	}
	// Under the default limits the session has not been idle long.
	if r := l.run(l.srv, Limits{}, "old-transactions")["old-transactions"]; slices.Contains(names(r), pid) {
		t.Errorf("a transaction a second old is a finding: %v", names(r))
	}

	// The fixes of the session and the slot, those alone: other findings are
	// not this test's to touch.
	for _, id := range []string{"old-transactions", "replication-slots"} {
		for _, f := range ill[id].Findings {
			if f.Object.Name == pid || f.Object.Name == slot {
				l.runScript(f.Fix)
				dropped = dropped || f.Object.Name == slot
			}
		}
	}
	l.exec(l.admin, "ALTER ROLE "+super+" NOSUPERUSER", "ALTER ROLE "+md5+" PASSWORD NULL")
	healed := l.run(l.srv, lim, ids...)
	for id, name := range map[string]string{"old-transactions": pid, "replication-slots": slot, "md5-passwords": md5, "superuser-logins": super} {
		if slices.Contains(names(healed[id]), name) {
			t.Errorf("%s still finds %s", id, name)
		}
	}

	// A role without privileges: refused is not checked, never passed.
	l.exec(l.conn, `CREATE TABLE s (id serial PRIMARY KEY)`, `INSERT INTO s DEFAULT VALUES`, `CREATE EXTENSION pgstattuple`)
	stranger := l.connect("postgres")
	l.exec(stranger, "SELECT 1")
	lim.BloatBytes = 1
	low := l.run(l.server(plain), lim, allIDs()...)
	for id, reason := range map[string]string{
		"hba-rules":        "needs a superuser, or SELECT on pg_hba_file_rules",
		"md5-passwords":    "needs a superuser",
		"bloat":            "needs a superuser or a member of pg_stat_scan_tables",
		"sequence-limit":   "1 sequence could not be read",
		"old-transactions": "needs pg_read_all_stats",
	} {
		if r := low[id]; r.Status == Passed || !strings.Contains(r.Reason, reason) {
			t.Errorf("as a plain role %s is %s (%s), want %q", id, r.Status, r.Reason, reason)
		}
	}
	for _, id := range []string{"invalid-indexes", "duplicate-indexes", "unindexed-foreign-keys", "no-primary-key", "table-age", "database-age"} {
		if r := low[id]; r.Status == NotChecked {
			t.Errorf("as a plain role %s is not checked: %s", id, r.Reason)
		}
	}
}
