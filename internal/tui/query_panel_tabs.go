package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/gdamore/tcell/v3"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/controls/editor"
	"github.com/radix29/tuikit/theme"
)

// query_panel_tabs.go is the results area's tabs: one grid per result set,
// then Messages (gossms's query_panel_tabs.go adapted; the plan tab is
// P12).

// messagesHighlighter colours a Messages line red when it belongs to an
// error (gossms's rule), and a notice's by its severity: a WARNING's every
// line in the warning colour; a NOTICE, INFO, LOG or DEBUG keeps its text
// plain, as SSMS's PRINT output is, with its severity label ("NOTICE:") in
// the info colour.
func (p *QueryPanel) messagesHighlighter(doc *editor.Document, idx int) []editor.ColorRun {
	pal := theme.Active()
	on := func(c tcell.Color) tcell.Style { return tcell.StyleDefault.Background(pal.EditorBg).Foreground(c) }
	line := doc.Line(idx)
	if idx < len(p.messageErrorLines) && p.messageErrorLines[idx] {
		return []editor.ColorRun{{Start: 0, Len: len(line), Style: on(pal.Error)}}
	}
	if idx >= len(p.messageNotices) || p.messageNotices[idx] == nil {
		return nil
	}
	n := p.messageNotices[idx]
	if (query.Message{Notice: n}).Severity() == "WARNING" {
		return []editor.ColorRun{{Start: 0, Len: len(line), Style: on(pal.Warning)}}
	}
	// The label is the (localized) severity the notice's first line opens
	// with; its DETAIL and HINT lines do not.
	if label := []rune(n.Severity + ":"); n.Severity != "" && slices.Equal(line[:min(len(label), len(line))], label) {
		return []editor.ColorRun{{Start: 0, Len: len(label), Style: on(pal.Info)}}
	}
	return nil
}

// tabCount is how many result tabs there are: one per set, plus Messages.
func (p *QueryPanel) tabCount() int {
	if p.result == nil {
		return 0
	}
	return len(p.result.Sets) + 1
}

// messagesTabIndex is the Messages tab's index (always the last), or -1
// with no tabs.
func (p *QueryPanel) messagesTabIndex() int { return p.tabCount() - 1 }

// onMessagesTab reports whether the active tab is Messages.
func (p *QueryPanel) onMessagesTab() bool {
	idx := p.messagesTabIndex()
	return idx >= 0 && p.activeTab == idx
}

// textTabActive reports whether the active tab is a result set shown as
// text (Results To Text) rather than the grid.
func (p *QueryPanel) textTabActive() bool {
	return !p.onMessagesTab() && p.resultsMode == ResultsModeText && p.result != nil
}

// gridTabActive reports whether the grid is what the results area shows:
// neither Messages nor Results To Text. Only then does its popup get input.
func (p *QueryPanel) gridTabActive() bool { return !p.onMessagesTab() && !p.textTabActive() }

// resultTabs is the tab labels: "Results" alone for one set, "Results N"
// for several, then Messages.
func (p *QueryPanel) resultTabs() []string {
	if p.result == nil {
		return nil
	}
	tabs := make([]string, 0, len(p.result.Sets)+1)
	if len(p.result.Sets) == 1 {
		tabs = append(tabs, "Results")
	} else {
		for i := range p.result.Sets {
			tabs = append(tabs, fmt.Sprintf("Results %d", i+1))
		}
	}
	return append(tabs, "Messages")
}

// tabBar is the tab bar for the current result, built fresh each call so
// draw and hit-test agree with what is on screen.
func (p *QueryPanel) tabBar() *controls.TabBar {
	b := &controls.TabBar{Labels: p.resultTabs(), Active: p.activeTab, Inset: 1, OnSelect: p.setActiveTab}
	b.SetBounds(p.tabRect.X, p.tabRect.Y, p.tabRect.W)
	return b
}

// setActiveTab switches the results area to tab i, if it exists.
func (p *QueryPanel) setActiveTab(i int) {
	if i < 0 || i >= p.tabCount() || i == p.activeTab {
		return
	}
	p.activeTab = i
	p.renderActiveTab()
}

// renderActiveTab loads the active tab's content into the grid or the
// Messages editor.
func (p *QueryPanel) renderActiveTab() {
	if p.result == nil {
		return
	}
	// +2: the Options "max cell length" is characters; the grid's clamp
	// counts a column of padding on each side.
	p.results.SetMaxCellWidth(p.app.cfg.MaxCellLength + 2)
	if p.onMessagesTab() {
		p.setMessages(p.result.Messages)
		return
	}
	set, ok := p.activeResultSet()
	if !ok {
		return
	}
	if p.resultsMode == ResultsModeText {
		p.showResultsText(set)
		return
	}
	p.showResultSet(set)
}

// resultColumnAligns right-aligns set's number columns, as psql and SSMS's
// grid do (query.ColumnKind.RightAligned).
func resultColumnAligns(set query.ResultSet) []controls.ColumnAlign {
	aligns := make([]controls.ColumnAlign, len(set.ColumnOIDs))
	for i, k := range set.Kinds() {
		if k.RightAligned() {
			aligns[i] = controls.AlignRight
		}
	}
	return aligns
}

// setMessages installs msgs into the Messages editor, one rendered line per
// line of each message's text, keeping messageErrorLines, messageLines,
// messageCols and messageNotices in step.
func (p *QueryPanel) setMessages(msgs []query.Message) {
	var textLines []string
	var errLines []bool
	var lineNos, cols []int
	var notices []*pgconn.Notice
	for _, m := range msgs {
		for l := range strings.SplitSeq(m.Text, "\n") {
			textLines = append(textLines, l)
			errLines = append(errLines, m.IsError)
			lineNos = append(lineNos, m.Line)
			cols = append(cols, m.Col)
			notices = append(notices, m.Notice)
		}
	}
	p.messageErrorLines = errLines
	p.messageLines = lineNos
	p.messageCols = cols
	p.messageNotices = notices
	p.messages.SetText(strings.Join(textLines, "\n"))
}

// goToMessageLine moves the editor's caret to the character the error on
// Messages line idx points at (the server's error position), and focuses
// the editor: Enter or a double-click there. Reports whether idx had a
// line to go to.
//
// The place is where the error was when the script ran: an edit since then
// can leave it pointing elsewhere, as in SSMS (gossms's rule).
func (p *QueryPanel) goToMessageLine(idx int) bool {
	if idx < 0 || idx >= len(p.messageLines) || p.messageLines[idx] <= 0 {
		return false
	}
	line, col := p.messageLines[idx], p.messageCols[idx]
	// GoToLine's column is 0; an empty range places the caret on the
	// column instead, scrolled into view and clamped to the buffer.
	p.editor.SelectRange(line-1, col, line-1, col)
	p.editor.ClearSelection()
	p.setResultsFocused(false)
	p.wentToLine = true
	p.app.setStatus(fmt.Sprintf("Line %d", line))
	return true
}
