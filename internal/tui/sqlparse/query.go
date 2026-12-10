package sqlparse

// ---------------------------------------------------------------------------
// Query tree: CTEs, derived tables and subqueries
//
// The parser builds a shallow tree of queries so a CTE body, a derived table
// and the cursor's own innermost SELECT each have a shape of their own. It
// is a lexical approximation, not a PostgreSQL parser: anything unrecognised
// becomes an unnamed item or a skipped span, never a guess.
// ---------------------------------------------------------------------------

// Query is one query's completion-relevant shape: a SELECT, VALUES, or the
// INSERT, UPDATE, DELETE or MERGE a statement (or a data-modifying CTE) is.
type Query struct {
	CTEs []CTE // WITH-bound names this query and its children see
	// Select is the select list, in order; for INSERT, UPDATE, DELETE and
	// MERGE their RETURNING list, the columns such a query yields.
	Select []SelectItem
	// From is every relation the query reads by name at its own level:
	// FROM and JOIN items, the target of INSERT INTO, UPDATE, DELETE FROM and
	// MERGE INTO, and a MERGE's or DELETE's USING items.
	From []FromRef

	// Target is the index in From of an INSERT's, UPDATE's, DELETE's or
	// MERGE's target, or -1.
	Target int
	// InsertColumns bounds an INSERT's "(a, b)" column list, its parentheses
	// included, or is {0, 0} when it has none.
	InsertColumns [2]int

	// Subqueries holds parenthesised queries that bind no name into this one
	// (an EXISTS or IN predicate, a scalar subquery) and the second and later
	// branches of a UNION/EXCEPT/INTERSECT chain, whose result names come from
	// the first branch. Kept so a cursor inside one finds its own scope.
	Subqueries []*Query

	// Values reports a VALUES list: its columns are column1, column2, …
	// (ValuesWidth of them) unless an alias list renames them.
	Values      bool
	ValuesWidth int

	Start int // rune offset of the query's first token
	End   int // rune offset just past its last token, or of its closing ')'

	// bounded records that End is a real end (a ')' or a set operator closed
	// the query) rather than "as far as the tokens went". A cursor past an
	// unbounded query's End is still inside it: the half-typed statement
	// completion exists for.
	bounded bool

	// branch marks the second or later branch of a set operation, hung off
	// the first's Subqueries: a sibling, not a correlated subquery.
	branch bool

	// tokStart/tokEnd bound this query's own tokens in the stream ScopeAt
	// was handed, for the clause scan.
	tokStart, tokEnd int
}

// SelectItem is one entry of a select list.
type SelectItem struct {
	Star      bool // "*" (StarQual nil) or "q.*" / "s.t.*" (StarQual the parts)
	StarQual  []string
	Qualifier string // "a" in "a.col"
	// Name is the column's name as PostgreSQL names the result: the column
	// in "a.col", the function in "count(*)", what a cast casts; "" for an
	// expression it would call ?column?.
	Name  string
	Alias string // AS alias, or a trailing bare identifier
}

// OutputName is the name the item's result column is known by: its alias,
// else Name.
func (it SelectItem) OutputName() string {
	if it.Alias != "" {
		return it.Alias
	}
	return it.Name
}

// CTE is one WITH binding.
type CTE struct {
	Name    string
	Columns []string // explicit "(a, b, c)" list; nil when absent
	Body    *Query
}

// FromRef is one relation reference.
type FromRef struct {
	// Schema and Name name a relation or a function. A three-part name's
	// first part (the current database, all PostgreSQL accepts) is dropped.
	Schema, Name, Alias string

	// ColumnAliases is the "AS a(x, y)" list renaming the first columns.
	ColumnAliases []string

	// Derived is the query behind "( ... ) [AS] alias", with Schema and Name
	// empty.
	Derived *Query

	// Call is set when the name is followed by an argument list: a function
	// in FROM, whose columns are its result's.
	Call bool
}

// RefName is what the reference is called inside the query: its alias, else
// its relation's name.
func (r FromRef) RefName() string {
	if r.Alias != "" {
		return r.Alias
	}
	return r.Name
}

// Scope is what is in scope at one cursor offset.
type Scope struct {
	Query  *Query  // innermost query containing the offset; nil if none parsed
	CTEs   []CTE   // visible CTE definitions, innermost first
	Clause Clause  // clause state within Query
	Outer  []Scope // visible correlation scopes, nearest first

	// InsertColumns reports the cursor inside an INSERT's column list, where
	// only the target's columns belong.
	InsertColumns bool
}

// ScopeAt parses one statement's tokens into a Query tree and returns what is
// in scope at upTo. tokens must span the whole statement: a CTE or FROM
// typed below the cursor still defines the names the cursor completes
// against.
func ScopeAt(tokens []Token, upTo int) Scope {
	p := &queryParser{toks: tokens}
	root := p.parseChain()
	if root == nil {
		return Scope{}
	}
	f := scopeFinder{upTo: upTo}
	f.visit(root, nil, nil, 0)
	if f.best == nil {
		return Scope{}
	}
	s := Scope{Query: f.best, CTEs: f.ctes, Clause: clauseWithin(tokens, f.best, upTo), Outer: f.outer}
	if ic := f.best.InsertColumns; ic[1] > ic[0] && upTo > ic[0] && upTo <= ic[1] {
		s.InsertColumns, s.Clause = true, ClauseColumn
	}
	return s
}

type scopeFinder struct {
	upTo  int
	best  *Query
	depth int
	ctes  []CTE
	outer []Scope
}

func (f *scopeFinder) visit(q *Query, enclosing []CTE, outer []Scope, depth int) {
	visible := enclosing
	if len(q.CTEs) > 0 {
		visible = append(append([]CTE{}, q.CTEs...), enclosing...)
	}
	if q.contains(f.upTo) && (f.best == nil || depth >= f.depth) {
		f.best, f.depth, f.ctes, f.outer = q, depth, visible, outer
	}
	for i := range q.CTEs {
		if q.CTEs[i].Body != nil {
			f.visit(q.CTEs[i].Body, visible, nil, depth+1)
		}
	}
	for _, r := range q.From {
		if r.Derived != nil {
			f.visit(r.Derived, visible, nil, depth+1)
		}
	}
	for _, s := range q.Subqueries {
		correlated := outer
		// Set-operation branches are siblings, not correlation parents.
		if !s.branch {
			correlated = append([]Scope{{Query: q, CTEs: visible}}, outer...)
		}
		f.visit(s, visible, correlated, depth+1)
	}
}

func (q *Query) contains(off int) bool {
	if off < q.Start {
		return false
	}
	return !q.bounded || off <= q.End
}

// clauseWithin runs CurrentClause over q's own tokens up to the cursor.
func clauseWithin(tokens []Token, q *Query, upTo int) Clause {
	lo, hi := q.tokStart, q.tokEnd
	// The word being typed is no clause word yet: "FROM or|" is on its way
	// to orders, not an OR.
	for hi > lo && (tokens[hi-1].Start >= upTo ||
		tokens[hi-1].End >= upTo && (tokens[hi-1].Kind == TokenIdent || tokens[hi-1].Kind == TokenKeyword)) {
		hi--
	}
	return CurrentClause(tokens[lo:hi])
}

// FromRefs is q's own refs, and nil for a nil q.
func (q *Query) FromRefs() []FromRef {
	if q == nil {
		return nil
	}
	return q.From
}

// ---------------------------------------------------------------------------
// The parser
// ---------------------------------------------------------------------------

type queryParser struct {
	toks []Token
	i    int
}

func (p *queryParser) cur() (Token, bool) {
	if p.i < len(p.toks) {
		return p.toks[p.i], true
	}
	return Token{}, false
}

func (p *queryParser) at(k TokenKind) bool {
	t, ok := p.cur()
	return ok && t.Kind == k
}

func (p *queryParser) atKeyword(text string) bool {
	t, ok := p.cur()
	return ok && t.Kind == TokenKeyword && t.Text == text
}

func (p *queryParser) atIdent(word string) bool {
	t, ok := p.cur()
	return ok && identFold(t, word)
}

// setOperators end a query branch: what follows is a sibling query.
var setOperators = map[string]bool{"UNION": true, "EXCEPT": true, "INTERSECT": true}

// queryStarters open a query inside parentheses.
var queryStarters = map[string]bool{"SELECT": true, "WITH": true, "VALUES": true, "TABLE": true}

// parseChain parses one query and the UNION/EXCEPT/INTERSECT branches chained
// onto it, returning the first with the rest hung off its Subqueries.
func (p *queryParser) parseChain() *Query {
	head := p.parseBranch()
	if head == nil {
		return nil
	}
	for p.i < len(p.toks) {
		t := p.toks[p.i]
		if t.Kind != TokenKeyword || !setOperators[t.Text] {
			break
		}
		p.i++
		if p.atKeyword("ALL") || p.atKeyword("DISTINCT") {
			p.i++
		}
		if next := p.parseBranch(); next != nil {
			next.branch = true
			head.Subqueries = append(head.Subqueries, next)
			head.End, head.bounded = next.End, next.bounded
		}
	}
	return head
}

// parseBranch parses one query up to its closing ')', a set operator, or the
// end of the tokens, leaving that terminator unconsumed.
func (p *queryParser) parseBranch() *Query {
	if p.i >= len(p.toks) {
		return nil
	}
	q := &Query{tokStart: p.i, Start: p.toks[p.i].Start, Target: -1}
	if p.atKeyword("WITH") {
		p.parseCTEs(q)
	}
	usingRefs := false // in a MERGE or DELETE, USING names relations
	for p.i < len(p.toks) {
		t := p.toks[p.i]
		if t.Kind == TokenParenClose || (t.Kind == TokenKeyword && setOperators[t.Text]) {
			break
		}
		if t.Kind != TokenKeyword {
			if t.Kind == TokenParenOpen {
				p.parseParenGroup(q)
			} else {
				p.i++
			}
			continue
		}
		switch t.Text {
		case "SELECT":
			p.i++
			q.Select = p.parseSelectList(q, false)
		case "RETURNING":
			p.i++
			q.Select = p.parseSelectList(q, true)
		case "VALUES":
			p.i++
			if q.Target < 0 && q.Select == nil {
				q.Values = true
				q.ValuesWidth = p.valuesWidth()
			}
		case "FROM":
			p.i++
			if IsDistinctFrom(p.toks, p.i-1) {
				continue
			}
			if p.i >= 2 && p.toks[p.i-2].Kind == TokenKeyword && p.toks[p.i-2].Text == "DELETE" {
				p.parseTarget(q, true)
				usingRefs = true
				continue
			}
			p.parseFromRefs(q)
		case "JOIN":
			p.i++
			p.parseFromRefs(q)
		case "USING":
			p.i++
			if usingRefs {
				p.parseFromRefs(q)
			} else if p.at(TokenParenOpen) {
				p.skipParenGroup() // a join's USING (a, b)
			}
		case "UPDATE":
			p.i++
			if !lockingOrAction(p.toks, p.i-1) {
				p.parseTarget(q, true)
			}
		case "INTO":
			p.i++
			switch {
			case p.i >= 2 && p.toks[p.i-2].Kind == TokenKeyword && p.toks[p.i-2].Text == "INSERT":
				p.parseTarget(q, false)
				if p.at(TokenParenOpen) {
					open := p.i
					p.skipParenGroup()
					q.InsertColumns = [2]int{p.toks[open].Start, p.toks[p.i-1].Start}
					if p.toks[p.i-1].Kind != TokenParenClose {
						q.InsertColumns[1] = p.toks[p.i-1].End
					}
				}
			case p.i >= 2 && p.toks[p.i-2].Kind == TokenKeyword && p.toks[p.i-2].Text == "MERGE":
				p.parseTarget(q, true)
				usingRefs = true
			}
		case "TABLE":
			// "TABLE t" as a query of its own; CREATE TABLE and TRUNCATE TABLE
			// name a relation too.
			p.i++
			p.parseFromRefs(q)
		case "ON":
			p.i++
			// INSERT ... ON CONFLICT ... DO UPDATE SET reads the row proposed
			// for insertion as "excluded".
			if p.atIdent("conflict") && q.Target >= 0 {
				ex := q.From[q.Target]
				ex.Alias, ex.ColumnAliases = "excluded", nil
				q.From = append(q.From, ex)
			}
		default:
			p.i++
		}
	}
	if p.i == q.tokStart {
		return nil // nothing here: an empty "()" or a stray terminator
	}
	q.tokEnd = p.i
	if t, ok := p.cur(); ok {
		q.End, q.bounded = t.Start, true
	} else {
		q.End = p.toks[p.i-1].End
	}
	return q
}

// parseTarget parses an INSERT's, UPDATE's, DELETE's or MERGE's target:
// "[ONLY] [schema.]name [*] [[AS] alias]". An INSERT's alias needs AS
// (bareAlias false): "INSERT INTO t OVERRIDING ..." aliases nothing.
func (p *queryParser) parseTarget(q *Query, bareAlias bool) {
	if p.atKeyword("ONLY") {
		p.i++
	}
	t, ok := p.cur()
	if !ok || t.Kind != TokenIdent {
		return
	}
	parts, next := multipartName(p.toks, p.i)
	ref := refFromParts(parts)
	p.i = next
	if p.at(TokenStar) {
		p.i++
	}
	if bareAlias || p.atKeyword("AS") {
		ref.Alias = p.parseAlias()
	}
	q.Target = len(q.From)
	q.From = append(q.From, ref)
}

// parseCTEs parses "WITH [RECURSIVE] name [(cols)] AS [[NOT] MATERIALIZED]
// ( query ) {, ...}". Bindings that parsed are kept when a later one does
// not: the tail of a half-typed clause stops matching until the next
// binding's name arrives.
func (p *queryParser) parseCTEs(q *Query) {
	p.i++ // WITH
	if p.atIdent("recursive") {
		p.i++
	}
	resume := p.i
	var ctes []CTE
	for {
		t, ok := p.cur()
		if !ok || t.Kind != TokenIdent {
			break
		}
		cte := CTE{Name: t.Text}
		p.i++
		if p.at(TokenParenOpen) {
			cols, ok := p.parseColumnNameList()
			if !ok {
				break
			}
			cte.Columns = cols
		}
		if !p.atKeyword("AS") {
			break
		}
		p.i++
		if p.atKeyword("NOT") {
			p.i++
		}
		if p.atIdent("materialized") {
			p.i++
		}
		if !p.at(TokenParenOpen) {
			break
		}
		p.i++
		cte.Body = p.parseChain()
		if p.at(TokenParenClose) {
			p.i++
		}
		p.skipCTEClauses()
		ctes = append(ctes, cte)
		resume = p.i
		if p.at(TokenComma) {
			p.i++
			continue
		}
		q.CTEs = ctes
		return
	}
	q.CTEs = ctes
	p.i = resume
}

// skipCTEClauses consumes a recursive CTE's SEARCH and CYCLE clauses, which
// follow its body: "SEARCH DEPTH FIRST BY a SET ord", "CYCLE a SET
// is_cycle [TO x DEFAULT y] USING path". The columns they add are not
// tracked.
func (p *queryParser) skipCTEClauses() {
	for p.atIdent("search") || p.atIdent("cycle") {
		for p.i < len(p.toks) {
			t := p.toks[p.i]
			if t.Kind == TokenComma && p.i+1 < len(p.toks) && p.toks[p.i+1].Kind == TokenIdent &&
				p.i+2 < len(p.toks) && (p.toks[p.i+2].Kind == TokenKeyword && p.toks[p.i+2].Text == "AS" || p.toks[p.i+2].Kind == TokenParenOpen) {
				return // the next binding
			}
			if t.Kind == TokenKeyword && (t.Text == "SELECT" || t.Text == "INSERT" || t.Text == "UPDATE" || t.Text == "DELETE" || t.Text == "MERGE") {
				return
			}
			if t.Kind == TokenKeyword && t.Text == "USING" {
				p.i += 2 // USING path_col
				break
			}
			if t.Kind == TokenKeyword && t.Text == "SET" && p.atSearchSet() {
				p.i += 2 // SEARCH's SET ord
				break
			}
			p.i++
		}
	}
}

func (p *queryParser) atSearchSet() bool {
	for j := p.i - 1; j >= 0; j-- {
		if identFold(p.toks[j], "search") {
			return true
		}
		if identFold(p.toks[j], "cycle") {
			return false
		}
	}
	return false
}

// parseColumnNameList parses "( a, b, c )" at p.i, reporting false — and
// consuming nothing — for a group holding anything else.
func (p *queryParser) parseColumnNameList() ([]string, bool) {
	start := p.i
	p.i++
	var names []string
	for {
		t, ok := p.cur()
		switch {
		case !ok:
			p.i = start
			return nil, false
		case t.Kind == TokenParenClose:
			p.i++
			return names, len(names) > 0
		case t.Kind == TokenIdent:
			names = append(names, t.Text)
			p.i++
		case t.Kind == TokenComma:
			p.i++
		default:
			p.i = start
			return nil, false
		}
	}
}

// parseAliasColumns parses an alias's column list, "(a, b)" or a function's
// column definition list "(a int, b text[])": the first identifier of each
// comma-separated element.
func (p *queryParser) parseAliasColumns() []string {
	start := p.i
	p.i++
	var names []string
	first := true
	depth := 1
	for p.i < len(p.toks) && depth > 0 {
		t := p.toks[p.i]
		switch t.Kind {
		case TokenParenOpen:
			depth++
		case TokenParenClose:
			depth--
		case TokenComma:
			if depth == 1 {
				first = true
			}
		case TokenIdent:
			if first && depth == 1 {
				names = append(names, t.Text)
			}
			first = false
		default:
			first = false
		}
		p.i++
	}
	if len(names) == 0 {
		p.i = start
		p.skipParenGroup()
	}
	return names
}

// valuesWidth counts the elements of the first row of a VALUES list at p.i,
// leaving p.i untouched.
func (p *queryParser) valuesWidth() int {
	if !p.at(TokenParenOpen) {
		return 0
	}
	n, depth := 1, 0
	for j := p.i; j < len(p.toks); j++ {
		switch p.toks[j].Kind {
		case TokenParenOpen:
			depth++
		case TokenParenClose:
			depth--
			if depth == 0 {
				return n
			}
		case TokenComma:
			if depth == 1 {
				n++
			}
		}
	}
	return n
}

// selectListEnders stop a select list.
var selectListEnders = map[string]bool{
	"FROM": true, "INTO": true, "WHERE": true, "GROUP": true, "ORDER": true, "HAVING": true,
	"WINDOW": true, "LIMIT": true, "OFFSET": true, "FETCH": true, "FOR": true,
}

// parseSelectList parses from just past SELECT (or RETURNING) to the list's
// end, leaving p.i on the terminator.
func (p *queryParser) parseSelectList(q *Query, returning bool) []SelectItem {
	if !returning {
		p.skipSelectModifiers()
	}
	var items []SelectItem
	var item []Token
	flush := func() {
		if it, ok := classifySelectItem(item); ok {
			items = append(items, it)
		}
		item = item[:0]
	}
	for p.i < len(p.toks) {
		t := p.toks[p.i]
		switch {
		case t.Kind == TokenParenClose:
			flush()
			return items
		case t.Kind == TokenKeyword && (selectListEnders[t.Text] || setOperators[t.Text]) && !returning:
			flush()
			return items
		case t.Kind == TokenKeyword && setOperators[t.Text]:
			flush()
			return items
		case t.Kind == TokenComma:
			flush()
			p.i++
		case t.Kind == TokenParenOpen:
			// The group's contents are a subquery's or an expression's, not this
			// item's shape; the brackets alone keep "count(*) c" an aliased call.
			p.parseParenGroup(q)
			item = append(item, t)
			if p.i > 0 && p.toks[p.i-1].Kind == TokenParenClose {
				item = append(item, p.toks[p.i-1])
			}
		default:
			item = append(item, t)
			p.i++
		}
	}
	flush()
	return items
}

// skipSelectModifiers consumes ALL, DISTINCT and DISTINCT ON (...).
func (p *queryParser) skipSelectModifiers() {
	switch {
	case p.atKeyword("ALL"):
		p.i++
	case p.atKeyword("DISTINCT"):
		p.i++
		if p.atKeyword("ON") && p.i+1 < len(p.toks) && p.toks[p.i+1].Kind == TokenParenOpen {
			p.i++
			p.skipParenGroup()
		}
	}
}

// classifySelectItem reads one select-list item's tokens.
func classifySelectItem(item []Token) (SelectItem, bool) {
	if len(item) == 0 {
		return SelectItem{}, false
	}
	var it SelectItem
	if n := len(item); n >= 2 {
		last, prev := item[n-1], item[n-2]
		switch {
		case prev.Kind == TokenKeyword && prev.Text == "AS" && (last.Kind == TokenIdent || last.Kind == TokenKeyword):
			it.Alias = aliasText(last)
			item = item[:n-2]
		case last.Kind == TokenIdent && (prev.Kind == TokenIdent || prev.Kind == TokenParenClose || prev.Kind == TokenLiteral ||
			prev.Kind == TokenKeyword && (prev.Text == "END" || prev.Text == "NULL" || prev.Text == "TRUE" || prev.Text == "FALSE")):
			// A bare alias: "a b", "f(x) b", "1 b". A cast's type ("x::int")
			// follows "::", never one of these; a multi-word type ("x::double
			// precision") is the exception the alias then wrongly names.
			if !castTypeTail(item) {
				it.Alias = last.Text
				item = item[:n-1]
			}
		}
	}
	// What a cast casts names the column: "id::text" is id.
	for i, t := range item {
		if t.Kind == TokenCast && i > 0 {
			item = item[:i]
			break
		}
	}
	switch {
	case len(item) == 1 && item[0].Kind == TokenStar:
		it.Star = true
	case len(item) >= 3 && item[len(item)-1].Kind == TokenStar && item[len(item)-2].Kind == TokenDot:
		if parts, ok := dottedIdents(item[:len(item)-1]); ok {
			it.Star, it.StarQual = true, parts
		}
	case len(item) == 1 && item[0].Kind == TokenIdent:
		it.Name = item[0].Text
	case len(item) >= 3 && item[len(item)-1].Kind == TokenIdent && item[len(item)-2].Kind == TokenDot:
		if parts, ok := dottedIdents(item[:len(item)-1]); ok {
			it.Qualifier, it.Name = parts[len(parts)-1], item[len(item)-1].Text
		}
	case len(item) >= 3 && item[0].Kind == TokenIdent && item[1].Kind == TokenParenOpen && item[len(item)-1].Kind == TokenParenClose:
		it.Name = item[0].Text // count(*) is "count"
	case len(item) >= 1 && item[0].Kind == TokenKeyword && item[0].Text == "CASE":
		it.Name = "case"
	case len(item) >= 1 && item[0].Kind == TokenKeyword && item[0].Text == "CAST" ||
		len(item) >= 1 && item[0].Kind == TokenKeyword && item[0].Text == "ARRAY":
		it.Name = lowerASCII(item[0].Text)
	}
	if !it.Star && it.OutputName() == "" && len(item) == 0 {
		return SelectItem{}, false
	}
	return it, true
}

// castTypeTail reports an item ending "x::type name", where the last word is
// a second word of the type, not an alias (double precision, character
// varying, time zone). Only the common ones are known.
func castTypeTail(item []Token) bool {
	n := len(item)
	if n < 3 || item[n-3].Kind != TokenCast {
		return false
	}
	switch item[n-2].Text {
	case "double", "character", "bit", "national":
		return true
	}
	return false
}

// dottedIdents reads "a.b." (identifiers each followed by a dot) into
// [a b]. ok is false for anything else.
func dottedIdents(toks []Token) ([]string, bool) {
	if len(toks)%2 != 0 {
		return nil, false
	}
	var parts []string
	for i := 0; i < len(toks); i += 2 {
		if toks[i].Kind != TokenIdent || toks[i+1].Kind != TokenDot {
			return nil, false
		}
		parts = append(parts, toks[i].Text)
	}
	return parts, true
}

// parseFromRefs parses the comma-separated reference list introduced by one
// FROM/JOIN/USING keyword. A JOIN later in the same clause comes back
// through the branch loop.
func (p *queryParser) parseFromRefs(q *Query) {
	for p.parseRef(q) {
		if !p.at(TokenComma) {
			return
		}
		p.i++
	}
}

// parseRef parses one table reference:
//
//	[LATERAL] ( query ) [AS] alias [(cols)]
//	( joined refs ) [[AS] alias]
//	[LATERAL] [ONLY] [schema.]name [*] [TABLESAMPLE m (args) [REPEATABLE (s)]] [[AS] alias [(cols)]]
//	[LATERAL] [schema.]func(args) [WITH ORDINALITY] [[AS] alias [(cols)]]
//	[LATERAL] ROWS FROM (...) [WITH ORDINALITY] [[AS] alias [(cols)]]
func (p *queryParser) parseRef(q *Query) bool {
	if p.atKeyword("LATERAL") {
		p.i++
	}
	if p.atKeyword("ONLY") {
		p.i++
	}
	t, ok := p.cur()
	if !ok {
		return false
	}
	if t.Kind == TokenParenOpen {
		p.i++
		if n, ok := p.cur(); ok && n.Kind == TokenKeyword && queryStarters[n.Text] || p.at(TokenParenOpen) && p.parenStartsQuery() {
			sub := p.parseChain()
			for p.at(TokenParenClose) && p.i+1 < len(p.toks) && p.toks[p.i+1].Kind == TokenParenClose && sub != nil && sub.Start > t.Start+1 {
				p.i++ // "((SELECT ...))": the extra closing parentheses
			}
			if p.at(TokenParenClose) {
				p.i++
			}
			if sub == nil {
				return false
			}
			ref := FromRef{Derived: sub}
			p.parseRefTail(&ref)
			q.From = append(q.From, ref)
			return true
		}
		// A parenthesised join: its refs are this query's.
		p.parseFromRefs(q)
		for p.i < len(p.toks) && !p.at(TokenParenClose) {
			if p.atKeyword("JOIN") {
				p.i++
				p.parseFromRefs(q)
				continue
			}
			if p.at(TokenParenOpen) {
				p.skipParenGroup()
				continue
			}
			p.i++
		}
		if p.at(TokenParenClose) {
			p.i++
		}
		alias := p.parseAlias()
		_ = alias // a join's alias hides its refs' names; not tracked
		return true
	}
	if identFold(t, "rows") && p.i+2 < len(p.toks) && p.toks[p.i+1].Kind == TokenKeyword && p.toks[p.i+1].Text == "FROM" &&
		p.toks[p.i+2].Kind == TokenParenOpen {
		p.i += 2
		p.skipParenGroup()
		ref := FromRef{Call: true}
		p.skipOrdinality()
		p.parseRefTail(&ref)
		q.From = append(q.From, ref)
		return true
	}
	if t.Kind != TokenIdent {
		return false
	}
	parts, next := multipartName(p.toks, p.i)
	ref := refFromParts(parts)
	p.i = next
	switch {
	case p.at(TokenParenOpen):
		p.skipParenGroup()
		ref.Call = true
		p.skipOrdinality()
	case p.at(TokenStar):
		p.i++
	}
	if p.atKeyword("TABLESAMPLE") {
		p.i++
		if p.at(TokenIdent) {
			p.i++
		}
		if p.at(TokenParenOpen) {
			p.skipParenGroup()
		}
		if p.atIdent("repeatable") {
			p.i++
			if p.at(TokenParenOpen) {
				p.skipParenGroup()
			}
		}
	}
	p.parseRefTail(&ref)
	q.From = append(q.From, ref)
	return true
}

// parenStartsQuery reports whether the parentheses opening at p.i (nested
// ones included) lead to a query: "((SELECT 1))".
func (p *queryParser) parenStartsQuery() bool {
	j := p.i
	for j < len(p.toks) && p.toks[j].Kind == TokenParenOpen {
		j++
	}
	return j < len(p.toks) && p.toks[j].Kind == TokenKeyword && queryStarters[p.toks[j].Text]
}

func (p *queryParser) skipOrdinality() {
	if p.atKeyword("WITH") && p.i+1 < len(p.toks) && identFold(p.toks[p.i+1], "ordinality") {
		p.i += 2
	}
}

// parseRefTail consumes an alias and its column list.
func (p *queryParser) parseRefTail(ref *FromRef) {
	ref.Alias = p.parseAlias()
	if ref.Alias != "" && p.at(TokenParenOpen) {
		ref.ColumnAliases = p.parseAliasColumns()
	} else if ref.Alias == "" && ref.Call && p.atKeyword("AS") {
		// "f() AS (a int, b text)": a column definition list with no alias.
		p.i++
		if p.at(TokenParenOpen) {
			ref.ColumnAliases = p.parseAliasColumns()
		}
	}
}

// multipartName reads the dotted name starting at the identifier tokens[i]
// and returns its parts and the index just past it. A trailing dot is left
// unconsumed: "FROM public." is a name being typed.
func multipartName(tokens []Token, i int) ([]string, int) {
	parts := []string{tokens[i].Text}
	j := i + 1
	for j+1 < len(tokens) && tokens[j].Kind == TokenDot && tokens[j+1].Kind == TokenIdent {
		parts = append(parts, tokens[j+1].Text)
		j += 2
	}
	return parts, j
}

// refFromParts names a reference from multipartName's parts, last part
// first. A third part from the end is the database, which PostgreSQL only
// accepts as the current one, so it is dropped.
func refFromParts(parts []string) FromRef {
	n := len(parts)
	ref := FromRef{Name: parts[n-1]}
	if n >= 2 {
		ref.Schema = parts[n-2]
	}
	return ref
}

// parseAlias consumes an optional "AS name" or bare trailing name.
func (p *queryParser) parseAlias() string {
	alias, next := aliasAt(p.toks, p.i)
	p.i = next
	return alias
}

// notAliases are unreserved words that can follow a table reference as the
// start of a clause, so they are no bare alias there.
var notAliases = map[string]bool{"overriding": true, "repeatable": true}

// aliasAt reads an optional "AS name" or bare trailing name at toks[i] and
// returns it with the index just past it. After AS any word is the alias
// (PostgreSQL's ColLabel); a bare alias is never one of keywordList.
func aliasAt(toks []Token, i int) (string, int) {
	if i < len(toks) && toks[i].Kind == TokenKeyword && toks[i].Text == "AS" {
		if i+1 < len(toks) && (toks[i+1].Kind == TokenIdent || toks[i+1].Kind == TokenKeyword) {
			return aliasText(toks[i+1]), i + 2
		}
		return "", i // "AS (a int)": a column definition list, parseRefTail's
	}
	if i >= len(toks) || toks[i].Kind != TokenIdent {
		return "", i
	}
	if t := toks[i]; !t.Quoted && notAliases[t.Text] {
		return "", i
	}
	return toks[i].Text, i + 1
}

// aliasText is the name an alias token defines: a keyword after AS is folded
// to lower case as a bare name is.
func aliasText(t Token) string {
	if t.Kind == TokenKeyword {
		return lowerASCII(t.Text)
	}
	return t.Text
}

func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// parseParenGroup walks the group at p.i and leaves p.i past its ')'. A group
// that opens a query is parsed as one and recorded on q.Subqueries; any other
// group is walked for nested ones.
func (p *queryParser) parseParenGroup(q *Query) {
	p.i++ // '('
	if t, ok := p.cur(); ok && t.Kind == TokenKeyword && queryStarters[t.Text] {
		if sub := p.parseChain(); sub != nil {
			q.Subqueries = append(q.Subqueries, sub)
		}
		if p.at(TokenParenClose) {
			p.i++
		}
		return
	}
	for p.i < len(p.toks) {
		switch p.toks[p.i].Kind {
		case TokenParenClose:
			p.i++
			return
		case TokenParenOpen:
			p.parseParenGroup(q)
		default:
			p.i++
		}
	}
}

// skipParenGroup walks the group at p.i without recording anything in it.
func (p *queryParser) skipParenGroup() {
	depth := 0
	for p.i < len(p.toks) {
		switch p.toks[p.i].Kind {
		case TokenParenOpen:
			depth++
		case TokenParenClose:
			depth--
		}
		p.i++
		if depth == 0 {
			return
		}
	}
}
