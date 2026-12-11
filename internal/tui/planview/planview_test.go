package planview

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/explain"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/tuikittest"
)

// loadTestPlan is an analyzed plan of 12 nodes in a branching tree (a CTE,
// an InitPlan and a SubPlan beside the join's inputs): the corpus's
// pg15_subplans.json.
func loadTestPlan(t *testing.T) *explain.Plan {
	t.Helper()
	return loadPlanFile(t, "pg15_subplans.json")
}

// loadEstimatedPlan is an estimated plan of 27 nodes, whose shares are of
// cost: the corpus's pg18_labels.json.
func loadEstimatedPlan(t *testing.T) *explain.Plan {
	t.Helper()
	return loadPlanFile(t, "pg18_labels.json")
}

// loadPlanFile parses one of internal/explain's corpus plans.
func loadPlanFile(t *testing.T, name string) *explain.Plan {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "explain", "testdata", name))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	p, err := explain.Parse(data)
	if err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	return p
}

// testNode is a childless node of the given type and total cost (its own
// cost, having no children).
func testNode(id int, nodeType string, cost float64) *explain.Node {
	return &explain.Node{ID: id, PlanNode: &pgmo.PlanNode{NodeType: nodeType, TotalCost: cost}}
}

func keyRune(r rune) *tcell.EventKey {
	return tcell.NewEventKey(tcell.KeyRune, string(r), tcell.ModNone)
}

func TestNew_EmptyState(t *testing.T) {
	v := New()
	v.SetBounds(0, 0, 80, 24)
	if v.Plan() != nil {
		t.Error("Plan() should be nil before any load")
	}
	if v.HasSelection() {
		t.Error("HasSelection() should be false with no plan loaded")
	}
}

func TestSetPlanJSON_InvalidReportsError(t *testing.T) {
	v := New()
	v.SetBounds(0, 0, 80, 24)
	if err := v.SetPlanJSON([]byte("QUERY PLAN")); err == nil {
		t.Fatal("SetPlanJSON(garbage) returned nil error")
	}
	if v.Plan() != nil {
		t.Error("Plan() should stay nil after a failed SetPlanJSON")
	}
}

func TestSetPlan_InstallsAndDefaultsToPlanTab(t *testing.T) {
	v := New()
	v.SetBounds(0, 0, 80, 24)
	v.SetPlan(loadTestPlan(t))
	if v.Plan() == nil {
		t.Fatal("Plan() is nil after SetPlan")
	}
	if v.activeTab != TabPlan {
		t.Errorf("activeTab = %v, want TabPlan", v.activeTab)
	}
	// The fixture is a single-statement plan, so no statement bar.
	if v.stmtRect.H != 0 {
		t.Errorf("stmtRect.H = %d, want 0 for a single-statement plan", v.stmtRect.H)
	}
}

// A node shows as EXPLAIN's text names it — its operation on a tile and a
// tree row, what it reads beside — and search finds it by either; the plan's
// JSON and text are the document's.
func TestNodesShowTheTextFormatsNames(t *testing.T) {
	v := New()
	v.SetBounds(0, 0, 160, 40)
	v.SetPlan(loadPlanFile(t, "pg18_analyze_buffers.json"))
	for tab, names := range map[Tab][]string{
		TabPlan: {"Limit", "Finalize GroupAggregate"}, // the rest are scrolled off to the right
		TabTree: {"Finalize GroupAggregate", "Parallel Seq Scan", "Hash Join"},
	} {
		v.setActiveTab(tab)
		s := tuikittest.NewScreen(160, 40)
		v.Draw(s)
		for _, want := range names {
			if _, _, found := s.Find(want); !found {
				t.Errorf("tab %v: %q not drawn\n%s", tab, want, s.Snapshot())
			}
		}
	}
	scan := v.currentStatement().Nodes()[7]
	if got := v.treeRowText(treeRow{node: scan}); !strings.HasPrefix(got, "Parallel Seq Scan (") || !strings.HasSuffix(got, "  on orders o") {
		t.Errorf("treeRowText = %q", got)
	}
	if tileObject(scan) != "orders o" {
		t.Errorf("tileObject = %q", tileObject(scan))
	}
	for _, q := range []string{"parallel seq", "orders o", "seq scan"} {
		if !nodeMatchesQuery(scan, q) {
			t.Errorf("search does not match %q", q)
		}
	}
	if !strings.HasPrefix(v.json.Text(), "[") || !strings.HasPrefix(v.text.Text(), "Limit  (cost=") {
		t.Errorf("text tabs: %q / %q", v.json.Text()[:20], v.text.Text()[:20])
	}
}

func TestHandleKey_TabSwitching(t *testing.T) {
	v := New()
	v.SetBounds(0, 0, 80, 24)
	v.SetPlan(loadTestPlan(t))

	if !v.HandleKey(keyRune('3')) {
		t.Fatal("HandleKey('3') returned false")
	}
	if v.activeTab != TabJSON {
		t.Errorf("activeTab = %v, want TabJSON after '3'", v.activeTab)
	}
	if !v.HandleKey(keyRune('4')) || v.activeTab != TabText {
		t.Errorf("activeTab = %v, want TabText after '4'", v.activeTab)
	}
	if !v.HandleKey(keyRune('2')) {
		t.Fatal("HandleKey('2') returned false")
	}
	if v.activeTab != TabTree {
		t.Errorf("activeTab = %v, want TabTree after '2'", v.activeTab)
	}
	if !v.HandleKey(keyRune('1')) {
		t.Fatal("HandleKey('1') returned false")
	}
	if v.activeTab != TabPlan {
		t.Errorf("activeTab = %v, want TabPlan after '1'", v.activeTab)
	}
}

func TestHandleKey_UnhandledReturnsFalse(t *testing.T) {
	v := New()
	v.SetBounds(0, 0, 80, 24)
	v.SetPlan(loadTestPlan(t))
	// On the Plan tab (no text editor routing), an arbitrary
	// key must be refused so a host can route it elsewhere — see the
	// keyboard-conventions rule (tuikit widgets must return false for keys
	// they don't act on).
	if v.HandleKey(keyRune('z')) {
		t.Error("HandleKey('z') on the Plan tab returned true, want false")
	}
}

func TestJSONTab_SelectionAndCopy(t *testing.T) {
	v := New()
	v.SetBounds(0, 0, 80, 24)
	v.SetPlan(loadTestPlan(t))
	v.setActiveTab(TabJSON)
	v.SetActive(true)

	v.json.SelectAll()
	if !v.HasSelection() {
		t.Fatal("HasSelection() = false after SelectAll on the JSON tab")
	}
	text := v.SelectedText()
	if text == "" {
		t.Error("SelectedText() is empty after SelectAll")
	}
	if got := v.Cut(); got != "" {
		t.Errorf("Cut() = %q on a read-only view, want \"\" (nothing cut)", got)
	}

	// The JSON tab's own text selection must not leak into the Plan tab's
	// notion of "selection" — the Plan tab has a legitimate selection of
	// its own (the highlighted operator node), reported as that node's
	// details rather than the JSON text.
	v.setActiveTab(TabPlan)
	if !v.HasSelection() {
		t.Error("HasSelection() = false on the Plan tab with a selected operator, want true")
	}
	if planText := v.SelectedText(); planText == text || planText == "" {
		t.Errorf("SelectedText() on the Plan tab = %q, want the selected operator's details, not the JSON tab's leftover text", planText)
	}
}

func TestStatementSelector_MultiStatement(t *testing.T) {
	v := New()
	v.SetBounds(0, 0, 80, 24)
	plan := loadTestPlan(t)
	// Synthesize a second statement to exercise the multi-statement path
	// without needing a second real fixture.
	plan.Statements = append(plan.Statements, plan.Statements[0])
	v.SetPlan(plan)

	if v.stmtRect.H != 1 {
		t.Fatalf("stmtRect.H = %d, want 1 for a multi-statement plan", v.stmtRect.H)
	}
	if v.stmtIdx != 0 {
		t.Fatalf("stmtIdx = %d, want 0 right after load", v.stmtIdx)
	}
	if !v.HandleKey(keyRune(']')) {
		t.Fatal("HandleKey(']') returned false")
	}
	if v.stmtIdx != 1 {
		t.Errorf("stmtIdx = %d, want 1 after ']'", v.stmtIdx)
	}
	if !v.HandleKey(keyRune(']')) {
		t.Fatal("HandleKey(']') returned false")
	}
	if v.stmtIdx != 0 {
		t.Errorf("stmtIdx = %d, want 0 after wrapping past the last statement", v.stmtIdx)
	}
}

func TestExpandButton_ClickNoopWithoutCallback(t *testing.T) {
	v := New()
	v.SetBounds(0, 0, 80, 24)
	v.SetPlan(loadTestPlan(t))
	// With OnExpand nil there is no button: a click where it would be must
	// be a harmless tab-bar click, not a panic.
	if r := v.expandRect(); r != (core.Rect{}) {
		t.Fatalf("expandRect = %+v with OnExpand nil, want zero", r)
	}
	if v.HandleMouse(newClick(72, 0)) == false {
		t.Fatal("HandleMouse on the tab bar row returned false, want true (tab click)")
	}
}

// TestExpandButton_ClickFiresCallback checks a click on the drawn Expand
// button calls OnExpand exactly once, and a search indicator replaces it.
func TestExpandButton_ClickFiresCallback(t *testing.T) {
	v := New()
	v.SetBounds(0, 0, 80, 24)
	v.SetPlan(loadTestPlan(t))
	calls := 0
	v.OnExpand = func() { calls++ }
	r := v.expandRect()
	if r.W == 0 {
		t.Fatal("expandRect is zero with OnExpand set on an 80-column bar")
	}

	if !v.HandleMouse(newClick(r.X+2, r.Y)) {
		t.Fatal("HandleMouse on the Expand button returned false, want true")
	}
	if calls != 1 {
		t.Errorf("OnExpand called %d times, want 1", calls)
	}

	v.searchSt.active, v.searchSt.query = true, "x"
	if r := v.expandRect(); r != (core.Rect{}) {
		t.Errorf("expandRect = %+v while a search shows, want zero", r)
	}
}

func newClick(x, y int) *tcell.EventMouse {
	return tcell.NewEventMouse(x, y, tcell.Button1, tcell.ModNone)
}

// twoStatementPlanJSON is a plan of two statements (a rule's rewrite) whose
// node IDs overlap, as explain numbers them: per statement, from 0. Node 2
// exists only in the second statement, under node 1.
const twoStatementPlanJSON = `[
 {"Plan": {"Node Type": "Nested Loop", "Join Type": "Inner", "Startup Cost": 0, "Total Cost": 1, "Plan Rows": 1, "Plan Width": 4,
   "Plans": [{"Node Type": "Index Scan", "Parent Relationship": "Outer", "Index Name": "ix_date", "Relation Name": "orders",
     "Alias": "orders", "Startup Cost": 0, "Total Cost": 0.5, "Plan Rows": 1, "Plan Width": 4}]}},
 {"Plan": {"Node Type": "Sort", "Startup Cost": 0, "Total Cost": 3, "Plan Rows": 9, "Plan Width": 4,
   "Plans": [{"Node Type": "Aggregate", "Strategy": "Hashed", "Parent Relationship": "Outer", "Startup Cost": 0, "Total Cost": 2,
     "Plan Rows": 9, "Plan Width": 4,
     "Plans": [{"Node Type": "Seq Scan", "Parent Relationship": "Outer", "Relation Name": "lines", "Alias": "lines",
       "Startup Cost": 0, "Total Cost": 1, "Plan Rows": 90, "Plan Width": 4}]}]}}
]`

// TestSelectNodeSwitchesStatementAndRevealsTheOperator. SelectNode is how a host
// opens a plan at an operator, so it has to land on the right statement (NodeIds
// repeat across a batch) and show the operator in the Tree tab even when an
// ancestor is collapsed — otherwise the details pane names it and the tree
// highlights nothing.
func TestSelectNodeSwitchesStatementAndRevealsTheOperator(t *testing.T) {
	v := New()
	v.SetBounds(0, 0, 100, 30)
	if err := v.SetPlanJSON([]byte(twoStatementPlanJSON)); err != nil {
		t.Fatal(err)
	}
	if len(v.Plan().Statements) != 2 {
		t.Fatalf("fixture parsed to %d statements, want 2", len(v.Plan().Statements))
	}
	v.setActiveTab(TabTree)
	v.treeSt.collapsed[1] = true // statement 2's HashAggregate, the scan's parent

	if !v.SelectNode(1, 2) {
		t.Fatal("SelectNode(1, 2) = false, want the second statement's scan selected")
	}
	if v.stmtIdx != 1 {
		t.Errorf("stmtIdx = %d, want 1", v.stmtIdx)
	}
	if n := v.selectedNode(); n == nil || n.NodeType != "Seq Scan" {
		t.Errorf("selected %v, want the Seq Scan", n)
	}
	if v.treeSt.collapsed[1] {
		t.Error("the scan's collapsed parent was left collapsed, so the Tree tab cannot show it")
	}
	found := false
	for _, r := range v.treeSt.rows {
		found = found || r.node.ID == 2
	}
	if !found {
		t.Error("the Tree tab's rows do not contain the selected operator")
	}
}

// TestSelectNodeRefusesAnOperatorTheStatementLacks — and changes nothing, so a
// stale (statement, node) pair cannot move the view to an unrelated operator.
func TestSelectNodeRefusesAnOperatorTheStatementLacks(t *testing.T) {
	v := New()
	v.SetBounds(0, 0, 100, 30)
	if err := v.SetPlanJSON([]byte(twoStatementPlanJSON)); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ stmt, id int }{{0, 2}, {2, 0}, {-1, 0}} {
		if v.SelectNode(c.stmt, c.id) {
			t.Errorf("SelectNode(%d, %d) = true, want false", c.stmt, c.id)
		}
		if v.stmtIdx != 0 || v.selectedID != 0 {
			t.Errorf("SelectNode(%d, %d) moved the view to statement %d node %d",
				c.stmt, c.id, v.stmtIdx, v.selectedID)
		}
	}
	if New().SelectNode(0, 0) {
		t.Error("SelectNode on an empty view = true")
	}
}

// A right-click on the operators opens the host's plan menu once per press —
// a held button resends Button2 on every motion — and nowhere else: the JSON
// tab's right-click is the editor's.
func TestRightClickOnOperatorsOpensTheHostMenuOncePerPress(t *testing.T) {
	v := New()
	v.SetBounds(0, 0, 100, 30)
	v.SetPlan(loadTestPlan(t))
	var at []core.Rect
	v.OnContextMenu = func(x, y int) { at = append(at, core.Rect{X: x, Y: y}) }

	c := v.graphCanvasRect
	press := tcell.NewEventMouse(c.X+2, c.Y+1, tcell.Button2, tcell.ModNone)
	v.HandleMouse(press)
	v.HandleMouse(tcell.NewEventMouse(c.X+3, c.Y+1, tcell.Button2, tcell.ModNone)) // held, moved
	v.HandleMouse(tcell.NewEventMouse(c.X+3, c.Y+1, tcell.ButtonNone, tcell.ModNone))
	if len(at) != 1 || at[0].X != c.X+2 || at[0].Y != c.Y+1 {
		t.Fatalf("plan tab: OnContextMenu calls = %v, want one at the press", at)
	}

	v.setActiveTab(TabTree)
	v.HandleMouse(tcell.NewEventMouse(v.treePaneRect.X+1, v.treePaneRect.Y, tcell.Button2, tcell.ModNone))
	v.HandleMouse(tcell.NewEventMouse(v.treePaneRect.X+1, v.treePaneRect.Y, tcell.ButtonNone, tcell.ModNone))
	if len(at) != 2 {
		t.Fatalf("tree tab: OnContextMenu calls = %d, want 2", len(at))
	}

	v.setActiveTab(TabJSON)
	v.HandleMouse(tcell.NewEventMouse(v.contentRect.X+1, v.contentRect.Y+1, tcell.Button2, tcell.ModNone))
	if len(at) != 2 {
		t.Error("a right-click in the JSON tab opened the plan menu")
	}
}
