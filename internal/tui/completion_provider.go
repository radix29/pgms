package tui

import (
	"time"

	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/sqltext"
	"github.com/radix29/pgms/internal/tui/sqlparse"
	"github.com/radix29/tuikit/controls/editor"
)

// ---------------------------------------------------------------------------
// The SQL editor's completion.Provider (P9.3). Resolves the name at the
// cursor against the database's completionInventory (completion_inventory.go)
// through the search_path: relations and CTEs where a relation goes, the
// columns of the statement's relations where an expression goes, a
// qualifier's members after a dot, types after "::", keywords for the rest
// (completion_keywords.go).
//
// A lexical approximation over sqlparse, not a parser: anything genuinely
// ambiguous offers nothing rather than guessing. Adapted from gossms's
// completion_provider.go at 1613e24866d7; the T-SQL phases (temp tables,
// cross-database and linked-server names, EXEC, PIVOT, spatial members) have
// no PostgreSQL counterpart and are not ported.
// ---------------------------------------------------------------------------

// sqlCompletion is one editor's provider: where its names resolve (a
// connection and a database, read fresh on every call) and its scratch.
type sqlCompletion struct {
	app *App
	ed  *editor.Editor
	// target answers the connection and database names resolve in; a nil
	// connection offers nothing.
	target func() (*db.ServerConn, string)
	// since is when the editor's host opened: a snapshot read before it is
	// reloaded once, so an object created since is offered.
	since time.Time
	// path, when set, answers the search_path to resolve through in place
	// of the database's pool's: a query tab's own session's (P9.8). nil or
	// an empty answer falls back to the catalog's.
	path func() []string
	buf  []rune
}

// installCompletion makes ed complete names of database on sc, returning
// the provider so a host can give it its own search_path.
func (a *App) installCompletion(ed *editor.Editor, target func() (*db.ServerConn, string)) *sqlCompletion {
	c := &sqlCompletion{app: a, ed: ed, target: target, since: time.Now()}
	ed.SetCompletionProvider(c.provide)
	return c
}

// searchPath is the path c resolves bare names through: its host's own, or
// the catalog's.
func (c *sqlCompletion) searchPath(inv *completionInventory) []string {
	if c.path != nil {
		if p := c.path(); len(p) > 0 {
			return p
		}
	}
	return inv.searchPath()
}

// loadingCompletionItem stands in for catalog names until the inventory's
// first load lands; the load re-asks the provider (RefreshCompletion).
var loadingCompletionItem = editor.CompletionItem{Label: "Loading suggestions...", Placeholder: true}

// completionPosition is what the provider's phases share about the cursor.
type completionPosition struct {
	buf   []rune
	upTo  int // the cursor's offset in buf
	cur   sqlparse.Cursor
	scope sqlparse.Scope
	// before is the statement's tokens ahead of the name being typed.
	before []sqlparse.Token
	// next is the first character after the cursor (and after a quoted
	// name's closing quote), 0 at the end.
	next rune
	// replaceAfter extends the replaced span over a quoted name's rest
	// through its closing quote.
	replaceAfter int
}

// provide answers one editor call.
func (c *sqlCompletion) provide(req editor.CompletionRequest) ([]editor.CompletionItem, int) {
	if c.app.cfg.IntelliSenseDisabled {
		return nil, req.Col
	}
	sc, database := c.target()
	if sc == nil || !sc.IsOpen() || database == "" {
		return nil, req.Col
	}
	pos, ok := c.positionAt(req)
	if !ok {
		return nil, req.Col
	}
	replaceCol := pos.cur.ReplaceFrom - sqlparse.OffsetForCursor(req.Lines, req.Row, 0)
	inv := c.app.completionInventoryFor(sc, database, c.since, c.ed)
	items := c.candidates(pos, inv)
	for i := range items {
		items[i].ReplaceAfter += pos.replaceAfter
	}
	softenExactMatches(items, pos)
	return items, replaceCol
}

// positionAt lexes the cursor's statement and finds the replaced span; false
// when nothing completes here: a literal or comment, mid-word, a name that
// starts on an earlier row.
func (c *sqlCompletion) positionAt(req editor.CompletionRequest) (*completionPosition, bool) {
	c.buf = sqlparse.FlattenLinesInto(c.buf, req.Lines)
	buf := c.buf
	upTo := sqlparse.OffsetForCursor(req.Lines, req.Row, req.Col)
	start, end := sqltext.StatementSpan(buf, upTo)
	pre := sqlparse.Tokenize(buf, start, upTo)
	pos := &completionPosition{buf: buf, upTo: upTo}
	forward := upTo
	switch pre.State {
	case sqltext.ModeNormal:
		if upTo < len(buf) && sqltext.IsWordContinue(buf[upTo]) {
			return nil, false
		}
	case sqltext.ModeQuotedIdent:
		quoted, after := sqltext.Next(buf, pre.QuoteStart, len(buf), sqltext.State{})
		forward = quoted.End
		if after.Mode == sqltext.ModeNormal && forward <= end {
			pos.replaceAfter = forward - upTo
		} else {
			forward = upTo
		}
	default:
		return nil, false
	}
	pos.cur = sqlparse.CursorAt(buf, pre, upTo)
	if pos.cur.ReplaceFrom < sqlparse.OffsetForCursor(req.Lines, req.Row, 0) {
		return nil, false
	}
	if forward < len(buf) {
		pos.next = buf[forward]
	}
	pos.before = pre.Tokens
	if n := len(pos.before); n > 0 && pos.before[n-1].Start >= pos.cur.ReplaceFrom {
		pos.before = pos.before[:n-1]
	}
	if forward > end {
		forward = end
	}
	whole := append(append([]sqlparse.Token{}, pre.Tokens...), sqlparse.Tokenize(buf, forward, end).Tokens...)
	pos.scope = sqlparse.ScopeAt(whole, upTo)
	return pos, true
}

// candidates picks the answer for pos. Keyword-only positions need no
// inventory; every other waits on it.
func (c *sqlCompletion) candidates(pos *completionPosition, inv *completionInventory) []editor.CompletionItem {
	cur := pos.cur
	// Right after a complete relation reference: an alias or a clause
	// keyword, never another relation.
	if !cur.MemberAccess && !cur.AfterCast && pos.scope.Clause == sqlparse.ClauseTable && afterReference(pos.before) {
		if ddlStatement(pos.before) {
			return nil // "DROP TABLE t |": nothing this list knows follows
		}
		return c.keywordItems(followRefKeywords, cur.Prefix, true)
	}
	if !cur.MemberAccess && !cur.AfterCast && len(pos.before) == 0 {
		return c.keywordItems(statementKeywords, cur.Prefix, false)
	}
	if !inv.ready() {
		if inv.err != nil {
			return nil
		}
		return []editor.CompletionItem{loadingCompletionItem}
	}
	path := c.searchPath(inv)
	switch {
	case cur.AfterCast:
		return c.typeItems(inv, path, nil, cur.Prefix)
	case cur.MemberAccess:
		if len(cur.Chain) == 0 {
			return nil
		}
		return c.memberItems(pos, inv, path)
	case pos.scope.InsertColumns:
		q := pos.scope.Query
		if q.Target < 0 {
			return nil
		}
		r := resolver{inv: inv, path: path, ctes: pos.scope.CTEs}
		return c.columnItems([]resolvedRef{{name: q.From[q.Target].RefName(), cols: r.refColumns(q.From[q.Target], 0)}}, cur.Prefix, false)
	case pos.scope.Clause == sqlparse.ClauseTable:
		items := c.relationItems(inv, path, pos.scope.CTEs, cur.Prefix, true)
		return sortItems(items)
	case pos.scope.Clause == sqlparse.ClauseColumn:
		r := resolver{inv: inv, path: path, ctes: pos.scope.CTEs}
		refs := r.scopeRefs(pos.scope.Query.FromRefs())
		var items []editor.CompletionItem
		items = append(items, c.columnItems(refs, cur.Prefix, len(refs) > 1)...)
		items = append(items, c.refItems(refs, cur.Prefix)...)
		if cur.Prefix != "" {
			items = append(items, c.routineItems(inv, path, "", cur.Prefix, pos.next)...)
			items = append(items, c.schemaItems(inv, cur.Prefix)...)
		}
		items = sortItems(items)
		return append(c.keywordItems(expressionKeywords, cur.Prefix, false), items...)
	default:
		if cur.Prefix == "" {
			return nil
		}
		return c.keywordItems(clauseKeywords, cur.Prefix, false)
	}
}

// memberItems answers after "q." or "s.t.": a reference's or relation's
// columns, a schema's relations or routines.
func (c *sqlCompletion) memberItems(pos *completionPosition, inv *completionInventory, path []string) []editor.CompletionItem {
	chain, prefix := pos.cur.Chain, pos.cur.Prefix
	r := resolver{inv: inv, path: path, ctes: pos.scope.CTEs}
	table := pos.scope.Clause == sqlparse.ClauseTable && !pos.scope.InsertColumns
	switch len(chain) {
	case 1:
		q := chain[0]
		if !table {
			// A reference by alias or name, in this query or a correlated parent.
			for _, s := range append([]sqlparse.Scope{pos.scope}, pos.scope.Outer...) {
				rr := resolver{inv: inv, path: path, ctes: s.CTEs}
				for _, ref := range s.Query.FromRefs() {
					if ref.RefName() == q {
						return sortItems(c.columnItems([]resolvedRef{{name: q, cols: rr.refColumns(ref, 0)}}, prefix, false))
					}
				}
			}
		}
		if !inv.schemas[q] {
			return nil
		}
		var items []editor.CompletionItem
		items = append(items, c.schemaRelationItems(inv, q, prefix)...)
		if table {
			items = append(items, c.sourceRoutineItems(inv, path, q, prefix)...)
		} else if prefix != "" {
			items = append(items, c.routineItems(inv, path, q, prefix, pos.next)...)
		}
		return sortItems(items)
	case 2:
		if table {
			return nil
		}
		// "s.t." names a FROM item by its relation's schema and name.
		for _, ref := range pos.scope.Query.FromRefs() {
			if ref.Alias == "" && ref.Name == chain[1] && (ref.Schema == chain[0] || ref.Schema == "" && r.schemaOf(ref) == chain[0]) {
				return sortItems(c.columnItems([]resolvedRef{{name: ref.Name, cols: r.refColumns(ref, 0)}}, prefix, false))
			}
		}
		if rel := inv.relation(path, chain[0], chain[1]); rel != nil {
			return sortItems(c.columnItems([]resolvedRef{{name: rel.Name, cols: catalogColumns(rel.Columns)}}, prefix, false))
		}
	}
	return nil
}

// ddlStatement reports a statement that names relations without querying
// them: ALTER, DROP, TRUNCATE, GRANT, COMMENT, LOCK.
func ddlStatement(before []sqlparse.Token) bool {
	if len(before) == 0 {
		return false
	}
	switch t := before[0]; {
	case t.Kind == sqlparse.TokenKeyword:
		return t.Text == "ALTER" || t.Text == "DROP" || t.Text == "TRUNCATE" || t.Text == "GRANT"
	case t.Kind == sqlparse.TokenIdent && !t.Quoted:
		return t.Text == "comment" || t.Text == "lock" || t.Text == "revoke" || t.Text == "vacuum" ||
			t.Text == "analyze" || t.Text == "cluster" || t.Text == "reindex"
	}
	return false
}

// afterReference reports whether before (a table clause's tokens up to the
// name being typed) ends with a complete reference: a name, an alias or a
// closing parenthesis, not FROM, JOIN, a comma or a dot waiting for one.
func afterReference(before []sqlparse.Token) bool {
	n := len(before)
	if n == 0 {
		return false
	}
	last := before[n-1]
	switch last.Kind {
	case sqlparse.TokenIdent:
		return true
	case sqlparse.TokenParenClose, sqlparse.TokenStar:
		return true
	}
	return false
}
