package tui

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/theme"
)

// log_viewer_draw.go renders the Server Log panel: the toolbar row, the
// entry grid, the splitter, and the details pane.

// Draw renders the panel (Panel interface).
func (lv *LogViewer) Draw(s tcell.Screen) {
	lv.DrawContent(s)
	lv.DrawOverlay(s)
}

func (lv *LogViewer) DrawContent(s tcell.Screen) {
	// The selectors are labelled with what they point at, so labels change
	// without a resize; relaying out here is a few width measurements.
	lv.refreshToolLabels()
	lv.layoutTools()
	lv.drawToolbar(s)
	lv.grid.Draw(s)
	lv.splitter.Draw(s)
	lv.drawDetails(s)
}

func (lv *LogViewer) DrawOverlay(s tcell.Screen) {
	// Last, over everything else: the grid's cell menu and Show Value popup
	// are drawn outside the grid's own rect.
	lv.grid.DrawOverlay(s)
}

// drawToolbar paints the toolbar row (selectors and buttons), then the filter
// field.
func (lv *LogViewer) drawToolbar(s tcell.Screen) {
	if lv.toolRect.H != 1 {
		return
	}
	lv.tools.Draw(s, lv.toolRect, nil, !lv.toolsEnabled())
	if lv.filterVisible() {
		lv.filter.Draw(s)
	}
}

// drawDetails paints the selected entry in full below the splitter.
func (lv *LogViewer) drawDetails(s tcell.Screen) {
	r := lv.detailRect
	row, ok := lv.selectedLogRow()
	if !ok {
		lv.detail.DrawEmpty(s, r, theme.StyleDefault(), "No entry selected")
		return
	}
	lv.detail.Draw(s, r, theme.StyleDefault(), lv.detailLines(row, r.W-2), nil)
}

// logDetailLabelW is the width of the details pane's labels.
const logDetailLabelW = 10

// detailLines renders one entry into the details pane's lines, wrapped to w:
// when, what and who on a line each, then every text the entry carries under
// its own heading, as the log wrote it. Separate from drawDetails so scroll
// bounds use the same text that is drawn. Cached per (entry, width); callers
// treat the slice as read-only.
func (lv *LogViewer) detailLines(row logRow, w int) []string {
	// Three columns, not one: the body is indented by two, so a narrower pane
	// leaves WrapText a width <= 0, which returns the paragraph unwrapped.
	if w < 3 {
		return nil
	}
	e := row.entry
	if e == lv.detailCacheEntry && w == lv.detailCacheWidth {
		return lv.detailCache
	}
	var lines []string
	field := func(label, v string) {
		if v != "" {
			lines = append(lines, fmt.Sprintf("%-*s%s", logDetailLabelW, label, v))
		}
	}
	field("Time", formatLogTime(e.Time, logTimeZoneLayout))
	severity := e.Severity
	if e.SQLState != "" && e.SQLState != "00000" {
		severity += "  SQLSTATE " + e.SQLState
	}
	field("Severity", severity)
	field("Process", logProcess(e))
	field("Session", logSession(e))
	field("Client", logClient(e))
	field("Command", logCommand(e))
	// The row's own file: with several merged this is the only place a row
	// names its file at full width.
	field("File", row.file)
	text := func(label, v string, pos int) {
		if v == "" {
			return
		}
		if pos > 0 {
			label += fmt.Sprintf(" (error at character %d)", pos)
		}
		lines = append(lines, label)
		for _, para := range splitLogLines(v) {
			for _, line := range core.WrapText(para, w-2) {
				lines = append(lines, "  "+line)
			}
		}
	}
	text("Message", e.Message, 0)
	text("Detail", e.Detail, 0)
	text("Hint", e.Hint, 0)
	text("Context", e.Context, 0)
	text("Statement", e.Statement, e.StatementPosition)
	text("Internal query", e.InternalQuery, e.InternalQueryPosition)
	text("Location", e.Location, 0)
	lv.detailCacheEntry, lv.detailCacheWidth, lv.detailCache = e, w, lines
	return lines
}

// logProcess is "12345 client backend (leader 12300)", as far as the entry
// says.
func logProcess(e *pgmo.LogEntry) string {
	parts := []string{logInt(e.PID), e.BackendType}
	if e.LeaderPID != 0 {
		parts = append(parts, "(leader "+logInt(e.LeaderPID)+")")
	}
	return joinNonEmpty(parts, " ")
}

// logSession is "role@database, application psql, session 6759…:3".
func logSession(e *pgmo.LogEntry) string {
	who := e.User
	if e.Database != "" {
		who += "@" + e.Database
	}
	parts := []string{who}
	if e.Application != "" {
		parts = append(parts, "application "+e.Application)
	}
	if e.SessionID != "" {
		id := "session " + e.SessionID
		if e.SessionLine != 0 {
			id += ":" + logInt(e.SessionLine)
		}
		parts = append(parts, id)
	}
	return joinNonEmpty(parts, ", ")
}

// logClient is the client's address, "[local]" for a Unix socket.
func logClient(e *pgmo.LogEntry) string {
	if e.RemotePort != 0 {
		return fmt.Sprintf("%s:%d", e.RemoteHost, e.RemotePort)
	}
	return e.RemoteHost
}

// logCommand is the statement's kind and transaction: "SELECT, transaction
// 3/45 (xid 789), query id -123".
func logCommand(e *pgmo.LogEntry) string {
	parts := []string{e.CommandTag}
	if e.VirtualXID != "" {
		tx := "transaction " + e.VirtualXID
		if e.TransactionID != 0 {
			tx += " (xid " + logInt(e.TransactionID) + ")"
		}
		parts = append(parts, tx)
	}
	if e.QueryID != 0 {
		parts = append(parts, "query id "+logInt(e.QueryID))
	}
	return joinNonEmpty(parts, ", ")
}

// joinNonEmpty joins the parts that are not empty.
func joinNonEmpty(parts []string, sep string) string {
	out := parts[:0:0]
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}
