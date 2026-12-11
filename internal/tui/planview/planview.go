package planview

import (
	"context"
	"strings"

	"github.com/radix29/gokit/format"
	"github.com/radix29/pgms/internal/explain"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/controls/editor"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
	"github.com/radix29/tuikit/theme"
)

// Tab selects which visualization PlanView is currently showing.
type Tab int

const (
	TabPlan Tab = iota // graphical operator plan (default)
	TabTree            // expandable operator tree
	TabJSON            // the plan's JSON, read-only
	TabText            // the plan as EXPLAIN (FORMAT TEXT) writes it, read-only
)

var tabLabels = [...]string{"Plan", "Tree", "JSON", "Text"}

// PlanView renders a parsed EXPLAIN plan as a tabbed control: a graphical
// plan, an expandable tree, the JSON and the text. See doc.go.
type PlanView struct {
	rect        core.Rect
	tabRect     core.Rect
	stmtRect    core.Rect
	contentRect core.Rect

	plan      *explain.Plan
	err       error // set by SetPlanJSON on a parse failure
	stmtIdx   int
	activeTab Tab
	active    bool

	json *editor.Editor // backs TabJSON
	text *editor.Editor // backs TabText

	// selectedID is the selected operator's ID, shared by the Tree and Plan
	// tabs so switching keeps it highlighted. -1 = none.
	selectedID int

	// searchSt is the shared operator search state (see search.go).
	// showEstimated ('p') makes a tile's row-count line prefer the estimate
	// over the actual count.
	searchSt      searchState
	showEstimated bool

	// Tree tab (TabTree) state — see tree.go, details.go, summary.go.
	treeSt             treeState
	treeSplit          *layout.Splitter // divides the tree pane from the details pane
	treeHeaderRect     core.Rect        // statement metrics row
	treePaneRect       core.Rect
	detailsPaneRect    core.Rect // whole right-of-splitter pane (header + content)
	detailsHeaderRect  core.Rect
	detailsContentRect core.Rect
	detailsPane        core.LinePane // the details content's scroll
	bottomMode         bottomMode    // hidden / properties / summary — cycled by 'o'
	bottomFocused      bool          // Tab-toggled; keyboard focus on the operator summary table rather than the tree — meaningful only in the Tree tab's bottomSummary mode (the Plan tab has no summary table)
	bottomHeaderRect   core.Rect
	bottomRect         core.Rect
	propsPane          core.LinePane // the bottom Properties section's own scroll
	summarySt          summaryState

	// Plan tab (TabPlan) state — see graph.go, graph_layout.go. The detail strip
	// (open initially; Enter toggles graphSt.detailOpen) is a draggable graphSplit
	// below the canvas, default 70/30, showing "Properties" (detailLines for the
	// selected node). The Operator Summary is Tree-tab-only.
	graphSt              graphState
	graphSplit           *layout.Splitter // divides the canvas from the Properties strip
	graphCanvasRect      core.Rect
	graphPropsHeaderRect core.Rect
	graphPropsRect       core.Rect
	graphPropsPane       core.LinePane

	// OnExpand, when set, shows a "[ Expand ]" button in the tab bar and is
	// called on click (the host decides what it opens). Hidden while nil.
	OnExpand func()
	// OnStatus, when set, is called with a one-line status message on
	// notable actions (statement switch, tab switch, ...).
	OnStatus func(msg string)
	// OnCopyRequest, when set, receives clipboard-ready text from the summary's
	// "Copy" menu item and is what makes that item appear (see
	// controls.DataGrid.OnCopyRequest).
	OnCopyRequest func(text string)
	// OnContextMenu, when set, is called with the pointer's screen position on
	// a right-click in the Plan tab's canvas or the Tree tab's operator pane —
	// the host's plan menu. Elsewhere a right-click keeps its own meaning: the
	// operator summary's cell menu, the text editors'.
	OnContextMenu func(x, y int)
	// OnTextContextMenu, when set, is called with the pointer's screen position
	// on a right-click in the JSON or Text tab's text: the host's Copy /
	// Select All menu, acting on this view as its clipboard target.
	OnTextContextMenu func(x, y int)

	// drag owns a Button1 press from the press to its release: every held
	// resend goes back to the zone that claimed the press (planZone,
	// routeDrag), never hit-tested again. Without it a twitching click on the
	// tab bar re-fired OnExpand per motion event, and a drag from a tile or
	// tree row grabbed a scrollbar it crossed.
	drag core.Gesture[planZone]

	// mouseDragging latches a right-button press on the operators, which
	// resends Button2 on every motion while held, so the host's menu opens once
	// per press (drag arms on Button1 only).
	mouseDragging bool
}

// New creates an empty PlanView. Call SetPlanJSON or SetPlan to load a plan.
func New() *PlanView {
	v := new(PlanView{activeTab: TabPlan, selectedID: -1})
	v.json = editor.NewEditor(editor.JSONHighlighter(theme.Active()))
	v.text = editor.NewEditor(nil)
	for _, e := range []*editor.Editor{v.json, v.text} {
		e.SetReadOnly(true)
		e.OnRightClick = func(x, y int) {
			if v.OnTextContextMenu != nil {
				v.OnTextContextMenu(x, y)
			}
		}
	}
	v.treeSplit = layout.NewSplitter(layout.SplitterVertical, 0.55) // tree gets more room than the details pane
	v.treeSplit.SetLimits(0.1, 0.8)
	v.treeSt.collapsed = make(map[int]bool)
	v.summarySt.grid = controls.NewDataGrid()
	// A cell cursor, as every read-only grid: it enables per-cell selection,
	// the right-click / Ctrl+Space menu and "Show Value" (the Status column's
	// full warning text gets clipped). Copy goes through OnCopyRequest.
	v.summarySt.grid.SetCellCursor(true)
	v.graphSplit = layout.NewStackSplitter("")
	v.graphSplit.SetRatio(0.7)  // the graph gets more room than the Properties strip
	v.graphSt.detailOpen = true // Properties strip visible from the start
	return v
}

// SetPlanJSON parses an EXPLAIN (FORMAT JSON) document and installs it as the
// displayed plan. On a parse error, the error is kept and rendered inline
// instead of the plan.
func (v *PlanView) SetPlanJSON(data []byte) error {
	plan, err := explain.Parse(data)
	if err != nil {
		v.plan = nil
		v.err = err
		v.layout()
		return err
	}
	v.installPlan(plan)
	return nil
}

// SetPlan installs an already-parsed plan (e.g. "[ Expand ]" hands the same
// *explain.Plan to a new PlanView).
func (v *PlanView) SetPlan(p *explain.Plan) {
	v.installPlan(p)
}

func (v *PlanView) installPlan(p *explain.Plan) {
	v.plan = p
	v.err = nil
	v.stmtIdx = 0
	v.activeTab = TabPlan
	v.json.SetText(indentJSON(p.JSON))
	v.text.SetText(strings.TrimSuffix(p.Text(), "\n"))
	v.bottomMode = bottomHidden
	v.treeSt.collapsed = make(map[int]bool)
	// searchSt.matches holds node IDs, assigned per statement from 0, so they
	// collide with unrelated operators in a different plan (a re-run, an
	// estimated/actual toggle, a host reusing this *PlanView). Without this
	// reset, n/N after a swap jumps to whatever now owns the stale ID.
	v.searchSt = searchState{}
	v.selectFirstNode()
	v.layout()
	v.syncFocus()
}

// indentJSON lays out a document written on one line (auto_explain's, a
// client's compact output) as EXPLAIN writes it, one key a line; one already
// laid out, or one the formatter refuses, is shown as it is.
func indentJSON(src string) string {
	if strings.Count(src, "\n") > 1 {
		return src
	}
	out, err := format.JSON(context.Background(), src, format.Options{IndentWidth: 2})
	if err != nil {
		return src
	}
	return out
}

// Plan returns the currently displayed plan, or nil.
func (v *PlanView) Plan() *explain.Plan { return v.plan }

// currentStatement returns the selected statement, or nil if no plan is loaded.
func (v *PlanView) currentStatement() *explain.Statement {
	if v.plan == nil || v.stmtIdx < 0 || v.stmtIdx >= len(v.plan.Statements) {
		return nil
	}
	return v.plan.Statements[v.stmtIdx]
}

// selectedNode resolves selectedID against the statement's tree, or nil if
// none or it no longer exists (e.g. after changing statement).
func (v *PlanView) selectedNode() *explain.Node {
	st := v.currentStatement()
	if st == nil || v.selectedID < 0 {
		return nil
	}
	return nodeByID(st.Root, v.selectedID)
}

// selectFirstNode selects the statement's root (or clears the selection if no
// plan tree) and rebuilds dependent tab state, on load and statement switch.
func (v *PlanView) selectFirstNode() {
	st := v.currentStatement()
	if st != nil && st.Root != nil {
		v.selectedID = st.Root.ID
	} else {
		v.selectedID = -1
	}
	v.rebuildTreeRows()
	v.rebuildSummaryRows()
	v.rebuildGraphLayout()
	v.propsPane.Scroll = 0
	v.detailsPane.Scroll = 0
	v.graphPropsPane.Scroll = 0
}

// nodeByID returns the node with the given ID in root's subtree, or nil.
func nodeByID(root *explain.Node, id int) *explain.Node {
	if root == nil {
		return nil
	}
	if root.ID == id {
		return root
	}
	for _, c := range root.Children {
		if n := nodeByID(c, id); n != nil {
			return n
		}
	}
	return nil
}

// SelectNode shows statement stmt (an index into Plan().Statements) and selects
// its node id, expanding any collapsed ancestor so the Tree tab shows it (how a
// host opens a plan "at" a node). Both are needed because node IDs are
// numbered per statement. It reports false, changing nothing, when the
// statement or node doesn't exist.
func (v *PlanView) SelectNode(stmt, id int) bool {
	if v.plan == nil || stmt < 0 || stmt >= len(v.plan.Statements) ||
		nodeByID(v.plan.Statements[stmt].Root, id) == nil {
		return false
	}
	if stmt != v.stmtIdx {
		v.stmtIdx = stmt
		v.selectFirstNode()
		v.layout()
	}
	v.revealAndSelect(id)
	return true
}

// SelectedOperator returns the statement on screen and the node selected in
// it — what SelectNode sets — with id -1 when the statement has no node.
func (v *PlanView) SelectedOperator() (stmt, id int) { return v.stmtIdx, v.selectedID }

// selectNode changes the selected node and syncs dependent tab state (tree
// and properties scroll).
func (v *PlanView) selectNode(id int) {
	if v.selectedID == id {
		return
	}
	v.selectedID = id
	v.propsPane.Scroll = 0
	v.detailsPane.Scroll = 0
	v.graphPropsPane.Scroll = 0
	v.ensureTreeRowVisible()
	v.ensureTileVisible(id)
}

// SetBounds positions the control and lays out its tab/statement bars and
// content area.
func (v *PlanView) SetBounds(x, y, w, h int) {
	v.rect = core.Rect{X: x, Y: y, W: w, H: h}
	v.layout()
}

// layout recomputes tabRect/stmtRect/contentRect from rect and the plan (the
// statement bar exists only for multi-statement plans), then re-bounds the
// text editors.
func (v *PlanView) layout() {
	y := v.rect.Y
	v.tabRect = core.Rect{X: v.rect.X, Y: y, W: v.rect.W, H: 1}
	y++
	if v.plan != nil && len(v.plan.Statements) > 1 {
		v.stmtRect = core.Rect{X: v.rect.X, Y: y, W: v.rect.W, H: 1}
		y++
	} else {
		v.stmtRect = core.Rect{}
	}
	h := max(v.rect.Bottom()-y, 0)
	v.contentRect = core.Rect{X: v.rect.X, Y: y, W: v.rect.W, H: h}
	for _, e := range []*editor.Editor{v.json, v.text} {
		e.SetBounds(v.contentRect.X, v.contentRect.Y, v.contentRect.W, v.contentRect.H)
	}
	v.layoutTree()
	v.layoutGraphTab()
	// installPlan calls selectFirstNode before layout(), which can't scroll into
	// view yet: SetPlanJSON/SetPlan usually precede the host's first SetBounds, so
	// graphCanvasRect/treePaneRect are still zero. The first real rect re-applies
	// "scroll the selection into view"; a no-op on later resizes while visible.
	v.ensureTreeRowVisible()
	v.ensureTileVisible(v.selectedID)
}

// SetActive marks the control focused; a text tab's cursor shows only when
// focused and that tab is active.
func (v *PlanView) SetActive(active bool) {
	v.active = active
	v.syncFocus()
}

func (v *PlanView) syncFocus() {
	v.json.Focus(v.active && v.activeTab == TabJSON)
	v.text.Focus(v.active && v.activeTab == TabText)
}

// textEditor returns the editor behind the active tab, nil on the Plan and
// Tree tabs.
func (v *PlanView) textEditor() *editor.Editor {
	switch v.activeTab {
	case TabJSON:
		return v.json
	case TabText:
		return v.text
	}
	return nil
}

// setActiveTab switches tabs, if t differs from the current one.
func (v *PlanView) setActiveTab(t Tab) {
	if v.activeTab == t {
		return
	}
	v.activeTab = t
	v.syncFocus()
	if v.OnStatus != nil {
		v.OnStatus(tabLabels[t] + " view selected")
	}
}

// stepStatement moves the statement selector by delta, wrapping around.
// A no-op for a plan with fewer than two statements.
func (v *PlanView) stepStatement(delta int) {
	if v.plan == nil || len(v.plan.Statements) < 2 {
		return
	}
	n := len(v.plan.Statements)
	v.stmtIdx = ((v.stmtIdx+delta)%n + n) % n
	v.selectFirstNode()
	// layout's ensure* tail: selectFirstNode alone can leave the new root
	// scrolled out of view, since an unbalanced tree's root tile isn't
	// necessarily near (0,0) and a rebuild that still fits the pane doesn't
	// reset scroll.
	v.layout()
}

// statementCostPct returns statement i's percentage of the plan's total
// estimated cost, 0 if that total is zero.
func (v *PlanView) statementCostPct(i int) float64 {
	var total float64
	for _, st := range v.plan.Statements {
		total += st.TotalCost()
	}
	if total <= 0 {
		return 0
	}
	return v.plan.Statements[i].TotalCost() / total * 100
}
