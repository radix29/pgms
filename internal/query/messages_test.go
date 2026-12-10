package query

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/pgms/internal/sqltext"
)

// positionIn counts characters, not bytes, and every line end as sqltext
// does.
func TestPositionIn(t *testing.T) {
	for _, c := range []struct {
		text      string
		pos       int
		row, col  int
		line      string
		wantFound bool
	}{
		{"SELECT x", 8, 0, 7, "SELECT x", true},
		{"SELECT 'é', y", 13, 0, 12, "SELECT 'é', y", true},
		{"SELECT\n  FROM t", 11, 1, 3, "  FROM t", true},
		{"SELECT\r\n  FROM t", 12, 1, 3, "  FROM t", true},
		{"SELECT\rFROM t", 8, 1, 0, "FROM t", true},
		// The LF of a CRLF: the end of the CR's line.
		{"SELECT\r\nx", 8, 0, 6, "SELECT", true},
		// Past the end: "syntax error at end of input".
		{"SELECT (", 9, 0, 8, "SELECT (", true},
		{"a\tb", 3, 0, 2, "a b", true},
		{"x", 0, 0, 0, "", false},
	} {
		row, col, line, ok := positionIn(c.text, c.pos)
		if ok != c.wantFound || row != c.row || col != c.col || line != c.line {
			t.Errorf("positionIn(%q, %d) = %d, %d, %q, %v; want %d, %d, %q, %v",
				c.text, c.pos, row, col, line, ok, c.row, c.col, c.line, c.wantFound)
		}
	}
}

// An error's editor line counts the script's offset and the statement's
// own start; its column the statement's start column on its first line.
func TestErrorMessage(t *testing.T) {
	st := sqltext.Statement{Text: "SELECT nope FROM t;", Line: 2, Col: 4}
	pe := &pgconn.PgError{Severity: "ERROR", Code: "42703", Message: `column "nope" does not exist`,
		Position: 8, Hint: "Perhaps you meant x.", Where: "somewhere"}
	m := errorMessage(pe, st, 10)
	if m.Line != 13 || m.Col != 11 || !m.IsError || m.Err != pe {
		t.Fatalf("line %d col %d", m.Line, m.Col)
	}
	want := strings.Join([]string{
		`ERROR:  42703: column "nope" does not exist`,
		"LINE 13: SELECT nope FROM t;",
		"                ^",
		"HINT:  Perhaps you meant x.",
		"CONTEXT:  somewhere",
	}, "\n")
	if m.Text != want {
		t.Errorf("text:\n%s\nwant:\n%s", m.Text, want)
	}
	// No position: the header and fields alone, no line.
	m = errorMessage(&pgconn.PgError{Severity: "FATAL", Code: "57P01", Message: "terminating"}, st, 0)
	if m.Line != 0 || m.Text != "FATAL:  57P01: terminating" {
		t.Errorf("%d %q", m.Line, m.Text)
	}
}

// A notice leaves CONTEXT out, as psql's default does.
func TestNoticeMessage(t *testing.T) {
	m := noticeMessage(&pgconn.Notice{Severity: "WARNING", Message: "w", Detail: "d", Where: "PL/pgSQL"})
	if m.Text != "WARNING:  w\nDETAIL:  d" || m.Notice == nil || m.IsError {
		t.Errorf("%+v", m)
	}
}

func TestRefused(t *testing.T) {
	for text, want := range map[string]string{
		"SELECT 1":                          "",
		"COPY t TO STDOUT":                  "COPY",
		"copy t (a) from stdin with csv":    "COPY",
		"COPY t TO '/tmp/x'":                "",
		"COPY (SELECT 'stdin') TO '/tmp/x'": "",
		"-- note\n\\d t":                    "psql",
		"/* c */ \\i file.sql":              "psql",
		"SELECT 1 \\gset":                   "",
		"SELECT stdin FROM copy":            "",
	} {
		got := refused(text)
		if want == "" && got != "" || want != "" && !strings.HasPrefix(got, want) {
			t.Errorf("refused(%q) = %q, want prefix %q", text, got, want)
		}
	}
}

func TestTxStatus(t *testing.T) {
	for tx, want := range map[TxStatus]string{TxIdle: "idle", TxActive: "in transaction", TxFailed: "in failed transaction", 0: "unknown"} {
		if tx.String() != want {
			t.Errorf("%c: %q", tx, tx.String())
		}
	}
	if TxIdle.Open() || !TxActive.Open() || !TxFailed.Open() {
		t.Error("Open wrong")
	}
}

func TestResultSetNulls(t *testing.T) {
	rs := ResultSet{Columns: []string{"a", "b"}, Rows: [][]string{{"1", "NULL"}, {"NULL", "x"}}}
	rs.MarkNull(0, 1)
	if !rs.IsNull(0, 1) || rs.IsNull(1, 0) || rs.IsNull(5, 5) || rs.IsNull(-1, 0) {
		t.Error("IsNull wrong")
	}
	r := &Result{Sets: []ResultSet{rs, rs}}
	if r.TotalRows() != 4 || r.HasErrors() {
		t.Error("totals wrong")
	}
}
