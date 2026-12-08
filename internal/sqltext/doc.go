// Package sqltext holds the PostgreSQL text rules more than one package must
// agree on, as plain functions over runes and strings. It imports nothing but
// the standard library — no tcell, no tuikit, no pgx — so the editor
// (internal/tui/sqledit), IntelliSense (internal/tui/sqlparse), the script
// executor (internal/query) and Format Document can all share it without any
// of them importing the others.
//
// Adapted from gossms internal/sqltext at ffa8e8b6afc7: the lexer's shape
// (Next, State, line-resumable tokens) carries over; the rules are
// PostgreSQL's (src/backend/parser/scan.l, standard_conforming_strings on),
// and statements split on ';' by psql's rule, since PostgreSQL has no GO and
// needs a ';' between statements.
//
//   - lexer.go     — Next, the one PostgreSQL lexer: comments (nested), the
//     string forms ('x', E'x', N'x', U&'x', B'1', X'f', $$x$$), quoted
//     identifiers, $n parameters, words, numbers
//   - split.go     — SplitStatements, the executor's script → statement
//     splitter, and the psql ';' rule it shares with StatementAt
//   - statement.go — StatementAt, the editor's Ctrl+Enter statement bounds
package sqltext
