package tui

import (
	"strings"

	"github.com/radix29/gokit/slicex"
	"github.com/radix29/gokit/textutil"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/explain"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/pgms/internal/sqltext"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
)

// what_if_compare.go is what a What-If Index run adds to the plan comparison:
// a row for the cost's change and one for each index above the statement's
// properties, and the CREATE INDEX script of one worth keeping.

// whatIfComparison is the run a PlanComparePanel shows: plan A as things
// are, plan B with the indexes.
type whatIfComparison struct {
	indexes   []query.WhatIfIndex
	suggested bool // pgMS proposed them (Suggest Indexes)

	// conn and database are where the script of an index opens.
	conn     *db.ServerConn
	database string
}

// whatIfLeadRows is how many rows stand above the indexes' own.
const whatIfLeadRows = 1

// The widest the property and Plan B columns open, for a table and its columns,
// and what became of the index, to be read off them; the grid's own default
// cuts them.
const (
	whatIfPropertyWidth = 40
	whatIfOutcomeWidth  = 44
)

// newWhatIfComparePanel compares p's plans before and after indexes, which
// pgMS suggested or the user gave.
func newWhatIfComparePanel(p *QueryPanel, before, after *explain.Plan, indexes []query.WhatIfIndex, suggested bool) *PlanComparePanel {
	name := "What-If Index"
	if suggested {
		name = "Suggested Indexes"
	}
	cp := NewPlanComparePanel(p.app, name+" — "+p.Title()+" — A: as it is · B: with the changes", before, after)
	cp.sideNames = [2]string{p.Title() + " (as it is)", p.Title() + " (what-if)"}
	cp.whatIf = &whatIfComparison{indexes: indexes, suggested: suggested, conn: p.conn, database: p.database}
	cp.props.OnMenuItems = cp.whatIfMenuItems
	cp.compare()
	property, outcome := 0, 0
	for _, row := range cp.whatIf.rows(statementAt(before, cp.stmtA), statementAt(after, cp.stmtB)) {
		property = max(property, core.DisplayWidth(row[0]))
		outcome = max(outcome, core.DisplayWidth(row[2]))
	}
	cp.props.SetColumnWidth(0, min(property+1, whatIfPropertyWidth))
	cp.props.SetColumnWidth(2, min(outcome+1, whatIfOutcomeWidth))
	return cp
}

// rows are the comparison's rows for statements a and b, in the properties'
// columns; none without a what-if run.
func (w *whatIfComparison) rows(a, b *explain.Statement) [][]string {
	if w == nil || a == nil || b == nil {
		return nil
	}
	change := explain.CostChange(a.TotalCost(), b.TotalCost())
	mark := func(on bool) string {
		if on {
			return "◆"
		}
		return ""
	}
	used := func(on bool) string {
		if on {
			return "used"
		}
		return "not used"
	}
	rows := [][]string{{"Estimated cost change", "", change, mark(a.TotalCost() != b.TotalCost())}}
	for _, x := range w.indexes {
		if x.Hidden {
			rows = append(rows, []string{"Hidden " + x.Text, used(x.UsedIn(a)), "hidden", mark(x.UsedIn(a))})
			continue
		}
		size := "partitioned: no size estimate"
		if x.Size >= 0 {
			size = "about " + core.FormatBytes(x.Size)
		}
		use := used(x.UsedIn(b))
		if len(x.Extends) > 0 {
			use += ", could replace " + strings.Join(slicex.Map(x.Extends, pgsql.QuoteIdent), ", ")
		}
		use += ", " + size
		kind := "What-if "
		if w.suggested {
			kind = "Suggested "
		}
		rows = append(rows, []string{kind + textutil.Collapse(sqltext.IndexTarget(x.Text)), "-",
			use, mark(x.UsedIn(b))})
	}
	if w.suggested {
		rows = append(rows, []string{"Not measured", "-", "write cost, real run time, other values", ""})
	}
	return rows
}

// whatIfMenuItems adds, on a hypothetical index's row, the script that would
// create it.
func (p *PlanComparePanel) whatIfMenuItems() []controls.MenuItem {
	row, _ := p.props.SelectedCell()
	i := row - whatIfLeadRows
	if i < 0 || i >= len(p.whatIf.indexes) || p.whatIf.indexes[i].Hidden {
		return nil
	}
	x := p.whatIf.indexes[i]
	open := func(concurrently bool) func() {
		return func() {
			p.app.openQueryWithText(p.whatIf.conn, p.whatIf.database, sqltext.SetConcurrently(x.Text, concurrently)+";\n")
		}
	}
	return []controls.MenuItem{
		{Label: "Script CREATE INDEX to New Query", Action: open(false)},
		{Label: "Script CREATE INDEX CONCURRENTLY to New Query", Action: open(true),
			Enabled: func() bool { return !x.Partitioned }, Note: "a partitioned table"},
	}
}
