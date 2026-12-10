package format

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/radix29/pgms/internal/sqltext"
)

var update = flag.Bool("update", false, "rewrite testdata/sql/*.out from the current formatter")

// TestGolden formats every testdata/sql/*.in at the default indent and
// compares with the matching .out. Run with -update to regenerate the .out
// files, then read the diff.
func TestGolden(t *testing.T) {
	ins, _ := filepath.Glob(filepath.Join("testdata", "sql", "*.in"))
	if len(ins) == 0 {
		t.Fatal("no golden inputs")
	}
	for _, in := range ins {
		outPath := strings.TrimSuffix(in, ".in") + ".out"
		t.Run(filepath.Base(outPath), func(t *testing.T) {
			src, err := os.ReadFile(in)
			if err != nil {
				t.Fatal(err)
			}
			got, err := Format(t.Context(), LangSQL, string(src), Options{})
			if err != nil {
				t.Fatalf("Format: %v", err)
			}
			if *update {
				if err := os.WriteFile(outPath, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(outPath)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("got:\n%s\nwant:\n%s", got, want)
			}
			again, err := Format(t.Context(), LangSQL, got, Options{})
			if err != nil || again != got {
				t.Errorf("not idempotent (err %v):\n%s", err, again)
			}
		})
	}
}

func TestFormatErrors(t *testing.T) {
	for src, want := range map[string]string{
		"select 'abc":            "SQL line 1 col 8: unterminated string literal",
		"select $$x":             "SQL line 1 col 8: unterminated dollar-quoted string",
		"select \"x":             "SQL line 1 col 8: unterminated quoted identifier",
		"select /* x":            "SQL line 1 col 8: unterminated block comment",
		"select (1":              `SQL line 1 col 8: "(" is never closed`,
		"select 1)":              `SQL line 1 col 9: ")" has no matching "("`,
		"select 1;\nselect \xff": "SQL line 2 col 8: invalid UTF-8",
	} {
		_, err := Format(t.Context(), LangSQL, src, Options{})
		var se *SyntaxError
		if !errors.As(err, &se) || err.Error() != want {
			t.Errorf("Format(%q) = %v, want %s", src, err, want)
		}
	}
	if _, err := Format(t.Context(), LangText, "x", Options{}); !errors.Is(err, ErrNoFormatter) {
		t.Errorf("LangText: %v, want ErrNoFormatter", err)
	}
}

// FuzzFormatSQL checks the SQL formatter on arbitrary text: it never panics,
// never trips its own guard (a guard refusal is a formatter bug the user
// would see as "safety check failed"), fails only with a *SyntaxError, keeps
// the statements psql would send, and formats its output to itself. Seeds:
// the goldens and sqltext's lexer fuzz corpus.
//
//	go test ./internal/format -run XXX -fuzz FuzzFormatSQL -fuzztime 60s -fuzzminimizetime 0
func FuzzFormatSQL(f *testing.F) {
	ins, _ := filepath.Glob(filepath.Join("testdata", "sql", "*.in"))
	corpus, _ := filepath.Glob(filepath.Join("..", "sqltext", "testdata", "fuzz", "*", "*"))
	for _, in := range append(ins, corpus...) {
		b, err := os.ReadFile(in)
		if err != nil {
			continue
		}
		if s, ok := fuzzCorpusString(string(b)); ok {
			f.Add(s)
		} else {
			f.Add(string(b))
		}
	}
	for _, s := range []string{
		"", "select 1;select 2", "select a<-1, a< -1, a - -1, a=-1, 1e+5, 1e-- c", "select a -- c\n, b from t",
		"case when", "end else", "create table t (a int, b int) as select 1", "select $1::int[], x[1:2]",
		"select 'a' 'b', e'x\\'y', u&\"x\", $f$ ; $f$", "insert into t values (1) on conflict do nothing",
		"create function f() returns int begin atomic select 1; end; select 2",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 4000 {
			return
		}
		for _, o := range []Options{{IndentWidth: 2}, {IndentWidth: 4, LineIndent: "  "}} {
			got, err := Format(t.Context(), LangSQL, src, o)
			if err != nil {
				if _, ok := errors.AsType[*SyntaxError](err); !ok {
					t.Fatalf("Format(%q, %+v): %v", src, o, err)
				}
				return
			}
			if a, b := statementCount(src), statementCount(got); a != b {
				t.Fatalf("statements changed: %d -> %d\n%q\n%q", a, b, src, got)
			}
			if o.LineIndent != "" {
				continue // a prefixed result is not itself unprefixed input
			}
			again, err := Format(t.Context(), LangSQL, got, o)
			if err != nil || again != got {
				t.Fatalf("not idempotent (%v):\n%q\n->\n%q\n->\n%q", err, src, got, again)
			}
		}
	})
}

// fuzzCorpusString decodes a "go test fuzz v1" file holding one string.
func fuzzCorpusString(b string) (string, bool) {
	rest, ok := strings.CutPrefix(b, "go test fuzz v1\n")
	if !ok {
		return "", false
	}
	rest = strings.TrimSpace(rest)
	lit, ok := strings.CutPrefix(rest, "string(")
	if !ok {
		return "", false
	}
	s, err := strconv.Unquote(strings.TrimSuffix(lit, ")"))
	return s, err == nil
}

func statementCount(s string) int { return len(sqltext.SplitStatements(s)) }

func formatSQLOrFail(t *testing.T, src string, o Options) string {
	t.Helper()
	got, err := Format(t.Context(), LangSQL, src, o)
	if err != nil {
		t.Fatalf("Format(%q): %v", src, err)
	}
	return got
}

// Keywords are upper-cased where they are keywords; names, types and
// called functions keep the case they were written in.
func TestFormatSQLKeywordCase(t *testing.T) {
	for src, want := range map[string]string{
		"select date, data, name, position from t":      "SELECT\n    date\n  , data\n  , name\n  , position\nFROM t",
		"select left(a, 1), t.select, s.from(x) from t": "SELECT\n    left(a, 1)\n  , t.select\n  , s.from(x)\nFROM t",
		"select a::int, cast(b as varchar(5)) from t":   "SELECT\n    a::int\n  , CAST(b AS varchar(5))\nFROM t",
		`select "Select", "from" from "T"`:              "SELECT\n    \"Select\"\n  , \"from\"\nFROM \"T\"",
		"alter table t drop column type":                "ALTER TABLE t DROP COLUMN type",
		"set enable_seqscan = off":                      "SET enable_seqscan = off",
		"set local work_mem to '1MB'":                   "SET LOCAL work_mem TO '1MB'",
		"select ÿ from t":                               "SELECT ÿ\nFROM t",
	} {
		if got := formatSQLOrFail(t, src, Options{}); got != want {
			t.Errorf("%q:\ngot  %q\nwant %q", src, got, want)
		}
	}
}

func TestFormatSQLOptions(t *testing.T) {
	src := "select a, b from t where x = 'two\nlines'"
	if got, want := formatSQLOrFail(t, src, Options{IndentWidth: 2}),
		"SELECT\n  a\n, b\nFROM t\nWHERE x = 'two\nlines'"; got != want {
		t.Errorf("IndentWidth 2:\ngot  %q\nwant %q", got, want)
	}
	// LineIndent prefixes every line the layout starts, not a literal's.
	if got, want := formatSQLOrFail(t, src, Options{LineIndent: "    "}),
		"    SELECT\n        a\n      , b\n    FROM t\n    WHERE x = 'two\nlines'"; got != want {
		t.Errorf("LineIndent:\ngot  %q\nwant %q", got, want)
	}
}

// The guard refuses any change beyond whitespace and keyword case.
func TestVerifySQL(t *testing.T) {
	in := "select a <> b, name from t"
	for out, ok := range map[string]bool{
		"SELECT a <> b,\n  name FROM t": true,
		"SELECT a < > b, name FROM t":   false, // an operator split
		"SELECT a <> b, NAME FROM t":    true,  // name is a keyword: case-blind
		"select a <> b, name from T":    false, // a name re-cased
		"select a <> b, name from t;":   false,
	} {
		err := Verify(t.Context(), LangSQL, in, out)
		if (err == nil) != ok || (err != nil && !errors.Is(err, ErrGuard)) {
			t.Errorf("Verify(%q) = %v, want ok %v", out, err, ok)
		}
	}
}
