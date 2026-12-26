package indexadvice

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/pgms/internal/explain"
)

// orders has 10,000 rows, a unique id and an index on (tenant).
func orders() *Table {
	return &Table{Schema: "s", Name: "orders", Rows: 10000, Indexes: []Index{
		{Name: "orders_pkey", Columns: []string{"id"}, Unique: true},
		{Name: "o_tenant", Columns: []string{"tenant"}, Plain: true},
	}}
}

func scanNode(rows int, filter string) string {
	return fmt.Sprintf(`{"Node Type": "Seq Scan", "Relation Name": "orders", "Schema": "s", "Alias": "o", "Plan Rows": %d, "Filter": %s}`,
		rows, quote(filter))
}

func quote(s string) string { b, _ := json.Marshal(s); return string(b) }

func candidates(t *testing.T, node string, tables ...*Table) []string {
	t.Helper()
	plan, err := explain.Parse([]byte(`[{"Plan": ` + node + `}]`))
	if err != nil {
		t.Fatal(err)
	}
	if tables == nil {
		tables = []*Table{orders()}
	}
	byName := map[Relation]*Table{}
	for i, r := range Relations(plan) {
		byName[r] = tables[min(i, len(tables)-1)]
	}
	var out []string
	for _, c := range Candidates(plan, byName) {
		var set []string
		for _, p := range c {
			s := strings.TrimPrefix(p.DDL(), "CREATE INDEX ON s.")
			if len(p.Extends) > 0 {
				s += "+" + strings.Join(p.Extends, ",")
			}
			set = append(set, s)
		}
		out = append(out, strings.Join(set, " & "))
	}
	return out
}

func TestCandidatesOfAFilter(t *testing.T) {
	for _, c := range []struct {
		filter string
		want   []string
	}{
		{"(o.a = 1)", []string{"orders (a)"}},
		{"((o.\"A b\")::text = 'x'::text)", []string{`orders ("A b")`}},
		{"(5 > o.a)", []string{"orders (a)"}},
		{"((o.b > 1) AND (o.a = 1))", []string{"orders (a)", "orders (a, b)", "orders (b)"}},
		{"((o.a = ANY ('{1,2}'::integer[])) AND (o.b = 3))", []string{"orders (b, a)", "orders (b)", "orders (a)"}},
		// The = columns start with those of the index there is.
		{"((o.kind = 'x'::text) AND (o.tenant = 1) AND (o.at > now()))",
			[]string{"orders (tenant, kind)+o_tenant", "orders (tenant, kind, at)+o_tenant", "orders (at)", "orders (kind)"}},
		// A column unique by itself is never in one.
		{"((o.id = 1) AND (o.at > now()))", []string{"orders (at)"}},
		{"(o.tenant = 1)", nil},
		// The sides of an OR go together, but for one served already.
		{"((o.a = 1) OR (o.b = 2))", []string{"orders (a) & orders (b)"}},
		{"((o.a = 1) OR (o.id = 2) OR (o.tenant = 3))", []string{"orders (a)"}},
		{"((o.a = 1) OR (o.b = 2) OR (lower(o.c) = 'x'::text))", nil},
		{"((o.a = 1) OR ((o.a = 2) AND (o.b < 3)))", []string{"orders (a) & orders (a, b)"}},
		// What a B-tree on columns does not serve.
		{"(o.a <> 1)", nil},
		{"(o.a ~~ 'x%'::text)", nil},
		{"(lower(o.a) = 'x'::text)", nil},
		{"((o.a + 1) = 5)", nil},
		{"(o.a = o.b)", nil},
		{"(o.a = ALL ('{1}'::integer[]))", nil},
		{"(NOT (o.a = 1))", nil},
		{"(o.a IS NULL)", nil},
		{"(o.note = ' AND (o.z = 1)'::text)", []string{"orders (note)"}},
	} {
		if got := candidates(t, scanNode(5, c.filter)); !slices.Equal(got, c.want) {
			t.Errorf("%s\n got %q\nwant %q", c.filter, got, c.want)
		}
	}
}

func TestCandidatesNeedSelectivity(t *testing.T) {
	if got := candidates(t, scanNode(999, "(o.a = 1)")); len(got) != 1 {
		t.Errorf("just under a tenth: %q", got)
	}
	if got := candidates(t, scanNode(1000, "(o.a = 1)")); got != nil {
		t.Errorf("a tenth: %q", got)
	}
	// 500 rows for each of two workers and the leader's 0.4 are 1,200.
	parallel := `{"Node Type": "Gather", "Workers Planned": 2, "Plans": [` +
		strings.Replace(scanNode(500, "(o.a = 1)"), `{`, `{"Parallel Aware": true, `, 1) + `]}`
	if got := candidates(t, parallel); got != nil {
		t.Errorf("parallel: %q", got)
	}
	small, unknown := orders(), orders()
	small.Rows, unknown.Rows = 999, -1
	if got := candidates(t, scanNode(5, "(o.a = 1)"), small); got != nil {
		t.Errorf("small table: %q", got)
	}
	if got := candidates(t, scanNode(5000, "(o.a = 1)"), unknown); len(got) != 1 {
		t.Errorf("never analyzed: %q", got)
	}
}

func sorted(keys, filter string) string {
	return `{"Node Type": "Sort", "Sort Key": [` + keys + `], "Plans": [` + scanNode(9000, filter) + `]}`
}

func TestCandidatesOfASort(t *testing.T) {
	for _, c := range []struct {
		keys string
		want []string
	}{
		{`"o.at DESC"`, []string{"orders (at)", "orders (st, at)"}},
		{`"o.at", "o.b DESC"`, []string{"orders (at, b DESC)", "orders (st, at, b DESC)"}},
		{`"o.at DESC NULLS LAST"`, []string{"orders (at DESC NULLS LAST)", "orders (st, at DESC NULLS LAST)"}},
		{`"o.at", "c.x"`, []string{"orders (at)", "orders (st, at)"}},
		{`"o.at", "o.id", "o.b"`, []string{"orders (at)", "orders (st, at)"}},
		{`"c.x", "o.at"`, nil},
		{`"(lower(o.at))"`, nil},
		{`"o.at COLLATE \"C\""`, nil},
	} {
		if got := candidates(t, sorted(c.keys, "(o.st = 'x'::text)")); !slices.Equal(got, c.want) {
			t.Errorf("%s\n got %q\nwant %q", c.keys, got, c.want)
		}
	}
}

func TestCandidatesOfAJoin(t *testing.T) {
	customers := &Table{Schema: "s", Name: "customers", Rows: 5000, Indexes: []Index{{Columns: []string{"id"}, Unique: true}}}
	join := `{"Node Type": "Hash Join", "Hash Cond": "(o.customer = c.id)", "Plans": [` + scanNode(9000, "(o.st = 'x'::text)") +
		`, {"Node Type": "Seq Scan", "Relation Name": "customers", "Schema": "s", "Alias": "c", "Plan Rows": 5000}]}`
	if got := candidates(t, join, orders(), customers); !slices.Equal(got, []string{"orders (customer)", "orders (customer, st)"}) {
		t.Errorf("%q", got)
	}
	// A partition's scan is p_1; the join above names its table, and the
	// index goes on that.
	part := &Table{Schema: "s", Name: "p", Rows: 5000}
	join = `{"Node Type": "Hash Join", "Hash Cond": "(p.ref = c.id)", "Plans": [{"Node Type": "Append", "Plans": [
		{"Node Type": "Seq Scan", "Relation Name": "p_a", "Schema": "s", "Alias": "p_1", "Plan Rows": 5000}]}]}`
	if got := candidates(t, join, part); !slices.Equal(got, []string{"p (ref)"}) {
		t.Errorf("partition: %q", got)
	}
}

func TestBest(t *testing.T) {
	trial := func(cost float64, used bool, extends string, columns ...string) Trial {
		p := Proposed{}
		for _, c := range columns {
			p.Columns = append(p.Columns, Column{Name: c})
		}
		if extends != "" {
			p.Extends = []string{extends}
		}
		return Trial{Candidate{p}, cost, used}
	}
	for name, c := range map[string]struct {
		trials []Trial
		want   int
	}{
		"none":                {nil, -1},
		"under the margin":    {[]Trial{trial(81, true, "", "a")}, -1},
		"at the margin":       {[]Trial{trial(80, true, "", "a")}, 0},
		"not used":            {[]Trial{trial(10, false, "", "a"), trial(50, true, "", "b")}, 1},
		"near tie, narrow":    {[]Trial{trial(10, true, "", "a", "b"), trial(11, true, "", "a")}, 1},
		"no tie":              {[]Trial{trial(10, true, "", "a", "b"), trial(11.1, true, "", "a")}, 0},
		"tie, extends":        {[]Trial{trial(10, true, "", "a", "b"), trial(10.5, true, "x", "b", "a")}, 1},
		"narrow over extends": {[]Trial{trial(10, true, "x", "a", "b"), trial(10.5, true, "", "b")}, 1},
	} {
		if got := Best(100, c.trials); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
}
