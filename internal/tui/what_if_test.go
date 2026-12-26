package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/tuikit/controls"
)

const whatIfBefore = `[{"Query Text": "SELECT * FROM app.orders o WHERE status = 'x' AND placed > 1",
  "Plan": {"Node Type": "Seq Scan", "Relation Name": "orders", "Alias": "o", "Filter": "((placed > 1) AND (status = 'x'::text))",
    "Startup Cost": 0, "Total Cost": 200, "Plan Rows": 1, "Plan Width": 4}}]`

const whatIfAfter = `[{"Query Text": "SELECT * FROM app.orders o WHERE status = 'x' AND placed > 1",
  "Plan": {"Node Type": "Index Scan", "Index Name": "<13602>btree_orders_status", "Relation Name": "orders", "Alias": "o",
    "Startup Cost": 0, "Total Cost": 8, "Plan Rows": 1, "Plan Width": 4}}]`

func whatIfOutcome() *query.WhatIfResult {
	return &query.WhatIfResult{
		Result: &query.Result{PlanJSON: []byte(whatIfAfter)}, Before: []byte(whatIfBefore),
		Indexes: []query.WhatIfIndex{
			{Text: "CREATE INDEX ON app.orders (status)", Names: []string{"<13602>btree_orders_status"}, Size: 2 << 20},
			{Text: "CREATE INDEX ON app.parts (id)", Names: []string{"<13603>btree_parts_id"}, Size: -1, Partitioned: true},
			{Text: "app.old", Names: []string{"old"}, Size: -1, Hidden: true},
		},
	}
}

func menuActions(items []controls.MenuItem) (out []string) {
	for _, it := range items {
		if !it.Divider {
			out = append(out, it.Label)
		}
	}
	return out
}

// A finished run leaves the plan as it is in the window and opens the
// comparison, whose first rows say what the indexes did.
func TestWhatIfComparison(t *testing.T) {
	a := newFrameApp(140, 40)
	qp := a.openQueryWithText(nil, "", "SELECT 1")
	qp.setWhatIf(whatIfOutcome(), false)
	if !qp.planTabActive() || qp.planView.Plan().Statements[0].TotalCost() != 200 {
		t.Fatal("the window does not hold the plan as it is")
	}
	cp, ok := a.panels.ActivePanel().(*PlanComparePanel)
	if !ok {
		t.Fatalf("active panel %T", a.panels.ActivePanel())
	}
	want := [][]string{
		{"Estimated cost change", "", "-96.0%", "◆"},
		{"What-if app.orders (status)", "-", "used, about 2.0 MB", "◆"},
		{"What-if app.parts (id)", "-", "not used, partitioned: no size estimate", ""},
		{"Hidden app.old", "not used", "hidden", ""},
	}
	got := cp.whatIf.rows(cp.planA.Statements[0], cp.planB.Statements[0])
	if !slices.EqualFunc(got, want, slices.Equal[[]string]) {
		t.Errorf("rows %q", got)
	}
	if a.statusText != "Estimated cost 200.00 → 8.00 (-96.0%) — 1 of 2 what-if index(es) used" {
		t.Errorf("status %q", a.statusText)
	}

	// The script of an index, CONCURRENTLY withheld on a partitioned table.
	cp.props.SetSelectedRow(0)
	if cp.whatIfMenuItems() != nil {
		t.Error("the cost row offers a script")
	}
	cp.props.SetSelectedRow(3)
	if cp.whatIfMenuItems() != nil {
		t.Error("a hidden index offers a script")
	}
	cp.props.SetSelectedRow(2)
	if items := cp.whatIfMenuItems(); len(items) != 2 || items[1].Enabled() {
		t.Error("CONCURRENTLY offered on a partitioned table")
	}
	cp.props.SetSelectedRow(1)
	items := cp.whatIfMenuItems()
	if !items[1].Enabled() {
		t.Fatal("CONCURRENTLY withheld")
	}
	items[1].Action()
	if got := a.panels.ActivePanel().(*QueryPanel).editor.Text(); got != "CREATE INDEX CONCURRENTLY ON app.orders (status);\n" {
		t.Errorf("script %q", got)
	}
}

// The comparison does not take the workspace from a user who has gone on.
func TestWhatIfComparisonInTheBackground(t *testing.T) {
	a := newFrameApp(140, 40)
	qp := a.openQueryWithText(nil, "", "SELECT 1")
	other := a.openQueryWithText(nil, "", "SELECT 2")
	open := a.panels.Count()
	qp.setWhatIf(whatIfOutcome(), false)
	if a.panels.ActivePanel() != other || a.panels.Count() != open+1 {
		t.Errorf("active %q of %d", a.panels.ActivePanel().Title(), a.panels.Count())
	}
}

// Without the extension the run's Messages say so and its script is offered,
// never run; a server that has no such extension gets no script.
func TestWhatIfWithoutHypoPG(t *testing.T) {
	for state, script := range map[query.HypoPGState]string{
		query.HypoPGMissing: "CREATE EXTENSION hypopg;", query.HypoPGOld: "ALTER EXTENSION hypopg UPDATE;", query.HypoPGUnavailable: "",
	} {
		a := newFrameApp(120, 40)
		qp := a.openQueryWithText(nil, "", "SELECT 1")
		open := a.panels.Count()
		res := &query.Result{Messages: []query.Message{{Text: "needs hypopg", IsError: true}}}
		qp.setWhatIf(&query.WhatIfResult{Result: res, HypoPG: state}, false)
		if !qp.onMessagesTab() || a.panels.Count() != open {
			t.Fatalf("%v: not on Messages", state)
		}
		if a.confirmDialog().Visible() != (script != "") {
			t.Fatalf("%v: prompt %v", state, a.confirmDialog().Visible())
		}
		if script == "" {
			continue
		}
		a.confirmDialog().HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
		if got := a.panels.ActivePanel().(*QueryPanel).editor.Text(); !strings.Contains(got, script) {
			t.Errorf("%v: script %q", state, got)
		}
	}
}

// The plan menu drafts an index from the selected scan, in the schema its
// statement names, and hides the index a node reads.
func TestWhatIfMenuItems(t *testing.T) {
	a := newFrameApp(120, 40)
	qp := a.openQueryWithText(nil, "", "")
	qp.setEstimatedPlan(&query.Result{PlanJSON: []byte(whatIfBefore)}, false)
	qp.planView.SelectNode(0, 0)
	items := qp.whatIfMenuItems()
	if got := menuActions(items); !slices.Equal(got, []string{"What-If Index on orders...", "Hide Index...", "Suggest Indexes"}) || items[3].Enabled != nil || items[1].Enabled != nil || items[2].Enabled() {
		t.Fatalf("items %q", got)
	}
	st, n := qp.selectedPlanNode()
	if got := draftIndex(st.QueryText, n); got != "CREATE INDEX ON app.orders (status, placed);" {
		t.Errorf("draft %q", got)
	}
	qp.setEstimatedPlan(&query.Result{PlanJSON: []byte(strings.ReplaceAll(whatIfAfter, "<13602>btree_orders_status", "Old"))}, false)
	qp.planView.SelectNode(0, 0)
	if got := menuActions(qp.whatIfMenuItems()); got[1] != "Hide Index Old..." {
		t.Errorf("items %q", got)
	}
	st, n = qp.selectedPlanNode()
	if got := qualifyLike(st.QueryText, n, n.IndexName); got != `app."Old"` {
		t.Errorf("hide %q", got)
	}
	// Two schemas with a table of the name: neither is guessed.
	if got := qualifyLike("SELECT * FROM a.orders, b.orders", n, "i"); got != "i" {
		t.Errorf("ambiguous: %q", got)
	}
}

func TestWhatIfDialog(t *testing.T) {
	a := newFrameApp(80, 24)
	qp := a.openQueryWithText(nil, "", "SELECT 1")
	d := a.whatIfDialog()
	var got query.WhatIf
	accepted := 0
	accept := func(_ whatIfDraft, w query.WhatIf) { got = w; accepted++ }
	d.ShowWhatIf(qp, "Plans the script.", whatIfDraft{}, accept)
	a.draw()
	d.pressButton(0)
	if !d.Visible() || !strings.Contains(d.hint.Text(), "Give an index to try") {
		t.Errorf("empty: %q", d.hint.Text())
	}
	d.create.SetText("DROP TABLE t")
	d.pressButton(0)
	if !d.Visible() || !strings.Contains(d.hint.Text(), "not a CREATE INDEX statement") {
		t.Errorf("DROP: %q", d.hint.Text())
	}
	d.create.SetText("CREATE INDEX ON t (a);\nCREATE INDEX ON t (b)")
	d.hide.SetValue("T_old, s.x")
	d.pressButton(0)
	if d.Visible() || accepted != 1 || len(got.Create) != 2 || !slices.Equal(got.Hide, []string{"t_old", "s.x"}) {
		t.Errorf("accepted %d: %+v", accepted, got)
	}
	d.ShowWhatIf(qp, "", whatIfDraft{hide: "i"}, accept)
	if d.create.Text() != "" || d.hint.Text() != "" || d.hide.Value() != "i" {
		t.Error("the last showing's text is still there")
	}
	d.pressButton(1)
	if d.Visible() || accepted != 1 {
		t.Error("Cancel ran it")
	}
}

// A search that found an index opens the comparison under its own name, with
// what the figures leave out; one that found none keeps to the window.
func TestSuggestIndexesOutcome(t *testing.T) {
	a := newFrameApp(140, 40)
	qp := a.openQueryWithText(nil, "", "SELECT 1")
	out := whatIfOutcome()
	out.Indexes = out.Indexes[:1]
	out.Indexes[0].Extends = []string{"Old"}
	qp.setSuggested(out, false)
	cp, ok := a.panels.ActivePanel().(*PlanComparePanel)
	if !ok || !strings.HasPrefix(cp.title, "Suggested Indexes") {
		t.Fatalf("active panel %T", a.panels.ActivePanel())
	}
	rows := cp.whatIf.rows(cp.planA.Statements[0], cp.planB.Statements[0])
	if len(rows) != 3 || rows[1][0] != "Suggested app.orders (status)" || rows[1][2] != `used, could replace "Old", about 2.0 MB` ||
		!strings.Contains(rows[2][2], "write cost") {
		t.Errorf("rows %q", rows)
	}
	cp.props.SetSelectedRow(1)
	if len(cp.whatIfMenuItems()) != 2 {
		t.Error("no script offered")
	}
	cp.props.SetSelectedRow(2)
	if cp.whatIfMenuItems() != nil {
		t.Error("the note offers a script")
	}

	qp = a.openQueryWithText(nil, "", "SELECT 1")
	open := a.panels.Count()
	qp.setSuggested(&query.WhatIfResult{Result: &query.Result{PlanJSON: []byte(whatIfBefore)}, Before: []byte(whatIfBefore)}, false)
	if a.panels.Count() != open || !qp.planTabActive() || !strings.HasPrefix(a.statusText, "No index to suggest") {
		t.Errorf("none found: %d panels, status %q", a.panels.Count(), a.statusText)
	}
}
