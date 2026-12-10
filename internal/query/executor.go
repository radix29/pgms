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
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/sqltext"
)

// Option adjusts one Execute call.
type Option func(*runOptions)

// runOptions is what the Options set.
type runOptions struct {
	progress *Progress
	origin   Origin
	maxRows  int
	// manualCommit is WithAutocommit(false).
	manualCommit bool
}

// WithProgress reports the rows read into prog. Rows streamed to a RowSink
// count too.
func WithProgress(prog *Progress) Option {
	return func(o *runOptions) { o.progress = prog }
}

// Origin is where in the editor a script was taken from, so an error's
// position names the editor's line and column rather than the script's: an
// executed selection starts mid-buffer, and mid-line (Ctrl+Enter on a
// line's second statement, a block selection on every line).
type Origin struct {
	// Line is the 0-based editor line the script's first line is on.
	Line int

	// Cols[i] is the rune column of its editor line that the script's line
	// i starts at; a line past the end of Cols starts at column 0.
	Cols []int
}

// editorPos maps the script's 0-based line row and rune column col to the
// editor's 1-based line and 0-based column.
func (o Origin) editorPos(row, col int) (line, c int) {
	if row < len(o.Cols) {
		col += o.Cols[row]
	}
	return o.Line + row + 1, col
}

// WithOrigin says where in the editor the script was taken from (Origin);
// without it the script is the whole buffer.
func WithOrigin(o Origin) Option {
	return func(opts *runOptions) { opts.origin = o }
}

// WithMaxRows keeps at most n rows of each result set, retained in
// Result.Sets (marking a set that had more ResultSet.Truncated) or streamed
// to a RowSink (counted in Result.SinkSetsTruncated). n <= 0 means no cap.
//
// Reaching the cap stops reading and cancels the statement: no cursor, so a
// statement runs exactly as typed (docs/decisions.md § Results). The cancel
// is a cancel request, so the session survives; inside a transaction block
// it fails the transaction, as any cancel does, and Messages says so. The
// script's later statements are not sent, as after an error.
func WithMaxRows(n int) Option {
	return func(o *runOptions) { o.maxRows = max(n, 0) }
}

// RowSink receives result rows as they are read instead of retaining them
// in Result.Sets, so Results To File is bounded by the file, not memory.
//
// BeginSet runs before a set's first row with its column names and type
// OIDs, EndSet after its last with the row count, for every set BeginSet was
// called for, a failed one included. A returned error stops the set's
// statement (cancelled) and the script, and is reported in Messages.
//
// Row's isNull parallels cells and marks SQL NULLs (text "NULL", as in a
// ResultSet). Both slices are reused for the next row: consume them before
// returning.
type RowSink interface {
	BeginSet(columns []string, oids []uint32) error
	Row(cells []string, isNull []bool) error
	EndSet(rows int) error
}

// CancelledMessage ends the Messages of a cancelled run.
const CancelledMessage = "Query was cancelled by user."

// run is one Execute in progress: what its statements share.
type run struct {
	ctx  context.Context
	opts runOptions
	sink RowSink
	res  *Result

	// sets counts the result sets read, retained or streamed: the 1-based
	// number a Max fetch rows note names.
	sets int

	// cutCancelled is set once a Max fetch rows cancel stopped a statement
	// on the server (57014), which inside a transaction block failed it.
	cutCancelled bool
}

// stmtOutcome is how runStatement left the script.
type stmtOutcome int

const (
	stmtDone   stmtOutcome = iota // completed: the script goes on
	stmtFailed                    // an error: the script stops
	stmtCut                       // stopped at Max fetch rows: the script stops
)

// Execute runs script's statements on the session in order. The first error
// stops the script (Result.Stopped): inside a transaction block PostgreSQL
// rejects every later statement anyway, and outside one, running on past a
// failure is how a half-applied script happens. Cancelling ctx sends the
// server a cancel request for the statement running (pgmo's
// UseCancelRequests), which fails with 57014 and leaves the session — and an
// open transaction, now failed — in place.
func (s *Session) Execute(ctx context.Context, script string, opts ...Option) *Result {
	return s.execute(ctx, script, nil, opts)
}

// ExecuteToSink is Execute streaming every row to sink: Result.Sets comes
// back empty and Result.RowsWritten totals the rows written.
func (s *Session) ExecuteToSink(ctx context.Context, script string, sink RowSink, opts ...Option) *Result {
	return s.execute(ctx, script, sink, opts)
}

func (s *Session) execute(ctx context.Context, script string, sink RowSink, opts []Option) *Result {
	start := time.Now()
	r := &run{ctx: ctx, sink: sink, res: &Result{}}
	for _, opt := range opts {
		opt(&r.opts)
	}
	res := r.res
	res.MaxRows = r.opts.maxRows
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
		out := s.runStatement(r, st)
		if out == stmtDone {
			continue
		}
		res.Stopped = i < len(stmts)-1
		if out == stmtCut && res.Stopped {
			res.addNote("The rest of the script was cancelled at Max fetch rows; its remaining statements did not run.")
		}
		break
	}
	if ctx.Err() != nil {
		res.addError(CancelledMessage)
	}
	pc := s.conn.PgConn()
	if pc.IsClosed() {
		s.lost.Store(true)
	}
	res.Tx = TxStatus(pc.TxStatus())
	// Read back on every run but a failed transaction's: a script's own
	// SET changes them as the toolbar does.
	res.Settings, res.SettingsRead = s.readSettings()
	res.SessionLost = s.lost.Load()
	if r.cutCancelled && res.Tx == TxFailed && ctx.Err() == nil {
		res.addError("Cancelling the statement at Max fetch rows failed the open transaction: ROLLBACK to continue.")
	}
	return res
}

// runStatement sends st through the extended protocol, results in text
// format, and records its rows, its command tag or its error on r.res.
//
// The extended protocol takes one statement per Parse, which is what the
// splitter hands it; the simple protocol would accept "SELECT 1; SELECT 2"
// in one message, and pgx would merge their results.
//
// The statement runs under a context of its own, so a set stopped at Max
// fetch rows (or by a failing sink) cancels this statement alone: rr.Close
// then reads off what the server sent before the cancel landed.
func (s *Session) runStatement(r *run, st sqltext.Statement) stmtOutcome {
	ctx, stop := context.WithCancel(r.ctx)
	defer stop()
	res := r.res
	if r.opts.manualCommit && TxStatus(s.conn.PgConn().TxStatus()) == TxIdle && !noBegin(st.Text) {
		// Autocommit off: the block psql opens, unannounced as psql's is.
		if _, err := s.conn.PgConn().Exec(ctx, "BEGIN").ReadAll(); err != nil {
			res.Messages = append(res.Messages, statementError(r.ctx, err, st, r.opts.origin)...)
			return stmtFailed
		}
	}
	rr := s.conn.PgConn().ExecParams(ctx, st.Text, nil, nil, nil, nil)
	cut := false
	var sinkErr error
	if fields := rr.FieldDescriptions(); len(fields) > 0 {
		r.sets++
		if r.sink != nil {
			var n int
			n, cut, sinkErr = s.streamSet(rr, fields, r)
			res.RowsWritten += n
			if cut {
				res.SinkSetsTruncated++
			}
		} else {
			set := s.readSet(rr, fields, r.opts)
			cut = set.Truncated
			res.Sets = append(res.Sets, set)
		}
	}
	if cut || sinkErr != nil {
		stop()
	}
	tag, err := rr.Close()
	switch {
	case sinkErr != nil:
		res.Messages = append(res.Messages, Message{Text: sinkErr.Error(), IsError: true})
		return stmtFailed
	case err != nil && cut && r.ctx.Err() == nil && (pgmo.IsQueryCanceled(err) || errors.Is(err, context.Canceled)):
		// The cancel the cut asked for: not a failure.
		r.cutCancelled = true
	case err != nil:
		res.Messages = append(res.Messages, statementError(r.ctx, err, st, r.opts.origin)...)
		return stmtFailed
	default:
		res.Messages = append(res.Messages, Message{Text: tag.String(), Tag: tag.String()})
	}
	if cut {
		res.addNote(fmt.Sprintf("Result set %d: only the first %d rows were fetched (Max fetch rows).", r.sets, r.opts.maxRows))
		return stmtCut
	}
	return stmtDone
}

// describe is a set's column names, type OIDs and pgx's names for the types.
func (s *Session) describe(fields []pgconn.FieldDescription) (names []string, oids []uint32, types []string) {
	n := len(fields)
	names, oids, types = make([]string, n), make([]uint32, n), make([]string, n)
	tm := s.conn.TypeMap()
	for i, f := range fields {
		names[i] = f.Name
		oids[i] = f.DataTypeOID
		if t, ok := tm.TypeForOID(f.DataTypeOID); ok {
			types[i] = t.Name
		}
	}
	return names, oids, types
}

// readSet reads the rows of the statement rr is running into a ResultSet,
// each cell the server's text output, packed into a cellArena. A positive
// maxRows stops at that many rows: a further row marks the set Truncated and
// is left unread, for runStatement to cancel. A read that fails part-way
// keeps the rows before it; rr.Close reports the failure.
func (s *Session) readSet(rr *pgconn.ResultReader, fields []pgconn.FieldDescription, o runOptions) ResultSet {
	var rs ResultSet
	rs.Columns, rs.ColumnOIDs, rs.ColumnTypes = s.describe(fields)
	n := len(fields)
	a := &cellArena{}
	for rr.NextRow() {
		if o.maxRows > 0 && len(rs.Rows) == o.maxRows {
			rs.Truncated = true
			break
		}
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
		o.progress.AddRow()
	}
	return rs
}

// streamSet writes the rows of the statement rr is running to r.sink,
// retaining none, and returns the rows written. cut reports a set stopped at
// maxRows, as readSet's Truncated; err a sink failure, which leaves the rest
// unread for runStatement to cancel.
func (s *Session) streamSet(rr *pgconn.ResultReader, fields []pgconn.FieldDescription, r *run) (n int, cut bool, err error) {
	names, oids, _ := s.describe(fields)
	// Paired with BeginSet on every exit, so a failed set still closes;
	// EndSet's own error surfaces only when nothing else failed.
	defer func() {
		if endErr := r.sink.EndSet(n); endErr != nil && err == nil {
			err = endErr
		}
	}()
	if err = r.sink.BeginSet(names, oids); err != nil {
		return 0, false, err
	}
	row := make([]string, len(fields))
	isNull := make([]bool, len(fields))
	for rr.NextRow() {
		if r.opts.maxRows > 0 && n == r.opts.maxRows {
			return n, true, nil
		}
		vals := rr.Values()
		for i := range row {
			if i >= len(vals) || vals[i] == nil {
				row[i], isNull[i] = "NULL", true
				continue
			}
			row[i], isNull[i] = string(vals[i]), false
		}
		if err = r.sink.Row(row, isNull); err != nil {
			return n, false, err
		}
		n++
		r.opts.progress.AddRow()
	}
	return n, false, nil
}

// statementError is the Messages entries for err, which ended statement st:
// the server's error worded as psql words it, or for a failure of the
// connection itself its text. A cancel the caller asked for adds nothing of
// its own here; Execute closes the run with CancelledMessage.
func statementError(ctx context.Context, err error, st sqltext.Statement, origin Origin) []Message {
	if pe, ok := errors.AsType[*pgconn.PgError](err); ok {
		return []Message{errorMessage(pe, st, origin)}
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
