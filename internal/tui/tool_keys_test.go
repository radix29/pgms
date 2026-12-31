package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/controls"
)

// TestToolbarKeysNameTheirCommand: a key runs its command's cell by ID, so a
// row that gains or moves a cell does not hand the key to a neighbour (gossms
// 1c013d0b). Each case puts a cell in front of the row and presses the key.
func TestToolbarKeysNameTheirCommand(t *testing.T) {
	f5 := tcell.NewEventKey(tcell.KeyF5, "", tcell.ModNone)
	char := func(s string) *tcell.EventKey { return tcell.NewEventKey(tcell.KeyRune, s, tcell.ModNone) }
	check := func(t *testing.T, row *controls.ToolRow, label string, press func()) {
		t.Helper()
		i := slices.IndexFunc(row.Cells, func(c controls.ToolCell) bool { return strings.HasPrefix(c.Label, label) })
		if i < 0 {
			t.Fatalf("no %q cell", label)
		}
		fired := 0
		row.Cells[i].Action = func() { fired++ }
		row.Cells = append([]controls.ToolCell{{Label: "Decoy", Action: func() {}}}, row.Cells...)
		row.Disabled = func(int) bool { return false }
		press()
		if fired != 1 {
			t.Errorf("%q ran %d times, want 1", label, fired)
		}
	}

	for _, c := range []struct {
		key   *tcell.EventKey
		label string
	}{{f5, "Refresh"}, {char("f"), "Follow:"}, {char("d"), "Deadlocks:"}, {char("a"), "Audit:"}} {
		t.Run("log viewer "+c.label, func(t *testing.T) {
			lv := NewLogViewer(newTestApp(), nil)
			check(t, &lv.Tools, c.label, func() { lv.HandleKey(c.key) })
		})
	}
	t.Run("top queries F5", func(t *testing.T) {
		p := NewTopQueriesPanel(newTestApp(), nil, "db", false)
		check(t, &p.sel, "Refresh", func() { p.handleReportKey(f5) })
	})
	t.Run("health report F5", func(t *testing.T) {
		p := NewHealthPanel(newTestApp(), nil, "db")
		check(t, &p.Tools, "Refresh", func() { p.HandleKey(f5) })
	})
	t.Run("notifications F5", func(t *testing.T) {
		p := NewNotificationsPanel(newTestApp(), &db.ServerConn{}, "db")
		p.lostWhy = "lost"
		check(t, &p.Tools, "Reconnect", func() { p.HandleKey(f5) })
	})
	for i, label := range []string{"search_path:", "Timeout:", "Autocommit:"} {
		t.Run("query menu "+label, func(t *testing.T) {
			a, qp := newQueryApp(t)
			qp.refreshSessionLabels()
			var items []controls.MenuItem
			for _, it := range a.sessionMenuItems() {
				if it.Label != "Change Database..." {
					items = append(items, it)
				}
			}
			check(t, &qp.sessionTools, label, func() { items[i].Action() })
		})
	}
	for _, c := range []struct{ key, label string }{
		{"+", "Zoom +"}, {"-", "Zoom -"}, {"f", "Fit"}, {"1", "1:1"}, {"m", "Mode:"},
		{"b", "Bright +"}, {"B", "Bright -"}, {"c", "Contrast +"}, {"C", "Contrast -"}, {"r", "Reset"},
	} {
		t.Run("picture "+c.key, func(t *testing.T) {
			pp := newPicturePanelShell(newTestApp(), "a.png")
			check(t, &pp.tools, c.label, func() { pp.HandleKey(char(c.key)) })
		})
	}
}
