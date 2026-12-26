//go:build livedb

package maintenance

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
)

// livedb is a libpq connection string naming a lab cluster by service
// (docs/verification.md § Credentials in tests): -livedb 'service=pg18'.
var livedb = flag.String("livedb", "", "libpq connection string of a live cluster (service=NAME)")

// reports collects what Run reports, safe from its poll goroutine.
type reports struct {
	mu   sync.Mutex
	msgs []string
}

func (r *reports) add(m string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.msgs = append(r.msgs, m)
}

func (r *reports) any(sub string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, m := range r.msgs {
		if strings.Contains(m, sub) {
			return true
		}
	}
	return false
}

func (r *reports) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.msgs, "\n")
}

// TestLiveMaintenance runs every command the menu offers against a
// throwaway database, through a Server connected to postgres (each
// database's own pool, as Object Explorer reads it), and checks:
//
//   - each runs, and its Script is the statement pgmo sends;
//   - a VACUUM slowed by vacuum_cost_delay reports its heap scan with block
//     counts, read from the run's own PID;
//   - a VACUUM FULL behind another session's lock reports the wait and the
//     blocker's PID;
//   - a cancelled run fails with context.Canceled;
//   - a NOTICE reaches Result.Notices.
func TestLiveMaintenance(t *testing.T) {
	if *livedb == "" {
		t.Skip("no -livedb")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	src := fmt.Sprintf("pgms_live_maint_%d", time.Now().UnixNano())
	q := pgsql.QuoteIdent

	connect := func(db string) *pgx.Conn {
		t.Helper()
		cfg, err := pgx.ParseConfig(*livedb)
		if err != nil {
			t.Fatal(err)
		}
		cfg.Database = db
		conn, err := pgx.ConnectConfig(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close(context.Background()) })
		return conn
	}
	exec := func(conn *pgx.Conn, stmts ...string) {
		t.Helper()
		for _, s := range stmts {
			if _, err := conn.Exec(ctx, s); err != nil {
				t.Fatalf("%s: %v", s, err)
			}
		}
	}
	admin := connect("postgres")
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+q(src)+" WITH (FORCE)"); err != nil {
			t.Errorf("drop %s: %v", src, err)
		}
	})
	exec(admin, "CREATE DATABASE "+q(src))
	conn := connect(src)
	exec(conn,
		`CREATE SCHEMA app`,
		`CREATE TABLE app.t (id integer PRIMARY KEY, v text)`,
		`INSERT INTO app.t SELECT g, md5(g::text) FROM generate_series(1, 300000) g`,
		`CREATE INDEX t_v_idx ON app.t (v)`,
		`CREATE TABLE app.bare (a integer)`,
		`CREATE MATERIALIZED VIEW app.m AS SELECT id, v FROM app.t`,
		`CREATE UNIQUE INDEX m_id_idx ON app.m (id)`,
	)

	o, err := pgmo.ParseConnectionString(*livedb)
	if err != nil {
		t.Fatal(err)
	}
	o.Database = "postgres"
	srv, err := pgmo.Connect(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)

	rel := Target{Scope: ScopeRelation, DBName: src, Schema: "app", Relation: "t"}
	mv := Target{Scope: ScopeRelation, DBName: src, Schema: "app", Relation: "m", MaterializedView: true}
	idx := Target{Scope: ScopeIndex, DBName: src, Schema: "app", Relation: "t", Index: "t_pkey"}
	mvIdx := Target{Scope: ScopeIndex, DBName: src, Schema: "app", Relation: "m", Index: "m_id_idx"}
	db := Target{Scope: ScopeDatabase, DBName: src}

	type runCase struct {
		op   Op
		want string
	}
	cases := []runCase{
		{Op{Command: Vacuum, Target: rel}, "VACUUM app.t"},
		{Op{Command: Vacuum, Target: rel, Analyze: true}, "VACUUM (ANALYZE) app.t"},
		{Op{Command: Vacuum, Target: rel, Freeze: true}, "VACUUM (FREEZE) app.t"},
		{Op{Command: Vacuum, Target: rel, Full: true}, "VACUUM (FULL) app.t"},
		{Op{Command: Analyze, Target: rel}, "ANALYZE app.t"},
		{Op{Command: Reindex, Target: rel}, "REINDEX TABLE app.t"},
		{Op{Command: Reindex, Target: rel, Concurrently: true}, "REINDEX TABLE CONCURRENTLY app.t"},
		{Op{Command: Reindex, Target: idx}, "REINDEX INDEX app.t_pkey"},
		{Op{Command: Reindex, Target: idx, Concurrently: true}, "REINDEX INDEX CONCURRENTLY app.t_pkey"},
		{Op{Command: Cluster, Target: idx}, "CLUSTER app.t USING t_pkey"},
		{Op{Command: Refresh, Target: mv}, "REFRESH MATERIALIZED VIEW app.m"},
		{Op{Command: Refresh, Target: mv, Concurrently: true}, "REFRESH MATERIALIZED VIEW CONCURRENTLY app.m"},
		{Op{Command: Vacuum, Target: mv}, "VACUUM app.m"},
		{Op{Command: Analyze, Target: mv}, "ANALYZE app.m"},
		{Op{Command: Reindex, Target: mv}, "REINDEX TABLE app.m"},
		{Op{Command: Reindex, Target: mvIdx}, "REINDEX INDEX app.m_id_idx"},
		{Op{Command: Cluster, Target: mvIdx}, "CLUSTER app.m USING m_id_idx"},
		{Op{Command: Vacuum, Target: db}, "VACUUM"},
		{Op{Command: Vacuum, Target: db, Analyze: true}, "VACUUM (ANALYZE)"},
		{Op{Command: Analyze, Target: db}, "ANALYZE"},
		{Op{Command: Reindex, Target: db}, "REINDEX DATABASE " + q(src)},
	}
	if srv.Version() >= pgmo.PostgreSQL19 {
		cases = append(cases, []runCase{
			{Op{Command: Repack, Target: rel}, "REPACK app.t"},
			{Op{Command: Repack, Target: rel, Analyze: true}, "REPACK (ANALYZE) app.t"},
			{Op{Command: Repack, Target: rel, Concurrently: true}, "REPACK (CONCURRENTLY) app.t"},
			{Op{Command: Repack, Target: idx}, "REPACK app.t USING INDEX t_pkey"},
			{Op{Command: Repack, Target: idx, Concurrently: true}, "REPACK (CONCURRENTLY) app.t USING INDEX t_pkey"},
			{Op{Command: Repack, Target: mv, Analyze: true}, "REPACK (ANALYZE) app.m"},
			{Op{Command: Repack, Target: mvIdx}, "REPACK app.m USING INDEX m_id_idx"},
			{Op{Command: Repack, Target: db}, "REPACK"},
			{Op{Command: Repack, Target: db, UsingIndex: true}, "REPACK USING INDEX"},
		}...)
	} else if _, err := Script(ctx, srv, Op{Command: Repack, Target: rel}); !errors.Is(err, pgmo.ErrUnsupportedVersion) {
		t.Errorf("REPACK on %s: %v, want ErrUnsupportedVersion", srv.Version(), err)
	}
	for _, c := range cases {
		text, err := Script(ctx, srv, c.op)
		if err != nil {
			t.Fatalf("script %s on %s: %v", c.op.Statement(), c.op.Target.Object(), err)
		}
		if got := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(text), ";")); got != c.want {
			t.Errorf("script %s on %s = %q, want %q", c.op.Statement(), c.op.Target.Object(), got, c.want)
		}
		var r reports
		if _, err := Run(ctx, srv, c.op, 50*time.Millisecond, r.add); err != nil {
			t.Errorf("run %s: %v", c.want, err)
		}
	}

	t.Run("vacuum progress", func(t *testing.T) {
		// Dead tuples on every page, and a session default that makes the
		// run's own session (a new connection) vacuum slowly.
		exec(conn, `UPDATE app.t SET v = v || 'x'`)
		exec(admin, "ALTER DATABASE "+q(src)+" SET vacuum_cost_delay = '5ms'",
			"ALTER DATABASE "+q(src)+" SET vacuum_cost_limit = 20")
		defer exec(admin, "ALTER DATABASE "+q(src)+" RESET vacuum_cost_delay",
			"ALTER DATABASE "+q(src)+" RESET vacuum_cost_limit")
		var r reports
		if _, err := Run(ctx, srv, Op{Command: Vacuum, Target: rel}, 100*time.Millisecond, r.add); err != nil {
			t.Fatal(err)
		}
		t.Logf("reports:\n%s", &r)
		if !r.any("Vacuuming app.t: scanning heap, ") || !r.any(" blocks (") {
			t.Errorf("no heap scan with block counts reported:\n%s", &r)
		}
	})

	t.Run("lock wait", func(t *testing.T) {
		blocker := connect(src)
		exec(blocker, "BEGIN", "LOCK TABLE app.t IN ACCESS SHARE MODE")
		var pid int
		if err := blocker.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
			t.Fatal(err)
		}
		var r reports
		done := make(chan error, 1)
		go func() {
			_, err := Run(ctx, srv, Op{Command: Vacuum, Target: rel, Full: true}, 100*time.Millisecond, r.add)
			done <- err
		}()
		want := "waiting for a lock held by PID " + strconv.Itoa(pid)
		deadline := time.Now().Add(10 * time.Second)
		for !r.any(want) && time.Now().Before(deadline) {
			time.Sleep(50 * time.Millisecond)
		}
		exec(blocker, "ROLLBACK")
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if !r.any(want) {
			t.Errorf("no %q reported:\n%s", want, &r)
		}
	})

	t.Run("cancel", func(t *testing.T) {
		blocker := connect(src)
		exec(blocker, "BEGIN", "LOCK TABLE app.t IN ACCESS SHARE MODE")
		defer exec(blocker, "ROLLBACK")
		cctx, stop := context.WithTimeout(ctx, time.Second)
		defer stop()
		_, err := Run(cctx, srv, Op{Command: Vacuum, Target: rel, Full: true}, 100*time.Millisecond, nil)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("cancelled run: err = %v, want context.DeadlineExceeded", err)
		}
	})

	t.Run("notice", func(t *testing.T) {
		res, err := Run(ctx, srv, Op{Command: Reindex, Target: Target{Scope: ScopeRelation, DBName: src, Schema: "app", Relation: "bare"}}, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Notices) != 1 || !strings.Contains(res.Notices[0], "has no indexes") {
			t.Errorf("notices = %q, want the no-indexes NOTICE", res.Notices)
		}
	})
}
