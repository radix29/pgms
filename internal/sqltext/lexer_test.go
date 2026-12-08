package sqltext

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// lexAll lexes s as one flat buffer and renders each token as kind:text.
func lexAll(s string, st State) ([]string, State) {
	buf := []rune(s)
	var out []string
	for i := 0; ; {
		var t Token
		t, st = Next(buf, i, len(buf), st)
		if t.Kind == KindEnd {
			return out, st
		}
		out = append(out, fmt.Sprintf("%s:%s", kindNames[t.Kind], string(buf[t.Start:t.End])))
		i = t.End
	}
}

var kindNames = map[Kind]string{
	KindNewline: "nl", KindWord: "w", KindNumber: "n", KindString: "s", KindDollarString: "d",
	KindQuotedIdent: "q", KindParam: "p$", KindComment: "c", KindPunct: "p",
}

func TestNextTokens(t *testing.T) {
	tests := []struct {
		in   string
		want []string
	}{
		{"SELECT a, b FROM t;", []string{"w:SELECT", "w:a", "p:,", "w:b", "w:FROM", "w:t", "p:;"}},
		{"x::int", []string{"w:x", "p::", "p::", "w:int"}},
		{"a\nb", []string{"w:a", "nl:\n", "w:b"}},
		{"a\f\v\r\tb", []string{"w:a", "w:b"}},
		// Non-ASCII runes, spaces included, are word runes, as to the server.
		{"名前 a\u00a0b é1$", []string{"w:名前", "w:a\u00a0b", "w:é1$"}},
		{"_x x$1 t.c", []string{"w:_x", "w:x$1", "w:t", "p:.", "w:c"}},
		// Comments: nested blocks, and "--" inside an operator.
		{"/* a /* b */ c */ x", []string{"c:/* a /* b */ c */", "w:x"}},
		{"1+--x\ny", []string{"n:1", "p:+", "c:--x", "nl:\n", "w:y"}},
		{"a -- c\rb", []string{"w:a", "c:-- c", "w:b"}},
		// Literal forms, prefix included.
		{"'it''s' E'a\\'b' N'n' U&'u' B'101' X'1f'", []string{"s:'it''s'", `s:E'a\'b'`, "s:N'n'", "s:U&'u'", "s:B'101'", "s:X'1f'"}},
		{"e'x' n'x' u&'x' b'1' x'f'", []string{"s:e'x'", "s:n'x'", "s:u&'x'", "s:b'1'", "s:x'f'"}},
		// A backslash is ordinary outside E'x', and escapes a quote inside.
		{`'a\' 'b'`, []string{`s:'a\'`, "s:'b'"}},
		{`E'a\\' x`, []string{`s:E'a\\'`, "w:x"}},
		// A doubled quote does not escape in a bit string.
		{"B'1''0'", []string{"s:B'1'", "s:'0'"}},
		// A prefix only as a word of its own.
		{"ME'x' aU&'y'", []string{"w:ME", "s:'x'", "w:aU", "p:&", "s:'y'"}},
		{"U&x", []string{"w:U", "p:&", "w:x"}},
		// Quoted identifiers.
		{`"a""b" U&"c" "x;y"`, []string{`q:"a""b"`, `q:U&"c"`, `q:"x;y"`}},
		// Dollar quotes: the tag must match exactly; nothing inside counts.
		{"$$a;'b$$ x", []string{"d:$$a;'b$$", "w:x"}},
		{"$fn$ $$ ; $FN$ $fn$;", []string{"d:$fn$ $$ ; $FN$ $fn$", "p:;"}},
		{"$a1$x$a1$ $_$y$_$", []string{"d:$a1$x$a1$", "d:$_$y$_$"}},
		{"$a$x$a$ab", []string{"d:$a$x$a$", "w:ab"}},
		{"$1a$ $1E'x'", []string{"p$:$1a$", "p$:$1E", "s:'x'"}},
		{"$E'x' $", []string{"p:$", "s:E'x'", "p:$"}},
		{"a$$b$$", []string{"w:a$$b$$"}},
		{"$ $-", []string{"p:$", "p:$", "p:-"}},
		// Parameters.
		{"$1 $23,$4", []string{"p$:$1", "p$:$23", "p:,", "p$:$4"}},
		// Numbers end where the server's do.
		{"42 1.5 1. .5 1e5 1.5e-3 1E+2 t.5", []string{"n:42", "n:1.5", "n:1.", "n:.5", "n:1e5", "n:1.5e-3", "n:1E+2", "w:t", "n:.5"}},
		{"0x1F 0o17 0b101 1_000 1__0 1_ 1abc", []string{"n:0x1F", "n:0o17", "n:0b101", "n:1_000", "n:1__0", "n:1_", "n:1abc"}},
		{"1.5.5 .5.5", []string{"n:1.5", "n:.5", "n:.5", "n:.5"}},
		{"1..10", []string{"n:1", "p:.", "p:.", "n:10"}},
		{"0xE+1 1e--c", []string{"n:0xE", "p:+", "n:1", "n:1e-", "p:-", "w:c"}},
		{"1.e5 1.E'x' 1e'x' 1e-E'x'", []string{"n:1.e5", "n:1.E", "s:'x'", "n:1e", "s:'x'", "n:1e-", "s:E'x'"}},
		{"1$$x$$ 1.$2 1..2", []string{"n:1", "d:$$x$$", "n:1.", "p$:$2", "n:1", "p:.", "p:.", "n:2"}},
		// Unterminated, each form.
		{"'abc", []string{"s:'abc"}},
		{"$t$ x", []string{"d:$t$ x"}},
		{"/* a", []string{"c:/* a"}},
		{`"a`, []string{`q:"a`}},
	}
	for _, tt := range tests {
		got, _ := lexAll(tt.in, State{})
		if !slices.Equal(got, tt.want) {
			t.Errorf("lex %q:\n got %q\nwant %q", tt.in, got, tt.want)
		}
	}
}

func TestNextResumes(t *testing.T) {
	tests := []struct {
		in   string
		from State
		want []string
		end  State
	}{
		{"b' c", State{Mode: ModeString}, []string{"s:b'", "w:c"}, State{}},
		{`\' '' c' d`, State{Mode: ModeEscapeString}, []string{`s:\' '' c'`, "w:d"}, State{}},
		{"1'' c", State{Mode: ModeBitString}, []string{"s:1'", "s:' c"}, State{Mode: ModeString}},
		{`b"" d" e`, State{Mode: ModeQuotedIdent}, []string{`q:b"" d"`, "w:e"}, State{}},
		{"x $T$ $t$ y", State{Mode: ModeDollarString, Tag: "$t$"}, []string{"d:x $T$ $t$", "w:y"}, State{}},
		{"x $T$", State{Mode: ModeDollarString, Tag: "$t$"}, []string{"d:x $T$"}, State{Mode: ModeDollarString, Tag: "$t$"}},
		{"*/ */ x", State{Mode: ModeBlockComment, Depth: 2}, []string{"c:*/ */", "w:x"}, State{}},
		{"*/ x", State{Mode: ModeBlockComment, Depth: 2}, []string{"c:*/ x"}, State{Mode: ModeBlockComment, Depth: 1}},
		{"x\ny", State{Mode: ModeLineComment}, []string{"c:x", "nl:\n", "w:y"}, State{}},
		{"", State{Mode: ModeString}, nil, State{Mode: ModeString}},
	}
	for _, tt := range tests {
		got, end := lexAll(tt.in, tt.from)
		if !slices.Equal(got, tt.want) || end != tt.end {
			t.Errorf("lex %q from %+v:\n got %q %+v\nwant %q %+v", tt.in, tt.from, got, end, tt.want, tt.end)
		}
	}
}

// lexCorpus mixes every construct whose state crosses a line.
var lexCorpus = strings.Join([]string{
	"SELECT 'one",
	"two' AS \"a",
	"b\"\"c\", E'd\\",
	"' FROM t -- x /* y",
	"/* outer /* inner",
	"*/ still */ SELECT 1.5 -- 'q",
	"CREATE FUNCTION f() RETURNS int AS $body$",
	"BEGIN RETURN 1; END",
	"$body$ LANGUAGE plpgsql;",
	"$$ $x$ ; ' \"",
	"$$ B'1''0' U&\"u",
	"\" '",
	"",
	"/*",
	"",
	"*/",
}, "\n")

// A caller lexing line by line, carrying the State and applying NextLine,
// sees the same tokens and the same states as one lexing the flat buffer.
// SplitStatements, StatementAt and the highlighter lex by line, and sqlparse
// lexes flat, so this is what makes the four agree.
func TestLineByLineLexingMatchesFlat(t *testing.T) { checkLineByLineMatchesFlat(t, lexCorpus) }

// checkLineByLineMatchesFlat is TestLineByLineLexingMatchesFlat over any
// text; FuzzLexer runs it too.
func checkLineByLineMatchesFlat(t *testing.T, text string) {
	t.Helper()
	type span struct {
		kind       Kind
		start, end int
	}
	buf := []rune(text)
	var flat []span
	var flatEnd State
	for i := 0; ; {
		var tok Token
		tok, flatEnd = Next(buf, i, len(buf), flatEnd)
		if tok.Kind == KindEnd {
			break
		}
		flat = append(flat, span{tok.Kind, tok.Start, tok.End})
		i = tok.End
	}

	// The line scan, in flat offsets. A token resumed from the line above is
	// the rest of that line's last token, newline included; a newline the
	// flat scan reports is one reached in ModeNormal.
	var byLine []span
	var st State
	off := 0
	for n, l := range strings.Split(text, "\n") {
		line := []rune(l)
		if n > 0 && st.Mode == ModeNormal {
			byLine = append(byLine, span{KindNewline, off - 1, off})
		} else if n > 0 {
			// The open token takes the '\n' even when this line is empty
			// and resumes nothing.
			byLine[len(byLine)-1].end = off
		}
		for i := 0; ; {
			resumed := st.Mode != ModeNormal
			var tok Token
			tok, st = Next(line, i, len(line), st)
			if tok.Kind == KindEnd {
				break
			}
			if resumed {
				byLine[len(byLine)-1].end = off + tok.End
			} else {
				byLine = append(byLine, span{tok.Kind, off + tok.Start, off + tok.End})
			}
			i = tok.End
		}
		st = st.NextLine()
		off += len(line) + 1
	}
	if !slices.Equal(byLine, flat) {
		t.Fatalf("%q: line-by-line lexing differs from flat:\n line %v\n flat %v", text, byLine, flat)
	}
	if st != flatEnd.NextLine() {
		t.Errorf("%q: end state: line-by-line %+v, flat %+v", text, st, flatEnd)
	}
}

// LineEnd is the step the highlighter cache replays; it must agree with the
// state a flat lex reaches at each line start.
func TestLineEndMatchesFlatStateAtEveryLineStart(t *testing.T) {
	checkLineEndMatchesFlat(t, lexCorpus)
}

// checkLineEndMatchesFlat is TestLineEndMatchesFlatStateAtEveryLineStart over
// any text; FuzzLexer runs it too.
func checkLineEndMatchesFlat(t *testing.T, text string) {
	t.Helper()
	lines := strings.Split(text, "\n")
	var st State
	off := 0
	buf := []rune(text)
	for n, line := range lines {
		// The flat state at this line's start.
		var flat State
		for i := 0; i < off; {
			var tok Token
			tok, flat = Next(buf, i, off, flat)
			if tok.Kind == KindEnd {
				break
			}
			i = tok.End
		}
		if flat.NextLine() != st {
			t.Errorf("line %d (%q): LineEnd chain says %+v, flat lex says %+v", n, line, st, flat)
		}
		st = LineEnd([]rune(line), st)
		off += len([]rune(line)) + 1
	}
}

func TestIsWordRune(t *testing.T) {
	for _, r := range "aZ_äé名\u00a0" {
		if !IsWordRune(r) {
			t.Errorf("IsWordRune(%q) = false", r)
		}
	}
	for _, r := range " \t\n.,;()[]'\"@#$-+*/`{|}~^09" {
		if IsWordRune(r) {
			t.Errorf("IsWordRune(%q) = true", r)
		}
	}
}

func TestIsWordContinue(t *testing.T) {
	for _, r := range "aZ_09é名$" {
		if !IsWordContinue(r) {
			t.Errorf("IsWordContinue(%q) = false", r)
		}
	}
	for _, r := range " .,;()[]'\"-+*/#@" {
		if IsWordContinue(r) {
			t.Errorf("IsWordContinue(%q) = true", r)
		}
	}
}

func TestWordStart(t *testing.T) {
	for _, tt := range []struct {
		line string
		end  int
		want int
	}{
		{"SELECT price$1", 14, 7},
		{"SELECT Pri", 10, 7},
		{"t.a1", 4, 2},
		{"x = $1", 6, 6}, // a parameter is no word
		{"$$a", 3, 2},
		{"a.", 2, 2},
		{"名前", 2, 0},
		{"", 0, 0},
	} {
		if got := WordStart([]rune(tt.line), tt.end); got != tt.want {
			t.Errorf("WordStart(%q, %d) = %d, want %d", tt.line, tt.end, got, tt.want)
		}
	}
}
