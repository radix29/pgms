package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/tuikittest"
)

// showTestFilterDialog opens the dialog on a Tables folder (the widest set
// of properties: Name, Schema) on a terminal of the given size.
func showTestFilterDialog(t *testing.T, w, h int) (*App, *FilterDialog, *explorerNode) {
	t.Helper()
	a := newTestApp()
	sc := addTestConn(a, "server-one")
	a.setScreen(tuikittest.NewScreen(w, h))
	node := &explorerNode{label: "Tables", data: nodeData{Type: NodeTables, DBName: "app", conn: sc}}
	d := a.filterDialog()
	d.show(node, filterProps(node.data.Type), "server-one")
	d.layout() // Draw's job; the test isn't drawing
	return a, d, node
}

// Every row's widgets stay inside the dialog's borders at any terminal
// width: the dialog is clamped to the screen, and columns laid out at full
// width drew the value fields through the right border (gossms).
func TestFilterDialogRowsFitInsideBorders(t *testing.T) {
	for _, w := range []int{120, 80, 74, 66, 55, 44} {
		_, d, _ := showTestFilterDialog(t, w, 30)
		inner := d.InnerRect()
		last := inner.X + inner.W - 1
		if len(d.rows) != 2 {
			t.Fatalf("width %d: %d rows, want Name and Schema", w, len(d.rows))
		}
		for i := range d.rows {
			r := &d.rows[i]
			if right := r.value.Bounds().X + r.value.Width() + 1; right > last {
				t.Errorf("terminal %d: row %d's value field ends at column %d, past %d", w, i, right, last)
			}
			if r.op.Bounds().X < inner.X {
				t.Errorf("terminal %d: row %d's operator starts left of the dialog", w, i)
			}
		}
	}
}

func TestFilterDialogKeepsFullColumnsWhenItFits(t *testing.T) {
	_, d, _ := showTestFilterDialog(t, 120, 30)
	if d.propColW != filterPropColW || d.opW != filterOpW || d.valueW != filterValueW {
		t.Errorf("columns on a wide terminal = %d/%d/%d, want %d/%d/%d",
			d.propColW, d.opW, d.valueW, filterPropColW, filterOpW, filterValueW)
	}
}

// A folder without a schema shows the Name row alone.
func TestFilterDialogRowsFollowTheFolder(t *testing.T) {
	a, d, node := showTestFilterDialog(t, 120, 30)
	schemas := &explorerNode{label: "Schemas", data: nodeData{Type: NodeSchemas, DBName: "app", conn: node.data.conn}}
	a.showFilterDialog(schemas)
	if len(d.rows) != 1 || d.rows[0].prop.id != fpName {
		t.Errorf("Schemas rows = %+v, want Name alone", d.rows)
	}
	a.showFilterDialog(&explorerNode{label: "Columns", data: nodeData{Type: NodeColumns, conn: node.data.conn}})
	if !strings.Contains(a.statusText, "can't be filtered") {
		t.Errorf("status = %q, want the refusal", a.statusText)
	}
}

func TestFilterDialogBuildsCriteriaFromFilledRowsOnly(t *testing.T) {
	_, d, _ := showTestFilterDialog(t, 120, 30)
	d.rows[1].op.SetSelected(2) // Schema equals
	d.rows[1].value.SetValue(`"Sales"`)

	f, badRow, err := d.buildFilter()
	if err != nil {
		t.Fatalf("buildFilter: %v (row %d)", err, badRow)
	}
	if len(f.criteria) != 1 {
		t.Fatalf("got %d criteria, want 1 — empty rows must not become criteria", len(f.criteria))
	}
	if c := f.criteria[0]; c.prop.id != fpSchema || c.op != opEquals || c.value != `"Sales"` {
		t.Errorf("criterion = %+v, want Schema equals \"Sales\" as typed (pgmo folds it)", c)
	}
}

// A value folding to no name (`""`) is refused on its row: pgmo would drop
// it and the folder would read "(filtered)" over everything.
func TestFilterDialogRejectsAnEmptyQuotedName(t *testing.T) {
	_, d, node := showTestFilterDialog(t, 120, 30)
	d.rows[1].value.SetValue(`""`)
	if _, row, err := d.buildFilter(); err == nil || row != 1 {
		t.Fatalf("buildFilter = row %d, %v; want row 1 refused", row, err)
	}
	d.applyAndClose()
	if !d.Visible() || node.data.Filter != nil {
		t.Error("OK with a refused value closed the dialog or installed a filter")
	}
	if d.ring.FocusIdx != 3 || !strings.HasPrefix(d.message, "Schema:") {
		t.Errorf("focus %d message %q, want the Schema value field and its message", d.ring.FocusIdx, d.message)
	}
}

// OK with every row empty means "no filter", which applyNodeFilter takes as
// a removal: Clear Filter + OK clears it. Whitespace counts as empty.
func TestFilterDialogEmptyRowsRemoveTheFilter(t *testing.T) {
	a, d, node := showTestFilterDialog(t, 120, 30)
	a.explorer.tree.Load = func(*explorerNode) {}
	node.data.Filter = nameFilter("x")
	d.clearRows()
	d.rows[0].value.SetValue("   ")
	d.applyAndClose()
	if node.data.Filter != nil {
		t.Error("OK with empty rows must remove the folder's filter")
	}
	if d.Visible() {
		t.Error("OK must close the dialog")
	}
}

func TestFilterDialogTrimsCriterionValues(t *testing.T) {
	_, d, _ := showTestFilterDialog(t, 120, 30)
	d.rows[0].value.SetValue("  cust  ")
	f, _, err := d.buildFilter()
	if err != nil || len(f.criteria) != 1 || f.criteria[0].value != "cust" {
		t.Errorf("criteria = %+v, %v; want Name contains cust", f, err)
	}
}

// Reopening offers back the filter in force, operator included.
func TestFilterDialogSeedsFromExistingFilter(t *testing.T) {
	_, d, node := showTestFilterDialog(t, 120, 30)
	node.data.Filter = &nodeFilter{criteria: []filterCriterion{{prop: schemaProp(), op: opNotEquals, value: "audit"}}}
	d.show(node, filterProps(node.data.Type), "server-one")
	if got := d.rows[1].value.Value(); got != "audit" {
		t.Errorf("Schema value = %q, want audit", got)
	}
	if got := d.rows[1].ops[d.rows[1].op.Selected()]; got != opNotEquals {
		t.Errorf("Schema operator = %v, want %v", got, opNotEquals)
	}
}

// Tab reaches every widget and the button row and comes back round.
func TestFilterDialogTabCyclesEveryStop(t *testing.T) {
	_, d, _ := showTestFilterDialog(t, 120, 30)
	want := len(d.rows)*2 + 1
	key := func(k tcell.Key) { d.HandleKey(tcell.NewEventKey(k, "", tcell.ModNone)) }
	seen := make(map[int]bool)
	for range want {
		seen[d.ring.FocusIdx] = true
		if d.ring.OnButtons() {
			key(tcell.KeyRight)
		}
		key(tcell.KeyTab)
	}
	if len(seen) != want {
		t.Errorf("Tab visited %d of %d stops", len(seen), want)
	}
	if d.ring.FocusIdx != 0 || d.ring.BtnFocus != filterButtonsOK {
		t.Errorf("after a full cycle focusIdx=%d btnFocus=%d, want 0 and OK", d.ring.FocusIdx, d.ring.BtnFocus)
	}
}

// Enter opens the focused operator dropdown rather than pressing OK, and
// Escape closes the list rather than the dialog.
func TestFilterDialogOpenDropDownTakesKeysFirst(t *testing.T) {
	_, d, _ := showTestFilterDialog(t, 120, 30)
	d.HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	if d.openDropDown() == nil || !d.Visible() {
		t.Fatal("Enter on the operator dropdown did not open its list")
	}
	d.HandleKey(tcell.NewEventKey(tcell.KeyEscape, "", tcell.ModNone))
	if d.openDropDown() != nil || !d.Visible() {
		t.Error("Escape did not close just the open list")
	}
}

// The message line shows how a value is read until there is a warning, and
// a setting's name is read differently from an object's.
func TestFilterDialogDrawsTheHint(t *testing.T) {
	a, d, _ := showTestFilterDialog(t, 120, 30)
	d.Draw(a.screen)
	if _, _, ok := a.screen.(*tuikittest.Screen).Find(`"Cust" only Cust`); !ok {
		t.Error("the hint is not drawn")
	}
	settings := &explorerNode{label: "Settings", data: nodeData{Type: NodeSettings, conn: d.node.data.conn}}
	a.showFilterDialog(settings)
	d.Draw(a.screen)
	if _, _, ok := a.screen.(*tuikittest.Screen).Find("datestyle finds DateStyle"); !ok {
		t.Error("Settings' hint does not say its names match in any case")
	}
}
