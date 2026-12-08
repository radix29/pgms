package sqltext

import "unicode/utf8"

// Mode is the lexical context the lexer is in between two tokens.
type Mode uint8

const (
	ModeNormal       Mode = iota
	ModeLineComment       // after "--", up to its CR or LF
	ModeBlockComment      // inside "/* ... */", State.Depth levels deep
	ModeString            // inside a 'x', N'x' or U&'x' literal: only a doubled quote escapes
	ModeEscapeString      // inside an E'x' literal: a backslash escapes the rune after it too
	ModeBitString         // inside a B'1' or X'f' literal: no escape at all
	ModeQuotedIdent       // inside a "quoted" or U&"quoted" identifier
	ModeDollarString      // inside a dollar quote, closed by State.Tag
)

// State is what the lexer carries from one token to the next: its Mode, in a
// block comment its nesting depth, and in a dollar quote its delimiter
// ("$$" or "$tag$"). PostgreSQL nests block comments, so "/* /* */ ; */" is
// one comment and its ';' no statement end. The zero value is the state a
// script starts in. States compare with ==.
type State struct {
	Mode  Mode
	Depth int
	Tag   string
}

// NextLine is the state the line after one ending in s starts in: a line
// comment ends with its line, everything else carries over. A caller lexing
// line by line passes the line's length as the limit, which leaves an
// unterminated line comment in ModeLineComment; this step closes it.
func (s State) NextLine() State {
	if s.Mode == ModeLineComment {
		return State{}
	}
	return s
}

// Kind is what a Token is.
type Kind uint8

const (
	// KindEnd means Next reached its limit without finding a token.
	KindEnd Kind = iota
	// KindNewline is a '\n' reached in ModeNormal. A newline inside a literal
	// or block comment is part of that token.
	KindNewline
	// KindWord is a keyword or a bare name: a word rune (IsWordRune) followed
	// by word-continue runes (IsWordContinue), scan.l's identifier. Any
	// non-ASCII rune is a word rune, as every byte >= 0x80 is to the server:
	// "a<NBSP>b" is one name.
	KindWord
	// KindNumber is a numeric literal as scan.l reads it (numberEnd): digits
	// ('_' between two), a '.' and its digits, an exponent and its digits —
	// 42, 1_000, 1.5, 1., .5, 1e5, 1.5e-3 — and then any word glued to it.
	// Since PostgreSQL 15 that word is part of the one token the server
	// rejects as trailing junk (1abc, 1.E, 0x1F on 15; a hex integer on 16+),
	// so it starts nothing: "1e'x'" is a number and then a plain literal. An
	// exponent sign without digits ends the junk: "1e--x" is 1e- and then
	// -x, no comment, as the server reads it. A number stops before "..", a
	// range in PL/pgSQL's FOR (1..10), and a '$' after it is a token of its
	// own ("1$$x$$" is 1 and a dollar quote).
	KindNumber
	// KindString is a quoted string literal of any form but the dollar quote:
	// 'x', E'x', N'x', U&'x', B'1' or X'f'. The prefix is part of the token,
	// so buf[Start] tells which form it is; a prefix only starts a literal as
	// a word of its own ("ME'x'" is the word ME and then 'x').
	KindString
	// KindDollarString is a dollar-quoted literal, $$...$$ or $tag$...$tag$,
	// delimiters included: usually a function body. Nothing inside it is
	// special; it ends at the first exact, case-sensitive repeat of its
	// opening delimiter.
	KindDollarString
	// KindQuotedIdent is a "quoted" or U&"quoted" identifier; a doubled
	// closing quote stays inside it.
	KindQuotedIdent
	// KindParam is a positional parameter, '$' and its digits: $1. A word
	// glued to it ("$1abc") is the server's trailing-junk error and part of
	// the token.
	KindParam
	// KindComment is a "--" comment up to (not including) its CR or LF, or a
	// "/* ... */" block comment, nested ones included. "--" and "/*" open a
	// comment even inside an operator ("1+--x").
	KindComment
	// KindPunct is any other rune that is not white space, one per token: an
	// operator's runes ("::", "->>") come one at a time.
	KindPunct
)

// Token is one lexeme: buf[Start:End].
//
// A token Next began in ModeNormal starts at its opening delimiter or prefix.
// One it resumed (a literal, identifier or comment the previous call left
// open) starts where that call stopped. Either way, a token reaching the limit
// unclosed leaves the returned State in its mode, and Next continues it from
// there.
type Token struct {
	Kind       Kind
	Start, End int
}

// Next lexes the token at or after buf[i], reading nothing at or past limit,
// and returns it with the state after it. In ModeNormal it first skips white
// space other than '\n' (scan.l's space: ' ', '\t', '\r', '\f', '\v'). It
// returns KindEnd, at limit, when only white space is left, and leaves st as
// it is when i is already at limit.
//
// This is the one PostgreSQL lexer: SplitStatements, StatementAt, the syntax
// highlighter and IntelliSense's scanner all use it, so a ';' or keyword
// inside a comment, literal, dollar quote or quoted identifier means the same
// to all four. A caller may lex a flat buffer, newlines included, or one line
// at a time with the State carried across and State.NextLine applied at each
// line end. The two agree: no delimiter ("--", "/*", "*/", a doubled quote, a
// dollar tag, a literal's prefix) can span a '\n', and the one escape that
// can — an E'x' backslash before a line break — escapes a rune that is not
// special anyway.
//
// The rules follow the server's lexer and agree with pgmo's pgsql.Spans, the
// library's own walk over the same text (FuzzLexersAgree).
func Next(buf []rune, i, limit int, st State) (Token, State) {
	if i >= limit {
		return Token{KindEnd, limit, limit}, st
	}
	switch st.Mode {
	case ModeLineComment:
		return lineComment(buf, i, i, limit)
	case ModeBlockComment:
		return blockComment(buf, i, i, limit, st.Depth)
	case ModeString, ModeEscapeString, ModeBitString, ModeQuotedIdent:
		return quoted(buf, i, i, limit, st.Mode)
	case ModeDollarString:
		return dollarQuoted(buf, i, i, limit, st.Tag)
	}
	for i < limit {
		c := buf[i]
		switch {
		case isSpace(c):
			i++
		case c == '\n':
			return Token{KindNewline, i, i + 1}, State{}
		case c == '-' && i+1 < limit && buf[i+1] == '-':
			return lineComment(buf, i, i+2, limit)
		case c == '/' && i+1 < limit && buf[i+1] == '*':
			return blockComment(buf, i, i+2, limit, 1)
		case c == '\'':
			return quoted(buf, i, i+1, limit, ModeString)
		case c == '"':
			return quoted(buf, i, i+1, limit, ModeQuotedIdent)
		case c == '$' && i+1 < limit && isASCIIDigit(buf[i+1]):
			j := i + 2
			for j < limit && isASCIIDigit(buf[j]) {
				j++
			}
			if j < limit && IsWordRune(buf[j]) {
				j = wordEnd(buf, j+1, limit)
			}
			return Token{KindParam, i, j}, State{}
		case c == '$':
			if n := dollarTagLen(buf, i, limit); n > 0 {
				return dollarQuoted(buf, i, i+n, limit, string(buf[i:i+n]))
			}
			return Token{KindPunct, i, i + 1}, State{}
		case isASCIIDigit(c), c == '.' && i+1 < limit && isASCIIDigit(buf[i+1]) && (i == 0 || buf[i-1] != '.'):
			return Token{KindNumber, i, numberEnd(buf, i, limit)}, State{}
		case IsWordRune(c):
			if n, mode := prefixAt(buf, i, limit); n > 0 {
				return quoted(buf, i, i+n+1, limit, mode)
			}
			return Token{KindWord, i, wordEnd(buf, i+1, limit)}, State{}
		default:
			return Token{KindPunct, i, i + 1}, State{}
		}
	}
	return Token{KindEnd, limit, limit}, State{}
}

// LineEnd returns the state the line after line starts in, given the state
// line starts in: Next over the whole line, then State.NextLine. The per-line
// step of every line-by-line scan, and the one the highlighter's cache
// replays.
func LineEnd(line []rune, st State) State {
	for i := 0; ; {
		var t Token
		t, st = Next(line, i, len(line), st)
		if t.Kind == KindEnd {
			return st.NextLine()
		}
		i = t.End
	}
}

// IsWordRune reports whether r can start a PostgreSQL word (scan.l's
// ident_start): an ASCII letter, '_', or any non-ASCII rune. Inside a word
// IsWordContinue applies instead.
func IsWordRune(r rune) bool {
	return r == '_' || r >= 0x80 || (r|0x20 >= 'a' && r|0x20 <= 'z')
}

// IsWordContinue reports whether r can continue a PostgreSQL word once
// started (scan.l's ident_cont): IsWordRune, an ASCII digit, or '$'. Only
// continuation: a leading '$' is a parameter ($1), a dollar quote or an
// operator rune, and a leading digit a number.
func IsWordContinue(r rune) bool {
	return IsWordRune(r) || isASCIIDigit(r) || r == '$'
}

// WordStart returns where the word ending at end in line starts, scanning
// back over IsWordContinue runes then forward past any that cannot start one,
// so the start is never a digit or a '$'. It is end when no word ends there.
func WordStart(line []rune, end int) int {
	start := end
	for start > 0 && IsWordContinue(line[start-1]) {
		start--
	}
	for start < end && !IsWordRune(line[start]) {
		start++
	}
	return start
}

// isSpace reports whether r is white space to the server other than '\n'.
// Non-ASCII spaces are not: they are word runes.
func isSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\r' || r == '\f' || r == '\v'
}

func isASCIIDigit(r rune) bool { return r >= '0' && r <= '9' }

// prefixAt reports whether the word rune buf[i] begins a prefixed literal or
// identifier — E'x', N'x', B'1', X'f', U&'x' or U&"x" — returning the
// prefix's length and the mode its body lexes in, or 0. The caller has
// checked that buf[i] starts a word.
func prefixAt(buf []rune, i, limit int) (int, Mode) {
	if i+1 >= limit {
		return 0, 0
	}
	c := buf[i]
	if buf[i+1] == '\'' {
		switch c {
		case 'E', 'e':
			return 1, ModeEscapeString
		case 'N', 'n':
			return 1, ModeString
		case 'B', 'b', 'X', 'x':
			return 1, ModeBitString
		}
	}
	if (c == 'U' || c == 'u') && buf[i+1] == '&' && i+2 < limit {
		switch buf[i+2] {
		case '\'':
			return 2, ModeString
		case '"':
			return 2, ModeQuotedIdent
		}
	}
	return 0, 0
}

// dollarTagLen returns the length of the dollar-quote delimiter starting at
// buf[i] — "$$" or "$tag$", a tag being a word rune and then word runes or
// digits — or 0 when none does.
func dollarTagLen(buf []rune, i, limit int) int {
	for j := i + 1; j < limit; j++ {
		switch c := buf[j]; {
		case c == '$':
			return j - i + 1
		case IsWordRune(c), j > i+1 && isASCIIDigit(c):
		default:
			return 0
		}
	}
	return 0
}

// numberEnd returns the end of the number starting at buf[i], an ASCII digit
// or a '.' before one (see KindNumber). pgmo's pgsql.Spans skips a number by
// the same rule, so the two agree on where a literal or comment after one
// starts (FuzzLexersAgree).
func numberEnd(buf []rune, i, limit int) int {
	digits := func(j int) int {
		for j < limit && (isASCIIDigit(buf[j]) || buf[j] == '_' && j+1 < limit && isASCIIDigit(buf[j+1])) {
			j++
		}
		return j
	}
	var j int
	if buf[i] == '.' {
		j = digits(i + 1)
	} else {
		j = digits(i)
		if j < limit && buf[j] == '.' && (j+1 >= limit || buf[j+1] != '.') {
			j = digits(j + 1)
		}
	}
	if j < limit && buf[j]|0x20 == 'e' {
		k := j + 1
		if k < limit && (buf[k] == '+' || buf[k] == '-') {
			if k+1 >= limit || !isASCIIDigit(buf[k+1]) {
				return k + 1
			}
			k++
		}
		if k < limit && isASCIIDigit(buf[k]) {
			j = digits(k)
		}
	}
	if j < limit && IsWordRune(buf[j]) {
		j = wordEnd(buf, j+1, limit)
	}
	return j
}

func wordEnd(buf []rune, j, limit int) int {
	for j < limit && IsWordContinue(buf[j]) {
		j++
	}
	return j
}

// lineComment ends the "--" comment that began at start, scanning from j. It
// stops before the first '\r' or '\n'; Next's ModeNormal loop then skips the
// '\r' as white space or returns the '\n' as KindNewline.
func lineComment(buf []rune, start, j, limit int) (Token, State) {
	for j < limit && buf[j] != '\n' && buf[j] != '\r' {
		j++
	}
	if j < limit {
		return Token{KindComment, start, j}, State{}
	}
	return Token{KindComment, start, j}, State{Mode: ModeLineComment}
}

// blockComment ends the block comment that began at start and is depth
// levels deep at j. Nested comments are counted, not matched.
func blockComment(buf []rune, start, j, limit, depth int) (Token, State) {
	for j < limit {
		switch {
		case buf[j] == '/' && j+1 < limit && buf[j+1] == '*':
			depth++
			j += 2
		case buf[j] == '*' && j+1 < limit && buf[j+1] == '/':
			j += 2
			if depth--; depth == 0 {
				return Token{KindComment, start, j}, State{}
			}
		default:
			j++
		}
	}
	return Token{KindComment, start, limit}, State{Mode: ModeBlockComment, Depth: depth}
}

// quoted ends the literal or identifier lexed in mode that began at start,
// scanning from j for its closing quote. In ModeString, ModeEscapeString and
// ModeQuotedIdent a doubled quote is not one; in ModeEscapeString a
// backslash escapes the rune after it too; in ModeBitString the first quote
// closes.
func quoted(buf []rune, start, j, limit int, mode Mode) (Token, State) {
	closer, kind := '\'', KindString
	if mode == ModeQuotedIdent {
		closer, kind = '"', KindQuotedIdent
	}
	for j < limit {
		switch {
		case buf[j] == '\\' && mode == ModeEscapeString:
			j += 2
			continue
		case buf[j] != closer:
			j++
			continue
		case mode != ModeBitString && j+1 < limit && buf[j+1] == closer:
			j += 2
			continue
		}
		return Token{kind, start, j + 1}, State{}
	}
	return Token{kind, start, limit}, State{Mode: mode}
}

// dollarQuoted ends the dollar quote delimited by tag that began at start,
// scanning from j for the tag's first repeat.
func dollarQuoted(buf []rune, start, j, limit int, tag string) (Token, State) {
	for ; j < limit; j++ {
		if buf[j] == '$' && hasTagAt(buf, j, limit, tag) {
			return Token{KindDollarString, start, j + utf8.RuneCountInString(tag)}, State{}
		}
	}
	return Token{KindDollarString, start, limit}, State{Mode: ModeDollarString, Tag: tag}
}

func hasTagAt(buf []rune, j, limit int, tag string) bool {
	for _, r := range tag {
		if j >= limit || buf[j] != r {
			return false
		}
		j++
	}
	return true
}
