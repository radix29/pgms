package format

import (
	"context"
	"errors"
	"fmt"
	"strings"

	kit "github.com/radix29/gokit/format"
)

// Language is what a document's text is written in: it picks the formatter,
// and the query panel picks its highlighter by it too.
type Language uint8

const (
	LangSQL  Language = iota // the zero value: a new query panel is SQL
	LangXML                  // .xml files, xml cell values
	LangJSON                 // .json files, json/jsonb cell values
	LangText                 // plain text with no formatter
)

// Ext is the file extension a document in l is saved and titled with,
// leading dot included.
func (l Language) Ext() string {
	switch l {
	case LangXML:
		return ".xml"
	case LangJSON:
		return ".json"
	case LangText:
		return ".txt"
	}
	return ".sql"
}

// String is l's display name, as a status message shows it ("Formatted as
// JSON").
func (l Language) String() string {
	switch l {
	case LangXML:
		return "XML"
	case LangJSON:
		return "JSON"
	case LangText:
		return "Text"
	}
	return "SQL"
}

// LanguageForExt maps a file extension (leading dot, any case) to its
// Language, reporting false for one it doesn't know. Detection is by
// extension only, never by sniffing content. ".txt" is deliberately unknown:
// a script opened or saved as notes.txt stays SQL.
func LanguageForExt(ext string) (Language, bool) {
	switch strings.ToLower(ext) {
	case ".sql", ".psql", ".pgsql":
		return LangSQL, true
	case ".xml":
		return LangXML, true
	case ".json":
		return LangJSON, true
	}
	return LangSQL, false
}

// Options are the settings every formatter honours: gokit's, shared with
// JSON and XML.
type Options = kit.Options

// SyntaxError is a parse failure in the source, positioned for the status
// bar; Lang is the language's display name (Language.String).
type SyntaxError = kit.SyntaxError

// DefaultIndentWidth is the indent a zero Options gets; it matches the query
// editor's default.
const DefaultIndentWidth = kit.DefaultIndentWidth

// ErrGuard reports that a formatter's output failed the token-equivalence
// check (verify.go): a formatter bug, caught before it reached the editor.
var ErrGuard = kit.ErrGuard

// ErrNoFormatter is Format's error for a language with no formatter.
var ErrNoFormatter = errors.New("no formatter for this language")

// Has reports whether l has a formatter: Edit > Format Document's gate.
func Has(l Language) bool { return l == LangSQL || l == LangXML || l == LangJSON }

// Format lays src out in l's style. It returns the formatted text or an
// error and never partial output: a *SyntaxError when src doesn't parse,
// ErrNoFormatter, ErrGuard when the result would differ from src in more
// than whitespace (and keyword case, for SQL), or ctx's error when ctx ends
// first.
//
// ctx is checked between phases and, inside the long ones (lexing, layout,
// the guard), every line or every checkEvery tokens, so a superseded format
// of a multi-MB script stops within milliseconds.
func Format(ctx context.Context, l Language, src string, o Options) (string, error) {
	switch l {
	case LangSQL:
		return runSQL(ctx, src, o)
	case LangJSON:
		return kit.JSON(ctx, src, o)
	case LangXML:
		return kit.XML(ctx, src, o)
	}
	return "", fmt.Errorf("%s: %w", l, ErrNoFormatter)
}

// Verify is the guard Format runs, for a caller that formatted part of a
// document and must check the result in the whole one: a selection that
// starts inside a string, comment or CDATA section above it passes the
// guard on its own (it lexes as code) yet rewrites that value in place. It
// returns nil or an error wrapping ErrGuard, or ctx's error when ctx ends
// first. A language with no formatter fails closed.
func Verify(ctx context.Context, l Language, before, after string) error {
	switch l {
	case LangSQL:
		return verifySQL(ctx, before, nil, after)
	case LangJSON:
		return kit.VerifyJSON(ctx, before, after)
	case LangXML:
		return kit.VerifyXML(ctx, before, after)
	}
	return fmt.Errorf("%w (no check for %s)", ErrGuard, l)
}

// checkEvery is how many tokens a loop runs between two ctx checks. A check
// is one atomic load, but the loops it sits in do little more per token.
const checkEvery = 512

// runSQL is Format for SQL: the layout, then the guard on its output.
func runSQL(ctx context.Context, src string, o Options) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	out, lexed, err := formatSQL(ctx, src, o)
	if err != nil {
		return "", err
	}
	if err := verifySQL(ctx, src, lexed, out); err != nil {
		return "", err
	}
	return out, nil
}

// verifySQL compares in and out as SQL token streams (sqlSameTokens), with
// in's lexing already done (inLex) or nil to lex it here. A lexing that
// stopped because ctx ended reads as text that "no longer tokenizes", so
// ctx's error is checked before any ErrGuard is reported: a cancelled format
// is not a formatter bug.
func verifySQL(ctx context.Context, in string, inLex *sqlLexed, out string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	n, same, err := sqlSameTokens(ctx, in, inLex, out)
	switch {
	case err != nil:
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		return fmt.Errorf("%w (SQL no longer tokenizes)", ErrGuard)
	case !same:
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		return fmt.Errorf("%w (SQL differs at token %d)", ErrGuard, n+1)
	}
	return nil
}
