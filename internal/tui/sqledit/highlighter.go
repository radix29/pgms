package sqledit

import (
	"unicode/utf8"

	"github.com/radix29/pgms/internal/sqltext"
	"github.com/radix29/tuikit/controls/editor"
	"github.com/radix29/tuikit/theme"
)

// Highlighter is the PostgreSQL syntax highlighter for an editor.Editor.
//
// It colours what sqltext.Next lexes — the lexer the executor splits scripts
// by and Ctrl+Enter selects statements by — so a keyword inside a "quoted"
// identifier is not coloured, and a "/*" inside one opens no comment. Every
// string form (E'x', U&'x', B'1', X'f') is a string with its prefix, and a
// dollar-quoted body ($$...$$, $fn$...$fn$) is one string token, delimiters
// included: nothing inside it is coloured as code, as nothing inside it is
// code to the server (docs/ui-rules.md § pgMS-specific). Block comments nest.
// A literal, identifier, dollar quote or comment left open at the end of a
// line carries onto the next, as it does for the server.
//
// The state each line begins in comes from LineState, the Document's cache (see
// editor.LineStateAt): replaying every prior line per row would be O(H*N) per
// Draw, and Draw runs on every event. The cache lives on the Document, not in
// this closure, so LineState reads the same states instead of lexing the script
// a second time, and the returned Highlighter holds no state.
func Highlighter(p *theme.Palette) editor.Highlighter {
	return func(doc *editor.Document, idx int) []editor.ColorRun {
		// Built per call, not once: p is the live palette, so a theme switch
		// recolours an open editor.
		kwStyle := theme.On(p.EditorBg, p.EditorKeyword).Bold(true)
		strStyle := theme.On(p.EditorBg, p.EditorString)
		cmtStyle := theme.On(p.EditorBg, p.EditorComment)
		numStyle := theme.On(p.EditorBg, p.EditorNumber)
		line := doc.Line(idx)
		runs := make([]editor.ColorRun, 0, 8)
		st := LineState(doc, idx)
		for i := 0; ; {
			var t sqltext.Token
			t, st = sqltext.Next(line, i, len(line), st)
			if t.Kind == sqltext.KindEnd {
				return runs
			}
			i = t.End
			switch t.Kind {
			case sqltext.KindComment:
				runs = append(runs, editor.ColorRun{Start: t.Start, Len: t.End - t.Start, Style: cmtStyle})
			case sqltext.KindString, sqltext.KindDollarString:
				runs = append(runs, editor.ColorRun{Start: t.Start, Len: t.End - t.Start, Style: strStyle})
			case sqltext.KindNumber:
				runs = append(runs, editor.ColorRun{Start: t.Start, Len: t.End - t.Start, Style: numStyle})
			case sqltext.KindWord:
				if isSQLKeyword(line[t.Start:t.End]) {
					runs = append(runs, editor.ColorRun{Start: t.Start, Len: t.End - t.Start, Style: kwStyle})
				}
			}
		}
	}
}

// lineStatesKey owns the Document's PostgreSQL line-state cache
// (editor.LineStateAt).
type lineStatesKey struct{}

// LineState returns the lexer state line row of doc begins in — inside a
// string, dollar quote, comment (with its nesting depth) or quoted identifier
// carried over from the lines above, or sqltext.ModeNormal — as Highlighter
// colours it. A line-oriented rewrite of SQL checks it before treating the
// line as code. It reads the cache Highlighter fills, so after a Draw it costs
// nothing, and an edit costs only the lines whose state changed.
func LineState(doc *editor.Document, row int) sqltext.State {
	return editor.LineStateAt(doc, lineStatesKey{}, row, sqltext.State{}, sqltext.LineEnd)
}

// maxSQLKeywordLen bounds isSQLKeyword's stack buffer, so it must be a
// constant. TestSQLKeywordsFitTheFoldBuffer fails if a keyword outgrows it.
const maxSQLKeywordLen = 32

// isSQLKeyword reports whether word is in sqlKeywords, ignoring case, without
// allocating: it runs per word per visible line on every Draw. The word is
// ASCII-uppercased into a stack array, and Go compiles a map index on
// string(byteSlice) without copying. A word longer than any keyword, or with a
// non-ASCII rune, cannot be one.
//
// Case is ignored as the server folds an unquoted word to lower case before
// matching keywords; a "quoted" word is a KindQuotedIdent and never gets here.
func isSQLKeyword(word []rune) bool {
	if len(word) > maxSQLKeywordLen {
		return false
	}
	var scratch [maxSQLKeywordLen]byte
	for i, c := range word {
		if c >= utf8.RuneSelf {
			return false
		}
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		scratch[i] = byte(c)
	}
	return sqlKeywords[string(scratch[:len(word)])]
}
