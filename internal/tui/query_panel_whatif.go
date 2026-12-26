package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/radix29/gokit/slicex"
	"github.com/radix29/gokit/textutil"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/explain"
	"github.com/radix29/pgms/internal/format"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/pgms/internal/tui/sqlparse"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
)

// query_panel_whatif.go is a query window's What-If Index: the script, or the
// statement of a plan node, planned on the window's session as it is and with
// other indexes (query.Session.ExplainWhatIf), and the two plans opened in a
// PlanComparePanel (what_if_compare.go). The window keeps the plan as it is,
// as Estimated Execution Plan leaves it. Suggest Indexes is the same with
// indexes pgMS looks for itself (query.Session.SuggestIndexes).

// showWhatIfIndex runs Query > What-If Index....
func (a *App) showWhatIfIndex() {
	a.withQueryPanel(func(qp *QueryPanel) { qp.ShowWhatIf() })
}

// ShowWhatIf opens the dialog for the editor's selection, or the whole script
// if nothing is selected (Execute's rule), with the window's last draft.
func (p *QueryPanel) ShowWhatIf() {
	p.editor.CloseCompletion()
	if sel := p.editor.SelectionText(); sel != "" {
		p.openWhatIf("the selected text", sel, p.selectionOrigin(sel), p.whatIf)
		return
	}
	p.openWhatIf("the script", p.editor.Text(), query.Origin{}, p.whatIf)
}

func (p *QueryPanel) openWhatIf(what, text string, origin query.Origin, draft whatIfDraft) {
	if p.runRefused(text, func() { p.openWhatIf(what, text, origin, draft) }) {
		return
	}
	p.app.whatIfDialog().ShowWhatIf(p, "Plans "+what+" as things are, then with these indexes, and compares the two.", draft,
		func(draft whatIfDraft, w query.WhatIf) {
			p.whatIf = draft
			if p.stillRunnable() {
				p.runWhatIf(text, origin, w)
			}
		})
}

// runWhatIf is runEstimatedPlan's what-if form, through the same launch.
func (p *QueryPanel) runWhatIf(text string, origin query.Origin, w query.WhatIf) {
	p.clearResults()
	p.runMode = ResultsModeGrid
	var out *query.WhatIfResult
	p.launch("the what-if plans", "Planning with the what-if indexes...", nil,
		func(ctx context.Context, sess *query.Session) *query.Result {
			out = sess.ExplainWhatIf(ctx, text, w, query.WithOrigin(origin))
			return out.Result
		},
		func(_ *query.Result, cancelled bool) { p.setWhatIf(out, cancelled) })
}

// showSuggestIndexes runs Query > Suggest Indexes.
func (a *App) showSuggestIndexes() {
	a.withQueryPanel(func(qp *QueryPanel) { qp.SuggestIndexes() })
}

// SuggestIndexes looks for indexes for the editor's selection, or for the
// statement at the cursor, which it selects as Execute at Cursor does: a
// suggestion is for one statement.
func (p *QueryPanel) SuggestIndexes() {
	p.editor.CloseCompletion()
	if p.editor.SelectionText() == "" {
		p.selectStatementAtCursor()
	}
	sel := p.editor.SelectionText()
	if sel == "" && p.lang == format.LangSQL {
		p.app.setStatus("Place the cursor in a statement, or select one, to look for its indexes")
		return
	}
	p.runSuggestIndexes(sel, p.selectionOrigin(sel))
}

func (p *QueryPanel) runSuggestIndexes(text string, origin query.Origin) {
	if p.runRefused(text, func() { p.runSuggestIndexes(text, origin) }) {
		return
	}
	p.clearResults()
	p.runMode = ResultsModeGrid
	var out *query.WhatIfResult
	p.launch("the index suggestions", "Looking for indexes...", nil,
		func(ctx context.Context, sess *query.Session) *query.Result {
			out = sess.SuggestIndexes(ctx, text, query.WithOrigin(origin))
			return out.Result
		},
		func(_ *query.Result, cancelled bool) { p.setSuggested(out, cancelled) })
}

// setSuggested installs a finished search as setWhatIf does a what-if run;
// when it found nothing the window has the plan, and Messages says why.
func (p *QueryPanel) setSuggested(out *query.WhatIfResult, cancelled bool) {
	if !out.HasErrors() && len(out.Indexes) == 0 {
		p.setEstimatedPlan(out.Result, cancelled)
		if p.planView != nil {
			p.app.setStatus("No index to suggest for this statement — see Messages")
		}
		return
	}
	p.showWhatIf(out, cancelled, true)
}

// setWhatIf installs a finished what-if run: the plan as things are in the
// window, and the comparison in a panel of its own, which takes the focus only
// from the window itself. A failed run shows its Messages, as an estimated
// plan's does, and one that lacked the extension offers the script for it.
func (p *QueryPanel) setWhatIf(out *query.WhatIfResult, cancelled bool) {
	p.showWhatIf(out, cancelled, false)
}

func (p *QueryPanel) showWhatIf(out *query.WhatIfResult, cancelled, suggested bool) {
	front := p.inFront()
	res := *out.Result
	with := res.PlanJSON
	res.PlanJSON = out.Before
	p.setEstimatedPlan(&res, cancelled)
	if out.HasErrors() || p.planView == nil {
		if out.HypoPG != query.HypoPGUsable && out.HypoPG != query.HypoPGUnavailable && front {
			p.offerHypoPG(out.HypoPG)
		}
		return
	}
	plan, err := explain.Parse(with)
	if err != nil {
		p.app.setStatus("Could not read the plan with the what-if indexes: " + err.Error())
		return
	}
	cp := newWhatIfComparePanel(p, p.planView.Plan(), plan, out.Indexes, suggested)
	i := p.app.panels.AddPanel(cp)
	if front {
		p.app.panels.SetActiveIndex(i)
		p.app.focusPanels()
	}
	status := whatIfStatus(p.planView.Plan(), plan, out.Indexes)
	if suggested {
		status = fmt.Sprintf("%d index(es) suggested — ", len(out.Indexes)) + costStatus(p.planView.Plan(), plan) +
			" — limits in Messages"
	}
	p.app.setStatus(status)
}

// offerHypoPG asks whether to open the script that would make the extension
// usable. pgMS never runs it by itself.
func (p *QueryPanel) offerHypoPG(state query.HypoPGState) {
	question := "Trying an index needs the hypopg extension, which is not installed in database " + p.database + "."
	script := "-- Installs HypoPG in this database, for What-If Index and Suggest Indexes. It needs a superuser.\nCREATE EXTENSION hypopg;\n"
	if state == query.HypoPGOld {
		question = "Hiding an index needs hypopg 1.4.0 or later, and database " + p.database + " has an older one."
		script = "-- Updates HypoPG to the newest version the server has the files of.\nALTER EXTENSION hypopg UPDATE;\n"
	}
	conn, database := p.conn, p.database
	p.app.confirmDialog().ShowConfirm("What-If Index", question+"\n\nOpen the script for it in a new query window? Nothing runs until you execute it.",
		func(yes bool) {
			if yes {
				p.app.openQueryWithText(conn, database, script)
			}
		})
}

// costStatus is the statements' cost before and after.
func costStatus(before, after *explain.Plan) string {
	total := func(p *explain.Plan) (cost float64) {
		for _, st := range p.Statements {
			cost += st.TotalCost()
		}
		return cost
	}
	a, b := total(before), total(after)
	return fmt.Sprintf("Estimated cost %.2f → %.2f (%s)", a, b, explain.CostChange(a, b))
}

// whatIfStatus sums a run up in one line: the cost, and how many of the
// indexes tried any plan uses.
func whatIfStatus(before, after *explain.Plan, indexes []query.WhatIfIndex) string {
	text := costStatus(before, after)
	tried, used := 0, 0
	for _, x := range indexes {
		if x.Hidden {
			continue
		}
		tried++
		for _, st := range after.Statements {
			if x.UsedIn(st) {
				used++
				break
			}
		}
	}
	if tried > 0 {
		text += fmt.Sprintf(" — %d of %d what-if index(es) used", used, tried)
	}
	return text
}

// whatIfMenuItems are the plan menu's items for the selected node: an index
// drafted from its table and conditions, its own index hidden, and indexes
// looked for. All plan the node's statement, not the editor's text, which may have moved on.
func (p *QueryPanel) whatIfMenuItems() []controls.MenuItem {
	st, n := p.selectedPlanNode()
	try := controls.MenuItem{Label: "What-If Index...", Note: "select a table's scan"}
	hide := controls.MenuItem{Label: "Hide Index...", Note: "select an index scan"}
	suggest := controls.MenuItem{Label: "Suggest Indexes"}
	no := func() bool { return false }
	try.Enabled, hide.Enabled = no, no
	if st == nil || st.QueryText == "" {
		try.Note, hide.Note, suggest.Note = "no statement text", "no statement text", "no statement text"
		suggest.Enabled = no
		return []controls.MenuItem{{Divider: true}, try, hide, suggest}
	}
	suggest.Action = func() { p.runSuggestIndexes(st.QueryText, query.Origin{}) }
	open := func(d whatIfDraft) func() {
		what := "statement “" + core.Truncate(textutil.Collapse(st.QueryText), 40) + "”"
		return func() { p.openWhatIf(what, st.QueryText, query.Origin{}, d) }
	}
	if n != nil && n.Scanned() != nil {
		try.Label = "What-If Index on " + core.Truncate(n.Scanned().RelationName, 30) + "..."
		try.Enabled, try.Action = nil, open(whatIfDraft{create: draftIndex(st.QueryText, n)})
	}
	if n != nil && n.IndexName != "" {
		hide.Label = "Hide Index " + core.Truncate(n.IndexName, 30) + "..."
		hide.Enabled, hide.Action = nil, open(whatIfDraft{hide: qualifyLike(st.QueryText, n, n.IndexName)})
	}
	return []controls.MenuItem{{Divider: true}, try, hide, suggest}
}

// selectedPlanNode is the Execution Plan tab's statement and selected node;
// either may be nil.
func (p *QueryPanel) selectedPlanNode() (*explain.Statement, *explain.Node) {
	if p.planView == nil || p.planView.Plan() == nil {
		return nil, nil
	}
	i, id := p.planView.SelectedOperator()
	st := statementAt(p.planView.Plan(), i)
	if st == nil {
		return nil, nil
	}
	if nodes := st.Nodes(); id >= 0 && id < len(nodes) {
		return st, nodes[id]
	}
	return st, nil
}

// draftIndex is a CREATE INDEX on the table n reads, over the columns its
// conditions name; the parentheses are left empty when they name none.
func draftIndex(text string, n *explain.Node) string {
	return "CREATE INDEX ON " + qualifyLike(text, n, n.Scanned().RelationName) + " (" +
		strings.Join(slicex.Map(n.ConditionColumns(), pgsql.QuoteIdent), ", ") + ");"
}

// qualifyLike quotes name, a relation in the schema of the table n reads,
// under the schema text, n's statement, gives that table: EXPLAIN names no
// schema. Bare when text gives none, or two.
func qualifyLike(text string, n *explain.Node, name string) string {
	schema := ""
	if scan := n.Scanned(); scan != nil {
		schema = scan.Schema
		if schema == "" {
			for i, t := range tablesNamed(text, scan.RelationName) {
				if i > 0 && t.Schema != schema {
					schema = ""
					break
				}
				schema = t.Schema
			}
		}
	}
	if schema == "" {
		return pgsql.QuoteIdent(name)
	}
	return pgsql.QuoteIdent(schema) + "." + pgsql.QuoteIdent(name)
}

// tablesNamed are the uses in text of a table called name.
func tablesNamed(text, name string) []sqlparse.TableName {
	var out []sqlparse.TableName
	for _, t := range sqlparse.TableNames([]rune(text)) {
		if t.Name == name {
			out = append(out, t)
		}
	}
	return out
}
