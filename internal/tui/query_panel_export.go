package tui

import (
	"context"
	"fmt"

	"github.com/radix29/gokit/export"
	"github.com/radix29/gokit/fileutil"
	"github.com/radix29/pgms/internal/query"
)

// query_panel_export.go is Results To File: every row of a run streamed to a
// CSV file as it is read (gossms's query_panel_export.go at 1613e24866d7; its
// Export Results half comes with P9.7).

// csvSink implements query.RowSink by writing each row to a CSV file as it
// arrives, so a run never holds more than one row in memory. The format —
// sets separated by a blank line, each led by its header row — and the NULL
// convention (a NULL is an empty field, an empty string "", the string
// 'NULL' NULL) are gokit export.RecordWriter's.
type csvSink struct {
	st *fileutil.Stream
	w  *export.RecordWriter
}

// newCSVSink returns a sink streaming to a temp file beside path; path
// itself is replaced only by Close, so a failed or stopped run (Abort)
// leaves what the user agreed to overwrite as it was. neutralizeFormulas is
// export.RecordWriter.NeutralizeFormulas.
func newCSVSink(path string, neutralizeFormulas bool) (*csvSink, error) {
	st, err := fileutil.CreateStream(path, 0o644)
	if err != nil {
		return nil, err
	}
	w := export.NewRecordWriter(st, export.CSV)
	w.NeutralizeFormulas = neutralizeFormulas
	return &csvSink{st: st, w: w}, nil
}

// BeginSet writes the separator (for every set after the first) and the
// header, and tells the writer which columns are numbers, so formula
// neutralization leaves their -5 alone.
func (s *csvSink) BeginSet(columns []string, oids []uint32) error {
	if err := s.w.BeginSet(columns); err != nil {
		return err
	}
	s.w.SetColumnKinds(query.ExportKinds(oids))
	return nil
}

func (s *csvSink) Row(cells []string, isNull []bool) error { return s.w.WriteRecord(cells, isNull) }

// EndSet flushes the set's rows, so a long run reaches the disk as it goes.
func (s *csvSink) EndSet(int) error { return s.w.Flush() }

// close flushes the rows and replaces the destination with them; on a
// failure the destination is left as it was.
func (s *csvSink) close() error {
	if err := s.w.Flush(); err != nil {
		s.st.Abort()
		return err
	}
	return s.st.Commit()
}

// exportOutcome is how a Results To File run left its file.
type exportOutcome struct {
	// kept reports that the run was stopped or failed, so the file was not
	// written and an existing one keeps its contents.
	kept bool
	// err is a failure to create or commit the file.
	err error
}

// runToFile runs text on sess, streaming its rows to a CSV file at path. A
// run that was cancelled or reported an error leaves path as it was: half a
// result written over a file the user agreed to replace would be worse than
// none. Off the UI goroutine.
func runToFile(ctx context.Context, sess *query.Session, text, path string, neutralize bool, opts []query.Option) (*query.Result, exportOutcome) {
	sink, err := newCSVSink(path, neutralize)
	if err != nil {
		return &query.Result{Messages: []query.Message{{Text: err.Error(), IsError: true}}}, exportOutcome{err: err}
	}
	res := sess.ExecuteToSink(ctx, text, sink, opts...)
	if ctx.Err() != nil || res.HasErrors() {
		sink.st.Abort()
		return res, exportOutcome{kept: true}
	}
	return res, exportOutcome{err: sink.close()}
}

// promptResultsFile asks where a Results To File run writes, then hands the
// path to run; cancelling the dialog runs nothing. Before the run, as SSMS
// asks: rows stream as read, so the file must exist by the first one.
func (p *QueryPanel) promptResultsFile(run func(path string)) {
	p.app.fileDialog().ShowSave("Results To File", "results.csv", run)
}

// reportExport adds a Results To File run's outcome to its Messages and the
// status bar.
func (p *QueryPanel) reportExport(res *query.Result, path string, out exportOutcome) {
	msg := query.Message{Text: fmt.Sprintf("%d row(s) written to %s", res.RowsWritten, path)}
	switch {
	case out.err != nil:
		msg = query.Message{Text: fmt.Sprintf("write results to %s: %v", path, out.err), IsError: true}
	case out.kept:
		msg = query.Message{Text: fmt.Sprintf("Results not written; %s was not changed", path)}
	}
	res.Messages = append(res.Messages, msg)
	if p.result == res {
		p.renderActiveTab()
	}
	p.app.setStatus(msg.Text)
}
