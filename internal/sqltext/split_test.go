package sqltext

import (
	"slices"
	"strings"
	"testing"
)

// texts is SplitStatements(script) reduced to the statements' texts, after
// checking each one's Start, Line and Col against the script.
func texts(t *testing.T, script string) []string {
	t.Helper()
	var out []string
	for _, s := range SplitStatements(script) {
		checkStatement(t, script, s)
		out = append(out, s.Text)
	}
	return out
}

// checkStatement fails unless s.Text is the script's text at s.Start and
// s.Line, s.Col name that offset, lines ending at CRLF, CR or LF.
func checkStatement(t *testing.T, script string, s Statement) {
	t.Helper()
	if s.Start < 0 || s.Start+len(s.Text) > len(script) || script[s.Start:s.Start+len(s.Text)] != s.Text {
		t.Fatalf("%q: statement %+v is not the script's text at Start", script, s)
	}
	// Trailing white space can be inside an unterminated literal; leading
	// white space never is. A non-ASCII space is a word rune.
	if s.Text == "" || strings.IndexByte(" \t\r\n\f\v", s.Text[0]) >= 0 {
		t.Fatalf("%q: statement %+v starts with white space", script, s)
	}
	line, lineStart := 0, 0
	for i := 0; i < s.Start; i++ {
		if c := script[i]; c == '\n' || (c == '\r' && (i+1 >= len(script) || script[i+1] != '\n')) {
			line, lineStart = line+1, i+1
		}
	}
	if col := len([]rune(script[lineStart:s.Start])); s.Line != line || s.Col != col {
		t.Fatalf("%q: statement %+v starts at line %d col %d", script, s, line, col)
	}
}

func TestSplitStatements(t *testing.T) {
	tests := []struct {
		name   string
		script string
		want   []string
	}{
		{"empty", "", nil},
		{"only white space and ';'", " ;\n;;\t;", nil},
		{"one, no ';'", "select 1", []string{"select 1"}},
		{"one", "select 1;", []string{"select 1;"}},
		{"two on a line", "select 1; select 2;", []string{"select 1;", "select 2;"}},
		{"last has no ';'", "select 1;\nselect 2\n", []string{"select 1;", "select 2"}},
		{"multi-line", "select a,\n  b\nfrom t;\n", []string{"select a,\n  b\nfrom t;"}},
		{"CRLF kept", "select 'a\r\nb';\r\nselect 2;\r\n", []string{"select 'a\r\nb';", "select 2;"}},
		{"CR only", "select 1;\rselect 2;\r", []string{"select 1;", "select 2;"}},
		// A ';' inside any literal, identifier or comment is none.
		{"in a literal", "select ';';", []string{"select ';';"}},
		{"in an E literal after an escaped quote", `select E'\';';`, []string{`select E'\';';`}},
		{"in a quoted identifier", `select 1 as "a;b";`, []string{`select 1 as "a;b";`}},
		{"in a dollar quote", "do $$ begin perform 1; end $$; select 2;",
			[]string{"do $$ begin perform 1; end $$;", "select 2;"}},
		{"in a tagged dollar quote with $$ inside", "select $f$ $$; $f$;", []string{"select $f$ $$; $f$;"}},
		{"in a line comment", "select 1 -- a; b\n;", []string{"select 1 -- a; b\n;"}},
		{"in a nested block comment", "select 1 /* a /* ; */ ; */;", []string{"select 1 /* a /* ; */ ; */;"}},
		// Comments around statements: a leading "--" comment is dropped, a
		// leading block comment kept, as psql does; comment-only statements
		// are dropped.
		{"leading line comment", "-- header\n\nselect 1;", []string{"select 1;"}},
		{"leading block comment", "/*+ SeqScan(t) */ select 1;", []string{"/*+ SeqScan(t) */ select 1;"}},
		{"line comment after a block one", "-- a\n/* b */\n-- c\nselect 1;", []string{"/* b */\n-- c\nselect 1;"}},
		{"trailing comment", "select 1; -- done", []string{"select 1;"}},
		{"comment-only statement", "/* x */;\nselect 1;", []string{"select 1;"}},
		{"comment inside the last statement", "select 1 -- done", []string{"select 1 -- done"}},
		// psql's rule: parentheses, and a SQL-standard routine body.
		{"rule actions in parentheses", "create rule r as on insert to t do also (select 1; select 2); select 3;",
			[]string{"create rule r as on insert to t do also (select 1; select 2);", "select 3;"}},
		{"begin atomic", "CREATE FUNCTION f() RETURNS int LANGUAGE sql BEGIN ATOMIC SELECT 1; SELECT 2; END; SELECT 3;",
			[]string{"CREATE FUNCTION f() RETURNS int LANGUAGE sql BEGIN ATOMIC SELECT 1; SELECT 2; END;", "SELECT 3;"}},
		{"begin atomic with case", "create or replace procedure p() begin atomic select case when true then 1 end; end; select 2;",
			[]string{"create or replace procedure p() begin atomic select case when true then 1 end; end;", "select 2;"}},
		{"case outside a body is not counted", "create function f() returns int language sql return case when true then 1 end; select 2;",
			[]string{"create function f() returns int language sql return case when true then 1 end;", "select 2;"}},
		{"transaction begin", "begin; select 1; commit;", []string{"begin;", "select 1;", "commit;"}},
		{"begin in another create", "create trigger tr before insert on t for each row execute function begin(); select 1;",
			[]string{"create trigger tr before insert on t for each row execute function begin();", "select 1;"}},
		{"the heuristic resets at ';'", "create table t (a int); begin; select 1;",
			[]string{"create table t (a int);", "begin;", "select 1;"}},
		{"quoted words are no keywords", `create "function" f begin; select 1;`,
			[]string{`create "function" f begin;`, "select 1;"}},
		// Unterminated: the rest of the script is one statement.
		{"unclosed parenthesis", "select (1; select 2;", []string{"select (1; select 2;"}},
		{"unterminated literal", "select 'a;\nselect 2;", []string{"select 'a;\nselect 2;"}},
		{"unterminated dollar quote", "do $$ x; select 2;", []string{"do $$ x; select 2;"}},
		{"stray ')'", "select 1); select 2;", []string{"select 1);", "select 2;"}},
	}
	for _, tt := range tests {
		if got := texts(t, tt.script); !slices.Equal(got, tt.want) {
			t.Errorf("%s: SplitStatements(%q)\n got %q\nwant %q", tt.name, tt.script, got, tt.want)
		}
	}
}

func TestSplitStatementsPositions(t *testing.T) {
	script := "-- a\r\nselect 1;  select\n  2;\r名; /* x */ select 3"
	want := []Statement{
		{"select 1;", 6, 1, 0},
		{"select\n  2;", 17, 1, 11},
		{"名;", 29, 3, 0},
		{"/* x */ select 3", 34, 3, 3},
	}
	if got := SplitStatements(script); !slices.Equal(got, want) {
		t.Errorf("SplitStatements(%q)\n got %+v\nwant %+v", script, got, want)
	}
}
