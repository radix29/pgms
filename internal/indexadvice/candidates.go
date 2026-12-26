package indexadvice

import (
	"slices"
	"strings"

	"github.com/radix29/gokit/slicex"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/explain"
)

const (
	// Selective is the share of a table's rows below which a filter is worth
	// an index of its own.
	Selective = 0.10

	// Margin is the share of the estimated cost an index must take off, and
	// each further one of what the ones before it left.
	Margin = 0.20

	// NearTie is how far above the lowest cost a narrower index still wins.
	NearTie = 0.10

	// MinRows is the size of a table below which none is proposed.
	MinRows = 1000

	// maxColumns is how many columns an index is given at most.
	maxColumns = 4
)

// Relation names a table as the plan does.
type Relation struct{ Schema, Name string }

// Table is what the catalog says of a relation a plan scans.
type Table struct {
	// Schema and Name are the table an index goes on: of a partition, the
	// partitioned table at its top.
	Schema, Name string

	// Rows is the scanned relation's own reltuples, negative when it was
	// never analyzed.
	Rows float64

	Indexes []Index
}

// Index is a valid B-tree index of a Table.
type Index struct {
	Name    string
	Columns []string // the key's, "" for an expression

	Unique, Partial bool

	// Plain is an index with nothing a wider one of the same leading columns
	// would lack: not of a constraint, no INCLUDE, every column ascending and
	// under its type's default operator class.
	Plain bool
}

// Column is one column of a Proposed index.
type Column struct {
	Name  string
	Order string // as DDL writes it after the name; "" for ascending
}

// Proposed is an index to test.
type Proposed struct {
	Table   *Table
	Columns []Column

	// Extends are the table's indexes that this one could stand in for: it
	// starts with all their columns.
	Extends []string
}

// DDL is the statement that creates p.
func (p Proposed) DDL() string {
	cols := slicex.Map(p.Columns, func(c Column) string {
		if c.Order == "" {
			return pgsql.QuoteIdent(c.Name)
		}
		return pgsql.QuoteIdent(c.Name) + " " + c.Order
	})
	return "CREATE INDEX ON " + pgsql.QuoteIdent(p.Table.Schema) + "." + pgsql.QuoteIdent(p.Table.Name) +
		" (" + strings.Join(cols, ", ") + ")"
}

// Candidate is what is tested at once: one index, or one for each side of an
// OR, neither of which is used alone.
type Candidate []Proposed

// width is c's columns over all its indexes.
func (c Candidate) width() int {
	n := 0
	for _, p := range c {
		n += len(p.Columns)
	}
	return n
}

func (c Candidate) extends() bool {
	return slices.ContainsFunc(c, func(p Proposed) bool { return len(p.Extends) > 0 })
}

// scanTypes are the nodes that read a table an index could serve.
var scanTypes = []string{"Seq Scan", "Index Scan", "Index Only Scan", "Bitmap Heap Scan"}

func isScan(n *explain.Node) bool {
	return n.RelationName != "" && slices.Contains(scanTypes, n.NodeType)
}

func relationOf(n *explain.Node) Relation { return Relation{n.Schema, n.RelationName} }

// Relations are the tables plan scans, each once.
func Relations(plan *explain.Plan) []Relation {
	var out []Relation
	for _, st := range plan.Statements {
		for _, n := range st.Nodes() {
			if isScan(n) && !slices.Contains(out, relationOf(n)) {
				out = append(out, relationOf(n))
			}
		}
	}
	return out
}

// Candidates are the indexes worth testing for plan, an EXPLAIN (VERBOSE):
// for each scan, over the columns of its selective filter, of the joins that
// compare it and of the sorts above it. Columns compared with = come first,
// then one range or the sort's. A relation tables does not hold is left out.
func Candidates(plan *explain.Plan, tables map[Relation]*Table) []Candidate {
	var g generator
	for _, st := range plan.Statements {
		nodes := st.Nodes()
		var all []condition
		for _, n := range nodes {
			all = append(all, conditionsOf(n)...)
		}
		for _, n := range nodes {
			t := tables[relationOf(n)]
			if !isScan(n) || t == nil || t.Rows >= 0 && t.Rows < MinRows {
				continue
			}
			g.scan(n, t, all)
		}
	}
	return g.out
}

// conditionsOf are the conditions EXPLAIN reports on n.
func conditionsOf(n *explain.Node) []condition {
	var out []condition
	for _, key := range []string{"Index Cond", "Recheck Cond", "Filter", "Hash Cond", "Merge Cond", "Join Filter"} {
		if v, ok := n.Properties.Get(key); ok {
			if s, _ := v.(string); s != "" {
				out = append(out, parseCondition(s))
			}
		}
	}
	return out
}

// access is what one relation's conditions compare.
type access struct {
	equal, in, ranges []string
	joins             []join
	ors               []condition
}

// join is the columns a relation is joined to another by.
type join struct {
	to      string
	columns []string
}

// read adds to a what c, an AND of conditions or one, compares of the
// relation called one of aliases. joinsOnly takes only comparisons with
// another relation.
func (a *access) read(c condition, aliases []string, joinsOnly bool) {
	switch {
	case c.or:
		if !joinsOnly {
			a.ors = append(a.ors, c)
		}
		return
	case c.cmp == nil:
		for _, kid := range c.kids {
			a.read(kid, aliases, joinsOnly)
		}
		return
	}
	cmp := *c.cmp
	if !cmp.any && !slices.Contains(aliases, cmp.left.alias) {
		cmp = cmp.flipped()
	}
	if cmp.left.column == "" || !slices.Contains(aliases, cmp.left.alias) ||
		slices.ContainsFunc(cmp.right.refs, func(r string) bool { return slices.Contains(aliases, r) }) {
		return
	}
	column := cmp.left.column
	switch {
	case len(cmp.right.refs) > 0:
		if cmp.op != "=" || cmp.any {
			return
		}
		to := cmp.right.refs[0]
		i := slices.IndexFunc(a.joins, func(j join) bool { return j.to == to })
		if i < 0 {
			i = len(a.joins)
			a.joins = append(a.joins, join{to: to})
		}
		a.joins[i].columns = appendNew(a.joins[i].columns, column)
	case joinsOnly:
	case cmp.any:
		a.in = appendNew(a.in, column)
	case cmp.op == "=":
		a.equal = appendNew(a.equal, column)
	default:
		a.ranges = appendNew(a.ranges, column)
	}
}

func appendNew(list []string, names ...string) []string {
	for _, name := range names {
		if !slices.Contains(list, name) {
			list = append(list[:len(list):len(list)], name)
		}
	}
	return list
}

// generator gathers candidates, each once.
type generator struct {
	out  []Candidate
	seen map[string]bool
}

func (g *generator) scan(n *explain.Node, t *Table, all []condition) {
	aliases := aliasesOf(n, t)
	var a access
	for _, c := range conditionsOf(n) {
		a.read(c, aliases, false)
	}
	for _, c := range all {
		a.read(c, aliases, true)
	}
	equal := appendNew(a.equal, a.in...)

	if selective(n, t) {
		g.add(t, equal, nil)
		for _, r := range a.ranges {
			g.add(t, equal, plain(r))
			g.add(t, nil, plain(r))
		}
		for _, e := range equal {
			g.add(t, []string{e}, nil)
		}
		for _, or := range a.ors {
			g.either(t, or, aliases)
		}
	}
	for _, j := range a.joins {
		g.add(t, j.columns, nil)
		g.add(t, appendNew(j.columns, equal...), nil)
		for _, r := range a.ranges {
			g.add(t, appendNew(j.columns, equal...), plain(r))
		}
	}
	// An IN list's rows come in no order: only = keeps the sort's.
	if s := sortColumns(n, aliases); len(s) > 0 {
		g.add(t, nil, s)
		g.add(t, a.equal, s)
		for _, j := range a.joins {
			g.add(t, appendNew(j.columns, a.equal...), s)
		}
	}
}

func plain(name string) []Column { return []Column{{Name: name}} }

// aliasesOf are the names conditions give the relation n reads: a partition's
// is p_1 in its own scan and p, its table's, in a join above the Append.
func aliasesOf(n *explain.Node, t *Table) []string {
	out := []string{n.Alias}
	if t.Name == n.RelationName {
		return out
	}
	if i := strings.LastIndexByte(n.Alias, '_'); i > 0 && strings.Trim(n.Alias[i+1:], "0123456789") == "" && i+1 < len(n.Alias) {
		out = append(out, n.Alias[:i])
	}
	return out
}

// selective reports whether n is expected to return few of the rows of t. A
// scan that runs in parallel reports one process's share.
func selective(n *explain.Node, t *Table) bool {
	rows := n.PlanRows
	if n.ParallelAware {
		for up := n.Parent; up != nil; up = up.Parent {
			if up.WorkersPlanned > 0 {
				// The planner's own divisor: the leader takes part less
				// the more workers it has to read from.
				w := float64(up.WorkersPlanned)
				rows *= w + max(0, 1-0.3*w)
				break
			}
		}
	}
	return t.Rows < 0 || rows < Selective*t.Rows
}

// sortColumns are the leading keys of the nearest sort above n that starts with
// a column of n's own; nil when none does. An order all ascending or
// all descending needs none written: an index reads both ways.
func sortColumns(n *explain.Node, aliases []string) []Column {
	for up := n.Parent; up != nil; up = up.Parent {
		if up.NodeType != "Sort" && up.NodeType != "Incremental Sort" {
			continue
		}
		v, _ := up.Properties.Get("Sort Key")
		entries, _ := v.([]any)
		var out []Column
		for _, e := range entries {
			s, _ := e.(string)
			key, ok := parseSortKey(s)
			if !ok || !slices.Contains(aliases, key.alias) {
				break
			}
			out = append(out, Column{key.column, key.order})
		}
		if len(out) == 0 {
			continue
		}
		if !slices.ContainsFunc(out, func(c Column) bool { return c.Order != "DESC" }) {
			for i := range out {
				out[i].Order = ""
			}
		}
		return out
	}
	return nil
}

// add proposes one index on t over equal, in any order, and then tail.
func (g *generator) add(t *Table, equal []string, tail []Column) {
	if p, ok := propose(t, equal, tail); ok {
		g.keep(Candidate{p})
	}
}

// either proposes an index for each side of or that none serves yet; nothing
// when a side cannot have one, since the whole table is then read anyway.
func (g *generator) either(t *Table, or condition, aliases []string) {
	var c Candidate
	for _, side := range or.kids {
		var a access
		a.read(side, aliases, false)
		equal := appendNew(a.equal, a.in...)
		for _, j := range a.joins {
			equal = appendNew(equal, j.columns...)
		}
		var tail []Column
		if len(a.ranges) > 0 {
			tail = plain(a.ranges[0])
		}
		if len(equal)+len(tail) == 0 {
			return
		}
		if slices.ContainsFunc(equal, t.unique) {
			continue
		}
		p, ok := propose(t, equal, tail)
		if ok && !slices.ContainsFunc(c, func(have Proposed) bool { return have.DDL() == p.DDL() }) {
			c = append(c, p)
		}
	}
	g.keep(c)
}

func (g *generator) keep(c Candidate) {
	key := strings.Join(slicex.Map(c, Proposed.DDL), ";")
	if len(c) == 0 || g.seen[key] {
		return
	}
	if g.seen == nil {
		g.seen = map[string]bool{}
	}
	g.seen[key] = true
	g.out = append(g.out, c)
}

// unique reports whether column alone identifies a row of t.
func (t *Table) unique(column string) bool {
	return slices.ContainsFunc(t.Indexes, func(x Index) bool {
		return x.Unique && !x.Partial && len(x.Columns) == 1 && x.Columns[0] == column
	})
}

// propose is the index on t over equal and then tail, false when there is
// nothing left to index or an index of t serves already. A column unique by
// itself is never in it: beside one, no other narrows anything.
func propose(t *Table, equal []string, tail []Column) (Proposed, bool) {
	equal = slices.DeleteFunc(slices.Clone(equal), t.unique)
	equal = extending(t, equal)
	equal = equal[:min(len(equal), maxColumns)]
	p := Proposed{Table: t}
	for _, name := range equal {
		p.Columns = append(p.Columns, Column{Name: name})
	}
	for _, c := range tail {
		if t.unique(c.Name) || len(p.Columns) == maxColumns {
			break
		}
		if !slices.ContainsFunc(p.Columns, func(have Column) bool { return have.Name == c.Name }) {
			p.Columns = append(p.Columns, c)
		}
	}
	if len(p.Columns) == 0 || covered(t, equal, p.Columns[len(equal):]) {
		return p, false
	}
	for _, x := range t.Indexes {
		if x.Plain && !x.Unique && !x.Partial && len(x.Columns) < len(p.Columns) && x.leads(p.Columns) {
			p.Extends = append(p.Extends, x.Name)
		}
	}
	return p, true
}

// leads reports whether columns starts with x's, ascending.
func (x Index) leads(columns []Column) bool {
	for i, name := range x.Columns {
		if name == "" || columns[i] != (Column{Name: name}) {
			return false
		}
	}
	return true
}

// extending is equal, whose order is free, with the columns of the longest
// index it could replace first.
func extending(t *Table, equal []string) []string {
	var lead []string
	for _, x := range t.Indexes {
		if x.Plain && !x.Unique && !x.Partial && len(x.Columns) > len(lead) &&
			!slices.ContainsFunc(x.Columns, func(c string) bool { return !slices.Contains(equal, c) }) {
			lead = x.Columns
		}
	}
	return appendNew(slices.Clone(lead), equal...)
}

// covered reports whether an index of t already starts with equal, in any
// order, and then tail. A tail of several columns may want another order than
// the index has: the test's margin tells.
func covered(t *Table, equal []string, tail []Column) bool {
	if len(tail) > 1 {
		return false
	}
	return slices.ContainsFunc(t.Indexes, func(x Index) bool {
		if x.Partial || len(x.Columns) < len(equal)+len(tail) {
			return false
		}
		for _, name := range equal {
			if !slices.Contains(x.Columns[:len(equal)], name) {
				return false
			}
		}
		return len(tail) == 0 || tail[0].Order == "" && x.Columns[len(equal)] == tail[0].Name
	})
}

// Trial is a Candidate as tested.
type Trial struct {
	Candidate Candidate
	Cost      float64 // the statement's estimated cost with it
	Used      bool    // the plan reads every index of it
}

// Best is the trial to take where the statement costs cost without any, -1
// for none: used, and lower by Margin. Among those within NearTie of the
// lowest, the narrowest wins, then one that extends an index there is.
func Best(cost float64, trials []Trial) int {
	good := func(t Trial) bool { return t.Used && t.Cost <= cost*(1-Margin) }
	lowest := -1
	for i, t := range trials {
		if good(t) && (lowest < 0 || t.Cost < trials[lowest].Cost) {
			lowest = i
		}
	}
	best := lowest
	for i, t := range trials {
		if !good(t) || t.Cost > trials[lowest].Cost*(1+NearTie) {
			continue
		}
		b := trials[best]
		tw, bw := t.Candidate.width(), b.Candidate.width()
		te, be := t.Candidate.extends(), b.Candidate.extends()
		if tw < bw || tw == bw && (te && !be || te == be && t.Cost < b.Cost) {
			best = i
		}
	}
	return best
}
