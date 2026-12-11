package planview

import (
	"fmt"
	"math"
	"strings"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/explain"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/theme"
)

// kv is one label and value of a details list.
type kv struct{ Key, Value string }

// detailsHeaderText builds a details header's title plus right-aligned scroll
// indicator, shared by the Tree tab's "Node Details" and the Plan tab's
// "Properties".
func detailsHeaderText(title string, w int, canUp, canDown bool) string {
	var indicator string
	switch {
	case canUp && canDown:
		indicator = "Scroll ▲▼"
	case canUp:
		indicator = "Scroll ▲"
	case canDown:
		indicator = "Scroll ▼"
	default:
		return title
	}
	pad := w - core.DisplayWidth(title) - core.DisplayWidth(indicator)
	if pad < 1 {
		return title
	}
	return title + strings.Repeat(" ", pad) + indicator
}

// drawDetailsHeader renders a details-style pane's title row.
func drawDetailsHeader(s tcell.Screen, rect core.Rect, title string, canUp, canDown bool) {
	if rect.H == 0 {
		return
	}
	hs := theme.StyleMenuBar()
	core.FillRect(s, rect, ' ', hs)
	core.DrawTextClipped(s, rect.X+1, rect.Y, rect.W-2, hs, detailsHeaderText(title, rect.W-2, canUp, canDown))
}

// scrollDetails shifts the Node Details pane's scroll offset by delta rows,
// clamped to the current selection's line count.
func (v *PlanView) scrollDetails(delta int) {
	total := len(detailLines(v.selectedNode(), v.currentStatement()))
	v.detailsPane.ScrollBy(delta, total, v.detailsContentRect.H)
}

// scrollBottomProps shifts the bottom Properties scroll by delta rows, clamped
// to its (Warnings-inclusive) row count; mirrors scrollDetails.
func (v *PlanView) scrollBottomProps(delta int) {
	total := len(nodePropsForDisplay(v.selectedNode()))
	v.propsPane.ScrollBy(delta, total, v.bottomRect.H)
}

// drawDetails renders n's aligned key/value lines in pane, shared by the Tree
// tab's right pane and the Plan tab's strip.
func drawDetails(s tcell.Screen, rect core.Rect, pane *core.LinePane, n *explain.Node, st *explain.Statement) {
	bg := theme.StylePanel()
	if n == nil {
		pane.DrawEmpty(s, rect, bg, "(no node selected)")
		return
	}
	lines := detailLines(n, st)
	pane.Draw(s, rect, bg, lines, func(i int) tcell.Style {
		if strings.HasPrefix(lines[i], "Warnings") && len(n.Warnings) > 0 {
			return warningStyle()
		}
		return bg
	})
}

// warningStyle is a Warnings row's style on the panel background.
func warningStyle() tcell.Style {
	pal := theme.Active()
	return tcell.StyleDefault.Background(pal.PanelBg).Foreground(pal.Warning)
}

// detailKVs builds n's ordered key/value pairs: what the node is, its share of
// the statement, the planner's estimate beside what it did, its own time and
// buffers, and its warnings — the figures explain derives, where the bottom
// Properties section lists the keys EXPLAIN reported.
func detailKVs(n *explain.Node, st *explain.Statement) []kv {
	var kvs []kv
	add := func(k, v string) { kvs = append(kvs, kv{k, v}) }

	add("Operation", n.DisplayOp())
	if obj := nodeObject(n); obj != "" {
		add("Object", obj)
	}
	switch {
	case n.SubplanName != "":
		add("Subplan", n.SubplanName)
	case n.ParentRelationship != "":
		add("Parent Relationship", n.ParentRelationship)
	}
	if st != nil {
		add("Cost %", fmt.Sprintf("%.1f%%", n.Cost(st.TotalCost())*100))
		if share, ok := st.TimeShare(n); ok {
			add("Time %", fmt.Sprintf("%.1f%%", share*100))
		}
	}
	add("Cost", fmt.Sprintf("%.2f..%.2f (own %.2f)", n.StartupCost, n.TotalCost, n.OwnCost()))
	add("Estimated Rows", explain.FormatCount(int64(math.Round(n.PlanRows)))+" per loop")
	switch {
	case n.Analyzed && n.ActualLoops == 0:
		add("Actual Rows", "never executed")
	case n.Analyzed:
		add("Actual Rows", fmt.Sprintf("%s (%s per loop × %d loops)",
			explain.FormatCount(n.ActualRowsTotal()), formatRows(n.ActualRows), n.ActualLoops))
		if r, ok := n.EstimateRatio(); ok {
			add("Row Estimate", estimateText(r))
		}
	}
	if n.Timed() && n.Executed() {
		add("Own Time", explain.FormatDuration(n.ExclusiveTime))
		add("Total Time", explain.FormatDuration(n.InclusiveTime))
	}
	if n.Processes > 1 {
		add("Processes", fmt.Sprintf("%d", n.Processes))
	}
	if n.NodeType == "Gather" || n.NodeType == "Gather Merge" {
		w := fmt.Sprintf("%d planned", n.WorkersPlanned)
		if n.Analyzed {
			w += fmt.Sprintf(", %d launched", n.WorkersLaunched)
		}
		add("Workers", w)
	}
	if b := buffersText(n.ExclusiveBuffers); b != "" {
		add("Own Buffers", b)
	}
	add("Width", fmt.Sprintf("%d bytes", n.PlanWidth))
	if isParallel(n) {
		add("Parallel", "Yes")
	} else {
		add("Parallel", "No")
	}
	warn := "—"
	if len(n.Warnings) > 0 {
		warn = strings.Join(n.Warnings, "; ")
	}
	add("Warnings", warn)
	return kvs
}

// formatRows writes rows per loop, an average: whole when it is one (and
// always before 18, which rounds it), else two decimals as 18 writes it.
func formatRows(r float64) string {
	if r == math.Trunc(r) {
		return explain.FormatCount(int64(r))
	}
	return fmt.Sprintf("%.2f", r)
}

// estimateText says how far the row estimate was off: "exact", or "49×
// under" / "20× over" (EstimateRatio's sense).
func estimateText(r float64) string {
	switch {
	case r == 1:
		return "exact"
	case r > 1:
		return trimFactor(r) + "× under"
	default:
		return trimFactor(1/r) + "× over"
	}
}

// trimFactor writes a factor with one decimal below ten, whole above.
func trimFactor(f float64) string {
	if f < 10 {
		return strings.TrimSuffix(fmt.Sprintf("%.1f", f), ".0")
	}
	return explain.FormatCount(int64(math.Round(f)))
}

// buffersText writes buffer counts as EXPLAIN's text does: "shared hit=3
// read=1, temp written=8", the positive counts only; "" for none.
func buffersText(b pgmo.PlanBuffers) string {
	var parts []string
	for _, g := range []struct {
		name   string
		counts [][2]any
	}{
		{"shared", [][2]any{{"hit", b.SharedHit}, {"read", b.SharedRead}, {"dirtied", b.SharedDirtied}, {"written", b.SharedWritten}}},
		{"local", [][2]any{{"hit", b.LocalHit}, {"read", b.LocalRead}, {"dirtied", b.LocalDirtied}, {"written", b.LocalWritten}}},
		{"temp", [][2]any{{"read", b.TempRead}, {"written", b.TempWritten}}},
	} {
		s := g.name
		for _, c := range g.counts {
			if v := c[1].(int64); v > 0 {
				s += fmt.Sprintf(" %s=%d", c[0], v)
			}
		}
		if s != g.name {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, ", ")
}

// detailLines renders detailKVs as "Label : Value" lines, labels padded so the
// colons align; shared by drawDetails and formatDetailsText (Copy).
func detailLines(n *explain.Node, st *explain.Statement) []string {
	if n == nil {
		return nil
	}
	kvs := detailKVs(n, st)
	width := 0
	for _, kv := range kvs {
		if w := core.DisplayWidth(kv.Key); w > width {
			width = w
		}
	}
	lines := make([]string, len(kvs))
	for i, kv := range kvs {
		lines[i] = core.PadRight(kv.Key, width) + " : " + kv.Value
	}
	return lines
}

// formatDetailsText renders detailLines as Copy-ready plain text.
func formatDetailsText(n *explain.Node, st *explain.Statement) string {
	return strings.Join(detailLines(n, st), "\n")
}

// nodePropsForDisplay returns every key EXPLAIN reported for n, in document
// order, with a "Warnings" entry first when n has any.
func nodePropsForDisplay(n *explain.Node) []kv {
	if n == nil {
		return nil
	}
	kvs := make([]kv, 0, len(n.Properties)+1)
	if len(n.Warnings) > 0 {
		kvs = append(kvs, kv{"Warnings", strings.Join(n.Warnings, "; ")})
	}
	for _, p := range n.Properties {
		kvs = append(kvs, kv{p.Key, explain.PropertyText(p.Value)})
	}
	return kvs
}

// drawProperties renders n's full ordered key list — the bottom section's
// "Properties" mode — in pane.
func drawProperties(s tcell.Screen, rect core.Rect, pane *core.LinePane, n *explain.Node) {
	bg := theme.StylePanel()
	kvs := nodePropsForDisplay(n)
	lines := make([]string, len(kvs))
	for i, kv := range kvs {
		lines[i] = kv.Key + " : " + kv.Value
	}
	pane.Draw(s, rect, bg, lines, func(i int) tcell.Style {
		if i == 0 && len(n.Warnings) > 0 {
			return warningStyle()
		}
		return bg
	})
}
