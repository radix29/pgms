//go:build livedb

package query

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/explain"
)

// whatIfDatabase makes a throwaway database with the hypopg extension in a
// schema off the search_path (unless extension is false), and a session on
// it.
func whatIfDatabase(t *testing.T, extension bool) *Session {
	t.Helper()
	admin := liveSession(t)
	name := fmt.Sprintf("pgms_test_%08x", rand.Uint32())
	mustRun(t, admin, "CREATE DATABASE "+name)
	t.Cleanup(func() { mustRun(t, admin, "DROP DATABASE "+name+" WITH (FORCE)") })
	s := liveSessionOn(t, name)
	if extension {
		mustRun(t, s, `CREATE SCHEMA "Ext"; CREATE EXTENSION hypopg SCHEMA "Ext"`)
	}
	mustRun(t, s, `CREATE TABLE t AS SELECT g AS id, g % 1000 AS k, md5(g::text) AS s FROM generate_series(1, 50000) g;
		CREATE INDEX t_k ON t (k);
		CREATE TABLE p (id int, k int) PARTITION BY RANGE (id);
		CREATE TABLE p1 PARTITION OF p FOR VALUES FROM (0) TO (20000);
		CREATE TABLE p2 PARTITION OF p FOR VALUES FROM (20000) TO (90000);
		INSERT INTO p SELECT id, k FROM t;
		CREATE INDEX "P k" ON p (k);
		ANALYZE`)
	return s
}

func mustRun(t *testing.T, s *Session, sql string) *Result {
	t.Helper()
	res := s.Execute(context.Background(), sql)
	if res.HasErrors() {
		t.Fatal(texts(res))
	}
	return res
}

// whatIfLeft is what the session holds of hypopg's: hypothetical, hidden.
func whatIfLeft(t *testing.T, s *Session) string {
	t.Helper()
	res := mustRun(t, s, `SELECT (SELECT count(*) FROM "Ext".hypopg()), (SELECT count(*) FROM "Ext".hypopg_hidden_indexes())`)
	return strings.Join(res.Sets[0].Rows[0], ",")
}

func wantClean(t *testing.T, s *Session, what, want string) {
	t.Helper()
	if got := whatIfLeft(t, s); got != want {
		t.Errorf("%s: the session holds %s, want %s", what, got, want)
	}
}

func statement(t *testing.T, doc []byte, i int) *explain.Statement {
	t.Helper()
	p, err := explain.Parse(doc)
	if err != nil {
		t.Fatalf("%v\n%s", err, doc)
	}
	return p.Statements[i]
}

func TestLiveWhatIf(t *testing.T) {
	s := whatIfDatabase(t, true)
	ctx := context.Background()

	// A hypothetical index is used by the second plan alone; a hidden one by
	// the first alone, its partitions' too.
	res := s.ExplainWhatIf(ctx, "SELECT * FROM t WHERE id = 5; SELECT * FROM t WHERE k = 5; SELECT * FROM p WHERE k = 5",
		WhatIf{Create: []string{"CREATE INDEX CONCURRENTLY ON t (id)", "CREATE INDEX ON p (id)"}, Hide: []string{"t_k", `public."P k"`}})
	if res.HasErrors() || res.Tx != TxIdle || len(res.Indexes) != 4 || res.HypoPG != HypoPGUsable {
		t.Fatalf("%q, %+v", texts(res.Result), res.Indexes)
	}
	made, part, hidden, hiddenPart := res.Indexes[0], res.Indexes[1], res.Indexes[2], res.Indexes[3]
	if made.UsedIn(statement(t, res.Before, 0)) || !made.UsedIn(statement(t, res.PlanJSON, 0)) || made.UsedIn(statement(t, res.PlanJSON, 1)) {
		t.Errorf("hypothetical %+v\n%s", made, res.PlanJSON)
	}
	if made.Size < 1<<19 || made.Size > 1<<22 || made.Partitioned || part.Size != -1 || !part.Partitioned {
		t.Errorf("sizes %+v %+v", made, part)
	}
	if !hidden.UsedIn(statement(t, res.Before, 1)) || hidden.UsedIn(statement(t, res.PlanJSON, 1)) {
		t.Errorf("hidden %+v", hidden)
	}
	if len(hiddenPart.Names) != 2 || !hiddenPart.UsedIn(statement(t, res.Before, 2)) || hiddenPart.UsedIn(statement(t, res.PlanJSON, 2)) {
		t.Errorf("hidden partitioned %+v", hiddenPart)
	}
	if a, b := statement(t, res.Before, 0).TotalCost(), statement(t, res.PlanJSON, 0).TotalCost(); b >= a {
		t.Errorf("cost %v, then %v", a, b)
	}
	wantClean(t, s, "after a run", "0,0")

	// A failure part-way leaves nothing, whichever half it is in.
	for _, w := range []WhatIf{
		{Create: []string{"CREATE INDEX ON t (id)", "CREATE INDEX ON t (nope)"}},
		{Create: []string{"CREATE INDEX ON t USING gin (s)"}},
		{Create: []string{"CREATE INDEX ON t (id)"}, Hide: []string{"t_k", "nope"}},
		{Hide: []string{"t_k", "t"}},
		{Hide: []string{"t_k", "t_k"}},
	} {
		res := s.ExplainWhatIf(ctx, "SELECT 1", w)
		if !res.HasErrors() || res.PlanJSON != nil || res.Tx != TxIdle {
			t.Errorf("%+v: %q", w, texts(res.Result))
		}
		wantClean(t, s, fmt.Sprint(w), "0,0")
	}

	// The script's own error comes first, with its line.
	res = s.ExplainWhatIf(ctx, "SELECT 1;\nSELECT nope FROM t", WhatIf{Create: []string{"CREATE INDEX ON t (id)"}})
	if !res.HasErrors() || res.Messages[len(res.Messages)-1].Line != 2 {
		t.Errorf("script error: %q", texts(res.Result))
	}

	// The user's own hypothetical and hidden indexes stay.
	mustRun(t, s, `SELECT * FROM "Ext".hypopg_create_index('CREATE INDEX ON t (s)'); SELECT "Ext".hypopg_hide_index('"P k"'::regclass)`)
	res = s.ExplainWhatIf(ctx, "SELECT * FROM t WHERE s = 'x'", WhatIf{Create: []string{"CREATE INDEX ON t (id)"}, Hide: []string{"t_k"}})
	if res.HasErrors() || statement(t, res.Before, 0).Root.NodeType == "Seq Scan" {
		t.Errorf("own indexes: %q", texts(res.Result))
	}
	wantClean(t, s, "with the user's own", "1,1")
	mustRun(t, s, `SELECT "Ext".hypopg_reset(); SELECT "Ext".hypopg_unhide_all_indexes()`)
}

// Inside a transaction block the run leaves the block open and healthy, a
// failed definition included; a failed block is refused.
func TestLiveWhatIfInTransaction(t *testing.T) {
	s := whatIfDatabase(t, true)
	ctx := context.Background()
	mustRun(t, s, "BEGIN; CREATE TABLE mine AS SELECT g AS a FROM generate_series(1, 20000) g; ANALYZE mine")
	res := s.ExplainWhatIf(ctx, "SELECT * FROM mine WHERE a = 1", WhatIf{Create: []string{"CREATE INDEX ON mine (a)"}, Hide: []string{"t_k"}})
	if res.HasErrors() || res.Tx != TxActive || !res.Indexes[0].UsedIn(statement(t, res.PlanJSON, 0)) {
		t.Fatalf("%q, tx %v", texts(res.Result), res.Tx)
	}
	wantClean(t, s, "in a block", "0,0")
	res = s.ExplainWhatIf(ctx, "SELECT 1", WhatIf{Create: []string{"CREATE INDEX ON mine (a)", "CREATE INDEX ON mine (b)"}})
	if !res.HasErrors() || res.Tx != TxActive {
		t.Fatalf("bad definition: %q, tx %v", texts(res.Result), res.Tx)
	}
	wantClean(t, s, "a bad definition in a block", "0,0")
	s.Execute(ctx, "SELECT 1/0")
	if res := s.ExplainWhatIf(ctx, "SELECT 1", WhatIf{Hide: []string{"t_k"}}); !res.HasErrors() || res.Tx != TxFailed {
		t.Errorf("failed block: %q, tx %v", texts(res.Result), res.Tx)
	}
	mustRun(t, s, "ROLLBACK")
}

// $n binds in both plans, and an EXECUTE is planned for its values though the
// session has a generic plan of it.
func TestLiveWhatIfParameters(t *testing.T) {
	s := whatIfDatabase(t, true)
	ctx := context.Background()
	w := WhatIf{Create: []string{"CREATE INDEX ON t (id)"}}
	res := s.ExplainWhatIf(ctx, "SELECT * FROM t WHERE id = $1", w, WithParams([]Param{{Value: "5", OID: 23}}))
	if res.HasErrors() || !res.Indexes[0].UsedIn(statement(t, res.PlanJSON, 0)) {
		t.Errorf("$1: %q\n%s", texts(res.Result), res.PlanJSON)
	}
	mustRun(t, s, "PREPARE q (int) AS SELECT * FROM t WHERE id = $1; SET plan_cache_mode = force_generic_plan; EXECUTE q (5)")
	res = s.ExplainWhatIf(ctx, "EXECUTE q (5)", w)
	if res.HasErrors() || !res.Indexes[0].UsedIn(statement(t, res.PlanJSON, 0)) {
		t.Errorf("EXECUTE: %q\n%s", texts(res.Result), res.PlanJSON)
	}
	if got := mustRun(t, s, "SHOW plan_cache_mode").Sets[0].Rows[0][0]; got != "force_generic_plan" {
		t.Errorf("plan_cache_mode is now %s", got)
	}
}

// A cancel at any moment leaves the session usable and clean.
func TestLiveWhatIfCancel(t *testing.T) {
	s := whatIfDatabase(t, true)
	script := strings.Repeat("SELECT * FROM t a JOIN t b USING (id) JOIN t c USING (id) JOIN p d USING (id) WHERE a.k = 3;\n", 5)
	w := WhatIf{Create: []string{"CREATE INDEX ON t (id)", "CREATE INDEX ON t (s)", "CREATE INDEX ON p (id)"}, Hide: []string{"t_k", `"P k"`}}
	cancelled := 0
	for d := time.Millisecond; d < 60*time.Millisecond; d += time.Millisecond {
		ctx, cancel := context.WithTimeout(context.Background(), d)
		res := s.ExplainWhatIf(ctx, script, w)
		cancel()
		if res.SessionLost || res.Tx != TxIdle {
			t.Fatalf("after %v: %q", d, texts(res.Result))
		}
		if res.HasErrors() {
			cancelled++
		}
		wantClean(t, s, "cancelled after "+d.String(), "0,0")
	}
	if cancelled < 10 {
		t.Errorf("only %d runs were cancelled", cancelled)
	}
}

func TestLiveWhatIfWithoutHypoPG(t *testing.T) {
	s := whatIfDatabase(t, false)
	res := s.ExplainWhatIf(context.Background(), "SELECT 1", WhatIf{Hide: []string{"t_k"}})
	if !res.HasErrors() || res.HypoPG != HypoPGMissing || !strings.Contains(texts(res.Result)[0], "CREATE EXTENSION hypopg") {
		t.Errorf("%v %q", res.HypoPG, texts(res.Result))
	}
	mustRun(t, s, `CREATE SCHEMA "Ext"; CREATE EXTENSION hypopg SCHEMA "Ext" VERSION '1.3.1'`)
	res = s.ExplainWhatIf(context.Background(), "SELECT 1", WhatIf{Hide: []string{"t_k"}})
	if res.HypoPG != HypoPGOld {
		t.Errorf("1.3.1, hiding: %v %q", res.HypoPG, texts(res.Result))
	}
	res = s.ExplainWhatIf(context.Background(), "SELECT * FROM t WHERE id = 5", WhatIf{Create: []string{"CREATE INDEX ON t (id)"}})
	if res.HasErrors() || !res.Indexes[0].UsedIn(statement(t, res.PlanJSON, 0)) {
		t.Errorf("1.3.1: %q", texts(res.Result))
	}
}

// A role needs SELECT on the table and USAGE on the extension's schema.
func TestLiveWhatIfPrivileges(t *testing.T) {
	s := whatIfDatabase(t, true)
	role := fmt.Sprintf("pgms_test_%08x", rand.Uint32())
	mustRun(t, s, "CREATE ROLE "+role+`; GRANT USAGE ON SCHEMA "Ext" TO `+role+"; GRANT SELECT ON t TO "+role)
	t.Cleanup(func() { mustRun(t, s, "RESET ROLE; DROP OWNED BY "+role+"; DROP ROLE "+role) })
	mustRun(t, s, "SET ROLE "+role)
	w := WhatIf{Create: []string{"CREATE INDEX ON t (id)"}, Hide: []string{"t_k"}}
	if res := s.ExplainWhatIf(context.Background(), "SELECT * FROM t WHERE id = 5", w); res.HasErrors() {
		t.Errorf("%q", texts(res.Result))
	}
	w.Create = []string{"CREATE INDEX ON p (id)"}
	res := s.ExplainWhatIf(context.Background(), "SELECT * FROM t WHERE id = 5", w)
	if !res.HasErrors() || !strings.Contains(texts(res.Result)[len(res.Messages)-1], "permission denied for table") {
		t.Errorf("no SELECT: %q", texts(res.Result))
	}
	mustRun(t, s, "RESET ROLE; REVOKE USAGE ON SCHEMA \"Ext\" FROM "+role+"; SET ROLE "+role)
	res = s.ExplainWhatIf(context.Background(), "SELECT 1", w)
	if !res.HasErrors() || !pgmo.IsPermissionDenied(res.Messages[0].Err) {
		t.Errorf("no USAGE: %q", texts(res.Result))
	}
}
