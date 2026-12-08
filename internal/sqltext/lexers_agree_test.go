package sqltext

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/radix29/pgmo/pgsql"
)

// lexedSpan is one comment, literal, quoted identifier or parameter as a byte
// range of the text, in a form both lexers reduce to.
type lexedSpan struct {
	kind       pgsql.SpanKind
	start, end int
	closed     bool
}

// sqltextSpans lexes s as one flat buffer with Next and keeps everything but
// code, as byte offsets into s and pgsql's span kinds (a KindString's prefix
// tells its form). A KindParam's trailing junk ("$1abc") is code to Spans,
// so the span ends after its digits. A line comment is closed (pgsql.Spans says so even at the
// end of the text); anything else is open when Next left its mode set, which
// on a flat buffer only the last token can.
func sqltextSpans(s string) []lexedSpan {
	buf := []rune(s)
	offs := make([]int, 0, len(buf)+1)
	for i := range s {
		offs = append(offs, i)
	}
	offs = append(offs, len(s))

	var out []lexedSpan
	st := State{}
	for i := 0; ; {
		var t Token
		t, st = Next(buf, i, len(buf), st)
		if t.Kind == KindEnd {
			return out
		}
		i = t.End
		var kind pgsql.SpanKind
		switch t.Kind {
		case KindComment:
			kind = pgsql.SpanBlockComment
			if buf[t.Start] == '-' {
				kind = pgsql.SpanLineComment
			}
		case KindString:
			switch buf[t.Start] | 0x20 {
			case 'e':
				kind = pgsql.SpanEscapeLiteral
			case 'b', 'x':
				kind = pgsql.SpanBitLiteral
			case 'u':
				kind = pgsql.SpanUnicodeLiteral
			default: // a quote, or N
				kind = pgsql.SpanLiteral
			}
		case KindDollarString:
			kind = pgsql.SpanDollarLiteral
		case KindQuotedIdent:
			kind = pgsql.SpanQuotedIdent
			if buf[t.Start] != '"' {
				kind = pgsql.SpanUnicodeIdent
			}
		case KindParam:
			kind = pgsql.SpanParam
			t.End = t.Start + 1
			for t.End < len(buf) && isASCIIDigit(buf[t.End]) {
				t.End++
			}
		default:
			continue
		}
		closed := st.Mode == ModeNormal || st.Mode == ModeLineComment
		out = append(out, lexedSpan{kind, offs[t.Start], offs[t.End], closed})
	}
}

// pgsqlSpans is pgmo's pgsql.Spans reduced the same way.
func pgsqlSpans(s string) []lexedSpan {
	var out []lexedSpan
	for sp := range pgsql.Spans(s) {
		if sp.Kind != pgsql.SpanCode {
			out = append(out, lexedSpan{sp.Kind, sp.Start, sp.End, sp.Closed})
		}
	}
	return out
}

// FuzzLexersAgree guards the second PostgreSQL lexer. Next is pgMS's one
// lexer, but pgmo's pgsql.Spans is another, which pgmo rewrites script text
// with (binding $n, redacting secrets) and pgMS will reach through pgmo. They
// are not merged — the editor needs Next's line-resumable State and rune
// offsets, which Spans has no use for — so this pins that they find the same
// comments, literals, dollar quotes, quoted identifiers and parameters at the
// same byte ranges, closed or not, on any text. A rule changed in one and not
// the other (a prefix, a dollar tag, nesting, where a comment ends) fails
// here.
//
// Text that is not valid UTF-8 is skipped: Next sees each invalid byte as
// U+FFFD, so two dollar tags differing only in an invalid byte match for it
// and not for Spans. The editor holds runes and the executor sends UTF-8, so
// such text never reaches either.
//
// Seeds run in plain go test; fuzzing is on demand:
//
//	go test ./internal/sqltext -run XXX -fuzz FuzzLexersAgree -fuzztime 60s -fuzzminimizetime 0
func FuzzLexersAgree(f *testing.F) {
	f.Add(lexCorpus)
	for l := range strings.SplitSeq(lexCorpus, "\n") {
		f.Add(l)
	}
	for _, s := range []string{
		"", "SELECT 1",
		// Nesting and overlapping block-comment delimiters.
		"/* a /* b */ c */ x", "/*/ x */", "/*/*/", "/**/*/", "*/ /*", "/* -- */ x",
		// Unterminated, each form.
		"'abc", `"abc`, "/* a /* b */", "/*", "E'a", "B'1", "U&'x", `U&"x`, "$$x", "$t$x$T$", "--",
		// Doubled closers, and closers that are not doubled.
		"'it''s'", `"c""d"`, "''''", `""""`, "E'a''b'", "B'1''0'", "X''''",
		// Backslashes.
		`E'a\'b'`, `E'a\\'b'`, `'a\'b'`, `U&'a\'b'`, `E'\`,
		// Each form inside the others.
		`"--x" y`, "'--x' y", `"/*" y`, "'/* x' */", "-- 'x\n'y'", "/* $$ */ $$ */ $$", "$$ /* $$ */",
		// Line-comment ends: LF, CR, CRLF, end of text.
		"SELECT 1 -- c\rDROP TABLE t", "-- c\r\n'x'", "-- c",
		// Prefixes: a word of their own, the tail of a word, either case.
		"E'x' e'x' N'x' n'x' B'1' b'1' X'f' x'f' U&'u' u&'u' U&\"i\" u&\"i\"",
		"ME'x' aN'x' 1E'x' $E'x' _B'1' éX'f' aU&'x' U&x U&",
		"'a'E'b' \"a\"N'b' $$a$$E'b' $1E'b' /**/E'b' --\nE'b'",
		// Dollar quotes and parameters.
		"$1 $12a $a$ $a$ $_1$ $1$ $$ a$$b$$ $é$x$é$ $a$$a$ $$$", "$ $- x$1 ($1)",
		// Numbers next to prefixes, dollars and comments.
		"1.E'x' 1.e5 1e'x' 1.$1 1.$$x$$ 1..2 1e--c 1e-E'x' 1e-5E'x' .5E'x' 0xE'x'",
		// Non-ASCII around delimiters.
		"名前 '値' \"列\" /* 註 */ -- 注", "\u2028E'x'\u00a0E'y'",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		if len(text) > fuzzMaxRunes || !utf8.ValidString(text) {
			return
		}
		if got, want := sqltextSpans(text), pgsqlSpans(text); !slices.Equal(got, want) {
			t.Fatalf("lexers disagree on %q:\n sqltext.Next %+v\n pgsql.Spans  %+v", text, got, want)
		}
	})
}
