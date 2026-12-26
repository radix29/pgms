package format

import (
	"unicode/utf8"

	"github.com/radix29/pgms/internal/sqltext"
)

// ---------------------------------------------------------------------------
// Keyword case
// ---------------------------------------------------------------------------

// text is code token i as written: its source spelling, upper-cased when it
// is a keyword where it stands (see sql_rules.go for the tables).
func (l *sqlLayout) text(i int) string {
	t := &l.t[i]
	if t.kind != sqltext.KindWord || t.text == t.up || !sqlKeywords[t.up] || l.qualified(i) {
		return t.text
	}
	if l.keyword(i) {
		return t.up
	}
	return t.text
}

// keyword reports whether keyword i is one where it stands.
func (l *sqlLayout) keyword(i int) bool {
	up := l.t[i].up
	call := l.tok(l.nextC[i]).isPunct("(")
	switch {
	case sqlTypeWords[up]:
		// AT TIME ZONE is a phrase; time with time zone a type.
		return (up == "TIME" && l.prevUp(i) == "AT") || (up == "ZONE" && l.prevUp(i) == "TIME" && l.prevUp(l.prevC[i]) == "AT")
	case sqlReserved[up]:
		switch {
		case sqlCalls[up] && call:
			return false
		case up == "WITH" && l.timeZone(i):
			return false // time with time zone
		}
		return true
	case sqlColName[up] && (sqlColNameAlways[up] || call):
		return true
	case !sqlUnreserved[up] && !sqlColName[up]:
		return false
	}
	// An unreserved keyword, or a column-name one not called (FOR EACH ROW).
	if l.start[i] || l.kw[i] {
		return true
	}
	f, o := l.top(), l.owner()
	switch {
	case f.kind == frCols:
		if !sqlColWords[up] {
			return false
		}
		// A column's name and the type after it are not keywords; a table
		// constraint (FOREIGN KEY, CONSTRAINT c PRIMARY KEY) has neither.
		return l.tok(f.item).kind == sqltext.KindWord && sqlReserved[l.tok(f.item).up] ||
			i != f.item && l.prevC[i] != f.item
	case f.kind == frParen && f.window:
		return sqlFrameWords[up]
	case o.st.rules && o.st.kind != "TABLE":
		return l.phraseWord(i)
	case f != o:
		return false // a parenthesis in a statement without rules: arguments, columns
	}
	return !l.nameAt(i)
}

// timeZone reports whether WITH at i is time('s) or timestamp's WITH TIME
// ZONE.
func (l *sqlLayout) timeZone(i int) bool {
	if l.nextUp(i) != "TIME" {
		return false
	}
	p := l.prevC[i]
	if l.tok(p).isPunct(")") && l.match[p] >= 0 {
		p = l.prevC[l.match[p]] // time(3) with time zone
	}
	up := l.tok(p).up
	return up == "TIME" || up == "TIMESTAMP"
}

// nameAt reports whether unreserved word i stands where a statement without
// clause rules names something (sqlNameKinds, sqlNameBefore), or where a value follows
// "=" (SET work_mem = default is not, SET x = off is).
func (l *sqlLayout) nameAt(i int) bool {
	p := l.prevC[i]
	pt := l.tok(p)
	if pt.isPunct("=") {
		return true
	}
	if pt.kind != sqltext.KindWord || l.qualified(p) {
		return false
	}
	up := l.t[i].up
	if sqlNameKinds[pt.up] {
		return up != "IF"
	}
	if !sqlNameBefore[pt.up] {
		return false
	}
	switch {
	case up == "DATA":
		// SET DATA TYPE, FOREIGN DATA WRAPPER; DROP COLUMN data.
		nu := l.nextUp(i)
		return nu != "TYPE" && nu != "WRAPPER"
	default:
		return !sqlObjectWords[up]
	}
}

// afterCall reports whether OVER at i follows a window function's call: its ")",
// or the IGNORE or RESPECT NULLS after that (19).
func (l *sqlLayout) afterCall(i int) bool {
	p := l.prevC[i]
	if l.tok(p).isWord("NULLS") && (l.prevUp(p) == "IGNORE" || l.prevUp(p) == "RESPECT") {
		p = l.prevC[l.prevC[p]]
	}
	return l.tok(p).isPunct(")")
}

// phraseWord reports whether unreserved word i is a keyword in the query
// phrase around it.
func (l *sqlLayout) phraseWord(i int) bool {
	pu, nu := l.prevUp(i), l.nextUp(i)
	prev, next := l.tok(l.prevC[i]), l.tok(l.nextC[i])
	o := l.owner()
	switch l.t[i].up {
	case "BY":
		return pu == "GROUP" || pu == "ORDER" || pu == "PARTITION"
	case "PARTITION":
		return nu == "BY"
	case "OVER":
		return l.afterCall(i)
	case "IGNORE", "RESPECT":
		return prev.isPunct(")") && nu == "NULLS"
	case "FILTER":
		return prev.isPunct(")") && next.isPunct("(")
	case "WITHIN":
		return prev.isPunct(")") && nu == "GROUP"
	case "NULLS":
		return nu == "FIRST" || nu == "LAST" || nu == "DISTINCT" || nu == "NOT" ||
			(pu == "IGNORE" || pu == "RESPECT") && l.tok(l.prevC[l.prevC[i]]).isPunct(")")
	case "FIRST", "LAST":
		return pu == "NULLS" || (o.st.clause == "FETCH" && l.top() == o)
	case "NEXT", "ROW", "ROWS", "TIES":
		return (o.st.clause == "FETCH" || o.st.clause == "OFFSET") && l.top() == o
	case "RECURSIVE":
		return pu == "WITH"
	case "MATERIALIZED":
		return (pu == "AS" || pu == "NOT") && o.st.clause == "CTE"
	case "ORDINALITY":
		return pu == "WITH"
	case "CONFLICT":
		return pu == "ON"
	case "NOTHING":
		return pu == "DO"
	case "MATCHED":
		return pu == "WHEN" || (pu == "NOT" && l.prevUp(l.prevC[i]) == "WHEN")
	case "SOURCE", "TARGET":
		return pu == "BY" && l.prevUp(l.prevC[i]) == "MATCHED"
	case "UPDATE", "SHARE", "NO", "KEY", "NOWAIT", "SKIP", "LOCKED", "OF":
		// FOR NO KEY UPDATE; WITH NO DATA after a view's query.
		return (o.st.clause == "LOCK" && l.top() == o) || (pu == "WITH" && nu == "DATA")
	case "AT":
		return nu == "TIME" || nu == "LOCAL"
	case "LOCAL":
		return pu == "AT"
	case "ESCAPE":
		return next.kind == sqltext.KindString
	case "ROLLUP", "CUBE":
		return next.isPunct("(") && o.st.clause == "GROUP BY"
	case "SETS":
		return pu == "GROUPING"
	case "DATA":
		return pu == "WITH" || (pu == "NO" && l.prevUp(l.prevC[i]) == "WITH")
	case "OVERRIDING":
		return nu == "SYSTEM" || nu == "USER"
	case "SYSTEM":
		return pu == "OVERRIDING"
	case "VALUE":
		return pu == "SYSTEM" || (pu == "USER" && l.prevUp(l.prevC[i]) == "OVERRIDING")
	}
	return false
}

// ---------------------------------------------------------------------------
// Spacing within a line
// ---------------------------------------------------------------------------

// isOp reports whether s is an operator: spelled with PostgreSQL's operator
// runes (<>, ->>, @>, ||, =, +).
func isOp(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return s != "" && opRune(r)
}

func punctOf(t *sqlTok) string {
	if t.kind == sqltext.KindPunct {
		return t.text
	}
	return ""
}

// space reports whether a space goes between code tokens p and i on one
// line. Operators and commas get one, parentheses hug their contents, and
// everywhere else the source's choice stands — never a space where the
// source had none between tokens that may mean something together
// (date'2024-01-01', a[1], t.c, x::int).
func (l *sqlLayout) space(p, i int) bool {
	a, b := &l.t[p], &l.t[i]
	ap, bp := punctOf(a), punctOf(b)
	switch {
	case bp == "," || bp == ";" || bp == ")":
		return false
	case ap == "(":
		return false
	case ap == ",":
		return true
	case isOp(ap) && isOp(bp):
		// Two operators the lexer did not join were written apart, and
		// written together they would be one ("< -" is not "<-").
		return true
	case ap == "[", bp == "]", ap == ";", ap == ".", bp == ".", ap == ":", bp == ":",
		ap == "::", bp == "::", bp == "(", bp == "[":
		return b.sp
	case isOp(bp):
		return true
	case isOp(ap):
		// Binary, or SELECT *: spaced. A prefix operator keeps its operand
		// as written.
		return l.binary(p) || ap == "*" || b.sp
	}
	return b.sp
}

// sqlValueWords are the reserved words that are values, so an operator
// after one is binary: CURRENT_DATE - 1.
var sqlValueWords = wordSet(`
CURRENT_CATALOG CURRENT_DATE CURRENT_ROLE CURRENT_SCHEMA CURRENT_TIME
CURRENT_TIMESTAMP CURRENT_USER END FALSE LOCALTIME LOCALTIMESTAMP NULL
SESSION_USER SYSTEM_USER TRUE USER
`)

// binary reports whether operator i follows a value, making it binary: x - 1,
// not SELECT -1 or (+2).
func (l *sqlLayout) binary(i int) bool {
	t := l.tok(l.prevC[i])
	switch t.kind {
	case sqltext.KindNumber, sqltext.KindString, sqltext.KindDollarString, sqltext.KindQuotedIdent, sqltext.KindParam:
		return true
	case sqltext.KindPunct:
		return t.text == ")" || t.text == "]"
	case sqltext.KindWord:
		return !sqlReserved[t.up] || sqlValueWords[t.up]
	}
	return false
}
