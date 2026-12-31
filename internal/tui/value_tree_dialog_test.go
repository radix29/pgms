package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/format"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/tuikit/core"
)

func treeKey(k tcell.Key) *tcell.EventKey { return tcell.NewEventKey(k, "", tcell.ModNone) }

// Show Value on JSON or XML opens the tree; Open in New Window closes it and
// opens the value's text panel, JSON laid out.
func TestHierarchicalCellOpensTreeThenPanel(t *testing.T) {
	const laidOut = "{\n    \"a\": [\n        1,\n        2\n    ]\n}"
	for _, tc := range []struct {
		kind                       query.ColumnKind
		value, copied, title, text string
		lang                       format.Language
	}{
		{query.KindJSON, `{"a": [1, 2]}`, "[1, 2]", "c.json", laidOut, format.LangJSON},
		{query.KindText, `{"a": [1, 2]}`, "[1, 2]", "c.json", laidOut, format.LangJSON},
		{query.KindXML, `<r><a>1</a></r>`, "<a>1</a>", "c.xml", `<r><a>1</a></r>`, format.LangXML},
		// xml takes a fragment: several roots, or text beside an element.
		{query.KindXML, `<r a="1"/><r/>`, `<r a="1"/>`, "c.xml", `<r a="1"/><r/>`, format.LangXML},
		{query.KindXML, `text<b/>`, `text`, "c.xml", `text<b/>`, format.LangXML},
	} {
		a := newTestApp()
		a.cfg.IndentWidth = 4
		if !a.openCellValuePanel(tc.kind, "c", tc.value) {
			t.Fatalf("%s: not taken", tc.value)
		}
		d := a.valueTreeDialog()
		if !d.Visible() || a.activeQueryPanel() != nil || d.Title() != "c" {
			t.Fatalf("%s: visible=%v panel=%v title=%q", tc.value, d.Visible(), a.activeQueryPanel() != nil, d.Title())
		}
		d.HandleKey(treeKey(tcell.KeyDown))
		a.modals.Sync()
		if text, ok := core.ClipboardCopyText(a.activeClipboardTarget()); !ok || text != tc.copied {
			t.Fatalf("%s: copy = %q, %v", tc.value, text, ok)
		}
		d.HandleKey(treeKey(tcell.KeyTab))
		d.HandleKey(treeKey(tcell.KeyEnter))
		qp := a.activeQueryPanel()
		if d.Visible() || qp == nil {
			t.Fatalf("%s: Open in New Window: visible=%v panel=%v", tc.value, d.Visible(), qp)
		}
		if qp.lang != tc.lang || qp.Title() != tc.title || strings.TrimSpace(qp.editor.Text()) != tc.text {
			t.Fatalf("%s: panel lang=%v title=%q text=%q", tc.value, qp.lang, qp.Title(), qp.editor.Text())
		}
	}
}

// A value the tree won't take opens as text, saying why; exactly the limit
// still opens the tree.
func TestHierarchicalCellFallsBackToPanel(t *testing.T) {
	big := func(n int) string { return `["` + strings.Repeat("x", n-4) + `"]` }
	for _, tc := range []struct {
		kind          query.ColumnKind
		value, status string
	}{
		{query.KindText, `{"broken": [1,2}`, "Not valid JSON — opened as text"},
		{query.KindText, `<a><b></a>`, "Not valid XML — opened as text"},
		{query.KindJSON, big(maxValueTreeBytes + 1), "Value too large for the tree (> 100 KB) — opened as text"},
		{query.KindJSON, big(maxValueTreeBytes), ""},
		// Nothing to expand: the text, with no complaint.
		{query.KindXML, "text node", "Opened c.xml"},
		{query.KindJSON, `"s"`, "Opened c.json"},
		{query.KindJSON, `{}`, "Opened c.json"},
	} {
		a := newTestApp()
		if !a.openCellValuePanel(tc.kind, "c", tc.value) {
			t.Errorf("%.20s: not taken, so the grid's popup opens too", tc.value)
		}
		tree := a.valueTreeDialog().Visible()
		if tc.status == "" {
			if !tree || a.activeQueryPanel() != nil {
				t.Errorf("%d bytes: tree=%v, want the tree", len(tc.value), tree)
			}
			continue
		}
		if tree || a.activeQueryPanel() == nil || a.statusText != tc.status {
			t.Errorf("%.20s: tree=%v status=%q, want the panel and %q", tc.value, tree, a.statusText, tc.status)
		}
	}
}

// F1 help's Value Tree block states the real limit and buttons.
func TestHelpDescribesTheValueTree(t *testing.T) {
	i := slices.IndexFunc(helpLines, func(l string) bool { return strings.HasPrefix(l, "Value Tree") })
	if i < 0 {
		t.Fatal("no Value Tree block in F1 help")
	}
	block := strings.Join(helpLines[i:i+8], "\n")
	for _, want := range []string{fmt.Sprintf("up to %d KB", maxValueTreeBytes>>10), "Open in New Window", "Close"} {
		if !strings.Contains(block, want) {
			t.Errorf("Value Tree help lacks %q", want)
		}
	}
}
