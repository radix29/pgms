package sqltext

import (
	"strings"
	"testing"
)

// fuzzMaxRunes bounds a fuzz input: the line-start check below is quadratic,
// and every construct the lexer knows fits in far less.
const fuzzMaxRunes = 2000

// FuzzLexer drives every entry point here with arbitrary text: every
// keystroke in the editor reaches Next, StatementAt and LineEnd, and every
// executed script SplitStatements. The seeds — lexCorpus, its lines, and the
// delimiter shapes the example tests pin — run in plain go test; fuzzing is on
// demand:
//
//	go test ./internal/sqltext -run XXX -fuzz FuzzLexer -fuzztime 60s -fuzzminimizetime 0
func FuzzLexer(f *testing.F) {
	f.Add(lexCorpus)
	for l := range strings.SplitSeq(lexCorpus, "\n") {
		f.Add(l)
	}
	for _, s := range []string{
		"", ";", "select 1;\nselect 2", "'it''s'", `"c""d"`, "/* /* */ ; */", "-- x\n;",
		`E'a\'b' E'a\`, "B'1''0'", "U&'x' U&\"y\"", "$$;$$ $t$;$T$;$t$ $1;$",
		"1.5e-3 0x1F 1..2 1.E'x' 1e--x .5", "名前 a b",
		"create function f() begin atomic select 1; end; select (1;\n2);",
		"select 1;\r\nselect 2;\rselect 3",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		buf := []rune(text)
		if len(buf) > fuzzMaxRunes {
			return
		}
		checkNextBounds(t, buf, 0, len(buf), State{})
		// Resuming across a limit: stop anywhere, then carry the state on.
		for k := 0; k <= len(buf); k += 1 + len(buf)/16 {
			st := checkNextBounds(t, buf, 0, k, State{})
			checkNextBounds(t, buf, k, len(buf), st)
		}
		checkLineByLineMatchesFlat(t, text)
		checkLineEndMatchesFlat(t, text)

		lines := make([][]rune, 0, strings.Count(text, "\n")+1)
		for l := range strings.SplitSeq(text, "\n") {
			lines = append(lines, []rune(l))
		}
		for row, line := range lines {
			for col := 0; col <= len(line); col++ {
				checkStatementAt(t, text, lines, row, col)
			}
		}

		for _, s := range SplitStatements(text) {
			checkStatement(t, text, s)
		}
	})
}

// checkNextBounds walks buf[from:limit] with Next from st and fails on a
// token out of bounds or a stuck lexer. It returns the state at limit.
//
// One empty token is progress: a line comment resumed at its '\n' is a
// zero-width comment that returns the lexer to ModeNormal. Two in a row are
// not.
func checkNextBounds(t *testing.T, buf []rune, from, limit int, st State) State {
	t.Helper()
	empty := false
	for i := from; ; {
		var tok Token
		tok, st = Next(buf, i, limit, st)
		if tok.Kind == KindEnd {
			return st
		}
		if tok.Start < i || tok.End < tok.Start || tok.End > limit || (empty && tok.End == tok.Start) {
			t.Fatalf("Next(%q, %d, %d) = %+v: out of bounds or no progress", string(buf), i, limit, tok)
		}
		empty = tok.End == tok.Start
		if st.Depth < 0 || (st.Mode != ModeBlockComment && st.Depth != 0) ||
			(st.Mode == ModeDollarString) != (st.Tag != "") {
			t.Fatalf("Next(%q, %d, %d): bad state %+v", string(buf), i, limit, st)
		}
		i = tok.End
	}
}

// checkStatementAt fails when StatementAt's span is not an ordered pair of
// positions inside lines.
func checkStatementAt(t *testing.T, text string, lines [][]rune, row, col int) {
	t.Helper()
	sr, sc, er, ec, ok := StatementAt(lines, row, col)
	if !ok {
		return
	}
	in := func(r, c int) bool { return r >= 0 && r < len(lines) && c >= 0 && c <= len(lines[r]) }
	if !in(sr, sc) || !in(er, ec) || sr > er || (sr == er && sc > ec) {
		t.Fatalf("StatementAt(%q, %d, %d) = %d,%d-%d,%d: out of bounds or reversed", text, row, col, sr, sc, er, ec)
	}
}
