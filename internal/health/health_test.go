package health

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// at is every fake read's time.
var at = time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

// checkWith runs the check id over f, past Run's own reads.
func checkWith(t *testing.T, f *pgmotest.Fake, id string, limit time.Duration, change func(*reader)) Result {
	t.Helper()
	checks, unknown := Select([]string{id})
	if unknown != "" {
		t.Fatalf("no check %s", unknown)
	}
	srv := f.Server()
	r := &reader{srv: srv, db: srv.DatabaseRef(pgmotest.DefaultDatabase), lim: DefaultLimits, rep: &Report{}}
	if change != nil {
		change(r)
	}
	return r.check(t.Context(), checks[0], limit)
}

// Every check has what a report and a command line show of it, and the fields
// that keep it from reading as passed where it says nothing.
func TestChecksAreDescribed(t *testing.T) {
	seen := map[string]bool{}
	server := false
	for _, c := range Checks {
		if c.ID == "" || strings.Trim(c.ID, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" || c.Title == "" || len(c.Title) > maxTitle || c.run == nil || seen[c.ID] {
			t.Errorf("check %+v", *c)
		}
		seen[c.ID] = true
		if c.Scope == ScopeServer {
			server = true
		} else if server {
			t.Errorf("%s, a database's check, comes after a server's", c.ID)
		}
	}
	all, _ := Select(nil)
	if slices.ContainsFunc(all, func(c *Check) bool { return c.OnRequest }) || len(all) == len(Checks) {
		t.Error("a check to be asked for runs unasked")
	}
	if got, _ := Select([]string{"bloat", "invalid-indexes"}); len(got) != 2 || got[0].ID != "invalid-indexes" {
		t.Errorf("Select keeps the report's order: %v", got)
	}
	if _, unknown := Select([]string{"bloat", "nope"}); unknown != "nope" {
		t.Errorf("unknown = %q", unknown)
	}
}

// A check that cannot run says so and why.
func TestNotChecked(t *testing.T) {
	denied := pgmotest.Fail(&pgconn.PgError{Severity: "ERROR", Code: "42501", Message: "permission denied for view pg_hba_file_rules"})
	for _, c := range []struct {
		name, id, want string
		version        pgmo.ServerVersion
		rule           pgmotest.Responder
		limit          time.Duration
		change         func(*reader)
	}{
		{"an older server", "autovacuum-score", "needs PostgreSQL 19 or later; the server is PostgreSQL 18", pgmo.PostgreSQL18, nil, time.Second, nil},
		{"a standby", "vacuum-overdue", "the server is a standby: it does not vacuum, and counts no dead rows", 0, nil, time.Second,
			func(r *reader) { r.rep.Standby = true }},
		{"no privilege", "hba-rules", "needs a superuser, or SELECT on pg_hba_file_rules and EXECUTE on its function", 0, denied, time.Second, nil},
		{"another error", "hba-rules", "the server refused it: out of shared memory", 0,
			pgmotest.Fail(&pgconn.PgError{Severity: "ERROR", Code: "53200", Message: "out of shared memory"}), time.Second, nil},
		{"too slow", "hba-rules", "stopped after 20ms, its time limit", 0, pgmotest.Hold(nil, pgmotest.Rows()), 20 * time.Millisecond, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := pgmotest.New(t)
			if c.version != 0 {
				f.Version = c.version
			}
			if c.rule != nil {
				f.On("pg_hba_file_rules", c.rule)
			}
			if r := checkWith(t, f, c.id, c.limit, c.change); r.Status != NotChecked || r.Reason != c.want {
				t.Errorf("%s: %q, want %q", r.Status, r.Reason, c.want)
			}
		})
	}
}

// The authentication lines the lab's servers do not have.
func TestHBARules(t *testing.T) {
	line := func(n int32, typ, addr, mask, method, problem string) []any {
		return []any{"/etc/pg_hba.conf", n, typ, []string{"all"}, []string{"all"}, addr, mask, method, []string{}, problem}
	}
	f := pgmotest.New(t).On("pg_hba_file_rules", pgmotest.Rows(
		line(1, "local", "", "", "peer", ""),
		line(2, "local", "", "", "trust", ""),
		line(3, "host", "127.0.0.1", "255.255.255.255", "trust", ""),
		line(4, "host", "::1", "ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff", "trust", ""),
		line(5, "host", "10.0.0.0", "255.0.0.0", "trust", ""),
		line(6, "host", "127.0.0.1", "0.0.0.0", "trust", ""),
		line(7, "host", "all", "", "trust", ""),
		line(8, "host", "10.0.0.0", "255.0.0.0", "scram-sha-256", ""),
		line(9, "", "", "", "", `invalid authentication method "trsut"`),
	))
	r := checkWith(t, f, "hba-rules", time.Second, nil)
	want := map[string]Severity{"/etc/pg_hba.conf:2": Warning, "/etc/pg_hba.conf:3": Warning, "/etc/pg_hba.conf:4": Warning,
		"/etc/pg_hba.conf:5": Critical, "/etc/pg_hba.conf:6": Critical, "/etc/pg_hba.conf:7": Critical, "/etc/pg_hba.conf:9": Critical}
	if len(r.Findings) != len(want) {
		t.Errorf("%d findings, want %d: %+v", len(r.Findings), len(want), r.Findings)
	}
	for _, f := range r.Findings {
		if sev, ok := want[f.Object.Name]; !ok || sev != f.Severity {
			t.Errorf("%s: %s (%s)", f.Object.Name, f.Severity, f.Evidence)
		}
	}
}

// Prepared transactions, which the lab's servers do not allow, and sessions
// the server withholds.
func TestPreparedAndHiddenTransactions(t *testing.T) {
	f := pgmotest.New(t)
	f.On("pg_stat_activity", pgmotest.Rows())
	f.On("pg_prepared_xacts", pgmotest.Rows(
		[]any{"it's", uint32(7), "app", "shop", at.Add(-25 * time.Hour), at},
		[]any{"new", uint32(8), "app", "shop", at.Add(-time.Minute), at},
	))
	r := checkWith(t, f, "old-transactions", time.Second, nil)
	if len(r.Findings) != 1 || r.Findings[0].Object.Name != "it's" || r.Findings[0].Severity != Critical ||
		!strings.Contains(r.Findings[0].Evidence, "1 d 1 h") || !strings.Contains(r.Findings[0].Fix, "ROLLBACK PREPARED 'it''s';") {
		t.Errorf("%+v", r)
	}
}

// Requested checkpoints are judged against the timed ones, and by enough of
// both.
func TestCheckpoints(t *testing.T) {
	for _, c := range []struct {
		timed, requested int64
		found            bool
	}{{100, 5, false}, {5, 100, true}, {2, 7, false}, {5, 5, false}, {4, 6, true}} {
		f := pgmotest.New(t)
		f.On("pg_stat_checkpointer", pgmotest.Rows([]any{c.timed, c.requested, int64(0), int64(0), int64(0), int64(0),
			0.0, 0.0, int64(0), int64(0), at, at}))
		f.On("pg_catalog.pg_settings", pgmotest.Fail(errors.New("read after the judgement")))
		r := checkWith(t, f, "checkpoints", time.Second, nil)
		// The setting is read only for a finding, so its failure marks one.
		if got := strings.Contains(r.Reason, "read after the judgement"); got != c.found || !got && r.Status != Passed {
			t.Errorf("%d timed, %d requested: %s (%s)", c.timed, c.requested, r.Status, r.Reason)
		}
	}
}

// The findings come the most severe first, each check's together.
func TestReportOrder(t *testing.T) {
	rep := &Report{Results: []Result{
		{Status: Found, Findings: []Finding{{Check: "a", Severity: Info}, {Check: "a", Severity: Critical}}},
		{Status: Passed},
		{Status: Found, Findings: []Finding{{Check: "b", Severity: Critical}, {Check: "b", Severity: Warning}}},
	}}
	var got []string
	for _, f := range rep.Findings() {
		got = append(got, f.Severity.String()+" "+f.Check)
	}
	if want := []string{"critical a", "critical b", "warning b", "info a"}; !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
	if rep.Count(Found) != 2 || rep.Count(NotChecked) != 0 {
		t.Error("counts")
	}
}

// A run whose context ends stops, and does not call what it cut short
// refused.
func TestRunCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	f := pgmotest.New(t)
	f.On("pg_postmaster_start_time", func(pgmotest.Query) pgmotest.Result { cancel(); return pgmotest.Result{Err: context.Canceled} })
	rep, err := Run(ctx, f.Server(), pgmotest.DefaultDatabase, Options{})
	if !errors.Is(err, context.Canceled) || len(rep.Results) != 0 {
		t.Errorf("%v with %d results", err, len(rep.Results))
	}
	if _, err := Run(t.Context(), f.Server(), pgmotest.DefaultDatabase, Options{Checks: []string{"nope"}}); err == nil {
		t.Error("an unknown check ran")
	}
}

func TestUnits(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{size(5), "5 bytes"}, {size(1536), "1.5 kB"}, {size(3 * gib), "3.0 GB"}, {size(2048 * gib), "2.0 TB"},
		{count(0), "0"}, {count(999), "999"}, {count(1000), "1,000"}, {count(-1234567), "-1,234,567"}, {count(-100), "-100"},
		{age(90 * time.Second), "1 min"}, {age(26 * time.Hour), "1 d 2 h"}, {age(5 * time.Second), "5 s"},
	} {
		if c.got != c.want {
			t.Errorf("%q, want %q", c.got, c.want)
		}
	}
}

// Which of two indexes of one shape is needless: never the one that enforces
// what the other does not, nor one dropped only with its parent's.
func TestDuplicateIndexes(t *testing.T) {
	plain := pgmo.IndexInfo{Immediate: true, Valid: true}
	with := func(change func(*pgmo.IndexInfo)) pgmo.IndexInfo { x := plain; change(&x); return x }
	unique := with(func(x *pgmo.IndexInfo) { x.Unique = true })
	primary := with(func(x *pgmo.IndexInfo) { x.Unique, x.Primary, x.Constraint = true, true, "k" })
	deferred := with(func(x *pgmo.IndexInfo) { x.Unique, x.Immediate, x.Constraint = true, false, "k" })
	nnd := with(func(x *pgmo.IndexInfo) { x.Unique, x.NullsNotDistinct = true, true })
	nndDeferred := with(func(x *pgmo.IndexInfo) {
		x.Unique, x.NullsNotDistinct, x.Immediate, x.Constraint = true, true, false, "k"
	})
	identity := with(func(x *pgmo.IndexInfo) { x.Unique, x.ReplicaIdentity = true, true })
	for _, c := range []struct {
		name string
		a, b pgmo.IndexInfo
		want string // the one reported
	}{
		{"two plain ones", plain, plain, "b"},
		{"a plain one before a unique one", plain, unique, "a"},
		{"a unique one beside the primary key", unique, primary, "a"},
		{"a deferrable constraint and an immediate index", deferred, unique, ""},
		{"NULLS NOT DISTINCT, the stricter", unique, nnd, "a"},
		{"NULLS NOT DISTINCT, but deferrable", nndDeferred, unique, ""},
		{"NULLS NOT DISTINCT beside a constraint without it", with(func(x *pgmo.IndexInfo) { x.Unique, x.Constraint = true, "k" }), nnd, ""},
		{"the replica identity beside the primary key", identity, primary, ""},
		{"an invalid one", plain, with(func(x *pgmo.IndexInfo) { x.Valid = false }), ""},
		{"an exclusion constraint's", plain, with(func(x *pgmo.IndexInfo) { x.Exclusion = true }), ""},
		{"one attached to a parent's", plain, with(func(x *pgmo.IndexInfo) { x.Root, x.RootOID = "r", 9 }), ""},
		{"another shape", plain, with(func(x *pgmo.IndexInfo) { x.Shape = "other" }), ""},
	} {
		c.a.Name, c.a.OID, c.b.Name, c.b.OID = "a", 1, "b", 2
		r := &reader{}
		r.indexes.done, r.indexes.v = true, []*pgmo.IndexInfo{&c.a, &c.b}
		found, _, err := duplicateIndexes(t.Context(), r)
		got := ""
		for _, f := range found {
			got += f.Object.Name
		}
		if err != nil || got != c.want {
			t.Errorf("%s: reports %q, want %q (%v)", c.name, got, c.want, err)
		}
	}
}

// The scores' view lists materialized views among the tables; the finding
// says which it is, so the panel looks for it where it is.
func TestAutovacuumScoreKinds(t *testing.T) {
	f := pgmotest.New(t)
	f.Version = pgmo.PostgreSQL19
	f.On("pg_catalog.pg_settings", pgmotest.Rows([]any{"track_counts", "on", "", "", "", "",
		"superuser", "bool", "default", "", "", []string(nil), "on", "on", "", 0, false, false}))
	score := func(oid uint32, name string) []any {
		return []any{oid, "public", name, 9.0, 0.0, 0.0, 9.0, 0.0, 0.0, true, false, false, at}
	}
	scores := pgmotest.Rows(score(1, "t"), score(2, "m"), score(3, "new"))(pgmotest.Query{})
	scores.Types = []uint32{pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID, pgtype.Float8OID, pgtype.Float8OID, pgtype.Float8OID,
		pgtype.Float8OID, pgtype.Float8OID, pgtype.Float8OID, pgtype.BoolOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.TimestamptzOID}
	f.On("pg_stat_autovacuum_scores", func(pgmotest.Query) pgmotest.Result { return scores })
	res := checkWith(t, f, "autovacuum-score", time.Second, func(r *reader) {
		r.tables.done, r.tables.v = true, []*pgmo.TableUpkeep{
			{OID: 1, Schema: "public", Name: "t", Kind: pgmo.RelationTable},
			{OID: 2, Schema: "public", Name: "m", Kind: pgmo.RelationMaterializedView},
		}
	})
	var got []ObjectKind
	for _, finding := range res.Findings {
		got = append(got, finding.Object.Kind)
	}
	if want := []ObjectKind{KindTable, KindMaterializedView, KindTable}; !slices.Equal(got, want) {
		t.Errorf("kinds = %v, want %v (%+v)", got, want, res)
	}
}
