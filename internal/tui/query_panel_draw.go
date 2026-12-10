package tui

import (
	"cmp"
	"fmt"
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
	if p.onMessagesTab() {
		p.messages.Draw(s)
		p.drawResultsStatus(s)
	} else {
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

// drawResultsStatus paints the status line under the Messages tab, which
// the grid (drawing its own) does not cover.
func (p *QueryPanel) drawResultsStatus(s tcell.Screen) {
	if p.statusRect.H != 1 {
		return
	}
	style := theme.StyleGridStatus()
	core.FillRect(s, p.statusRect, ' ', style)
	core.DrawTextRight(s, p.statusRect.X+1, p.statusRect.Y, p.statusRect.W-2, style, p.resultsStatusText())
}

// resultsStatusText is the results area's status line for the active tab:
// the one-shot notice, the live "Executing..." counter, or the last run's
// figures.
func (p *QueryPanel) resultsStatusText() string {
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
	set, ok := p.activeResultSet()
	if !ok {
		return elapsed
	}
	row, col := 0, 0
	if len(set.Rows) > 0 {
		r, c := p.results.SelectedCell()
		row, col = r+1, c+1
	}
	return fmt.Sprintf("%s | Row: %d, Col: %d | %d rows", elapsed, row, col, len(set.Rows))
}
