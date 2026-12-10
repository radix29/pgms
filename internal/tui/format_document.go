package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/radix29/pgms/internal/format"
	"github.com/radix29/pgms/internal/sqltext"
	"github.com/radix29/pgms/internal/tui/sqledit"
	"github.com/radix29/tuikit/controls/editor"
)

// format_document.go is Edit > Format Document (Alt+Shift+F): gossms's
// format_document.go at 1613e24866d7 with one SQL style, PostgreSQL's
// (internal/format), so no style cascade and no Options setting.

// canFormatActiveDocument gates Edit > Format Document (and Alt+F): a query
// panel whose editor is writable, whose language has a formatter, and with no
// block selection — a column span has no lines to rewrite.
func (a *App) canFormatActiveDocument() bool {
	qp := a.activeQueryPanel()
	return qp != nil && !qp.editor.ReadOnly() && !qp.editor.HasBlockSelection() && format.Has(qp.lang)
}

// formatSyncBytes is the largest text Format Document formats on the UI
// goroutine; gossms measured its SQL formatter at about 55 ms on 256 KB.
// Below this a "Formatting..." flash would cost more than it saves.
var formatSyncBytes = 256 << 10

// formatText is format.Format; a variable so a test can make it slow.
var formatText = format.Format

// formatActiveDocument is Alt+Shift+F and Edit > Format Document: it lays out
// the active query panel's text in its language's style, as one undo step.
// With a selection it formats the whole lines the selection touches,
// re-indented at the first line's indent; otherwise the whole document. A
// parse failure or a guard refusal leaves the text untouched and says why on
// the status bar.
//
// A selection is guarded twice: by Format on its own, and in the whole
// document (formatJob.verifyInDocument). Lines inside a multi-line literal,
// dollar quote, comment or CDATA section lex as code when cut out, so the
// first check alone would let their text be re-laid-out and re-cased — a
// silent change to the value.
//
// A document over formatSyncBytes is formatted off the UI goroutine. Its
// result lands only if the panel's formatRun is still current (a repeat
// supersedes it, closing the panel abandons it) and the text and selection
// are as they were when it started; otherwise the typing done meanwhile
// wins, and abandonStaleFormat stops the run.
func (a *App) formatActiveDocument() {
	qp := a.activeQueryPanel()
	if qp == nil {
		return
	}
	e := qp.editor
	switch {
	case e.ReadOnly():
		a.setStatus("Format Document: the editor is read-only")
		return
	case !format.Has(qp.lang):
		a.setStatus(fmt.Sprintf("Format Document: no formatter for %s", qp.lang))
		return
	case e.HasBlockSelection():
		a.setStatus("Format Document: not available for a block selection")
		return
	}
	j := formatJob{qp: qp, lang: qp.lang, doc: e.Document(), ver: e.Document().Version(), sel: e.HasSelection()}
	o := format.Options{IndentWidth: e.IndentWidth()}
	if j.sel {
		j.top, j.bottom, _ = e.SelectedLineRange() // !ok only for a block selection, refused above
		// Refused here for SQL with a clearer message than verifyInDocument's,
		// which still covers XML and anything this misses.
		if j.lang == format.LangSQL && sqledit.LineState(e.Document(), j.top).Mode != sqltext.ModeNormal {
			a.setStatus("Format failed: the selection starts inside a string, dollar quote, comment or quoted identifier")
			return
		}
		j.src, _ = e.SelectedLinesText()
		j.full = e.Text()
		// The formatter indents the lines it lays out, not those inside a
		// multi-line literal or text value, before its guard checks the result.
		o.LineIndent = leadingIndent(j.src)
	} else {
		j.src = e.Text()
		j.full = j.src
	}

	// Sized by the whole document, not the selection: verifyInDocument lexes
	// all of it.
	if len(j.full) <= formatSyncBytes {
		qp.formatRun.Abandon() // this one is newer than any still running
		qp.formatJob = nil
		out, err := j.format(context.Background(), o)
		a.applyFormatted(j, out, err)
		return
	}
	ctx, token := qp.formatRun.Begin(context.Background())
	qp.formatJob = &j
	a.setStatus(fmt.Sprintf("Formatting as %s...", j.lang))
	repair := func() {
		if qp.formatRun.Done(token) {
			qp.formatJob = nil
		}
	}
	a.safegoRepair("Format Document", repair, func() {
		out, err := j.format(ctx, o)
		a.postAndWake(func() {
			if !qp.formatRun.Done(token) {
				return // superseded or abandoned: a cancel's error included
			}
			qp.formatJob = nil
			if !j.current() {
				a.setStatus("Format Document: the text changed while formatting; not applied")
				return
			}
			a.applyFormatted(j, out, err)
		})
	})
}

// abandonStaleFormat stops the active panel's background Format Document once
// an edit (or a moved selection) means its result could not land. Run after
// every event (handleEvent), so typing during a large format stops it at
// once; it costs nothing while no format is in flight.
func (a *App) abandonStaleFormat() {
	qp := a.activeQueryPanel()
	if qp == nil || qp.formatJob == nil {
		return
	}
	if qp.formatRun.Idle() {
		qp.formatJob = nil // finished, or abandoned elsewhere
		return
	}
	if qp.formatJob.current() {
		return
	}
	qp.formatRun.Abandon()
	qp.formatJob = nil
	a.setStatus("Format Document: the text changed while formatting; stopped")
}

// formatJob is what one Format Document run read from its panel, enough to
// apply its result and to tell whether the editor still holds that text.
type formatJob struct {
	qp   *QueryPanel
	lang format.Language
	src  string // the text formatted: the whole document or the selected lines
	full string // the whole document
	doc  *editor.Document
	ver  uint64
	sel  bool
	// The selection's rows, inclusive (Editor.SelectedLineRange): the lines
	// j.src holds. Zero without a selection.
	top, bottom int
}

// format formats j.src and, for a selection, checks the result in the whole
// document.
func (j formatJob) format(ctx context.Context, o format.Options) (string, error) {
	out, err := formatText(ctx, j.lang, j.src, o)
	if err == nil && j.sel {
		err = j.verifyInDocument(ctx, out)
	}
	return out, err
}

// verifyInDocument runs the formatter's guard on the whole document with the
// selected lines replaced by out. It refuses what the selection's own guard
// cannot see: a selection starting or ending inside a string, dollar quote,
// comment or CDATA section, whose lines lex as code once cut out of it.
func (j formatJob) verifyInDocument(ctx context.Context, out string) error {
	start := 0 // byte offset of line j.top in j.full
	for range j.top {
		start += strings.IndexByte(j.full[start:], '\n') + 1
	}
	after := j.full[:start] + out + j.full[start+len(j.src):]
	if err := format.Verify(ctx, j.lang, j.full, after); err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		return errors.New("the selection starts or ends inside a string, dollar quote, comment or CDATA section")
	}
	return nil
}

// current reports whether j's editor still holds the text j formatted, at the
// same place and selected the same way, so applying the result replaces
// exactly what was formatted. The document version catches any edit; a moved
// selection leaves it alone, so its row range is compared too.
func (j formatJob) current() bool {
	e := j.qp.editor
	if e.ReadOnly() || j.qp.lang != j.lang || e.Document() != j.doc || e.Document().Version() != j.ver ||
		e.HasSelection() != j.sel {
		return false
	}
	if !j.sel {
		return true
	}
	top, bottom, ok := e.SelectedLineRange()
	return ok && top == j.top && bottom == j.bottom
}

// applyFormatted puts a run's result into its editor, or reports its error.
func (a *App) applyFormatted(j formatJob, out string, err error) {
	e := j.qp.editor
	if err != nil {
		// Positions count from the selection's first line; report document lines.
		if se, ok := errors.AsType[*format.SyntaxError](err); ok && j.sel {
			what := fmt.Sprintf("is not a complete %s value", se.Lang)
			if j.lang == format.LangSQL {
				what = "does not lex as SQL" // any run of statements is a whole SQL "value"
			}
			a.setStatus(fmt.Sprintf("Format failed: selection %s: line %d col %d: %s",
				what, se.Line+j.top, se.Col, se.Msg))
			return
		}
		a.setStatus("Format failed: " + err.Error())
		return
	}
	changed := false
	if j.sel {
		changed = e.ReplaceSelectedLines(out)
	} else {
		changed = e.ReplaceText(out)
	}
	if !changed {
		a.setStatus(fmt.Sprintf("Already formatted as %s", j.lang))
		return
	}
	a.setStatus(fmt.Sprintf("Formatted as %s", j.lang))
}

// leadingIndent is the run of spaces and tabs s starts with.
func leadingIndent(s string) string {
	return s[:len(s)-len(strings.TrimLeft(s, " \t"))]
}
