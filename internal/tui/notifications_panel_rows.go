package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/radix29/gokit/export"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/tuikit/core"
)

// notifications_panel_rows.go is what the Notifications panel shows of what
// arrived: the inbox between the session's goroutine and the UI's, the grid,
// the filter, the summary line, the details pane and an export's table.

// notifyInbox holds what arrived until the UI goroutine takes it, the newest
// notifyKeep of it: a popup left open must not let it grow without end.
type notifyInbox struct {
	mu    sync.Mutex
	items []*notification
	lost  int
	asked bool // the UI goroutine has been asked to take it
}

// put adds n and reports whether the UI goroutine is still to be asked.
func (b *notifyInbox) put(n *notification) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.items) >= 2*notifyKeep { // cut by halves, not one by one
		b.lost += len(b.items) - notifyKeep
		b.items = slices.Clone(b.items[len(b.items)-notifyKeep:])
	}
	b.items = append(b.items, n)
	ask := !b.asked
	b.asked = true
	return ask
}

// take empties it: what arrived, oldest first, and how much it had let go.
func (b *notifyInbox) take() ([]*notification, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	items, lost := b.items, b.lost
	b.items, b.lost, b.asked = nil, 0, false
	return items, lost
}

const notifyColPayload = "Payload"

var notifyColumns = []string{"Received ▼", "Channel", "PID", notifyColPayload}

func (n *notification) cells() []string {
	return []string{n.at.Format(logTimeLayout), n.channel, n.process(), flattenLogText(n.payload)}
}

func (n *notification) process() string { return strconv.FormatUint(uint64(n.pid), 10) }

func (p *NotificationsPanel) gridRows() [][]string {
	rows := make([][]string, len(p.shown))
	for i, n := range p.shown {
		rows[i] = n.cells()
	}
	return rows
}

// filterShown narrows items to shown: a case-insensitive substring of the
// channel, the payload or the PID.
func (p *NotificationsPanel) filterShown() {
	p.Details.Invalidate()
	needle := strings.ToLower(strings.TrimSpace(p.filter.Value()))
	p.shown = nil
	for _, n := range p.items {
		if needle == "" || strings.Contains(strings.ToLower(n.channel), needle) ||
			strings.Contains(strings.ToLower(n.payload), needle) || strings.Contains(n.process(), needle) {
			p.shown = append(p.shown, n)
		}
	}
}

// applyFilter rebuilds the grid, the cursor back on the first row.
func (p *NotificationsPanel) applyFilter() {
	p.filterShown()
	p.Grid.SetData(notifyColumns, p.gridRows())
	p.Details.Scroll = 0
	p.showSummary()
}

// refreshShown is applyFilter for new arrivals: the cursor stays on its row
// or, on the newest, on the newest.
func (p *NotificationsPanel) refreshShown() {
	was := p.selected()
	if p.Grid.SelectedRow() == 0 {
		was = nil
	}
	p.filterShown()
	row := 0
	if was != nil {
		row = max(slices.Index(p.shown, was), 0)
	}
	resetGrid(p.Grid, notifyColumns, p.gridRows(), row)
	if row == 0 {
		p.Details.Scroll = 0
	}
	p.showSummary()
}

// showSummary writes the summary, unless a change under way has the line.
func (p *NotificationsPanel) showSummary() {
	if !p.busy {
		p.setStatus(p.summary())
	}
}

// summary is the status line: the channels, or why none is listened to, and
// how much arrived.
func (p *NotificationsPanel) summary() string {
	var s string
	switch {
	case p.lostWhy != "":
		s = p.lostWhy
	case len(p.channels) == 0:
		s = "Listening to nothing: Listen... adds a channel"
	default:
		s = "Listening to " + channelList(p.channels)
	}
	if len(p.items) == 0 {
		return s
	}
	if len(p.shown) == len(p.items) {
		s += fmt.Sprintf(" — %d received", len(p.items))
	} else {
		s += fmt.Sprintf(" — %d of %d match the filter", len(p.shown), len(p.items))
	}
	if p.dropped > 0 {
		s += fmt.Sprintf(" — the oldest %d dropped", p.dropped)
	}
	return s
}

// selected is the grid's row, nil for none.
func (p *NotificationsPanel) selected() *notification {
	if i := p.Grid.SelectedRow(); i >= 0 && i < len(p.shown) {
		return p.shown[i]
	}
	return nil
}

// detailLines renders one notification, a JSON payload laid out.
func (p *NotificationsPanel) detailLines(n *notification, w int) []string {
	if n == nil || w < 3 {
		return nil
	}
	lines := []string{
		"Received  " + n.at.Format(logTimeZoneLayout),
		"Channel   " + n.channel,
		"Process   " + n.process(),
	}
	if n.payload == "" {
		return append(lines, "Payload   (none)")
	}
	text := n.payload
	if classifyCellValue(text) == cellJSON {
		text = prettyJSON(text, p.app.cfg.IndentWidth)
	}
	lines = append(lines, fmt.Sprintf("Payload   %d bytes", len(n.payload)))
	for _, para := range splitLogLines(text) {
		// WrapText drops the indent a JSON layout is.
		body := strings.TrimLeft(para, " ")
		indent := "  " + para[:min(len(para)-len(body), w/2)]
		for _, line := range core.WrapText(body, max(w-len(indent), 1)) {
			lines = append(lines, indent+line)
		}
	}
	return lines
}

// showValue is the grid's Show Value: a payload that is a document opens
// whole, as a tree (openValueTree); any other cell is the grid's popup's, but for a payload
// the cell shows on one line.
func (p *NotificationsPanel) showValue(_ int, column, _ string) bool {
	n := p.selected()
	return n != nil && column == notifyColPayload && p.app.openCellValuePanel(query.KindText, column, n.payload)
}

// notifyTable is an export: the rows shown, payloads whole.
type notifyTable []*notification

func (t notifyTable) Len() int { return len(t) }
func (t notifyTable) Row(i int) []string {
	n := t[i]
	return []string{n.at.Format("2006-01-02 15:04:05.000Z07:00"), n.channel, n.process(), n.payload}
}
func (t notifyTable) IsNull(int, int) bool { return false } // a NOTIFY without a payload sends an empty one

var _ export.Table = notifyTable(nil)

var notifyExportColumns = []string{"received", "channel", "pid", "payload"}
