package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/radix29/pgms/internal/format"
	"github.com/radix29/pgms/internal/query"
)

// query_panel_exec.go runs a query panel's SQL on its session: Execute,
// Execute Selection, Cancel, Reconnect, and ending an open transaction
// before the session goes (gossms's query_panel_exec.go adapted).

// Execute runs the selected text if the editor has a selection, otherwise
// the whole content (F5, Query > Execute). The completion popup closes
// first: running is never a completion gesture.
func (p *QueryPanel) Execute() {
	p.editor.CloseCompletion()
	if sel := p.editor.SelectedText(); sel != "" {
		p.runQuery(sel, p.selectionOrigin(sel))
		return
	}
	p.runQuery(p.editor.Text(), query.Origin{})
}

// selectionOrigin is where sel, the editor's selected text, sits in the
// editor: its top row, and the column each of its lines starts at (the
// selection's start column on the first, 0 on a stream selection's later
// lines, a block selection's left edge on every line).
func (p *QueryPanel) selectionOrigin(sel string) query.Origin {
	top := p.editor.SelectionTopRow()
	o := query.Origin{Line: top, Cols: make([]int, strings.Count(sel, "\n")+1)}
	for i := range o.Cols {
		o.Cols[i], _ = p.editor.SelectionStartCol(top + i)
	}
	return o
}

// ExecuteSelection runs only the selection, saying so when there is none
// (the toolbar's Execute Selection).
func (p *QueryPanel) ExecuteSelection() {
	p.editor.CloseCompletion()
	if sel := p.editor.SelectedText(); sel != "" {
		p.runQuery(sel, p.selectionOrigin(sel))
		return
	}
	p.app.setStatus("No selection to execute")
}

// cancellable reports whether CancelExecution would cancel something: a
// run in flight that is not endTransaction's COMMIT or ROLLBACK.
func (p *QueryPanel) cancellable() bool { return p.executing && p.ending == "" }

// CancelExecution cancels the run in flight: its context ends, pgmo sends
// the server a cancel request, and the statement fails with 57014, leaving
// the session in place (docs/db-rules.md § Query execution). A COMMIT or
// ROLLBACK from endTransaction cannot be stopped: its outcome would be
// unknown.
func (p *QueryPanel) CancelExecution() {
	switch {
	case p.executing && p.ending != "":
		p.app.setStatus(p.ending + " the open transaction — this cannot be stopped")
	case p.executing && p.cancel != nil:
		p.cancel()
		p.app.setStatus("Cancelling query...")
	default:
		p.app.setStatus("No query is currently executing")
	}
}

// connected reports whether the panel can run anything: an open connection
// and its session.
func (p *QueryPanel) connected() bool {
	return isConnected(p.conn) && p.session != nil
}

// Reconnect re-dials the panel's connection with the same server, login and
// database: the way on after a dropped connection or a terminated backend.
// The new session starts empty (no temporary tables, settings or
// transaction); an open transaction is offered for commit first.
func (p *QueryPanel) Reconnect() {
	switch {
	case p.conn == nil:
		p.app.setStatus("Nothing to reconnect — this query window was never connected")
		return
	case p.executing:
		p.app.setStatus("Cannot reconnect while a query is executing")
		return
	case p.connectingTo != "":
		p.app.setStatus(p.notConnectedMessage())
		return
	}
	p.app.confirmOpenTransaction(p, "reconnecting", func() {
		old := p.conn
		p.closeConnection()
		p.app.connectForQueryPanel(p, old, p.database, func() {
			gone := "temporary tables, settings and transaction"
			if len(p.pins) > 0 {
				gone = "temporary tables, transaction and settings but the toolbar's"
			}
			p.app.setStatus(fmt.Sprintf("Reconnected to %s — new session (PID %d); the previous session's %s are gone",
				connectTarget(old.Opts), p.pid, gone))
		})
	})
}

// Close cancels a run in flight and ends the panel's session and
// connection (layout.Disposable); App.closePanelAt calls it.
func (p *QueryPanel) Close() {
	if p.executing && p.cancel != nil {
		p.cancel()
	}
	p.textRun.Cancel()
	p.sortRun.Abandon()
	p.formatRun.Abandon()
	p.closeConnection()
}

// closeConnection ends the panel's session and closes its connection. The
// session closes off the UI goroutine: query.Session.Close waits for a run
// still unwinding from its cancel.
func (p *QueryPanel) closeConnection() {
	if s := p.session; s != nil {
		p.session = nil
		p.app.safego("closing a query session", s.Close)
	}
	if p.conn != nil {
		p.conn.Close()
	}
	p.tx = query.TxIdle
	p.settings = query.Settings{}
}

// endTransactionTimeout bounds the COMMIT or ROLLBACK a close, reconnect or
// quit prompt issues.
const endTransactionTimeout = 30 * time.Second

// endTransaction commits or rolls back the session's open transaction in
// the background, then runs then on the UI goroutine — unless a commit
// failed: that leaves the panel open with an alert, since then would end
// the session and lose the work the user asked to keep. A COMMIT of a
// failed transaction is such a failure (the server rolled it back). A
// failed rollback goes on to then regardless: ending the session rolls
// back anyway.
func (p *QueryPanel) endTransaction(commit bool, then func()) {
	sess := p.session
	ctx, cancel := context.WithTimeout(p.conn.Server.Context(), endTransactionTimeout)
	verb := "Rolling back"
	if commit {
		verb = "Committing"
	}
	p.executing, p.ending = true, verb
	p.execStart = time.Now()
	p.app.setStatus(fmt.Sprintf("%s the open transaction in %s...", verb, p.Title()))
	p.app.safegoRepair("ending a query window's transaction", p.execPanicked, func() {
		defer cancel()
		err := sess.EndTransaction(ctx, commit)
		state := sess.State()
		// A ROLLBACK undoes a SET made inside the block.
		settings, read := sess.Settings()
		lost := sess.Lost()
		p.app.postAndWake(func() {
			p.executing, p.ending = false, ""
			if p.session == sess {
				p.tx = state.Tx
				if read {
					p.settings = settings
				}
			}
			switch {
			case err != nil && commit && errors.Is(err, query.ErrCommitRolledBack):
				p.app.setStatus("Commit failed — the transaction had failed and was rolled back")
				p.app.alertDialog().ShowAlert("Commit Failed",
					fmt.Sprintf("The transaction in %s had failed, so COMMIT rolled it back: nothing it did was kept.\n\nThe window was left open.", p.Title()))
				return
			case err != nil && commit && lost:
				p.closeConnection()
				p.app.setStatus("Connection lost — the session's state is gone; use Query > Reconnect")
				p.app.alertDialog().ShowAlert("Commit Failed",
					fmt.Sprintf("The transaction in %s could not be committed: %v\n\nThe connection to the server was lost, and the server rolled the transaction back. The window was left open; use Query > Reconnect to start a new session.", p.Title(), err))
				return
			case err != nil && commit:
				p.app.setStatus("Commit failed — " + p.Title() + " was left open")
				p.app.alertDialog().ShowAlert("Commit Failed",
					fmt.Sprintf("The transaction in %s could not be committed: %v\n\nThe window was left open; the transaction is still there to deal with.", p.Title(), err))
				return
			}
			done := "Rolled back"
			if commit {
				done = "Committed"
			}
			p.app.setStatus(fmt.Sprintf("%s the open transaction in %s", done, p.Title()))
			then()
		})
	})
}

// clearResults empties the results area before a new run, so the previous
// run's grid, tabs and messages do not look current.
func (p *QueryPanel) clearResults() {
	p.result = nil
	p.activeTab = 0
	p.results.SetData(nil, nil)
	p.messages.SetText("")
	p.resultsText.SetText("")
	p.textRun.Abandon()
	p.textMemo.key, p.textMemo.lines = textKey{}, nil
	p.messageErrorLines = nil
	p.messageLines = nil
	p.messageCols = nil
	p.messageNotices = nil
	p.layoutChildren() // the tab bar's row goes back to the results area
}

// runQuery runs text, taken from the editor at origin (so an error's line
// and column are the editor's), on the panel's session. Under Results To
// File it asks for the file first: rows stream there as they are read, so
// the destination must exist before the first one.
func (p *QueryPanel) runQuery(text string, origin query.Origin) {
	switch {
	case p.lang != format.LangSQL:
		p.app.setStatus(fmt.Sprintf("This tab holds a %s value, not SQL — nothing to execute", p.lang))
		return
	case text == "":
		p.resultsNotice = "No query to execute"
	case !p.connected():
		p.resultsNotice = p.notConnectedMessage()
		if p.connectingTo == "" && !p.executing {
			// The run the user asked for, once the dialog connects this
			// window: the Connect dialog stands between a lost session and
			// a new one, so nothing runs on a session nobody connected.
			p.app.connectDialog().ShowForQueryPanel(p, func() { p.runQuery(text, origin) })
		}
	case p.executing:
		p.app.setStatus("A query is already executing in this panel")
		return
	case p.resultsMode == ResultsModeFile:
		p.promptResultsFile(func(path string) {
			// Re-checked: the dialog is modal, the connection is not.
			switch {
			case p.executing:
				p.app.setStatus("A query is already executing in this panel")
			case !p.connected():
				p.app.setStatus(p.notConnectedMessage())
			default:
				p.startRun(text, origin, path)
			}
		})
		return
	default:
		p.startRun(text, origin, "")
		return
	}
	p.showResultsPane() // the notice is drawn on the results status line
	p.app.setStatus(p.resultsNotice)
}

// startRun executes text on the session in the background. It holds the
// single-flight latch, the cancel CancelExecution reaches and the
// elapsed-time ticker for the run's duration, and repairs all three after a
// panic. exportPath is set for a Results To File run, which streams every
// row there instead of retaining it.
func (p *QueryPanel) startRun(text string, origin query.Origin, exportPath string) {
	p.clearResults()
	p.runMode = ResultsModeGrid
	if exportPath != "" {
		p.runMode = ResultsModeFile
	}
	p.resultsNotice = ""
	p.showResultsPane()
	prog := &query.Progress{}
	// Read here, on the UI goroutine: Options may change cfg mid-run.
	opts := []query.Option{query.WithProgress(prog), query.WithOrigin(origin),
		query.WithMaxRows(p.app.cfg.MaxFetchRows), query.WithAutocommit(!p.manualCommit)}
	neutralize := !p.app.cfg.ExportKeepFormulas
	// Snapshotted: closeConnection and connectForQueryPanel replace it on
	// the UI goroutine while the run is in flight.
	sess := p.session
	ctx, cancel := context.WithCancel(p.conn.Server.Context())
	p.cancel = cancel
	p.executing = true
	p.execStart = time.Now()
	p.progress = prog
	p.app.setStatus("Executing query...")

	done := make(chan struct{})
	p.execDone = done
	p.app.animateUntil("the query elapsed-time timer", time.Second, done)

	p.app.safegoRepair("query execution", p.execPanicked, func() {
		// Both on every exit: a panic past them would leak ctx and leave the
		// ticker waking the event loop for the life of the process.
		defer cancel()
		defer close(done)
		var res *query.Result
		var export exportOutcome
		if exportPath != "" {
			res, export = runToFile(ctx, sess, text, exportPath, neutralize, opts)
		} else {
			res = sess.Execute(ctx, text, opts...)
		}
		// Read while ctx is live: the deferred cancel sets ctx.Err itself.
		cancelled := ctx.Err() != nil
		p.app.postAndWake(func() {
			p.executing = false
			p.cancel = nil
			p.progress = nil
			if !p.app.panelHosted(p) {
				p.app.setStatus(closedPanelResultStatus(p.Title(), cancelled))
				return
			}
			lost := p.noteSessionState(sess, res)
			p.setResult(res, cancelled)
			if exportPath != "" {
				p.reportExport(res, exportPath, export)
			}
			if lost {
				p.app.setStatus("Connection lost — the session's state is gone; use Query > Reconnect")
			}
		})
	})
}

// sessionLostMessage closes the Messages of a run that lost its session.
const sessionLostMessage = "The connection to the server was lost. This session's temporary tables, " +
	"settings and any open transaction are gone; use Query > Reconnect to start a new session."

// noteSessionState takes in what a finished run on sess says about it,
// reporting whether the session was lost. A lost session takes the panel's
// connection with it, so the panel shows as disconnected and Reconnect is
// the way on, never a silent re-dial.
func (p *QueryPanel) noteSessionState(sess *query.Session, res *query.Result) (lost bool) {
	if p.session != sess {
		return false // replaced while the run was in flight
	}
	if res.SessionLost {
		p.closeConnection()
		res.Messages = append(res.Messages, query.Message{Text: sessionLostMessage, IsError: true})
		return true
	}
	p.tx = res.Tx
	if res.SettingsRead {
		pathChanged := !slices.Equal(p.settings.Schemas, res.Settings.Schemas)
		p.settings = res.Settings
		if pathChanged {
			p.app.reloadCompletionPath(p)
		}
	}
	return false
}

// closedPanelResultStatus is the status once a run whose panel was closed
// mid-flight returns.
func closedPanelResultStatus(title string, cancelled bool) string {
	if cancelled {
		return fmt.Sprintf("%s was closed — its query was cancelled", title)
	}
	return fmt.Sprintf("%s was closed — its query finished, results discarded", title)
}

// execPanicked releases the single-flight latch after a panic on a run or
// endTransaction goroutine, or every later Execute would be refused.
func (p *QueryPanel) execPanicked() {
	p.executing = false
	p.ending = ""
	p.cancel = nil
	p.progress = nil
	p.resultsNotice = "Execution stopped unexpectedly — see the log for details."
}

// setResult installs a finished run: the first grid is active, or Messages
// when there is none or the run had errors (as SSMS does).
func (p *QueryPanel) setResult(res *query.Result, cancelled bool) {
	p.result = res
	p.showResultsPane()
	p.activeTab = 0
	if len(res.Sets) == 0 || res.HasErrors() {
		p.activeTab = p.messagesTabIndex()
	}
	p.layoutChildren()
	p.renderActiveTab()

	elapsed := res.Elapsed.Round(time.Millisecond)
	switch {
	case cancelled:
		p.app.setStatus("Query cancelled")
	case res.HasErrors():
		p.app.setStatus(fmt.Sprintf("Query completed with errors in %v — see Messages", elapsed))
	default:
		p.app.setStatus(fmt.Sprintf("Query completed in %v — %d row(s), %d statement(s)",
			elapsed, res.TotalRows(), res.Statements))
	}
	if p.tx == query.TxFailed && !res.SessionLost {
		msg := "The transaction has failed: every statement is refused until ROLLBACK"
		if cancelled {
			msg = "Query cancelled — " + msg
		}
		p.app.setStatus(msg)
	}
}
