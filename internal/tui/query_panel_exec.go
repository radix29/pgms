package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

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
	if sel := p.editor.SelectionText(); sel != "" {
		p.runQuery(sel, p.selectionOrigin(sel))
		return
	}
	p.runQuery(p.editor.Text(), query.Origin{})
}

// executeGenerated runs text, a generated query, once its window has
// connected (openQueryWithTextAndExecute), and never an edit or selection
// made while connecting: the user has taken the text over (gossms b7422a4).
func (p *QueryPanel) executeGenerated(text string) {
	if p.editor.Text() != text {
		return
	}
	if p.resultsMode == ResultsModeFile {
		// The run would open a file prompt, which must not take over a dialog,
		// tab or Object Explorer the user moved to meanwhile (gossms 31516bc).
		if !p.inFront() {
			return
		}
	}
	p.editor.CloseCompletion()
	p.runQuery(text, query.Origin{})
}

// inFront reports whether the panel is what the user is at: active, focused
// and under no dialog or menu. Work that ends in the background asks before it
// opens anything over the workspace.
func (p *QueryPanel) inFront() bool {
	a := p.app
	a.modals.Sync()
	return a.panels.Focused() && a.panels.ActivePanel() == p && a.overlaySnapshot() == (overlayStack{})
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
	if sel := p.editor.SelectionText(); sel != "" {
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

// connecting reports whether a dial for this panel is still in flight; run
// commands are greyed while it is.
func (p *QueryPanel) connecting() bool { return p.connectingTo != "" }

// Reconnect re-dials the panel's connection with the same server, login and
// database: the way on after a dropped connection or a terminated backend.
// The new session starts empty (no temporary tables, settings or
// transaction); an open transaction is offered for commit first.
func (p *QueryPanel) Reconnect() {
	switch {
	case p.conn != nil && p.conn.IsEntra():
		p.app.setStatus(entraUnsupportedMessage)
		return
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
			p.app.setStatus(fmt.Sprintf("Reconnected to %s — new session (PID %d); the previous session's %s are gone",
				connectTarget(old.Opts), p.pid, p.sessionGone()))
		})
	})
}

// sessionGone names what a new session lacks of the one before it.
func (p *QueryPanel) sessionGone() string {
	if len(p.pins) > 0 {
		return "temporary tables, prepared statements, transaction and settings but those set in the title bar"
	}
	return "temporary tables, prepared statements, settings and transaction"
}

// autoReconnects reports whether a lost session is dialled anew at once:
// Options asks for it, and the login is not Entra's, which signs in again
// from the server root.
func (p *QueryPanel) autoReconnects() bool {
	return p.app.cfg.AutoReconnect && p.conn != nil && !p.conn.IsEntra()
}

// reconnectLost is Options' AutoReconnect for a lost session (gossms
// 363ee613): it dials a new session at once, as Reconnect does, with nothing
// run again on it. res is the lost run's result, nil outside a run, and its
// Messages say how the dial went while it is still the one the panel shows;
// the status bar says so either way. A failed dial leaves the panel
// disconnected. open is redialQuerySession, but for tests.
func (p *QueryPanel) reconnectLost(res *query.Result, open openSessionFunc) {
	old := p.conn
	shown := func() bool { return res != nil && p.result == res }
	note := func(m query.Message) {
		if !shown() {
			return
		}
		res.Messages = append(res.Messages, m)
		if p.onMessagesTab() {
			p.setMessages(res.Messages)
		}
	}
	p.app.connectForQueryPanelUsing(p, old, p.database,
		func(err error) bool {
			if err != nil {
				note(query.Message{Text: "Reconnecting failed: " + errorLine(err.Error()) +
					"; use Query > Reconnect to try again.", IsError: true})
			}
			// Without the run's Messages the dial's own Connection Error alert says
			// so, unless it would replace one still being read (a COMMIT's "check
			// the data"): the status bar then does.
			return err == nil || !shown() && !p.app.alertDialog().Visible()
		},
		func() {
			note(query.Message{Text: fmt.Sprintf("Reconnected to %s with a new session (PID %d) in database %s. The previous session's %s are gone.",
				connectTarget(old.Opts), p.pid, p.database, p.sessionGone())})
			p.app.setStatus(fmt.Sprintf("Reconnected — new session (PID %d); the previous session's %s are gone",
				p.pid, p.sessionGone()))
		}, open)
}

// Close cancels a run in flight and ends the panel's session and
// connection (layout.Disposable); App.closePanelAt calls it.
func (p *QueryPanel) Close() {
	p.connectRun.Abandon()
	p.connectingTo, p.connectingDB, p.connectSource = "", "", nil
	if p.executing && p.cancel != nil {
		p.cancel()
	}
	p.textRun.Cancel()
	p.sortRun.Abandon()
	p.formatRun.Abandon()
	p.nameMarks.run.Abandon()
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
		if p.conn.IsEntra() {
			p.app.safego("closing an Entra query connection", p.conn.Close)
		} else {
			p.conn.Close()
		}
	}
	p.tx = query.TxIdle
	p.settings = query.Settings{}
}

// endTransactionTimeout bounds the COMMIT or ROLLBACK a close, reconnect or
// quit prompt or the Query menu issues.
const endTransactionTimeout = 30 * time.Second

// endTransaction commits or rolls back the session's open transaction in
// the background, then runs then on the UI goroutine — unless a commit
// failed: that leaves the panel open with an alert, since then would end
// the session and lose the work the user asked to keep. A COMMIT of a
// failed transaction is such a failure (the server rolled it back). A
// failed rollback goes on to then regardless: ending the session rolls
// back anyway. A nil then is the Query menu's Commit or Rollback Transaction
// (gossms 12a7e7b): the session goes on, so a failed rollback is alerted too.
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
		// A ROLLBACK undoes a SET made inside the block.
		settings, read := sess.Settings()
		// After the read, which fails a block still open if it fails.
		state := sess.State()
		lost := sess.Lost()
		p.app.postAndWake(func() {
			p.executing, p.ending = false, ""
			if p.conn != nil && p.conn.IsEntra() && (!p.conn.EntraActive() || p.session != sess) {
				return
			}
			if p.session == sess {
				p.tx = state.Tx
				if read {
					p.settings = settings
				}
			}
			if err != nil && (commit || then == nil) {
				p.endTransactionFailed(sess, commit, then == nil, state.Tx, lost, err)
				return
			}
			done := "Rolled back"
			if commit {
				done = "Committed"
			}
			p.app.setStatus(fmt.Sprintf("%s the open transaction in %s", done, p.Title()))
			if then != nil {
				then()
			}
		})
	})
}

// endTransactionFailed reports a COMMIT or ROLLBACK on sess that failed with
// err and left the window open; tx is the state the server reported after it.
// menu is the Query menu's Commit or Rollback, the only one whose lost session
// is dialled anew: a close, quit or reconnect ends it anyway.
func (p *QueryPanel) endTransactionFailed(sess *query.Session, commit, menu bool, tx query.TxStatus, lost bool, err error) {
	title, noun, past := "Rollback Failed", "Rollback", "rolled back"
	if commit {
		title, noun, past = "Commit Failed", "Commit", "committed"
	}
	if p.session != sess {
		// Closed meanwhile, which ended the session: no window to deal with it in.
		p.app.setStatus(fmt.Sprintf("%s was closed before its open transaction was confirmed %s", p.Title(), past))
		return
	}
	alert := func(rest string) {
		p.app.alertDialog().ShowAlert(title,
			fmt.Sprintf("The transaction in %s could not be %s: %v\n\n%s", p.Title(), past, err, rest))
	}
	switch {
	case errors.Is(err, query.ErrCommitRolledBack):
		p.app.setStatus("Commit failed — the transaction had failed and was rolled back")
		p.app.alertDialog().ShowAlert(title,
			fmt.Sprintf("The transaction in %s had failed, so COMMIT rolled it back: nothing it did was kept.\n\nThe window was left open.", p.Title()))
	case lost:
		p.closeConnection()
		redial := menu && p.autoReconnects()
		if redial {
			p.reconnectLost(nil, redialQuerySession)
		} else {
			p.app.setStatus(p.lostConnectionGuidance())
		}
		fate := "and the server rolled the transaction back."
		if errors.Is(err, query.ErrCommitUnknown) {
			title, fate = "Commit Not Confirmed", "so the transaction may have been committed or rolled back: check the data."
		}
		next := "The window was left open; use Query > Reconnect to start a new session."
		switch {
		case redial:
			next = "A new session is being opened in the window (if that fails, use Query > Reconnect); the old one's temporary tables, prepared statements and settings are gone."
		case p.conn != nil && p.conn.IsEntra():
			next = entraRecoveryMessage
		}
		alert("The connection to the server was lost, " + fate + " " + next)
	case tx.Open():
		p.app.setStatus(noun + " failed — " + p.Title() + " was left open")
		alert("The window was left open; the transaction is still there to deal with.")
	default:
		// A COMMIT the server refuses (a deferred constraint) ends the transaction.
		p.app.setStatus(noun + " failed — the server rolled the transaction back")
		alert("The server rolled the transaction back: nothing it did was kept. The window was left open.")
	}
}

// clearResultData releases the result's rows and the views and runs derived
// from them (the grid's source, the text rendering, the sorts) without
// touching the tabs or messages (gossms 538d479).
func (p *QueryPanel) clearResultData() {
	p.result = nil
	p.results.SetData(nil, nil)
	p.resultsText.SetText("")
	p.textRun.Abandon()
	p.textMemo.key, p.textMemo.lines = textKey{}, nil
	p.sortRun.Abandon()
	p.sortRunKey = sortRunKey{}
	p.sorts = resultSorts{}
}

// clearResults empties the results area before a new run, so the previous
// run's grid, tabs and messages do not look current.
func (p *QueryPanel) clearResults() {
	p.clearResultData()
	p.planView = nil
	p.messages.SetText("")
	p.messageErrorLines = nil
	p.messageLines = nil
	p.messageCols = nil
	p.messageNotices = nil
	p.bindResultTabs(0) // the tab bar's row goes back to the results area
}

// runQuery runs text, taken from the editor at origin (so an error's line
// and column are the editor's), on the panel's session. Under Results To
// File it asks for the file first: rows stream there as they are read, so
// the destination must exist before the first one. With Include Actual
// Execution Plan on, a script that writes asks first (confirmActualPlan), and
// with Options' "Confirm destructive statements" on, before either, one holding
// such a statement (confirmDestructive).
func (p *QueryPanel) runQuery(text string, origin query.Origin) {
	if p.runRefused(text, func() { p.runQuery(text, origin) }) {
		return
	}
	p.confirmDestructive(text, origin, func() { p.runConfirmed(text, origin) })
}

// runConfirmed is runQuery past its checks and that question.
func (p *QueryPanel) runConfirmed(text string, origin query.Origin) {
	if p.resultsMode == ResultsModeFile {
		sess, database, path := p.session, p.database, p.settings.SearchPath
		p.promptResultsFile(func(file string) {
			// Re-checked: neither the connection nor, under a desktop picker, the
			// panel waits for the answer. A DELETE confirmed for one database ran
			// in the one switched to under it (gossms fc5ade04).
			if !p.stillRunnable() {
				return
			}
			changed := ""
			switch {
			case p.database != database:
				changed = fmt.Sprintf("database changed from %s to %s", database, p.database)
			case p.session != sess:
				changed = "connection changed"
			case p.settings.SearchPath != path:
				changed = fmt.Sprintf("search_path changed from %s to %s", path, p.settings.SearchPath)
			}
			if changed != "" {
				p.app.setStatus("Not executed — this window's " + changed + " while the file was being chosen")
				return
			}
			p.startRun(text, origin, file)
		})
		return
	}
	actual := p.app.actualPlanEnabled
	p.confirmActualPlan(text, actual, func() { p.startRun(text, origin, "") })
}

// runRefused reports whether text cannot run now, having said why: a tab
// that is not SQL, nothing to run, no session (the Connect dialog offered,
// retry run once it connects) or a run already in flight. Execute and the
// estimated plan share it (gossms's runRefused).
func (p *QueryPanel) runRefused(text string, retry func()) bool {
	switch {
	case p.lang != format.LangSQL:
		p.app.setStatus(fmt.Sprintf("This tab holds a %s value, not SQL — nothing to execute", p.lang))
		return true
	case text == "":
		p.resultsNotice = "No query to execute"
	case !p.connected():
		p.resultsNotice = p.notConnectedMessage()
		if p.connectingTo == "" && !p.executing {
			// The run the user asked for, once the dialog connects this
			// window: the Connect dialog stands between a lost session and
			// a new one, so nothing runs on a session nobody connected.
			p.app.connectDialog().ShowForQueryPanel(p, retry)
		}
	case p.executing:
		p.app.setStatus("A query is already executing in this panel")
		return true
	default:
		return false
	}
	p.showResultsPane() // the notice is drawn on the results status line
	p.app.setStatus(p.resultsNotice)
	return true
}

// stillRunnable re-checks, after a modal question, that a run can start:
// the dialog is modal, the connection is not.
func (p *QueryPanel) stillRunnable() bool {
	switch {
	case p.executing:
		p.app.setStatus("A query is already executing in this panel")
	case !p.connected():
		p.app.setStatus(p.notConnectedMessage())
	default:
		return true
	}
	return false
}

// lossyRunMessage closes the Messages pane of a run that sent the server the
// U+FFFD standing for a byte the file's decoder could not read (fileLossy).
const lossyRunMessage = "The file is not valid UTF-8: the characters that could not be read were sent as \uFFFD. " +
	"File > Reopen as Windows-1252 may read them."

// startRun executes text on the session in the background. exportPath is
// set for a Results To File run, which streams every row there instead of
// retaining it and captures no plan.
func (p *QueryPanel) startRun(text string, origin query.Origin, exportPath string) {
	p.clearResults()
	p.runMode = ResultsModeGrid
	p.runText = text
	if exportPath != "" {
		p.runMode = ResultsModeFile
	}
	prog := &query.Progress{}
	// Read here, on the UI goroutine: Options and the plan toggle may
	// change mid-run.
	opts := []query.Option{query.WithProgress(prog), query.WithOrigin(origin),
		query.WithMaxRows(p.app.cfg.MaxFetchRows), query.WithAutocommit(!p.manualCommit)}
	if p.app.actualPlanEnabled && exportPath == "" {
		opts = append(opts, query.WithActualPlan())
	}
	neutralize := !p.app.cfg.ExportKeepFormulas
	lossy := p.fileLossy && strings.ContainsRune(text, utf8.RuneError)
	var export exportOutcome
	p.launch("query execution", "Executing query...", prog,
		func(ctx context.Context, sess *query.Session) *query.Result {
			if exportPath != "" {
				var res *query.Result
				res, export = runToFile(ctx, sess, text, exportPath, neutralize, opts)
				return res
			}
			return sess.Execute(ctx, text, opts...)
		},
		func(res *query.Result, cancelled bool) {
			if lossy {
				res.Messages = append(res.Messages, query.Message{Text: lossyRunMessage})
			}
			p.setResult(res, cancelled)
			if exportPath != "" {
				p.reportExport(res, exportPath, export)
			}
		})
}

// launch starts run on the panel's session in the background: the one
// run-start path Execute, Results To File and the estimated plan share
// (gossms's). It holds the single-flight latch, the cancel CancelExecution
// reaches and the elapsed-time ticker for the run's duration, and repairs
// all three after a panic. Once run returns, the session's state is taken
// in and finish installs the result on the UI goroutine — for a panel still
// hosted; a closed one gets the status bar told instead. prog is the run's
// row counter, nil for a run that reads no rows.
func (p *QueryPanel) launch(what, status string, prog *query.Progress,
	run func(context.Context, *query.Session) *query.Result,
	finish func(res *query.Result, cancelled bool)) {
	p.resultsNotice = ""
	p.showResultsPane()
	// Snapshotted: closeConnection and connectForQueryPanel replace it on
	// the UI goroutine while the run is in flight.
	sess := p.session
	ctx, cancel := context.WithCancel(p.conn.Server.Context())
	p.cancel = cancel
	p.executing = true
	p.execStart = time.Now()
	p.progress = prog
	p.app.setStatus(status)

	done := make(chan struct{})
	p.execDone = done
	p.app.animateUntil("the query elapsed-time timer", time.Second, done)

	p.app.safegoRepair(what, p.execPanicked, func() {
		// Both on every exit: a panic past them would leak ctx and leave the
		// ticker waking the event loop for the life of the process.
		defer cancel()
		defer close(done)
		res := run(ctx, sess)
		// Read while ctx is live: the deferred cancel sets ctx.Err itself.
		cancelled := ctx.Err() != nil
		p.app.postAndWake(func() {
			p.executing = false
			p.cancel = nil
			p.progress = nil
			if p.conn != nil && p.conn.IsEntra() && (!p.conn.EntraActive() || p.session != sess) {
				return
			}
			if !p.app.panelHosted(p) {
				p.app.setStatus(closedPanelResultStatus(p.Title(), cancelled))
				return
			}
			hadTx := p.tx.Open()
			lost := p.noteSessionState(sess, res)
			finish(res, cancelled)
			switch {
			case lost && p.autoReconnects():
				// p.result, not res: a What-If run installs a copy.
				p.reconnectLost(p.result, redialQuerySession)
			case lost:
				p.app.setStatus(p.lostConnectionGuidance())
			case !hadTx && p.tx == query.TxActive && !p.manualCommit:
				// First, so a narrow status bar cuts the run's summary and not this.
				// Not with Autocommit off, where every transaction is left open. A
				// failed one has its own message (setResult).
				p.app.setStatus("Transaction left open — " + p.app.statusText)
			}
		})
	})
}

// sessionLostMessage starts the Messages line of a run that lost its session;
// lostSessionGuidance ends it with the way on. The statement in flight, a COMMIT too, may have ended unheard.
const sessionLostMessage = "The connection to the server was lost; the statement that was running may have finished. This session's temporary tables, " +
	"prepared statements, settings and any open transaction are gone; "

func (p *QueryPanel) lostConnectionGuidance() string {
	if p.conn != nil && p.conn.IsEntra() {
		return "Connection lost. " + entraRecoveryMessage
	}
	return "Connection lost — the session's state is gone; use Query > Reconnect"
}

func (p *QueryPanel) lostSessionGuidance() string {
	if p.conn != nil && p.conn.IsEntra() {
		return "The connection was lost and the server rolled back any open transaction. " + entraRecoveryMessage
	}
	if p.autoReconnects() {
		return sessionLostMessage + "reconnecting with a new session (nothing is run again)..."
	}
	return sessionLostMessage + "use Query > Reconnect to start a new session."
}

// noteSessionState takes in what a finished run on sess says about it,
// reporting whether the session was lost. A lost session takes the panel's
// connection with it, so the panel shows as disconnected and Reconnect is
// the way on, never a silent re-dial. Options' AutoReconnect dials at once
// instead (reconnectLost), saying so.
func (p *QueryPanel) noteSessionState(sess *query.Session, res *query.Result) (lost bool) {
	if p.session != sess {
		return false // replaced while the run was in flight
	}
	if res.SessionLost {
		p.closeConnection()
		res.Messages = append(res.Messages, query.Message{Text: p.lostSessionGuidance(), IsError: true})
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
	if p.conn != nil && p.conn.IsEntra() && !p.conn.EntraActive() {
		return
	}
	p.resultsNotice = "Execution stopped unexpectedly — see the log for details."
}

// setResult installs a finished run: the first grid is active, or Messages
// when there is none or the run had errors (as SSMS does).
func (p *QueryPanel) setResult(res *query.Result, cancelled bool) {
	// Added to res.Messages once here, not when Messages is drawn, which
	// happens again on every tab switch.
	if p.app.metaEnabled {
		if meta := columnMetaMessages(res.Sets); len(meta) > 0 {
			if len(res.Messages) > 0 {
				res.Messages = append(res.Messages, query.Message{})
			}
			res.Messages = append(res.Messages, meta...)
		}
	}
	p.result = res
	p.showResultsPane()
	p.setResultPlan(res)
	selected := 0
	switch {
	case res.HasErrors():
		selected = p.messagesTabIndex()
	case len(res.Sets) == 0 && p.planView != nil:
		selected = len(res.Sets) // the plan is what the run produced
	case len(res.Sets) == 0:
		selected = p.messagesTabIndex()
	}
	p.bindResultTabs(selected)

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
