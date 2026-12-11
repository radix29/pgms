package planview

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/explain"
)

func TestDetailLines_AlignedAndCurated(t *testing.T) {
	v := newTreeTabView(t)
	lines := detailLines(v.selectedNode(), v.currentStatement())
	if len(lines) == 0 {
		t.Fatal("detailLines returned nothing for the selected root")
	}

	col := strings.Index(lines[0], " : ")
	if col < 0 {
		t.Fatalf("line %q has no \" : \" separator", lines[0])
	}
	for _, l := range lines {
		if i := strings.Index(l, " : "); i != col {
			t.Errorf("line %q separator at column %d, want %d (labels must line up)", l, i, col)
		}
	}

	joined := strings.Join(lines, "\n")
	for _, want := range []string{"Operation", "Estimated Rows", "Actual Rows", "Own Time", "Warnings"} {
		if !strings.Contains(joined, want) {
			t.Errorf("detailLines missing expected label %q; got:\n%s", want, joined)
		}
	}
}

// TestDetailKVs_IncludesCostPercent checks Cost %, and Time % on a timed
// plan, appear in the shared Properties field list for both tabs.
func TestDetailKVs_IncludesCostPercent(t *testing.T) {
	v := newTreeTabView(t)
	lines := detailLines(v.selectedNode(), v.currentStatement())
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "Cost %") || !strings.Contains(joined, "Time %") {
		t.Errorf("detailLines missing \"Cost %%\" or \"Time %%\"; got:\n%s", joined)
	}
}

func TestDetailLines_NilNode(t *testing.T) {
	if lines := detailLines(nil, nil); lines != nil {
		t.Errorf("detailLines(nil) = %v, want nil", lines)
	}
}

func TestDetailsPane_WheelScrolls(t *testing.T) {
	v := newTreeTabView(t)
	v.SetBounds(0, 0, 120, 8) // short enough that the details pane can't fit every line

	total := len(detailLines(v.selectedNode(), v.currentStatement()))
	if total <= v.detailsContentRect.H {
		t.Fatalf("detail lines (%d) fit entirely in the pane (%d rows) — test needs an overflow to be meaningful", total, v.detailsContentRect.H)
	}

	mx, my := v.detailsPaneRect.X+1, v.detailsPaneRect.Y+1
	if !v.HandleMouse(tcell.NewEventMouse(mx, my, tcell.WheelDown, tcell.ModNone)) {
		t.Fatal("HandleMouse(WheelDown) over the details pane returned false")
	}
	if v.detailsPane.Scroll != 1 {
		t.Errorf("detailsPane.Scroll = %d after WheelDown, want 1", v.detailsPane.Scroll)
	}
	if !v.HandleMouse(tcell.NewEventMouse(mx, my, tcell.WheelUp, tcell.ModNone)) {
		t.Fatal("HandleMouse(WheelUp) over the details pane returned false")
	}
	if v.detailsPane.Scroll != 0 {
		t.Errorf("detailsPane.Scroll = %d after WheelUp, want back to 0", v.detailsPane.Scroll)
	}
}

// TestNodePropsForDisplay_PrependsWarnings checks the bottom Properties
// section's own row list — n.Properties, the keys EXPLAIN reported, which
// never hold explain's derived Warnings — surfaces a node's warning text as
// its first row.
func TestNodePropsForDisplay_PrependsWarnings(t *testing.T) {
	v := newTreeTabView(t)
	n := v.currentStatement().Nodes()[5]
	n.Warnings = []string{"Test Warning"}

	kvs := nodePropsForDisplay(n)
	if len(kvs) != len(n.Properties)+1 {
		t.Fatalf("nodePropsForDisplay returned %d rows, want len(Properties)+1 = %d", len(kvs), len(n.Properties)+1)
	}
	if kvs[0].Key != "Warnings" || kvs[0].Value != "Test Warning" {
		t.Errorf("nodePropsForDisplay[0] = %+v, want {Warnings Test Warning}", kvs[0])
	}
}

// TestNodePropsForDisplay_NoWarningsIsJustProps checks a warning-free node
// gets one row per key, no synthetic row.
func TestNodePropsForDisplay_NoWarningsIsJustProps(t *testing.T) {
	v := newTreeTabView(t)
	n := v.currentStatement().Nodes()[5]
	n.Warnings = nil

	kvs := nodePropsForDisplay(n)
	if len(kvs) != len(n.Properties) {
		t.Fatalf("nodePropsForDisplay returned %d rows, want len(Properties) = %d", len(kvs), len(n.Properties))
	}
	for _, kv := range kvs {
		if kv.Key == "Warnings" {
			t.Errorf("nodePropsForDisplay includes a Warnings row for a node with none: %+v", kvs)
		}
	}
}

func TestNodePropsForDisplay_NilNode(t *testing.T) {
	if kvs := nodePropsForDisplay(nil); kvs != nil {
		t.Errorf("nodePropsForDisplay(nil) = %v, want nil", kvs)
	}
}

// TestBottomProperties_WheelScrolls checks the bottom Properties section's
// scroll offset is actually reachable: without a wheel handler driving
// propsPane.Scroll, any node with more attributes than the fixed-height
// bottom section is unreachable past the last visible row.
func TestBottomProperties_WheelScrolls(t *testing.T) {
	v := newTreeTabView(t)
	v.cycleBottomMode() // bottomHidden -> bottomProperties
	if v.bottomMode != bottomProperties {
		t.Fatalf("bottomMode = %v, want bottomProperties", v.bottomMode)
	}
	n := v.currentStatement().Nodes()[5]
	n.Warnings = []string{"Test Warning"}
	v.selectNode(n.ID)

	total := len(nodePropsForDisplay(v.selectedNode()))
	if total <= v.bottomRect.H {
		t.Fatalf("node has %d display rows, bottom section fits %d — test needs an overflow to be meaningful", total, v.bottomRect.H)
	}

	mx, my := v.bottomRect.X+1, v.bottomRect.Y+1
	if !v.HandleMouse(tcell.NewEventMouse(mx, my, tcell.WheelDown, tcell.ModNone)) {
		t.Fatal("HandleMouse(WheelDown) over the bottom Properties section returned false")
	}
	if v.propsPane.Scroll != 1 {
		t.Errorf("propsPane.Scroll = %d after WheelDown, want 1", v.propsPane.Scroll)
	}
	if !v.HandleMouse(tcell.NewEventMouse(mx, my, tcell.WheelUp, tcell.ModNone)) {
		t.Fatal("HandleMouse(WheelUp) over the bottom Properties section returned false")
	}
	if v.propsPane.Scroll != 0 {
		t.Errorf("propsPane.Scroll = %d after WheelUp, want back to 0", v.propsPane.Scroll)
	}
}

func TestDetailsHeaderText_ShowsScrollIndicatorOnlyWhenNeeded(t *testing.T) {
	if got := detailsHeaderText("Node Details", 40, false, false); got != "Node Details" {
		t.Errorf("detailsHeaderText(no overflow) = %q, want plain title", got)
	}
	if got := detailsHeaderText("Node Details", 40, false, true); !strings.Contains(got, "▼") {
		t.Errorf("detailsHeaderText(canDown) = %q, want a ▼ indicator", got)
	}
	if got := detailsHeaderText("Node Details", 40, true, false); !strings.Contains(got, "▲") {
		t.Errorf("detailsHeaderText(canUp) = %q, want a ▲ indicator", got)
	}
	if got := detailsHeaderText("Properties", 40, true, true); !strings.HasPrefix(got, "Properties") {
		t.Errorf("detailsHeaderText(custom title) = %q, want it to start with the given title", got)
	}
}

// The details read what explain derived, in words: the row estimate's
// error, own buffers, and nothing that needs ANALYZE on an estimated plan.
func TestDetailKVs_Figures(t *testing.T) {
	// Labels are padded to the longest, which varies by node: compared with
	// the padding collapsed.
	text := func(n *explain.Node, st *explain.Statement) string {
		lines := detailLines(n, st)
		for i, l := range lines {
			lines[i] = strings.Join(strings.Fields(l), " ")
		}
		return strings.Join(lines, "\n")
	}
	st := loadPlanFile(t, "pg15_nested_loop.json").Statements[0]
	joined := text(st.Root, st)
	for _, want := range []string{"Row Estimate : 49× under", "Actual Rows : 7,350 (7,350 per loop × 1 loops)"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q:\n%s", want, joined)
		}
	}
	buf := loadPlanFile(t, "pg18_analyze_buffers.json").Statements[0]
	scan := buf.Nodes()[7]
	if joined := text(scan, buf); !strings.Contains(joined, "Own Buffers : shared hit=3093") ||
		!strings.Contains(joined, "Processes : 3") || !strings.Contains(joined, "Parallel : Yes") {
		t.Errorf("parallel scan:\n%s", joined)
	}
	est := loadEstimatedPlan(t).Statements[0]
	joined = text(est.Root, est)
	for _, absent := range []string{"Actual Rows", "Own Time", "Time %", "Row Estimate"} {
		if strings.Contains(joined, absent) {
			t.Errorf("estimated plan shows %q:\n%s", absent, joined)
		}
	}
	if got := estimateText(0.05); got != "20× over" {
		t.Errorf("estimateText(0.05) = %q", got)
	}
	if got := estimateText(1.25); got != "1.2× under" {
		t.Errorf("estimateText(1.25) = %q", got)
	}
}
