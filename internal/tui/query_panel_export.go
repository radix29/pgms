package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/radix29/gokit/export"
	"github.com/radix29/gokit/fileutil"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/tuikit/controls"
)

// query_panel_export.go is Results To File — every row of a run streamed to
// a CSV file as it is read — and Export Results, the set on screen written
// as CSV, TSV, JSON or XML (gossms's query_panel_export.go at 1613e24866d7).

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

// resultsExportFormats are Export Results' formats, in menu order.
var resultsExportFormats = []struct {
	label, ext string
	format     export.Format
}{
	{"To CSV File...", "csv", export.FormatCSV},
	{"To Tab-Separated File...", "tsv", export.FormatTSV},
	{"To JSON File...", "json", export.FormatJSON},
	{"To XML File...", "xml", export.FormatXML},
}

// exportResultsMenu is the Export Results cascade, in the File menu and both
// of the results grid's context menus. target is the panel to export from
// when the item is chosen: the File menu's is whichever query panel is active
// then, the grid's is its own. The cascade is greyed when there is no result
// set to export.
func exportResultsMenu(target func() *QueryPanel) controls.MenuItem {
	sub := make([]controls.MenuItem, len(resultsExportFormats))
	for i, f := range resultsExportFormats {
		sub[i] = controls.MenuItem{Label: f.label, Action: func() {
			if p := target(); p != nil {
				p.exportResults(f.format, f.ext)
			}
		}}
	}
	return controls.MenuItem{Label: "Export Results", Sub: sub,
		Enabled: func() bool { p := target(); return p != nil && p.canExportResults() },
		Note:    "no result set"}
}

// canExportResults reports whether a result set's tab is the active one:
// Export writes that set, not the Messages tab.
func (p *QueryPanel) canExportResults() bool {
	_, ok := p.activeResultSet()
	return ok
}

// gridExportMenuItems is the results grid's OnGridMenuItems: Export Results
// below Copy All on the row-number header cell's menu.
func (p *QueryPanel) gridExportMenuItems() []controls.MenuItem {
	if !p.canExportResults() {
		return nil
	}
	return []controls.MenuItem{exportResultsMenu(func() *QueryPanel { return p })}
}

// resultMenuItems is the results grid's OnMenuItems: the column's sort items,
// then Export Results, so the keyboard (Ctrl+Space) reaches Export too.
func (p *QueryPanel) resultMenuItems() []controls.MenuItem {
	items := p.resultSortMenuItems()
	if exp := p.gridExportMenuItems(); len(exp) > 0 {
		if len(items) > 0 {
			items = append(items, controls.MenuItem{Divider: true})
		}
		items = append(items, exp...)
	}
	return items
}

// exportResults asks where to write the active result set as format f, then
// writes it off the UI goroutine. The rows go in the order the grid shows them
// (a column sort included), every row and column, whole: unlike Copy, an
// export is lossless, and a NULL stays distinct from the string 'NULL' in
// every format. The set is a snapshot taken now: a result is never changed
// once installed, and a new run replaces it rather than writing into it.
func (p *QueryPanel) exportResults(f export.Format, ext string) {
	set, ok := p.activeResultSet()
	if !ok {
		p.app.setStatus("No result set to export")
		return
	}
	var rows export.Table = set
	if p.resultsMode != ResultsModeText {
		if s, ok := p.activeSort(); ok {
			rows = controls.PermutedSource{Src: set, Perm: s.perm}
		}
	}
	p.app.fileDialog().ShowSave("Export Results", p.exportFileName(ext), func(path string) {
		n, neutralize := rows.Len(), !p.app.cfg.ExportKeepFormulas
		p.app.safego("exporting results", func() {
			err := writeResultSet(path, f, set, rows, neutralize)
			p.app.postAndWake(func() {
				if err != nil {
					p.app.setStatus(fmt.Sprintf("Export failed: %v", err))
					return
				}
				p.app.setStatus(fmt.Sprintf("Exported %d row(s) to %s", n, path))
			})
		})
		p.app.setStatus(fmt.Sprintf("Exporting %d row(s) to %s...", n, path))
	})
}

// exportFileName suggests the export's name: the script's own name, or
// "results", with the set's number when the result has more than one.
func (p *QueryPanel) exportFileName(ext string) string {
	name := "results"
	if p.filePath != "" {
		name = strings.TrimSuffix(filepath.Base(p.filePath), filepath.Ext(p.filePath))
	}
	if p.result != nil && len(p.result.Sets) > 1 {
		name += fmt.Sprintf("-%d", p.activeTab+1)
	}
	return name + "." + ext
}

// writeResultSet writes rows (set's, in the order shown) to path as format f,
// through a temp file: a failed write leaves path as it was. The columns'
// kinds come from their type OIDs (query.ExportKinds): numbers bare in JSON
// and exempt from formula neutralization, numeric as a string so no digit is
// lost, json documents as JSON values. neutralizeFormulas applies to CSV and
// TSV.
func writeResultSet(path string, f export.Format, set query.ResultSet, rows export.Table, neutralizeFormulas bool) error {
	st, err := fileutil.CreateStream(path, 0o644)
	if err != nil {
		return err
	}
	if err := export.WriteTable(st, f, set.Columns, query.ExportKinds(set.ColumnOIDs), rows, neutralizeFormulas); err != nil {
		st.Abort()
		return err
	}
	return st.Commit()
}
