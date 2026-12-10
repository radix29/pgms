package query

import (
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/pgms/internal/sqltext"
)

// Messages are worded as psql words them, with its VERBOSITY verbose
// SQLSTATE after the severity, so what a PostgreSQL user reads in psql they
// read here:
//
//	ERROR:  42P01: relation "nosuch" does not exist
//	LINE 3: SELECT * FROM nosuch;
//	                      ^
//	HINT:  …

// errorMessage is the Messages entry for the server's error pe, raised by
// statement st of a script starting on 0-based editor line lineOffset. Its
// position, when it has one, is a 1-based character offset into st.Text,
// which gives the editor line and column and psql's LINE/caret pair.
func errorMessage(pe *pgconn.PgError, st sqltext.Statement, lineOffset int) Message {
	m := Message{IsError: true, Err: pe}
	var b strings.Builder
	writeHeader(&b, pe.Severity, pe.Code, pe.Message)
	if pe.Position > 0 {
		row, col, text, ok := positionIn(st.Text, int(pe.Position))
		if ok {
			m.Line = lineOffset + st.Line + row + 1
			m.Col = col
			if row == 0 {
				m.Col += st.Col
			}
			label := "LINE " + strconv.Itoa(m.Line) + ": "
			b.WriteString("\n" + label + text)
			b.WriteString("\n" + strings.Repeat(" ", len(label)+col) + "^")
		}
	}
	if pe.InternalQuery != "" {
		b.WriteString("\nQUERY:  " + pe.InternalQuery)
	}
	writeFields(&b, pe.Detail, pe.Hint, pe.Where)
	m.Text = b.String()
	return m
}

// noticeMessage is the Messages entry for the server's notice n (RAISE
// NOTICE, a WARNING, a DROP … IF EXISTS that found nothing). Its CONTEXT is
// left out, as psql's default SHOW_CONTEXT errors leaves it: every RAISE
// in a function would otherwise carry a line naming the function.
func noticeMessage(n *pgconn.Notice) Message {
	var b strings.Builder
	writeHeader(&b, n.Severity, "", n.Message)
	writeFields(&b, n.Detail, n.Hint, "")
	return Message{Text: b.String(), Notice: n}
}

// writeHeader writes psql's first line: severity, SQLSTATE when given, text.
func writeHeader(b *strings.Builder, severity, code, text string) {
	if severity == "" {
		severity = "ERROR"
	}
	b.WriteString(severity + ":  ")
	if code != "" {
		b.WriteString(code + ": ")
	}
	b.WriteString(text)
}

// writeFields writes the DETAIL, HINT and CONTEXT lines that are set.
func writeFields(b *strings.Builder, detail, hint, where string) {
	for _, f := range [...]struct{ label, text string }{
		{"DETAIL", detail}, {"HINT", hint}, {"CONTEXT", where},
	} {
		if f.text != "" {
			b.WriteString("\n" + f.label + ":  " + f.text)
		}
	}
}

// positionIn resolves a server error position — 1-based, counted in
// characters from the start of text — to the 0-based line and rune column it
// falls on, and that line's text with tabs as single spaces, so a caret
// written under it lines up. Line ends count as sqltext counts them: CRLF,
// lone CR and LF each end one line. A position past the end (the server
// points just after the text for "syntax error at end of input") lands after
// the last character. ok is false for a position below 1.
func positionIn(text string, pos int) (row, col int, line string, ok bool) {
	if pos < 1 {
		return 0, 0, "", false
	}
	rs := []rune(text)
	target := min(pos-1, len(rs))
	lineStart := 0
scan:
	for i := 0; i < target; {
		switch {
		case rs[i] == '\r' && i+1 < len(rs) && rs[i+1] == '\n':
			if i+1 == target {
				// The position names the LF of a CRLF: the line's end.
				target = i
				break scan
			}
			i += 2
		case rs[i] == '\r' || rs[i] == '\n':
			i++
		default:
			i++
			continue
		}
		row++
		lineStart = i
	}
	col = target - lineStart
	end := lineStart
	for end < len(rs) && rs[end] != '\n' && rs[end] != '\r' {
		end++
	}
	line = strings.ReplaceAll(string(rs[lineStart:end]), "\t", " ")
	return row, col, line, true
}
