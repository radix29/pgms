package tui

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
	"github.com/radix29/tuikit/theme"
)

// Draw renders the connection bar, editor, splitter, results tab bar and
// the active tab.
func (p *QueryPanel) Draw(s tcell.Screen) {
	layout.DrawTitleBar(s, p.rect, p.connInfoText(), p.editorHasFocus(), "")
	if p.toolRect.H == 1 {
		p.layoutSessionTools()
		p.sessionTools.Draw(s, p.toolRect, nil, false)
	}

	p.editor.Draw(s)
	if !p.resultsShown {
		p.editor.DrawOverlay(s)
		return
	}
	p.splitter.Focus(p.resultsHasFocus())
	p.splitter.Draw(s)
	if p.tabRect.H == 1 {
		p.tabBar().Draw(s)
	}
	p.results.SetStatus(p.resultsStatusText())
	switch {
	case p.onMessagesTab():
		p.messages.Draw(s)
		p.drawResultsStatus(s)
	case p.textTabActive():
		p.resultsText.Draw(s)
		p.drawResultsStatus(s)
	default:
		p.results.SetTrailingSeparator(theme.Active().ShowGridTrailingSeparator)
		p.results.Draw(s)
		p.results.DrawOverlay(s)
	}
	// Last, over the grid's own overlay (tuikit ARCHITECTURE.md § Overlays).
	p.editor.DrawOverlay(s)
}

// connInfoText is the connection bar above the editor: "server | user
// (pid) | database | transaction state" — the one place in the panel that
// says what this query runs against and in what state its session is
// (docs/ui-rules.md: shown, not guessed). A failed transaction says how to
// go on.
func (p *QueryPanel) connInfoText() string {
	if p.connectingTo != "" {
		if p.connectingDB != "" {
			return fmt.Sprintf("Connecting to %s | %s...", p.connectingTo, p.connectingDB)
		}
		return fmt.Sprintf("Connecting to %s...", p.connectingTo)
	}
	if p.conn == nil {
		return "(not connected)"
	}
	user := cmp.Or(p.conn.User(), "(default user)")
	if p.pid != 0 {
		user += fmt.Sprintf(" (%d)", p.pid)
	}
	text := fmt.Sprintf("%s | %s | %s", cmp.Or(p.profile, connectTarget(p.conn.Opts)), user, p.database)
	if !p.connected() {
		return text + " (disconnected)"
	}
	return text + " | " + txStateText(p.tx)
}

// txStateText is the connection bar's transaction state.
func txStateText(tx query.TxStatus) string {
	if tx == query.TxFailed {
		return "in failed transaction — ROLLBACK to continue"
	}
	return tx.String()
}

// notConnectedMessage is runQuery's notice when connected() is false:
// connecting, dropped (Reconnect has something to redial) or never
// connected.
func (p *QueryPanel) notConnectedMessage() string {
	switch {
	case p.connectingTo != "":
		return fmt.Sprintf("Still connecting to %s — try again once it connects", p.connectingTo)
	case p.conn != nil:
		return "Not connected — use Query > Reconnect"
	}
	return notConnectedMessage
}

// drawResultsStatus paints the status line under the Messages and Results
// To Text tabs, which the grid (drawing its own) does not cover.
func (p *QueryPanel) drawResultsStatus(s tcell.Screen) {
	if p.statusRect.H != 1 {
		return
	}
	style := p.resultsStatusStyle()
	core.FillRect(s, p.statusRect, ' ', style)
	core.DrawTextRight(s, p.statusRect.X+1, p.statusRect.Y, p.statusRect.W-2, style, p.resultsStatusText())
}

// resultsStatusStyle is the status line's style: the usual one, or an alert
// while the line carries truncatedNotice, which must not read as a routine
// count.
func (p *QueryPanel) resultsStatusStyle() tcell.Style {
	if p.truncatedNotice() == "" {
		return theme.StyleGridStatus()
	}
	return theme.StyleAlert()
}

// truncatedNotice is the status line's shout that Max fetch rows cut a
// result short: for the active set on a grid or text tab, for any set on
// Messages. "" when nothing was cut, or the line shows something else (a
// notice, a run in flight).
func (p *QueryPanel) truncatedNotice() string {
	if p.resultsNotice != "" || p.executing || p.result == nil {
		return ""
	}
	// The cap is the cut set's own length, not cfg's: Options may have
	// changed it since the run.
	cut := -1
	if set, ok := p.activeResultSet(); ok {
		if set.Truncated {
			cut = len(set.Rows)
		}
	} else if i := slices.IndexFunc(p.result.Sets, func(rs query.ResultSet) bool { return rs.Truncated }); i >= 0 {
		cut = len(p.result.Sets[i].Rows)
	} else if p.result.SinkSetsTruncated > 0 { // Results To File
		cut = p.result.MaxRows
	}
	if cut < 0 {
		return ""
	}
	return fmt.Sprintf("MORE ROWS NOT FETCHED - MAX FETCH ROWS IS %d", cut)
}

// resultsStatusText is the results area's status line for the active tab,
// led by truncatedNotice when a result was cut short.
func (p *QueryPanel) resultsStatusText() string {
	text := p.statusDetailText()
	if n := p.truncatedNotice(); n != "" {
		return n + " | " + text
	}
	return text
}

// statusDetailText is the status line without truncatedNotice: the one-shot
// notice, the live "Executing..." counter, or the last run's figures.
func (p *QueryPanel) statusDetailText() string {
	if p.resultsNotice != "" {
		return p.resultsNotice
	}
	if p.executing {
		text := core.FormatClock(time.Since(p.execStart)) + " | Executing..."
		if p.ending != "" {
			return core.FormatClock(time.Since(p.execStart)) + " | " + p.ending + "..."
		}
		if p.progress != nil {
			text += fmt.Sprintf(" | %d rows", p.progress.Rows())
		}
		return text
	}
	if p.result == nil {
		return ""
	}
	elapsed := core.FormatClock(p.result.Elapsed)
	if p.onMessagesTab() {
		return fmt.Sprintf("%s | %d message(s)", elapsed, len(p.result.Messages))
	}
	if p.runMode == ResultsModeFile && len(p.result.Sets) == 0 {
		return fmt.Sprintf("%s | %d row(s) written", elapsed, p.result.RowsWritten)
	}
	set, ok := p.activeResultSet()
	if !ok {
		return elapsed
	}
	if p.textTabActive() {
		if p.textFormatting() {
			return fmt.Sprintf("%s | Formatting %d rows...", elapsed, len(set.Rows))
		}
		return fmt.Sprintf("%s | %d rows", elapsed, len(set.Rows))
	}
	row, col := 0, 0
	if len(set.Rows) > 0 {
		r, c := p.results.SelectedCell()
		row, col = r+1, c+1
	}
	if p.sorting() {
		return fmt.Sprintf("%s | Row: %d, Col: %d | %d rows | Sorting...", elapsed, row, col, len(set.Rows))
	}
	return fmt.Sprintf("%s | Row: %d, Col: %d | %d rows", elapsed, row, col, len(set.Rows))
}
