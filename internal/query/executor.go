// Package query runs a query window's SQL on its own PostgreSQL session:
// the script is split into statements (internal/sqltext, psql's ';' rule),
// each is sent on its own through the extended protocol, and every result
// set, command tag, notice and error lands in order (ARCHITECTURE.md § How a
// query runs).
//
// gossms's internal/query at 1613e24866d7 adapted: its Session/Result/
// Message/Progress shape carries over; what SQL Server needed (GO batches,
// TDS message streams, showplan capture, a pool's reset bit) does not.
package query

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/sqltext"
)

// Option adjusts one Execute call.
type Option func(*runOptions)

// runOptions is what the Options set.
type runOptions struct {
	progress   *Progress
	lineOffset int
}

// WithProgress reports the rows read into prog.
func WithProgress(prog *Progress) Option {
	return func(o *runOptions) { o.progress = prog }
}

// WithLineOffset says the script starts on 0-based editor line n, as an
// executed selection does, so an error's line counts from the editor's first
// line, not the script's.
func WithLineOffset(n int) Option {
	return func(o *runOptions) { o.lineOffset = n }
}

// CancelledMessage ends the Messages of a cancelled run.
const CancelledMessage = "Query was cancelled by user."

// Execute runs script's statements on the session in order. The first error
// stops the script (Result.Stopped): inside a transaction block PostgreSQL
// rejects every later statement anyway, and outside one, running on past a
// failure is how a half-applied script happens. Cancelling ctx sends the
// server a cancel request for the statement running (pgmo's
// UseCancelRequests), which fails with 57014 and leaves the session — and an
// open transaction, now failed — in place.
func (s *Session) Execute(ctx context.Context, script string, opts ...Option) *Result {
	start := time.Now()
	var o runOptions
	for _, opt := range opts {
		opt(&o)
	}
	res := &Result{}
	defer func() { res.Elapsed = time.Since(start) }()

	s.busy.Lock()
	defer s.busy.Unlock()
	if s.lost.Load() {
		res.addError(ErrSessionLost.Error())
		res.SessionLost = true
		return res
	}
	s.attach(res)
	defer s.detach()

	stmts := sqltext.SplitStatements(script)
	for i, st := range stmts {
		if ctx.Err() != nil {
			break
		}
		if refusal := refused(st.Text); refusal != "" {
			res.addError(refusal)
			res.Stopped = i < len(stmts)-1
			break
		}
		res.Statements++
		if !s.runStatement(ctx, st, &o, res) {
			res.Stopped = i < len(stmts)-1
			break
		}
	}
	if ctx.Err() != nil {
		res.addError(CancelledMessage)
	}
	pc := s.conn.PgConn()
	if pc.IsClosed() {
		s.lost.Store(true)
	}
	res.SessionLost = s.lost.Load()
	res.Tx = TxStatus(pc.TxStatus())
	return res
}

// runStatement sends st through the extended protocol, results in text
// format, and records its rows, its command tag or its error on res. It
// reports whether the script goes on.
//
// The extended protocol takes one statement per Parse, which is what the
// splitter hands it; the simple protocol would accept "SELECT 1; SELECT 2"
// in one message, and pgx would merge their results.
func (s *Session) runStatement(ctx context.Context, st sqltext.Statement, o *runOptions, res *Result) bool {
	rr := s.conn.PgConn().ExecParams(ctx, st.Text, nil, nil, nil, nil)
	if fields := rr.FieldDescriptions(); len(fields) > 0 {
		res.Sets = append(res.Sets, s.readSet(rr, fields, o.progress))
	}
	tag, err := rr.Close()
	if err != nil {
		res.Messages = append(res.Messages, statementError(ctx, err, st, o.lineOffset)...)
		return false
	}
	res.Messages = append(res.Messages, Message{Text: tag.String(), Tag: tag.String()})
	return true
}

// readSet reads the rows of the statement rr is running into a ResultSet,
// each cell the server's text output, packed into a cellArena. A read that
// fails part-way keeps the rows before it; rr.Close reports the failure.
func (s *Session) readSet(rr *pgconn.ResultReader, fields []pgconn.FieldDescription, prog *Progress) ResultSet {
	n := len(fields)
	rs := ResultSet{
		Columns:     make([]string, n),
		ColumnOIDs:  make([]uint32, n),
		ColumnTypes: make([]string, n),
	}
	tm := s.conn.TypeMap()
	for i, f := range fields {
		rs.Columns[i] = f.Name
		rs.ColumnOIDs[i] = f.DataTypeOID
		if t, ok := tm.TypeForOID(f.DataTypeOID); ok {
			rs.ColumnTypes[i] = t.Name
		}
	}
	a := &cellArena{}
	for rr.NextRow() {
		vals := rr.Values()
		row := a.row(n)
		for i := range min(n, len(vals)) {
			if vals[i] == nil {
				row[i] = "NULL"
				rs.MarkNull(len(rs.Rows), i)
				continue
			}
			row[i] = a.str(vals[i])
		}
		rs.Rows = append(rs.Rows, row)
		prog.AddRow()
	}
	return rs
}

// statementError is the Messages entries for err, which ended statement st:
// the server's error worded as psql words it, or for a failure of the
// connection itself its text. A cancel the caller asked for adds nothing of
// its own here; Execute closes the run with CancelledMessage.
func statementError(ctx context.Context, err error, st sqltext.Statement, lineOffset int) []Message {
	if pe, ok := errors.AsType[*pgconn.PgError](err); ok {
		return []Message{errorMessage(pe, st, lineOffset)}
	}
	if ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || pgmo.IsQueryCanceled(err)) {
		return nil
	}
	return []Message{{Text: err.Error(), IsError: true}}
}

// refused is why a statement is not sent, "" to send it. COPY … FROM STDIN
// and TO STDOUT would start the copy sub-protocol, which needs a file to
// stream to or from that the editor does not have; a psql meta-command
// (\d, \i) is psql's, not SQL, and the server would only answer it with a
// syntax error.
func refused(text string) string {
	buf := []rune(text)
	var st sqltext.State
	first := true
	isCopy := false
	for i := 0; ; {
		var t sqltext.Token
		t, st = sqltext.Next(buf, i, len(buf), st)
		if t.Kind == sqltext.KindEnd {
			return ""
		}
		i = t.End
		switch t.Kind {
		case sqltext.KindNewline, sqltext.KindComment:
			continue
		case sqltext.KindPunct:
			if first && buf[t.Start] == '\\' {
				return "psql meta-commands such as \\d or \\i are not SQL: pgMS sends SQL statements only."
			}
		case sqltext.KindWord:
			w := string(buf[t.Start:t.End])
			switch {
			case first:
				isCopy = equalFold(w, "copy")
			case isCopy && (equalFold(w, "stdin") || equalFold(w, "stdout")):
				return "COPY … FROM STDIN and COPY … TO STDOUT are not supported in the query editor: " +
					"use COPY with a server-side file, or psql's \\copy."
			}
		}
		first = false
	}
}

// equalFold reports whether w is k, ASCII case folded.
func equalFold(w, k string) bool {
	if len(w) != len(k) {
		return false
	}
	for i := range len(w) {
		c := w[i]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != k[i] {
			return false
		}
	}
	return true
}
