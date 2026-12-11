package tui

import (
	"strconv"

	"github.com/radix29/tuikit/controls"
)

// top_queries_panel_toolbar.go is the panel's two tool rows: what each cell
// says, when it is dimmed and why, and the menu each selector pops
// (gossms's query_store_panel_toolbar.go).

// Selector-row cell indexes, in buildTools' order. HandleKey runs Refresh
// for F5.
const (
	tqToolOrder = iota
	tqToolDatabase
	tqToolTop
	tqToolStatements
	tqToolRefresh
)

// Action-row cell indexes.
const (
	tqActShowPlan = iota
	tqActOpen
	tqActReset
	tqActResetAll
)

// buildTools defines both rows in the order the constants name;
// refreshToolLabels rewrites the selectors' labels every draw.
func (p *TopQueriesPanel) buildTools() {
	p.sel.Cells = []controls.ToolCell{
		{Action: p.showOrderMenu},
		{Action: p.showDatabaseMenu},
		{Action: p.showTopMenu},
		{Action: p.showStatementsMenu},
		{Label: "Refresh", Action: p.Refresh},
	}
	p.acts.Cells = []controls.ToolCell{
		{Label: "Show Plan", Action: p.showPlan},
		{Label: "Open in Query Window", Action: p.openInQueryWindow},
		{Label: "Reset Statement...", Action: func() { p.reset(true) }},
		{Label: "Reset All...", Action: func() { p.reset(false) }},
	}
	p.sel.Disabled, p.sel.Status = p.selDisabled, p.setStatus
	p.acts.Disabled, p.acts.Reason, p.acts.Status = p.actDisabled, p.actReason, p.setStatus
	// The reasons are whole sentences (gossms's ReasonOnly).
	p.sel.ReasonOnly, p.acts.ReasonOnly = true, true
	p.refreshToolLabels()
}

// refreshToolLabels labels each selector with what it points at.
func (p *TopQueriesPanel) refreshToolLabels() {
	p.sel.Cells[tqToolOrder].Label = "Order: " + p.order().label + " ▾"
	db := p.dbName
	if p.allDBs {
		db = "All"
	}
	p.sel.Cells[tqToolDatabase].Label = "Database: " + db + " ▾"
	p.sel.Cells[tqToolTop].Label = "Top: " + strconv.Itoa(tqTopCounts[p.topIdx]) + " ▾"
	stmts := "All"
	if p.topLevel {
		stmts = "Top level"
	}
	p.sel.Cells[tqToolStatements].Label = "Statements: " + stmts + " ▾"
}

// selDisabled dims the whole selector row while a read or reset is out.
func (p *TopQueriesPanel) selDisabled(int) bool { return p.busy }

// actDisabled reports whether action cell i is inert now: the panel is
// busy, no statement is selected, or the statement or the role refuses it.
// Asked on demand, so it follows the cursor and the last read.
func (p *TopQueriesPanel) actDisabled(i int) bool {
	if p.busy {
		return true
	}
	if i == tqActResetAll {
		return p.resetDenied()
	}
	st := p.selected()
	if st == nil {
		return true
	}
	switch i {
	case tqActShowPlan:
		return p.planRefusal(st) != ""
	case tqActOpen:
		return openRefusal(st) != ""
	case tqActReset:
		return st.DetailsHidden || st.QueryID == 0 || p.resetDenied()
	}
	return false
}

// actReason is what a click on a dimmed action cell says: a dimmed cell
// that swallows its click silently is what the context-gating rule forbids.
func (p *TopQueriesPanel) actReason(i int) string {
	if p.busy {
		return "" // the whole row is grey while a read is out
	}
	if i == tqActResetAll {
		return p.resetDeniedReason()
	}
	st := p.selected()
	if st == nil {
		return "Select a statement in the ranking first"
	}
	switch i {
	case tqActShowPlan:
		return p.planRefusal(st)
	case tqActOpen:
		return openRefusal(st)
	case tqActReset:
		if st.DetailsHidden || st.QueryID == 0 {
			return "The server withholds this statement's query id from your role, so it cannot be reset alone"
		}
		return p.resetDeniedReason()
	}
	return ""
}

// popMenu shows items under selector cell i, or at the panel's top-left if
// that cell is behind More.
func (p *TopQueriesPanel) popMenu(i int, items []controls.MenuItem) {
	x, y := p.sel.MenuAnchor(i, p.rect)
	p.app.contextMenu.Show(x, y, items)
}

func (p *TopQueriesPanel) showOrderMenu() {
	p.popMenu(tqToolOrder, controls.ChoiceItems(tqIndexes(len(tqOrders)), p.orderIdx,
		func(i int) string { return tqOrders[i].label },
		func(i int) { p.orderIdx = i; p.Load() }))
}

func (p *TopQueriesPanel) showDatabaseMenu() {
	p.popMenu(tqToolDatabase, controls.ChoiceItems([]bool{false, true}, p.allDBs,
		func(all bool) string {
			if all {
				return "All databases"
			}
			return p.dbName
		},
		func(all bool) { p.allDBs = all; p.Load() }))
}

func (p *TopQueriesPanel) showTopMenu() {
	p.popMenu(tqToolTop, controls.ChoiceItems(tqIndexes(len(tqTopCounts)), p.topIdx,
		func(i int) string { return strconv.Itoa(tqTopCounts[i]) },
		func(i int) { p.topIdx = i; p.Load() }))
}

func (p *TopQueriesPanel) showStatementsMenu() {
	p.popMenu(tqToolStatements, controls.ChoiceItems([]bool{false, true}, p.topLevel,
		func(top bool) string {
			if top {
				return "Top level (sent by a client)"
			}
			return "All (nested in functions too)"
		},
		func(top bool) { p.topLevel = top; p.Load() }))
}

// tqIndexes is 0..n-1, for a selector whose menu picks a table position.
func tqIndexes(n int) []int {
	idxs := make([]int, n)
	for i := range idxs {
		idxs[i] = i
	}
	return idxs
}
