package sqlparse

import (
	"unicode/utf8"

	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/sqltext"
)

// ---------------------------------------------------------------------------
// Tokenizer
// ---------------------------------------------------------------------------

// TokenKind is what a Token is.
type TokenKind int

const (
	TokenIdent TokenKind = iota
	TokenKeyword
	TokenDot
	TokenComma
	TokenParenOpen
	TokenParenClose
	// TokenStar is '*'. A token only because the select-list parser must tell
	// "SELECT *" and "SELECT a.*" from a named column, and "FROM ONLY t *" is
	// an inheritance star; other operators are dropped.
	TokenStar
	// TokenCast is "::", PostgreSQL's cast operator: what follows names a type.
	TokenCast
	// TokenLiteral is a string or numeric literal or a $n parameter: "1 b"
	// may alias it.
	TokenLiteral
	// TokenOther is an operator rune other than the ones above. Kept so
	// "a + b" is not read as "a b".
	TokenOther
)

// Token is one lexeme the parser reads.
type Token struct {
	Kind TokenKind
	// Text is, for a TokenIdent, the name the server reads: a bare word
	// folded (pgsql.FoldIdent: Orders is orders), a quoted one unquoted with
	// its case kept. For a TokenKeyword it is the upper-cased keyword. Empty
	// for punctuation.
	Text string
	// Start and End bound the token in the flattened buffer, in runes.
	Start, End int
	// Quoted marks a "quoted" identifier. Its Text can spell a reserved word
	// ("select") that is still a name, never the clause word.
	Quoted bool
}

// LexState is the lexer's mode at the end of a scan (sqltext.Mode).
type LexState = sqltext.Mode

// FlattenLinesInto joins a multi-line buffer into one rune slice with '\n'
// separators, so the tokenizer scans linearly and a multi-line comment or
// literal falls out of the same state machine. It reuses dst's capacity when
// big enough: callers keep dst across keystrokes so a large script isn't
// reallocated each time. The result borrows dst, valid until the next call
// with the same dst; every consumer copies what it keeps.
func FlattenLinesInto(dst []rune, lines [][]rune) []rune {
	n := 0
	for _, l := range lines {
		n += len(l) + 1
	}
	if n > 0 {
		n--
	}
	buf := dst[:0]
	if cap(buf) < n {
		buf = make([]rune, 0, n)
	}
	for i, l := range lines {
		if i > 0 {
			buf = append(buf, '\n')
		}
		buf = append(buf, l...)
	}
	return buf
}

// OffsetForCursor converts an editor (row, col) into an offset into
// FlattenLinesInto's output.
func OffsetForCursor(lines [][]rune, row, col int) int {
	off := 0
	for i := 0; i < row && i < len(lines); i++ {
		off += len(lines[i]) + 1
	}
	if row < len(lines) {
		off += min(max(col, 0), len(lines[row]))
	}
	return off
}

// Scan is the token stream of buf[from:upTo] and what the lexer was in at
// upTo.
type Scan struct {
	Tokens []Token
	// State is the lexer's mode at upTo: ModeNormal, or ModeQuotedIdent when
	// upTo sits inside an unterminated "quoted identifier (which completion
	// still completes); any other mode is a literal or comment, where
	// completion offers nothing.
	State LexState
	// QuoteStart is the offset of the opening '"' when State is
	// ModeQuotedIdent: where the replaced span starts.
	QuoteStart int
}

// Tokenize scans buf[from:upTo], starting in normal lexer state: valid from
// the buffer start and at any statement boundary (sqltext.StatementSpan).
// Comments, white space and newlines produce no token.
func Tokenize(buf []rune, from, upTo int) Scan {
	tokens := make([]Token, 0, (upTo-from)/6+16)
	var st sqltext.State
	quoteStart := 0
	for i := from; i < upTo; {
		var t sqltext.Token
		t, st = sqltext.Next(buf, i, upTo, st)
		if t.Kind == sqltext.KindEnd {
			break
		}
		i = t.End
		switch t.Kind {
		case sqltext.KindQuotedIdent:
			if st.Mode != sqltext.ModeNormal {
				// Unclosed at upTo: the identifier the cursor sits in.
				quoteStart = t.Start
				break
			}
			tokens = append(tokens, Token{Kind: TokenIdent, Text: quotedName(buf[t.Start:t.End]), Start: t.Start, End: t.End, Quoted: true})
		case sqltext.KindWord:
			if kw, ok := keywordCanonical(buf, t.Start, t.End); ok {
				tokens = append(tokens, Token{Kind: TokenKeyword, Text: kw, Start: t.Start, End: t.End})
			} else {
				tokens = append(tokens, Token{Kind: TokenIdent, Text: pgsql.FoldIdent(string(buf[t.Start:t.End])), Start: t.Start, End: t.End})
			}
		case sqltext.KindPunct:
			k := TokenOther
			switch buf[t.Start] {
			case '.':
				k = TokenDot
			case ',':
				k = TokenComma
			case '(':
				k = TokenParenOpen
			case ')':
				k = TokenParenClose
			case '*':
				k = TokenStar
			case ':':
				// The lexer hands operators back one rune at a time; "::" is two.
				if n := len(tokens); n > 0 && tokens[n-1].Kind == TokenOther && tokens[n-1].End == t.Start && buf[t.Start-1] == ':' {
					tokens[n-1] = Token{Kind: TokenCast, Start: tokens[n-1].Start, End: t.End}
					continue
				}
			case ';':
				continue // a statement's own ';' bounds it; nothing to parse
			}
			tokens = append(tokens, Token{Kind: k, Start: t.Start, End: t.End})
		case sqltext.KindComment, sqltext.KindNewline:
		default:
			tokens = append(tokens, Token{Kind: TokenLiteral, Start: t.Start, End: t.End})
		}
	}
	return Scan{Tokens: tokens, State: st.Mode, QuoteStart: quoteStart}
}

// quotedName is a "quoted" or U&"quoted" identifier's stored name: the
// delimiters dropped and each doubled quote collapsed. The U& form's escapes
// are not decoded; such a name resolves to nothing rather than to a guess.
func quotedName(tok []rune) string {
	s := string(tok)
	if len(tok) >= 2 && tok[0] == '"' {
		return pgsql.UnquoteIdent(s)
	}
	return s
}

// maxKeywordLen bounds keywordCanonical's stack buffer.
// TestKeywordsFitCanonicalScratch fails if a keyword exceeds it.
const maxKeywordLen = 16

var keywordCanon = func() map[string]string {
	m := make(map[string]string, len(keywordList))
	for _, k := range keywordList {
		m[k] = k
	}
	return m
}()

// keywordCanonical reports whether buf[start:end] is one of keywordList and,
// if so, returns its canonical spelling without allocating.
func keywordCanonical(buf []rune, start, end int) (string, bool) {
	n := end - start
	if n <= 0 || n > maxKeywordLen {
		return "", false
	}
	var scratch [maxKeywordLen]byte
	for i := range n {
		c := buf[start+i]
		if c >= utf8.RuneSelf {
			return "", false
		}
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		scratch[i] = byte(c)
	}
	kw, ok := keywordCanon[string(scratch[:n])]
	return kw, ok
}

// keywordList holds the words the tokenizer marks TokenKeyword: the clause
// and statement words the scope parser reads, not the server's keyword list.
// Nearly all are reserved or type/function-name keywords
// (pg_get_keywords() catcode R or T), which PostgreSQL never takes as a bare
// alias, so the alias rule may stop at any of them. The rest are statement
// verbs (INSERT, UPDATE, DELETE, MERGE, SET, VALUES, TRUNCATE, ALTER, DROP)
// that the parser must see as clause boundaries; a table named one of them
// must be quoted to be read here, a deliberate trade. Unreserved words the
// grammar uses in one place only (RECURSIVE, MATERIALIZED, CONFLICT,
// NOTHING, MATCHED, ORDINALITY) stay identifiers and are matched by text
// where they matter.
var keywordList = []string{
	"SELECT", "FROM", "WHERE", "JOIN", "INNER", "LEFT", "RIGHT", "FULL", "OUTER",
	"CROSS", "NATURAL", "LATERAL", "ON", "USING", "GROUP", "ORDER", "BY",
	"HAVING", "WINDOW", "LIMIT", "OFFSET", "FETCH", "FOR", "INTO", "VALUES",
	"INSERT", "UPDATE", "DELETE", "MERGE", "SET", "TRUNCATE", "TABLE", "ONLY",
	"AS", "AND", "OR", "NOT", "NULL", "IS", "IN", "BETWEEN", "LIKE", "ILIKE",
	"SIMILAR", "DISTINCT", "UNION", "EXCEPT", "INTERSECT", "ALL", "ANY", "SOME",
	"CASE", "WHEN", "THEN", "ELSE", "END", "CAST", "WITH", "RETURNING", "DO",
	"CREATE", "ALTER", "DROP", "TO", "ASC", "DESC", "COLLATE", "ARRAY", "TRUE",
	"FALSE", "DEFAULT", "CHECK", "CONSTRAINT", "PRIMARY", "FOREIGN", "REFERENCES",
	"UNIQUE", "GRANT", "TABLESAMPLE", "VARIADIC", "EXISTS",
}
