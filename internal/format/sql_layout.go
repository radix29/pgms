package format

import (
	"context"
	"strings"

	"github.com/radix29/pgms/internal/sqltext"
)

// ---------------------------------------------------------------------------
// The SQL style's layout pass
// ---------------------------------------------------------------------------
//
// gossms's layout at 1613e24866d7, without T-SQL's control flow: PostgreSQL
// keeps its procedural code in dollar-quoted bodies, one token each, so
// there are no BEGIN … END blocks, IF/WHILE bodies or GO batches to track.
//
// One walk over the tokens decides, for each, whether it starts a new line
// and at what indent; nothing but that whitespace (and keyword case) is
// produced. Statement boundaries come first, from psql's ';' rule
// (sqltext.Splitter) plus the queries nested in a statement's tail
// (statements). The walk then keeps a stack of frames: the script and each
// open parenthesis — a subquery (laid out as a statement of its own,
// indented), a table definition's column list (one column per line), or any
// other group (inline).
//
// Every decision depends on the tokens alone, never on the source's layout,
// except where the source's choice is kept on purpose: blank lines between
// statements (at most one), whether a comment stood on its own line, the
// line breaks of a statement the style has no rules for, and whether two
// tokens were written touching (date'2024-01-01', a[1]). Each of those
// survives into the output unchanged, so formatting twice gives what
// formatting once did.

type frKind uint8

const (
	frRoot  frKind = iota // the script
	frSub                 // ( SELECT ... ): a statement of its own
	frCols                // a table definition's column list
	frParen               // any other parenthesis, laid out inline
)

// sqlFrame is one level of nesting. A frame of kind root or sub owns a
// statement (st); a paren or cols frame lives inside its owner's statement.
type sqlFrame struct {
	kind   frKind
	base   int    // indent the statements of an owner frame start at
	open   int    // sub, cols: indent of the line that opened it, where its closer goes
	first  int    // sub: its first token, which starts its statement
	opener string // paren: the word before "(", e.g. CAST, OVER
	window bool   // paren: a window definition, OVER (…) or WINDOW w AS (…)
	expand bool   // cols: one column per line (more than one column)
	item   int    // cols: first token of the current column definition
	ctx    int    // indent of the current logical line — continuations sit one level deeper
	cases  []sqlCase
	st     stmtState
}

type sqlCase struct {
	expand bool // WHEN / ELSE / END each on a line of their own
	ind    int  // indent of CASE's line, where END goes
}

// stmtState is an owner frame's statement in progress.
type stmtState struct {
	kind     string // its leader: SELECT, UPDATE, ..., TABLE (CREATE TABLE, a composite CREATE TYPE)
	rules    bool   // laid out by clause rules; false keeps the source's line breaks
	clause   string // the clause in progress: SELECT, FROM, JOIN, WHERE, SET, CTE, ...
	list     bool   // top-level commas start a new line, leading
	listInd  int    // indent of the list's items
	deferAt  int    // a token that must start a line at deferInd (a list's first item, a MERGE action); -1 when none
	deferInd int
	pred     bool // top-level AND/OR start a new line (WHERE, HAVING, ON)
	between  int  // BETWEENs awaiting their AND
	act      bool // inside a MERGE action (after WHEN ... THEN): clauses one level deeper
	colsDone bool // CREATE TABLE's column list has been opened
}

type sqlLayout struct {
	lx     *sqlLexed
	t      []sqlTok
	w      int
	prefix string // Options.LineIndent, before every line the layout starts
	start  []bool // the token begins a statement
	// inlineStart marks a statement start that stays on the line before it:
	// the query EXPLAIN, PREPARE … AS and DECLARE … FOR run.
	inlineStart []bool
	kw          []bool // a word the clause rules took as a keyword
	prevC       []int  // previous non-comment token, -1 at none
	nextC       []int  // next non-comment token, -1 at none
	match       []int  // a parenthesis's partner
	frames      []*sqlFrame
	b           strings.Builder
	wrote       bool // anything is on the page
	empty       bool // the current line holds only its indent
	last        int  // last code token written, -1 at none
	afterLC     bool // a "--" comment ended the line: the next token needs a new one
	pending     []int

	inlineComment bool // a comment was written after the last code token, on its line
}

func newSQLLayout(lx *sqlLexed, o Options) *sqlLayout {
	w := o.IndentWidth
	if w <= 0 {
		w = DefaultIndentWidth
	}
	l := &sqlLayout{lx: lx, t: lx.toks, w: w, prefix: o.LineIndent, last: -1}
	l.kw = make([]bool, len(l.t))
	l.links()
	l.statements()
	return l
}

// run lays the tokens out, or returns ctx's error once ctx ends.
func (l *sqlLayout) run(ctx context.Context) (string, error) {
	l.frames = []*sqlFrame{{kind: frRoot, st: freshStmt()}}
	for i := range l.t {
		if i%checkEvery == 0 {
			if err := ctx.Err(); err != nil {
				return "", err
			}
		}
		if l.t[i].comment() {
			l.comment(i)
		} else {
			l.code(i)
		}
	}
	l.flush(l.owner().base, nlLine)
	return l.b.String(), nil
}

// ---------------------------------------------------------------------------
// Pre-pass: neighbours, paren partners, statement starts
// ---------------------------------------------------------------------------

func (l *sqlLayout) links() {
	n := len(l.t)
	l.prevC, l.nextC, l.match = make([]int, n), make([]int, n), make([]int, n)
	p := -1
	var open []int
	for i := range l.t {
		l.prevC[i], l.match[i] = p, -1
		if l.t[i].comment() {
			continue
		}
		p = i
		switch {
		case l.t[i].isPunct("("):
			open = append(open, i)
		case l.t[i].isPunct(")") && len(open) > 0:
			o := open[len(open)-1]
			open = open[:len(open)-1]
			l.match[o], l.match[i] = i, o
		}
	}
	nx := -1
	for i := n - 1; i >= 0; i-- {
		l.nextC[i] = nx
		if !l.t[i].comment() {
			nx = i
		}
	}
}

func (l *sqlLayout) tok(i int) *sqlTok {
	if i < 0 || i >= len(l.t) {
		return &sqlTok{}
	}
	return &l.t[i]
}

// prevUp and nextUp are the upper-cased words either side of token i
// (comments skipped); "" past either end or for i < 0.
func (l *sqlLayout) prevUp(i int) string {
	if i < 0 {
		return ""
	}
	return l.tok(l.prevC[i]).up
}

func (l *sqlLayout) nextUp(i int) string {
	if i < 0 {
		return ""
	}
	return l.tok(l.nextC[i]).up
}

// qualified reports whether word i is a part of a dotted name (s.t, t.date),
// which is never a keyword.
func (l *sqlLayout) qualified(i int) bool {
	return l.tok(l.prevC[i]).isPunct(".") || (l.nextC[i] >= 0 && l.t[l.nextC[i]].isPunct("."))
}

// sqlQueryLeaders begin a query nested in another statement's tail.
var sqlQueryLeaders = wordSet(`DELETE INSERT MERGE SELECT UPDATE VALUES WITH`)

// statements marks the tokens that begin a statement: the first after each
// ';' that ends one by psql's rule (sqltext.Splitter, so a BEGIN ATOMIC
// body's ';' ends none), and the query in another statement's tail — CREATE
// VIEW / MATERIALIZED VIEW / TABLE … AS on a line of its own, EXPLAIN's,
// PREPARE … AS's and DECLARE … FOR's on the line they follow.
func (l *sqlLayout) statements() {
	n := len(l.t)
	l.start, l.inlineStart = make([]bool, n), make([]bool, n)
	var sp sqltext.Splitter
	nextStart := true
	depth := 0
	lead, words := "", 0 // the statement's leader, and its words so far at depth 0
	viewAs := false      // CREATE … VIEW / TABLE: its AS opens a query
	queryNext, inline := false, false
	for i := range l.t {
		t := &l.t[i]
		if t.comment() {
			continue
		}
		if nextStart {
			l.start[i] = true
			nextStart, depth, lead, words, viewAs, queryNext = false, 0, t.up, 0, false, false
		}
		if queryNext {
			queryNext = false
			if t.kind == sqltext.KindWord && sqlQueryLeaders[t.up] {
				l.start[i], l.inlineStart[i] = true, inline
				lead = t.up
			}
		}
		if sp.Feed(l.lx.buf, sqltext.Token{Kind: t.kind, Start: t.r0, End: t.r1}) {
			nextStart = true
			continue
		}
		switch {
		case t.isPunct("("):
			depth++
			continue
		case t.isPunct(")"):
			depth = max(depth-1, 0)
			continue
		}
		if depth > 0 || t.kind != sqltext.KindWord || l.qualified(i) {
			continue
		}
		words++
		switch lead {
		case "EXPLAIN":
			// EXPLAIN [ANALYZE] [VERBOSE] [(options)] query: the query is the
			// first leader after the options.
			if words > 1 && sqlQueryLeaders[t.up] {
				l.start[i], l.inlineStart[i] = true, true
				lead = t.up
			}
		case "PREPARE":
			if t.up == "AS" {
				queryNext, inline = true, true
			}
		case "DECLARE":
			if t.up == "FOR" {
				queryNext, inline = true, true
			}
		case "CREATE":
			switch {
			case t.up == "VIEW" || t.up == "TABLE":
				viewAs = true
			case t.up == "AS" && viewAs:
				queryNext, inline = true, false
			}
		}
	}
}

// ---------------------------------------------------------------------------
// Frames
// ---------------------------------------------------------------------------

func freshStmt() stmtState { return stmtState{deferAt: -1} }

func (l *sqlLayout) top() *sqlFrame { return l.frames[len(l.frames)-1] }

// owner is the innermost frame that owns a statement.
func (l *sqlLayout) owner() *sqlFrame {
	for k := len(l.frames) - 1; k > 0; k-- {
		if f := l.frames[k]; f.kind != frParen && f.kind != frCols {
			return f
		}
	}
	return l.frames[0]
}

func (l *sqlLayout) push(f *sqlFrame) { l.frames = append(l.frames, f) }

func (l *sqlLayout) pop() *sqlFrame {
	f := l.top()
	if len(l.frames) > 1 {
		l.frames = l.frames[:len(l.frames)-1]
	}
	return f
}

// afterLCInd is where the line a "--" comment forced continues: where the
// token would have begun its own line anyway when the comment trails a list
// comma or an opening parenthesis, one level under the line otherwise.
func (l *sqlLayout) afterLCInd() int {
	if p := l.tok(l.last); p.isPunct(",") || p.isPunct("(") {
		return l.top().ctx
	}
	return l.cont()
}

// cont is where a line the rules didn't ask for (after a "--" comment, or a
// kept source break) continues: one level under the current logical line.
func (l *sqlLayout) cont() int { return l.top().ctx + l.w }

// ---------------------------------------------------------------------------
// Writing
// ---------------------------------------------------------------------------

const (
	nlNone = iota // on the current line
	nlLine        // on a new line
	nlStmt        // on a new line, a blank one before it kept if the source had one
)

func (l *sqlLayout) newline(blank bool, ind int) {
	if l.wrote {
		l.b.WriteByte('\n')
		if blank {
			l.b.WriteByte('\n')
		}
	}
	l.b.WriteString(l.prefix)
	l.b.WriteString(strings.Repeat(" ", ind))
	l.wrote, l.empty = true, true
}

func (l *sqlLayout) write(s string) {
	l.b.WriteString(s)
	l.wrote, l.empty = true, false
}

// put writes code token i: on the current line (nl nlNone) or on a new one
// at ind. Own-line comments waiting before it go on lines of their own at
// the same indent.
func (l *sqlLayout) put(i, nl, ind int) { l.putC(i, nl, ind, ind) }

// putC is put with the waiting comments at cind (a subquery's closing
// parenthesis takes the comments that end the subquery at its indent).
func (l *sqlLayout) putC(i, nl, ind, cind int) {
	t := &l.t[i]
	if f := l.owner(); f.st.deferAt == i {
		if nl == nlNone {
			nl, ind, cind = nlLine, f.st.deferInd, f.st.deferInd
		}
		f.st.deferAt = -1
	}
	if len(l.pending) > 0 {
		if nl == nlNone {
			nl, ind = nlLine, l.cont()
			cind = ind
		}
		last := l.flush(cind, nl)
		if !last.lineComment() && t.nl == 0 {
			l.write(" ")
		} else {
			l.newline(nl >= nlStmt && t.nl >= 2, ind)
		}
	} else if nl != nlNone {
		l.newline(nl == nlStmt && t.nl >= 2, ind)
	} else if l.afterLC {
		l.newline(false, l.afterLCInd())
	} else if !l.empty && l.wrote && (l.last < 0 || l.inlineComment || l.space(l.last, i)) {
		l.write(" ")
	}
	l.write(l.text(i))
	l.last, l.afterLC, l.inlineComment = i, false, false
}

// flush writes the waiting own-line comments, the first on a new line at ind
// (after a blank one as the source had it, for nlStmt), and returns the
// last.
func (l *sqlLayout) flush(ind, nl int) *sqlTok {
	var last *sqlTok
	for k, c := range l.pending {
		t := &l.t[c]
		switch {
		case k > 0 && t.nl == 0 && !last.lineComment():
			l.write(" ")
		default:
			l.newline(nl >= nlStmt && t.nl >= 2, ind)
		}
		l.write(t.text)
		last = t
	}
	l.pending = l.pending[:0]
	if last != nil {
		l.afterLC = last.lineComment()
		l.inlineComment = false
	}
	return last
}

// comment places comment i: on the current line when the source had it
// there, else held until the next code token decides its line.
func (l *sqlLayout) comment(i int) {
	t := &l.t[i]
	// After an inline -- comment nothing can share its line, whatever the
	// source's line count says: written there, this comment would be inside
	// that one.
	if t.nl > 0 || !l.wrote || len(l.pending) > 0 || l.afterLC {
		l.pending = append(l.pending, i)
		return
	}
	l.write(" " + t.text)
	l.afterLC = t.lineComment()
	l.inlineComment = true
}
