package query

import "github.com/radix29/pgms/internal/sqltext"

// autocommit.go is the query window's Autocommit off (P9.8): psql's
// \set AUTOCOMMIT off. PostgreSQL itself always autocommits a statement
// outside a transaction block, so the client opens one: a BEGIN before any
// statement run while the session is idle, except those psql's
// command_no_begin (src/bin/psql/common.c) leaves alone — transaction
// control, and what the server refuses inside a block.

// WithAutocommit off opens a transaction block before the first statement
// that needs one, as psql does under AUTOCOMMIT off; the block stays open
// after the run for the user to COMMIT or ROLLBACK. On, the default, sends
// every statement as typed.
func WithAutocommit(on bool) Option {
	return func(o *runOptions) { o.manualCommit = !on }
}

// noBegin reports whether psql's AUTOCOMMIT off sends text without a BEGIN
// ahead of it (command_no_begin): transaction control (ABORT, BEGIN, START,
// COMMIT, END, ROLLBACK, PREPARE TRANSACTION — not SAVEPOINT, which needs a
// block), and the statements that call PreventInTransactionBlock: VACUUM,
// CLUSTER without arguments, CREATE/DROP DATABASE and TABLESPACE, CREATE
// [UNIQUE] INDEX CONCURRENTLY, DROP INDEX/TABLE CONCURRENTLY, REINDEX
// DATABASE/SYSTEM and REINDEX INDEX/TABLE CONCURRENTLY, ALTER SYSTEM,
// DISCARD ALL. Words are matched as psql matches them, comments skipped.
func noBegin(text string) bool {
	w := leadingWords(text, 4)
	word := func(i int) string {
		if i < len(w) {
			return w[i]
		}
		return ""
	}
	switch word(0) {
	case "abort", "begin", "start", "commit", "end", "rollback":
		return true
	case "prepare":
		return word(1) == "transaction"
	case "vacuum":
		return true
	case "cluster":
		return len(w) == 1 // psql: no word follows (a quoted name does not count)
	case "create":
		rest := w[1:]
		switch word(1) {
		case "database", "tablespace":
			return true
		case "unique":
			rest = w[2:]
		}
		return len(rest) >= 2 && rest[0] == "index" && rest[1] == "concurrently"
	case "alter":
		return word(1) == "system"
	case "drop", "reindex":
		switch word(1) {
		case "database", "system", "tablespace":
			return true
		case "index", "table":
			return word(2) == "concurrently"
		}
	case "discard":
		return word(1) == "all"
	}
	return false
}

// leadingWords is text's first n words up to anything else (punctuation, a
// number, a quoted name), lower-cased ASCII, comments and white space
// skipped: what psql's command_no_begin reads.
func leadingWords(text string, n int) []string {
	buf := []rune(text)
	var st sqltext.State
	var out []string
	for i := 0; len(out) < n; {
		var t sqltext.Token
		t, st = sqltext.Next(buf, i, len(buf), st)
		i = t.End
		switch t.Kind {
		case sqltext.KindNewline, sqltext.KindComment:
		case sqltext.KindWord:
			out = append(out, lowerASCII(string(buf[t.Start:t.End])))
		default:
			return out
		}
	}
	return out
}

// lowerASCII lower-cases ASCII letters only, as pg_strncasecmp compares.
func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}
