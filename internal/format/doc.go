// Package format is Edit > Format Document's engine: per-language
// pretty-printers for a query panel's text (SQL, XML, JSON).
//
// SQL is pgms's own: gossms's Standard style (internal/format at
// 1613e24866d7) — its layout pass, frames, clause rules and guard — with
// PostgreSQL's keywords and clauses and none of T-SQL's control flow or GO
// batches. JSON and XML are gokit's format package, whose Options,
// SyntaxError and ErrGuard every language here shares.
//
// Pure text in, text out: the standard library, gokit and internal/sqltext
// only, no TUI or database imports, so it can be driven without the app.
package format
