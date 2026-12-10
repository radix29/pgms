// Package sqlparse is the lexical PostgreSQL scanner behind the SQL editor's
// completion: it turns editor lines into a token stream, locates the
// statement the cursor sits in, and reports what that statement puts in
// scope.
//
// The lexing itself is sqltext.Next, the lexer the executor splits scripts
// by and the editor selects statements and colours text by, and statements
// end by psql's ';' rule (sqltext.StatementSpan); this package turns the
// lexer's output into Tokens. It is a lexical approximation, not a
// PostgreSQL parser: it recognises enough of the grammar (dot-qualified and
// quoted names, the clause keywords, CTEs, derived tables, LATERAL, joins,
// set operations, INSERT/UPDATE/DELETE/MERGE targets and RETURNING) for
// common queries; anything genuinely ambiguous is reported as unknown, not
// guessed.
//
// Names are the server's: a bare word is folded (pgsql.FoldIdent), a quoted
// one kept, so a Token or FromRef names a catalog object exactly
// (docs/db-rules.md). Only Cursor.Prefix, what is being typed, is kept as
// typed, for matching candidates.
//
// ScopeAt parses a statement's tokens into a shallow Query tree. Given a
// cursor offset it reports the innermost containing query, the CTEs visible
// from there, its correlation parents and the clause state within that
// query. Resolving names to relations and columns — search_path included —
// is the caller's job (internal/tui/completion_*.go): the package knows
// nothing about connections or catalogs, and everything in it is a pure
// function over runes.
//
// Adapted from gossms internal/tui/sqlparse at 1613e24866d7: the tree, the
// scope finder and the cursor context carry over; T-SQL's GO batches,
// temp-table bindings, PIVOT and rowset functions do not, and statements
// stacked with no ';' are one statement, as PostgreSQL reads them.
//
//   - token.go — Tokenize, Token, FlattenLinesInto, OffsetForCursor
//   - scope.go — Cursor (CursorAt), Clause (CurrentClause)
//   - query.go — Query, FromRef, SelectItem, CTE, Scope (ScopeAt)
package sqlparse
