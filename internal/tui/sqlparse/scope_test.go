package sqlparse

import (
	"reflect"
	"strings"
	"testing"

	"github.com/radix29/pgms/internal/sqltext"
)

// at parses text with the cursor at its '|' the way the completion provider
// does: the statement's span, its tokens up to the cursor (for Cursor) and
// whole (for ScopeAt).
func at(t *testing.T, text string) (Cursor, Scope) {
	t.Helper()
	i := strings.IndexByte(text, '|')
	if i < 0 {
		t.Fatalf("no cursor in %q", text)
	}
	buf := []rune(text[:i] + text[i+1:])
	upTo := len([]rune(text[:i]))
	start, end := sqltext.StatementSpan(buf, upTo)
	prefix := Tokenize(buf, start, upTo)
	c := CursorAt(buf, prefix, upTo)
	from := upTo
	if prefix.State == sqltext.ModeQuotedIdent {
		quoted, _ := sqltext.Next(buf, prefix.QuoteStart, len(buf), sqltext.State{})
		from = quoted.End
	}
	whole := append(append([]Token{}, prefix.Tokens...), Tokenize(buf, from, end).Tokens...)
	return c, ScopeAt(whole, upTo)
}

func refNames(refs []FromRef) []string {
	var out []string
	for _, r := range refs {
		s := r.Name
		if r.Schema != "" {
			s = r.Schema + "." + s
		}
		if r.Derived != nil {
			s = "(derived)"
		}
		if r.Call {
			s += "()"
		}
		if r.Alias != "" {
			s += " " + r.Alias
		}
		if len(r.ColumnAliases) > 0 {
			s += "(" + strings.Join(r.ColumnAliases, ",") + ")"
		}
		out = append(out, s)
	}
	return out
}

func TestCursorAt(t *testing.T) {
	for _, c := range []struct {
		text   string
		prefix string
		chain  []string
		member bool
		cast   bool
		quoted bool
	}{
		{text: "SELECT |", prefix: ""},
		{text: "SELECT Ord|", prefix: "Ord"},
		{text: "SELECT a.|", chain: []string{"a"}, member: true},
		{text: "SELECT A.b|", prefix: "b", chain: []string{"a"}, member: true},
		{text: `SELECT "A".b|`, prefix: "b", chain: []string{"A"}, member: true},
		{text: `SELECT s.t.c|`, prefix: "c", chain: []string{"s", "t"}, member: true},
		{text: `SELECT f(x).|`, member: true},
		{text: `SELECT x::te|`, prefix: "te", cast: true},
		{text: `SELECT * FROM "Ord|`, prefix: "Ord", quoted: true},
		{text: `SELECT * FROM public."Ord|`, prefix: "Ord", quoted: true, chain: []string{"public"}, member: true},
		{text: `SELECT * FROM or|`, prefix: "or"}, // a keyword on the way to orders
		{text: `SELECT 'a|`, prefix: ""},
	} {
		got, _ := at(t, c.text)
		if got.Prefix != c.prefix || !reflect.DeepEqual(got.Chain, c.chain) || got.MemberAccess != c.member ||
			got.AfterCast != c.cast || got.Quoted != c.quoted {
			t.Errorf("%s: got %+v", c.text, got)
		}
	}
}

func TestScopeRefs(t *testing.T) {
	for _, c := range []struct {
		text   string
		refs   []string
		clause Clause
	}{
		{"SELECT | FROM orders o JOIN app.items AS i ON i.id = o.id", []string{"orders o", "app.items i"}, ClauseColumn},
		{"SELECT * FROM orders o, |", []string{"orders o"}, ClauseTable},
		{"SELECT * FROM orders o WHERE |", []string{"orders o"}, ClauseColumn},
		{"SELECT * FROM ONLY orders * o WHERE |", []string{"orders o"}, ClauseColumn},
		{"SELECT * FROM a NATURAL LEFT JOIN b USING (|)", []string{"a", "b"}, ClauseColumn},
		{"SELECT * FROM a JOIN b USING (id) WHERE |", []string{"a", "b"}, ClauseColumn},
		{"SELECT * FROM generate_series(1, 3) WITH ORDINALITY AS g(n, ord) WHERE |", []string{"generate_series() g(n,ord)"}, ClauseColumn},
		{"SELECT * FROM a, LATERAL (SELECT 1) x WHERE |", []string{"a", "(derived) x"}, ClauseColumn},
		{"SELECT * FROM (a JOIN b ON true) WHERE |", []string{"a", "b"}, ClauseColumn},
		{"SELECT * FROM t TABLESAMPLE system (10) REPEATABLE (1) s WHERE |", []string{"t s"}, ClauseColumn},
		{"SELECT * FROM f() AS (a int, b text) WHERE |", []string{"f()(a,b)"}, ClauseColumn},
		{"SELECT * FROM t WHERE a IS DISTINCT FROM |", []string{"t"}, ClauseColumn},
		{"SELECT extract(year FROM |) FROM t", []string{"t"}, ClauseColumn},
		{"UPDATE ONLY app.t AS x SET |", []string{"app.t x"}, ClauseColumn},
		{"UPDATE t x SET a = 1 FROM u WHERE |", []string{"t x", "u"}, ClauseColumn},
		{"DELETE FROM t x USING u, |", []string{"t x", "u"}, ClauseTable},
		{"DELETE FROM t USING u WHERE |", []string{"t", "u"}, ClauseColumn},
		{"INSERT INTO t AS x (a) VALUES (1) RETURNING |", []string{"t x"}, ClauseColumn},
		{"INSERT INTO t OVERRIDING SYSTEM VALUE SELECT |", []string{"t"}, ClauseColumn},
		{"INSERT INTO t (a) VALUES (1) ON CONFLICT (a) DO UPDATE SET a = |", []string{"t", "t excluded"}, ClauseColumn},
		{"MERGE INTO t USING s ON t.id = s.id WHEN MATCHED THEN UPDATE SET |", []string{"t", "s"}, ClauseColumn},
		{"MERGE INTO t x USING |", []string{"t x"}, ClauseTable},
		{"SELECT * FROM t FOR UPDATE OF |", []string{"t"}, ClauseUnknown},
		{"TABLE |", nil, ClauseTable},
		{"SELECT 1;\nSELECT * FROM b WHERE |", []string{"b"}, ClauseColumn},
		{"SELECT a, | FROM t GROUP BY a", []string{"t"}, ClauseColumn},
		{"SELECT * FROM t ORDER BY |", []string{"t"}, ClauseColumn},
	} {
		_, s := at(t, c.text)
		if got := refNames(s.Query.FromRefs()); !reflect.DeepEqual(got, c.refs) || s.Clause != c.clause {
			t.Errorf("%s:\n refs %q clause %d, want %q clause %d", c.text, got, s.Clause, c.refs, c.clause)
		}
	}
}

func TestScopeNesting(t *testing.T) {
	text := `WITH RECURSIVE r(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM r WHERE |),
	c AS MATERIALIZED (SELECT id, name AS nm, count(*), x::text, 1 one FROM t)
SELECT * FROM c`
	_, s := at(t, text)
	if got := refNames(s.Query.FromRefs()); !reflect.DeepEqual(got, []string{"r"}) {
		t.Errorf("recursive branch refs = %q", got)
	}
	if len(s.CTEs) != 2 || s.CTEs[0].Name != "r" || !reflect.DeepEqual(s.CTEs[0].Columns, []string{"n"}) || s.CTEs[1].Name != "c" {
		t.Fatalf("CTEs = %+v", s.CTEs)
	}
	var names []string
	for _, it := range s.CTEs[1].Body.Select {
		names = append(names, it.OutputName())
	}
	if want := []string{"id", "nm", "count", "x", "one"}; !reflect.DeepEqual(names, want) {
		t.Errorf("c's output names = %q, want %q", names, want)
	}

	// A correlated subquery sees its parent's refs; a UNION branch does not.
	_, s = at(t, "SELECT * FROM a WHERE EXISTS (SELECT 1 FROM b WHERE b.x = |)")
	if got := refNames(s.Query.From); !reflect.DeepEqual(got, []string{"b"}) || len(s.Outer) != 1 ||
		!reflect.DeepEqual(refNames(s.Outer[0].Query.From), []string{"a"}) {
		t.Errorf("correlated: refs %q, outer %d", got, len(s.Outer))
	}
	_, s = at(t, "SELECT x FROM a UNION SELECT | FROM b")
	if got := refNames(s.Query.From); !reflect.DeepEqual(got, []string{"b"}) || len(s.Outer) != 0 {
		t.Errorf("union branch: refs %q, outer %d", got, len(s.Outer))
	}

	// A derived table's own scope, and its select list from outside.
	_, s = at(t, "SELECT d.| FROM (SELECT a, b AS bb FROM t) d")
	if r := s.Query.From; len(r) != 1 || r[0].Derived == nil || len(r[0].Derived.Select) != 2 || r[0].Derived.Select[1].OutputName() != "bb" {
		t.Errorf("derived: %+v", r)
	}
	_, s = at(t, "SELECT * FROM (SELECT | FROM t) d")
	if got := refNames(s.Query.From); !reflect.DeepEqual(got, []string{"t"}) {
		t.Errorf("inside derived: %q", got)
	}
	_, s = at(t, "SELECT * FROM (VALUES (1, 'a'), (2, 'b')) v(n, s) WHERE |")
	if r := s.Query.From; len(r) != 1 || r[0].Derived == nil || !r[0].Derived.Values || r[0].Derived.ValuesWidth != 2 ||
		!reflect.DeepEqual(r[0].ColumnAliases, []string{"n", "s"}) {
		t.Errorf("values: %+v", r)
	}
}

func TestInsertColumns(t *testing.T) {
	_, s := at(t, "INSERT INTO app.t (a, |) VALUES (1, 2)")
	if !s.InsertColumns || s.Query.Target != 0 || s.Clause != ClauseColumn {
		t.Errorf("in the column list: %+v", s)
	}
	_, s = at(t, "INSERT INTO app.t (a, b) VALUES (|)")
	if s.InsertColumns {
		t.Errorf("in VALUES: InsertColumns set")
	}
}

func TestSelectItemNames(t *testing.T) {
	_, s := at(t, "SELECT |, t.*, s.t.*, a.b, x::double precision, CASE WHEN true THEN 1 END, a + b, a + b AS c FROM t")
	var got []string
	for _, it := range s.Query.Select {
		switch {
		case it.Star:
			got = append(got, "*"+strings.Join(it.StarQual, "."))
		default:
			got = append(got, it.Qualifier+":"+it.OutputName())
		}
	}
	want := []string{"*t", "*s.t", "a:b", ":x", ":case", ":", ":c"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("items = %q, want %q", got, want)
	}
}

func TestKeywordsFitCanonicalScratch(t *testing.T) {
	for _, k := range keywordList {
		if len(k) > maxKeywordLen || strings.ToUpper(k) != k {
			t.Errorf("keyword %q: longer than %d or not upper case", k, maxKeywordLen)
		}
	}
}

// FuzzScope runs the whole pipeline on arbitrary text: it must never panic.
func FuzzScope(f *testing.F) {
	for _, s := range []string{"SELECT * FROM a WHERE |", "WITH x AS (SELECT", "((((", "INSERT INTO t (", `"a"."`, "SELECT a::"} {
		f.Add(s, 3)
	}
	f.Fuzz(func(t *testing.T, s string, at int) {
		buf := []rune(s)
		if len(buf) == 0 {
			return
		}
		upTo := min(max(at, 0), len(buf))
		start, end := sqltext.StatementSpan(buf, upTo)
		prefix := Tokenize(buf, start, upTo)
		CursorAt(buf, prefix, upTo)
		if prefix.State == sqltext.ModeNormal {
			whole := append(prefix.Tokens, Tokenize(buf, upTo, end).Tokens...)
			ScopeAt(whole, upTo)
		}
	})
}
