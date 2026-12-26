package cli

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/pgms/internal/query"
)

// whatIfDoc is a one-scan plan of t at cost, through index when it is given.
func whatIfDoc(cost, index string) []byte {
	node := `"Node Type": "Seq Scan"`
	if index != "" {
		node = `"Node Type": "Index Scan", "Index Name": "` + index + `"`
	}
	return []byte(`[{"Query Text": "SELECT * FROM t", "Plan": {` + node +
		`, "Relation Name": "t", "Alias": "t", "Startup Cost": 0, "Total Cost": ` + cost + `, "Plan Rows": 1, "Plan Width": 4}}]`)
}

func TestPlanWhatIf(t *testing.T) {
	h := newQueryHarness(t)
	h.sess.whatIfRes = &query.WhatIfResult{
		Result: &query.Result{Statements: 1, PlanJSON: whatIfDoc("8", "<13602>btree_t_id")},
		Before: whatIfDoc("200", "t_old"),
		Indexes: []query.WhatIfIndex{
			{Text: "CREATE INDEX ON t (id)", Names: []string{"<13602>btree_t_id"}, Size: 4096},
			{Text: "CREATE INDEX ON p (id)", Names: []string{"<13603>btree_p_id"}, Size: -1, Partitioned: true},
			{Text: "t_old", Names: []string{"t_old"}, Size: -1, Hidden: true},
		},
	}
	r := h.run(t, "", "plan", "estimated", "-p", "dev", "--sql", "SELECT * FROM t", "-o", "json",
		"--hypothetical-index", "CREATE INDEX ON t (id);", "--hypothetical-index", "CREATE INDEX ON p (id)", "--hide-index", "T_old")
	if r.exit != 0 {
		t.Fatalf("exit %d\n%s", r.exit, r.stdout)
	}
	if w := h.sess.whatIf; !slices.Equal(w.Create, []string{"CREATE INDEX ON t (id)", "CREATE INDEX ON p (id)"}) || !slices.Equal(w.Hide, []string{"t_old"}) {
		t.Errorf("asked for %+v", w)
	}
	env := envelope(t, r.stdout)
	if got := fmt.Sprint(resultSet(env, "cost_comparison")["rows"]); got != "[[1 200 8 -96]]" {
		t.Errorf("cost_comparison %s", got)
	}
	want := "[[1 hypothetical CREATE INDEX ON t (id) true 4096 <13602>btree_t_id <nil>] " +
		"[2 hypothetical CREATE INDEX ON p (id) false <nil> <13603>btree_p_id <nil>] [3 hidden t_old true <nil> t_old <nil>]]"
	if got := fmt.Sprint(resultSet(env, "whatif_indexes")["rows"]); got != want {
		t.Errorf("whatif_indexes %s\nwant %s", got, want)
	}
	// The plan itself is the second one.
	if got := fmt.Sprint(resultSet(env, "statements")["rows"]); !strings.Contains(got, " 8 ") {
		t.Errorf("statements %s", got)
	}
}

func TestPlanWhatIfRefusals(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--hypothetical-index", "DROP TABLE t"}, "not a CREATE INDEX statement: DROP TABLE t"},
		{[]string{"--hypothetical-index", " "}, "it holds no statement"},
		{[]string{"--hide-index", "a.b.c"}, "too many dots"},
		{[]string{"--hide-index", ""}, "the name is empty"},
	} {
		h := newQueryHarness(t)
		h.dialled = 0
		r := h.run(t, "", append([]string{"plan", "estimated", "-p", "dev", "--sql", "SELECT 1"}, c.args...)...)
		if r.exit != 2 || !strings.Contains(r.stdout, c.want) || h.dialled != 0 {
			t.Errorf("%q: exit %d, dialled %d\n%s", c.args, r.exit, h.dialled, r.stdout)
		}
	}
	for state, want := range map[query.HypoPGState]string{
		query.HypoPGMissing:     "hypopg is not installed in database app",
		query.HypoPGUnavailable: "the server does not have the extension hypopg",
		query.HypoPGOld:         "needs hypopg 1.4.0",
	} {
		h := newQueryHarness(t)
		h.sess.whatIfRes = &query.WhatIfResult{Result: &query.Result{}, HypoPG: state}
		r := h.run(t, "", "plan", "estimated", "-p", "dev", "--sql", "SELECT 1", "--hide-index", "i")
		if r.exit != 11 || !strings.Contains(r.stdout, want) {
			t.Errorf("%v: exit %d\n%s", state, r.exit, r.stdout)
		}
	}
}

func TestPlanSuggestIndexes(t *testing.T) {
	h := newQueryHarness(t)
	h.sess.whatIfRes = &query.WhatIfResult{
		Result:  &query.Result{Statements: 1, PlanJSON: whatIfDoc("8", "<13602>btree_t_a_b"), Messages: []query.Message{{Text: "not measured"}}},
		Before:  whatIfDoc("200", ""),
		Indexes: []query.WhatIfIndex{{Text: "CREATE INDEX ON s.t (a, b)", Names: []string{"<13602>btree_t_a_b"}, Size: 4096, Extends: []string{"t_a", "Old"}}},
	}
	r := h.run(t, "", "plan", "estimated", "-p", "dev", "--sql", "SELECT * FROM t", "-o", "json", "--suggest-indexes")
	if r.exit != 0 || !strings.Contains(r.stdout, "not measured") {
		t.Fatalf("exit %d\n%s", r.exit, r.stdout)
	}
	env := envelope(t, r.stdout)
	want := `[[1 suggested CREATE INDEX ON s.t (a, b) true 4096 <13602>btree_t_a_b t_a, "Old"]]`
	if got := fmt.Sprint(resultSet(env, "whatif_indexes")["rows"]); got != want {
		t.Errorf("whatif_indexes %s\nwant %s", got, want)
	}
	h = newQueryHarness(t)
	h.dialled = 0
	r = h.run(t, "", "plan", "estimated", "-p", "dev", "--sql", "SELECT 1", "--suggest-indexes", "--hide-index", "i")
	if r.exit != 2 || !strings.Contains(r.stdout, "--suggest-indexes cannot go with") || h.dialled != 0 {
		t.Errorf("with --hide-index: exit %d, dialled %d\n%s", r.exit, h.dialled, r.stdout)
	}
}
