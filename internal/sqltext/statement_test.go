package sqltext

import (
	"strings"
	"testing"
)

// statementAt is StatementAt over text split at '\n', with the cursor at the
// '|' in it, returning the selected text ("" for none).
func statementAt(text string) string {
	i := strings.IndexByte(text, '|')
	text = text[:i] + text[i+1:]
	before := strings.Split(text[:i], "\n")
	row, col := len(before)-1, len([]rune(before[len(before)-1]))
	var lines [][]rune
	for l := range strings.SplitSeq(text, "\n") {
		lines = append(lines, []rune(l))
	}
	sr, sc, er, ec, ok := StatementAt(lines, row, col)
	if !ok {
		return ""
	}
	if sr == er {
		return string(lines[sr][sc:ec])
	}
	parts := []string{string(lines[sr][sc:])}
	for r := sr + 1; r < er; r++ {
		parts = append(parts, string(lines[r]))
	}
	return strings.Join(append(parts, string(lines[er][:ec])), "\n")
}

func TestStatementAt(t *testing.T) {
	tests := []struct {
		text, want string
	}{
		{"|", ""},
		{"sel|ect 1", "select 1"},
		{"|select 1;\nselect 2;", "select 1;"},
		{"select 1|;\nselect 2;", "select 1;"},
		// Right after the ';' is still the statement it ends.
		{"select 1;|\nselect 2;", "select 1;"},
		// White space between two statements belongs to the next.
		{"select 1; |\nselect 2;", "select 2;"},
		{"select 1;\n|\nselect 2;", "select 2;"},
		{"select 1;\nselect| 2;", "select 2;"},
		// A shared point picks the statement beginning there.
		{"select 1;|select 2;", "select 2;"},
		{"select 1;\n|", ""},
		{"select 1;\n\n  |  ", ""},
		{"select 1;\nselect\n  a|,\n  b\nfrom t;\nselect 3;", "select\n  a,\n  b\nfrom t;"},
		// A comment before the statement is part of its span.
		{"select 1;\n-- next\nselect |2;", "-- next\nselect 2;"},
		// No verb-based cut: two statements with no ';' are one.
		{"select 1\nselect |2", "select 1\nselect 2"},
		// ';' inside literals, dollar quotes, comments and parentheses.
		{"select ';' |;", "select ';' ;"},
		{"do $$\nbegin\n  perform 1;|\nend\n$$;\nselect 2;", "do $$\nbegin\n  perform 1;\nend\n$$;"},
		{"select 1 /* ;\n; */ |+ 1;", "select 1 /* ;\n; */ + 1;"},
		{"create rule r as on insert to t do also (select 1;| select 2);", "create rule r as on insert to t do also (select 1; select 2);"},
		{"create function f() returns int language sql\nbegin atomic\n  select 1;|\nend;\nselect 2;",
			"create function f() returns int language sql\nbegin atomic\n  select 1;\nend;"},
		// A non-ASCII space is a word rune, not trimmed.
		{"select 1;\n |", " "},
	}
	for _, tt := range tests {
		if got := statementAt(tt.text); got != tt.want {
			t.Errorf("StatementAt(%q) = %q, want %q", tt.text, got, tt.want)
		}
	}
}

// What Ctrl+Enter selects F5 runs as one statement: SplitStatements over the
// selection gives back a single statement, the selection less any leading
// line comment.
func TestStatementAtSelectsWhatSplitStatementsRuns(t *testing.T) {
	text := "select 1; select 2;\n-- c\ncreate function f() returns int language sql begin atomic select 1; end;\n" +
		"do $$ begin perform 1; end $$; select (1;\n2);"
	for i := range text {
		got := statementAt(text[:i] + "|" + text[i:])
		if got == "" {
			continue
		}
		stmts := SplitStatements(got)
		if len(stmts) != 1 || !strings.HasSuffix(got, stmts[0].Text) {
			t.Errorf("cursor at %d selects %q, which splits into %+v", i, got, stmts)
		}
	}
}

func TestStatementSpan(t *testing.T) {
	buf := []rune("SELECT 1; SELECT (1;2) FROM t;\nCREATE FUNCTION f() BEGIN ATOMIC SELECT 1; END; x")
	for _, c := range []struct {
		at, start, end int
	}{
		{0, 0, 8},
		{8, 0, 8},   // on the ';' that ends it
		{9, 9, 29},  // just past it: the next statement
		{20, 9, 29}, // a ';' in parentheses ends nothing
		{45, 30, 77},
		{len(buf), 78, len(buf)},
	} {
		if s, e := StatementSpan(buf, c.at); s != c.start || e != c.end {
			t.Errorf("StatementSpan(%d) = %d, %d, want %d, %d", c.at, s, e, c.start, c.end)
		}
	}
	if s, e := StatementSpan([]rune("SELECT ';' -- ;\n"), 3); s != 0 || e != 16 {
		t.Errorf("a ';' in a literal or comment: got %d, %d, want 0, 16", s, e)
	}
}
