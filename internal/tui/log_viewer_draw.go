package tui

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/tuikit/core"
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
	// without a resize; the composition lays the row out again as it draws.
	lv.refreshToolLabels()
	lv.GridDetailView.DrawContent(s)
}

// logDetailLabelW is the width of the details pane's labels.
const logDetailLabelW = 10

// detailLines renders one entry into the details pane's lines, wrapped to w:
// when, what and who on a line each, then every text the entry carries under
// its own heading, as the log wrote it. InfoPane caches the result per entry and
// width and scrolls by the lines it draws.
func (lv *LogViewer) detailLines(row logRow, w int) []string {
	// Three columns, not one: the body is indented by two, so a narrower pane
	// leaves WrapText a width <= 0, which returns the paragraph unwrapped.
	if w < 3 {
		return nil
	}
	e := row.entry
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
	if row.audit != nil {
		for _, f := range auditFields(row.audit) {
			field(f[0], f[1])
		}
	}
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
	if d := row.deadlock; d != nil && d.Report != nil {
		// In place of the texts it is read from: the Detail has the same
		// without the names, the Hint points a client to this very log.
		lines = append(lines, deadlockLines(d, w)...)
	} else if a := row.audit; a != nil {
		text("Audited statement", a.Statement, 0)
		text("Parameters", a.Parameters, 0)
	} else {
		text("Message", e.Message, 0)
		text("Detail", e.Detail, 0)
		text("Hint", e.Hint, 0)
	}
	text("Context", e.Context, 0)
	text("Statement", e.Statement, e.StatementPosition)
	text("Internal query", e.InternalQuery, e.InternalQueryPosition)
	text("Location", e.Location, 0)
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
