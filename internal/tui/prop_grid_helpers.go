package tui

import (
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/propsheet"
)

// prop_grid_helpers.go holds the small helpers Properties pages share, ported
// from gossms 765e0891e2a3 (prop_grid_helpers.go) as each is first needed.

// redrawGrid replaces a grid's rows, keeping the cell cursor, dragged column
// widths and scroll position. SetData would reset the cursor to 0,0, and
// propsheet.GridRow (which diffs SelectedCell around the key) would then report
// the arrow "not handled", so Form moves focus out of the grid.
func redrawGrid(grid *controls.DataGrid, headers []string, rows [][]string) {
	grid.SetDataPreservingView(headers, rows)
}

// resetGrid is redrawGrid for a change to the row *set* (a filter, a revert):
// the old cursor means nothing, so row is selected afterwards and scrolled just
// far enough to show. SetData is wrong here too: it clears dragged column widths.
func resetGrid(grid *controls.DataGrid, headers []string, rows [][]string, row int) {
	grid.SetDataPreservingView(headers, rows)
	grid.SetSelectedRow(row)
}

// autoAlignFormGrids gives every grid on a property-sheet page listAutoAlign
// (the Details pane's numeric right-alignment), at the one place each page's
// form is installed (PropDialog.onLoadPage), rather than at each page's grid.
// Form.Grids, not a type switch on *GridRow: that misses a ToggleGridRow's.
func autoAlignFormGrids(f *propsheet.Form) {
	if f == nil {
		return
	}
	for _, g := range f.Grids() {
		g.SetAutoAlign(listAutoAlign)
	}
}

// unknownOwnerItem is the Owner picker's entry when the owner the catalog names
// is in no role list read with it (dropped between the two reads): shown, never
// written back.
const unknownOwnerItem = "(unresolved owner)"
