package tui

import (
	"cmp"

	"github.com/radix29/pgms/internal/format"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/dialogs"
)

// value_tree_dialog.go is gossms's at 981d3ab5, without its FOR JSON/XML
// chunks: PostgreSQL returns a document in one cell.

// maxValueTreeBytes is the largest value Show Value opens as a tree; a larger
// one opens only as text (openDocumentPanel).
const maxValueTreeBytes = 100 << 10

// valueTreeDialog is Show Value's viewer for a hierarchical value: the value
// as a tree, with Open in New Window for the text panel. Its own type, so its
// dialogOf slot is its own, holding the showing's column, language and value
// for that button.
type valueTreeDialog struct {
	*dialogs.TreeDialog
	tree          *controls.TreeView
	column, value string
	lang          format.Language
}

func newValueTreeDialog(a *App) *valueTreeDialog {
	d := &valueTreeDialog{tree: controls.NewTreeView()}
	d.TreeDialog = dialogs.NewTreeDialog(dialogs.TreeDialogSpec{
		Buttons: []string{"Open in New Window", "Close"},
		// Closed first: a panel opened under a modal is unreachable.
		OnButton: func(int) bool {
			d.Hide()
			a.openDocumentPanel(d.column, d.lang, d.value)
			return false
		},
	}, d.tree)
	return d
}

// openValueTree shows a cell decoded by decode as a tree, or as lang text
// when it is too large, decode refuses it or it has nothing to expand.
func (a *App) openValueTree(column string, lang format.Language, value string, decode func([]byte) (controls.ValueNode, error)) bool {
	if len(value) > maxValueTreeBytes {
		a.openDocumentPanel(column, lang, value)
		a.setStatus("Value too large for the tree (> 100 KB) — opened as text")
		return true
	}
	root, err := decode([]byte(value))
	if err != nil {
		a.openDocumentPanel(column, lang, value)
		a.setStatus("Not valid " + lang.String() + " — opened as text")
		return true
	}
	// Nothing to expand (a scalar, an xml value that is one text node): one
	// flattened row would hide it.
	if root.Children == nil {
		return a.openDocumentPanel(column, lang, value)
	}
	d := a.valueTreeDialog()
	controls.ShowValueTree(d.tree, root)
	d.column, d.lang, d.value = column, lang, value
	d.SetTitle(cmp.Or(column, lang.String()))
	d.Show()
	return true
}

// openDocumentPanel is openValuePanel for a JSON or XML value: JSON is laid
// out first, jsonb's output being one line.
func (a *App) openDocumentPanel(column string, lang format.Language, value string) bool {
	if lang == format.LangJSON {
		value = prettyJSON(value, a.cfg.IndentWidth)
	}
	return a.openValuePanel(column, lang, value)
}
