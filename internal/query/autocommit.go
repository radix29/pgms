package query

import (
	"strings"

	"github.com/radix29/pgms/internal/sqltext"
)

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

// noBegin reports whether AUTOCOMMIT off sends text without a BEGIN
// ahead of it (command_no_begin): transaction control (ABORT, BEGIN, START,
// COMMIT, END, ROLLBACK, PREPARE TRANSACTION — not SAVEPOINT, which needs a
// block), and the statements that call PreventInTransactionBlock: VACUUM,
// CLUSTER without arguments, CREATE/DROP DATABASE and TABLESPACE, CREATE
// [UNIQUE] INDEX CONCURRENTLY, DROP INDEX/TABLE CONCURRENTLY, REINDEX
// SCHEMA/DATABASE/SYSTEM and REINDEX INDEX/TABLE CONCURRENTLY, ALTER SYSTEM,
// DISCARD ALL. REINDEX also handles parenthesized options, unlike psql, and
// so does 19's REPACK: refused in a block without a table, or with ANALYZE
// or CONCURRENTLY.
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
	case "reindex":
		return reindexNoBegin(text)
	case "repack":
		return repackNoBegin(text)
	case "drop":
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

// reindexNoBegin reads REINDEX options separately from the object kind.
// Unlike psql, it recognizes SCHEMA and parenthesized options.
func reindexNoBegin(text string) bool {
	r := &optionReader{buf: []rune(text)}
	concurrent, _, t, ok := r.options()
	if !ok {
		return false
	}
	switch r.word(t) {
	case "schema", "database", "system":
		return true
	case "index", "table":
		return concurrent || r.word(r.next()) == "concurrently"
	}
	return false
}

// repackNoBegin reads REPACK [(options)] [table [USING INDEX …]]: ANALYZE,
// CONCURRENTLY, and every table at once (no name, or USING INDEX in its
// place), run in no block. Checked on pg19.
func repackNoBegin(text string) bool {
	r := &optionReader{buf: []rune(text)}
	concurrent, analyze, t, ok := r.options()
	return ok && (concurrent || analyze || t.Kind == sqltext.KindEnd || r.punct(t, ";") || r.word(t) == "using")
}

// optionReader reads the tokens of a REINDEX or REPACK.
type optionReader struct {
	buf   []rune
	state sqltext.State
	pos   int
}

// next is the next token but comments and line ends.
func (r *optionReader) next() sqltext.Token {
	for {
		t, st := sqltext.Next(r.buf, r.pos, len(r.buf), r.state)
		r.pos, r.state = t.End, st
		if t.Kind != sqltext.KindComment && t.Kind != sqltext.KindNewline {
			return t
		}
	}
}

// word is t folded to lower case, "" for a token that is no word.
func (r *optionReader) word(t sqltext.Token) string {
	if t.Kind != sqltext.KindWord {
		return ""
	}
	return sqltext.LowerASCII(string(r.buf[t.Start:t.End]))
}

func (r *optionReader) punct(t sqltext.Token, c string) bool {
	return t.Kind == sqltext.KindPunct && string(r.buf[t.Start:t.End]) == c
}

// options reads the statement's verb and parenthesized options, reporting
// whether CONCURRENTLY and ANALYZE (or ANALYSE) are on, the last of a repeated
// option winning, and the token after them. ok is false for options that do
// not parse.
func (r *optionReader) options() (concurrent, analyze bool, t sqltext.Token, ok bool) {
	r.next() // the verb
	t = r.next()
	if !r.punct(t, "(") {
		return false, false, t, true
	}
	for {
		option := r.word(r.next())
		if option == "" {
			return false, false, t, false
		}
		t = r.next()
		enabled := true
		if !r.punct(t, ",") && !r.punct(t, ")") {
			value := strings.Trim(sqltext.LowerASCII(string(r.buf[t.Start:t.End])), "'")
			if value == "false" || value == "off" || value == "0" {
				enabled = false
			}
			t = r.next()
		}
		switch option {
		case "concurrently":
			concurrent = enabled
		case "analyze", "analyse":
			analyze = enabled
		}
		if r.punct(t, ")") {
			return concurrent, analyze, r.next(), true
		}
		if !r.punct(t, ",") {
			return false, false, t, false
		}
	}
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
			out = append(out, sqltext.LowerASCII(string(buf[t.Start:t.End])))
		default:
			return out
		}
	}
	return out
}
