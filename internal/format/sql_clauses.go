package format

import (
	"github.com/radix29/pgms/internal/sqltext"
)

// ---------------------------------------------------------------------------
// The SQL style's rules: where each code token goes
// ---------------------------------------------------------------------------

// Where a list's lookahead stops: the clause keywords that end the list a
// clause opened (a statement start, ";" and the enclosing ")" always do).
var (
	selectEnds    = wordSet(`FROM INTO WHERE GROUP ORDER HAVING UNION EXCEPT INTERSECT WINDOW LIMIT OFFSET FETCH FOR`)
	fromEnds      = wordSet(`WHERE GROUP ORDER HAVING UNION EXCEPT INTERSECT WINDOW LIMIT OFFSET FETCH FOR RETURNING CROSS INNER LEFT RIGHT FULL NATURAL JOIN`)
	byEnds        = wordSet(`HAVING ORDER UNION EXCEPT INTERSECT WINDOW LIMIT OFFSET FETCH FOR`)
	setEnds       = wordSet(`FROM WHERE RETURNING WHEN`)
	valuesEnds    = wordSet(`ON ORDER LIMIT OFFSET FETCH RETURNING WHEN UNION EXCEPT INTERSECT`)
	returningEnds = wordSet(`INTO`)
	dmlKinds      = wordSet(`INSERT UPDATE DELETE MERGE`)
)

func (l *sqlLayout) code(i int) {
	t := &l.t[i]
	f := l.top()
	if f.kind == frSub && i == f.first {
		l.kw[i] = true
		l.beginStatement(f, i, f.base, nlLine)
		return
	}
	if l.start[i] && f == l.owner() {
		nl := nlStmt
		if l.inlineStart[i] {
			nl = nlNone
		}
		l.beginStatement(f, i, f.base, nl)
		return
	}
	switch {
	case t.isPunct("("):
		l.openParen(i, nlNone, 0)
	case t.isPunct(")"):
		l.closeParen(i)
	case t.isPunct(","):
		l.comma(i)
	case t.kind == sqltext.KindWord:
		l.word(i)
	default:
		l.inline(i)
	}
}

// inline writes i on the current line — unless its statement keeps the
// source's line breaks and the source broke the line before it.
func (l *sqlLayout) inline(i int) {
	if o := l.owner(); !o.st.rules && l.t[i].nl > 0 {
		l.put(i, nlLine, o.base+l.w)
		return
	}
	l.put(i, nlNone, 0)
}

// beginStatement resets f's statement for the one i begins, writes i, and
// sets up what its leader implies: a select list, a CTE, a table's columns.
func (l *sqlLayout) beginStatement(f *sqlFrame, i, ind, nl int) {
	t := &l.t[i]
	f.st, f.ctx = freshStmt(), ind
	kind := t.up
	rules := sqlRulesStatements[kind]
	switch {
	case t.isPunct("("):
		// (SELECT …) UNION (SELECT …): a query in parentheses.
		f.st.kind, f.st.rules = "SELECT", true
		l.openParen(i, nl, ind)
		return
	case kind == "CREATE" && l.tableHeader(i):
		kind, rules = "TABLE", true
	}
	f.st.kind, f.st.rules = kind, rules
	l.put(i, nl, ind)
	switch kind {
	case "SELECT":
		f.st.clause = "SELECT"
		l.list(f, l.selectItems(i), ind, selectEnds, true)
	case "VALUES":
		f.st.clause = "VALUES"
		l.list(f, l.nextC[i], ind, valuesEnds, false)
	case "WITH":
		f.st.clause = "CTE"
	case "INSERT", "UPDATE", "DELETE", "MERGE":
		f.st.clause = "HEAD"
	}
}

// tableHeader reports whether CREATE at i heads a table definition: CREATE
// [GLOBAL|LOCAL] [TEMP|UNLOGGED] TABLE, or CREATE TYPE (a composite's
// column list after AS is laid out the same way).
func (l *sqlLayout) tableHeader(i int) bool {
	k := l.nextC[i]
	for sqlTableKinds[l.tok(k).up] {
		k = l.nextC[k]
	}
	up := l.tok(k).up
	return up == "TABLE" || up == "TYPE"
}

// list starts the list a clause opened, its first item at j, if it is worth
// a line per item: more than one item, or (a select list) a CASE to expand.
func (l *sqlLayout) list(f *sqlFrame, j, base int, ends map[string]bool, cases bool) {
	f.st.list = false
	if j < 0 || !l.expands(j, ends, cases) {
		return
	}
	f.st.list, f.st.listInd = true, base+l.w
	f.st.deferAt, f.st.deferInd = j, base+l.w
	f.ctx = base + l.w
}

// expands looks ahead from j, at its own paren depth, to the end of the list
// it begins: true at a top-level comma (or CASE, when cases).
func (l *sqlLayout) expands(j int, ends map[string]bool, cases bool) bool {
	depth, cs := 0, 0
	for k := j; k >= 0; k = l.nextC[k] {
		t := &l.t[k]
		if k != j && l.start[k] {
			return false
		}
		switch {
		case t.isPunct("("):
			depth++
			continue
		case t.isPunct(")"):
			if depth == 0 {
				return false
			}
			depth--
			continue
		}
		if depth > 0 {
			continue
		}
		word := t.kind == sqltext.KindWord && !l.qualified(k)
		switch {
		case t.isPunct(";"):
			return false
		case word && t.up == "CASE":
			if cs == 0 && cases {
				return true
			}
			cs++
		case word && t.up == "END" && cs > 0:
			cs--
		case cs > 0:
		case t.isPunct(","):
			return true
		case word && ends[t.up]:
			return false
		}
	}
	return false
}

// selectItems is the first select-list item after SELECT at i, past ALL,
// DISTINCT and DISTINCT ON (…).
func (l *sqlLayout) selectItems(i int) int {
	j := l.nextC[i]
	for j >= 0 {
		switch l.t[j].up {
		case "ALL":
			j = l.nextC[j]
			continue
		case "DISTINCT":
			j = l.nextC[j]
			if l.tok(j).up == "ON" {
				j = l.nextC[j]
				if j >= 0 && l.t[j].isPunct("(") && l.match[j] >= 0 {
					j = l.nextC[l.match[j]]
				}
			}
			continue
		}
		break
	}
	return j
}

func (l *sqlLayout) clauseBase(o *sqlFrame) int {
	if o.st.act {
		return o.base + l.w
	}
	return o.base
}

func (l *sqlLayout) word(i int) {
	t := &l.t[i]
	f, o := l.top(), l.owner()
	if !l.qualified(i) {
		if l.caseWord(i, f) {
			return
		}
		if f == o && len(f.cases) == 0 {
			if o.st.rules && l.clause(i, o) {
				return
			}
			switch t.up {
			case "BETWEEN":
				o.st.between++
			case "AND", "OR":
				if t.up == "AND" && o.st.between > 0 {
					o.st.between--
					break
				}
				if o.st.pred && o.st.rules {
					ind := l.clauseBase(o) + l.w
					l.put(i, nlLine, ind)
					f.ctx = ind
					return
				}
			}
		}
	}
	l.inline(i)
}

// caseWord lays out CASE, WHEN, ELSE and END of a CASE expression. A CASE
// in a select list, or nested in one that is, puts WHEN, ELSE and END on
// lines of their own; any other stays inline.
func (l *sqlLayout) caseWord(i int, f *sqlFrame) bool {
	n := len(f.cases)
	switch l.t[i].up {
	case "CASE":
		exp := false
		if n > 0 {
			exp = f.cases[n-1].expand
		} else if f == l.owner() && f.st.clause == "SELECT" && f.st.list {
			exp = true
		}
		l.inline(i)
		f.cases = append(f.cases, sqlCase{expand: exp, ind: f.ctx})
		return true
	case "WHEN", "ELSE":
		if n == 0 {
			return false
		}
		if c := f.cases[n-1]; c.expand {
			l.put(i, nlLine, c.ind+l.w)
			f.ctx = c.ind + l.w
		} else {
			l.inline(i)
		}
		return true
	case "END":
		if n == 0 {
			return false
		}
		if c := f.cases[n-1]; c.expand {
			l.put(i, nlLine, c.ind)
			f.ctx = c.ind
		} else {
			l.inline(i)
		}
		f.cases = f.cases[:n-1]
		return true
	}
	return false
}

// clause places word i when it begins a clause of o's statement, reporting
// whether it did. A word it takes as a clause keyword is marked (kw), so
// an unreserved one (CONFLICT, SET) is upper-cased.
func (l *sqlLayout) clause(i int, o *sqlFrame) bool {
	s := &o.st
	up := l.t[i].up
	base := l.clauseBase(o)
	line := func(clause string) {
		l.kw[i] = true
		l.put(i, nlLine, base)
		o.ctx = base
		s.clause, s.list, s.pred, s.between = clause, false, false, 0
	}
	inline := func(clause string) {
		l.kw[i] = true
		l.inline(i)
		s.clause = clause
	}
	switch up {
	case "SELECT":
		if s.clause == "CONFLICT" && l.prevUp(i) == "DO" {
			inline("CONFLICT") // ON CONFLICT … DO SELECT (19)
			return true
		}
		line("SELECT")
		if s.kind == "WITH" || s.kind == "INSERT" {
			s.kind = "SELECT"
		}
		l.list(o, l.selectItems(i), base, selectEnds, true)
		return true
	case "INTO":
		if s.clause == "SELECT" {
			line("INTO") // SELECT … INTO new_table
			return true
		}
	case "FROM":
		if l.prevUp(i) == "DELETE" || l.prevUp(i) == "DISTINCT" {
			return false // DELETE FROM, IS [NOT] DISTINCT FROM
		}
		if s.kind == "SELECT" || s.kind == "UPDATE" {
			line("FROM")
			l.list(o, l.nextC[i], base, fromEnds, false)
			return true
		}
	case "USING":
		switch {
		case s.kind == "MERGE":
			line("USING")
			return true
		case s.kind == "DELETE" && s.clause == "HEAD":
			line("FROM") // DELETE FROM t USING u: joins follow as after FROM
			l.list(o, l.nextC[i], base, fromEnds, false)
			return true
		}
	case "WHERE", "HAVING":
		line(up)
		s.pred = true
		return true
	case "GROUP", "ORDER":
		if l.nextUp(i) == "BY" {
			line(up + " BY")
			l.list(o, l.nextC[l.nextC[i]], base, byEnds, false)
			return true
		}
	case "UNION", "EXCEPT", "INTERSECT":
		line(up)
		return true
	case "WINDOW":
		if s.kind == "SELECT" {
			line("WINDOW")
			return true
		}
	case "LIMIT", "OFFSET", "FETCH":
		if s.kind == "SELECT" || s.kind == "VALUES" {
			line(up)
			return true
		}
	case "FOR":
		// FOR UPDATE / NO KEY UPDATE / SHARE / KEY SHARE: a locking clause.
		switch l.nextUp(i) {
		case "UPDATE", "NO", "SHARE", "KEY":
			switch {
			case s.kind == "SELECT":
				line("LOCK")
				return true
			case s.clause == "CONFLICT": // DO SELECT FOR UPDATE
				inline("LOCK")
				return true
			}
		}
	case "VALUES":
		if l.prevUp(i) != "DEFAULT" && (s.kind == "INSERT" || s.act) {
			line("VALUES")
			l.list(o, l.nextC[i], base, valuesEnds, false)
			return true
		}
	case "SET":
		switch {
		case s.kind == "UPDATE" && s.clause == "HEAD":
			line("SET")
		case l.prevUp(i) == "UPDATE" && (s.clause == "CONFLICT" || s.act):
			inline("SET") // ON CONFLICT … DO UPDATE SET, MERGE … THEN UPDATE SET
		default:
			return false
		}
		l.list(o, l.nextC[i], base, setEnds, false)
		return true
	case "ON":
		switch {
		case s.clause == "JOIN" || s.clause == "USING":
			inline(s.clause)
			s.pred = true
			return true
		case s.kind == "INSERT" && l.nextUp(i) == "CONFLICT":
			line("CONFLICT")
			l.kw[l.nextC[i]] = true
			return true
		}
	case "RETURNING":
		if dmlKinds[s.kind] {
			s.act, base = false, o.base
			line("RETURNING")
			l.list(o, l.nextC[i], base, returningEnds, false)
			return true
		}
	case "DO":
		if s.clause == "CONFLICT" {
			inline("CONFLICT")
			if nx := l.nextC[i]; l.tok(nx).up == "NOTHING" || l.tok(nx).up == "UPDATE" {
				l.kw[nx] = true
			}
			return true
		}
	case "WHEN":
		if s.kind == "MERGE" {
			s.act, base = false, o.base
			line("WHEN")
			return true
		}
	case "THEN":
		if s.kind == "MERGE" && s.clause == "WHEN" {
			l.inline(i)
			s.act, s.clause = true, "ACTION"
			s.deferAt, s.deferInd = l.nextC[i], o.base+l.w
			o.ctx = o.base + l.w
			if nx := l.nextC[i]; dmlKinds[l.tok(nx).up] || l.tok(nx).up == "DO" {
				l.kw[nx] = true
			}
			return true
		}
	case "INSERT", "UPDATE", "DELETE", "MERGE":
		switch {
		case s.kind == "WITH" && s.clause == "CTE":
			line("HEAD")
			s.kind = up
			return true
		case s.kind == "MERGE" && s.clause == "ACTION":
			inline("HEAD")
			return true
		}
	}
	if (s.clause == "FROM" || s.clause == "JOIN") && l.joinAt(i) {
		line("JOIN")
		return true
	}
	return false
}

// joinAt reports whether word i opens a join phrase: [NATURAL]
// [INNER|LEFT|RIGHT|FULL] [OUTER] JOIN, CROSS JOIN.
func (l *sqlLayout) joinAt(i int) bool {
	up, nx := l.t[i].up, l.nextUp(i)
	if sqlJoinWords[l.prevUp(i)] {
		return false // inside a phrase already begun
	}
	switch up {
	case "JOIN":
		return true
	case "NATURAL":
		return sqlJoinWords[nx]
	case "INNER", "LEFT", "RIGHT", "FULL":
		return nx == "JOIN" || nx == "OUTER"
	case "CROSS":
		return nx == "JOIN"
	}
	return false
}

// openParen writes "(" at i — on the current line, or as a statement's
// first token (nl, ind) — and opens its frame: a subquery, a table
// definition's columns, or an inline group.
func (l *sqlLayout) openParen(i, nl, ind int) {
	f, o := l.top(), l.owner()
	nx := l.tok(l.nextC[i])
	opener := ""
	p := l.prevC[i]
	if p >= 0 && l.t[p].kind == sqltext.KindWord && nl == nlNone {
		opener = l.t[p].up
	}
	if nl == nlNone {
		l.inline(i)
	} else {
		l.put(i, nl, ind)
	}
	switch {
	case nx.kind == sqltext.KindWord && sqlQueryLeaders[nx.up] && !l.qualified(l.nextC[i]):
		l.push(&sqlFrame{kind: frSub, base: f.ctx + l.w, open: f.ctx, first: l.nextC[i], ctx: f.ctx + l.w, st: freshStmt()})
	case f == o && l.colsParen(i, o):
		o.st.colsDone = true
		c := &sqlFrame{kind: frCols, open: f.ctx, item: l.nextC[i], ctx: f.ctx}
		if c.expand = l.expands(l.nextC[i], nil, false); c.expand {
			c.ctx = f.ctx + l.w
			o.st.deferAt, o.st.deferInd = l.nextC[i], c.ctx
		}
		l.push(c)
	default:
		// OVER (…) after a call's ")", or WINDOW w AS (…).
		window := (opener == "OVER" && l.afterCall(p)) ||
			(opener == "AS" && f == o && o.st.clause == "WINDOW")
		l.push(&sqlFrame{kind: frParen, opener: opener, window: window, ctx: f.ctx})
	}
}

// colsParen reports whether "(" at i opens a table definition's column
// list: right after the name in CREATE TABLE [IF NOT EXISTS] name, or after
// AS in CREATE TYPE name AS (a composite's attributes).
func (l *sqlLayout) colsParen(i int, o *sqlFrame) bool {
	if o.st.kind != "TABLE" || o.st.colsDone {
		return false
	}
	k := l.prevC[i]
	if l.tok(k).isWord("AS") {
		return l.tok(l.beforeName(l.prevC[k])).isWord("TYPE")
	}
	b := l.beforeName(k)
	if l.tok(b).isWord("EXISTS") && l.prevUp(b) == "NOT" {
		b = l.prevC[l.prevC[b]] // IF NOT EXISTS: IF
		if !l.tok(b).isWord("IF") {
			return false
		}
		b = l.prevC[b]
	}
	return l.tok(b).isWord("TABLE")
}

// beforeName is the token before the name ending at k (s.t, "My Table"),
// -1 when k ends no name.
func (l *sqlLayout) beforeName(k int) int {
	for k >= 0 {
		t := &l.t[k]
		isName := t.kind == sqltext.KindQuotedIdent ||
			(t.kind == sqltext.KindWord && (l.qualified(k) || !sqlReserved[t.up]))
		if !isName {
			return -1
		}
		p := l.prevC[k]
		if !l.tok(p).isPunct(".") {
			return p
		}
		k = l.prevC[p]
	}
	return -1
}

func (l *sqlLayout) closeParen(i int) {
	f := l.top()
	if f.kind == frParen || f.kind == frSub || f.kind == frCols {
		l.pop()
	}
	switch {
	case f.kind == frSub:
		l.putC(i, nlLine, f.open, f.base)
	case f.kind == frCols && f.expand:
		l.putC(i, nlLine, f.open, f.ctx)
	default:
		l.inline(i)
	}
}

func (l *sqlLayout) comma(i int) {
	f, o := l.top(), l.owner()
	lead := min(2, l.w)
	switch {
	case f.kind == frCols:
		f.item = l.nextC[i]
		if f.expand {
			l.put(i, nlLine, f.ctx-lead)
			return
		}
	case f == o && len(f.cases) == 0 && o.st.list:
		l.put(i, nlLine, o.st.listInd-lead)
		f.ctx = o.st.listInd
		return
	case f == o && len(f.cases) == 0 && o.st.kind == "WITH" && o.st.clause == "CTE":
		l.put(i, nlLine, o.base)
		return
	}
	l.inline(i)
}
