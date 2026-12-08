package sqledit

import (
	"testing"

	"github.com/radix29/tuikit/controls/editor"
)

func newTestEditor(text string) *editor.Editor {
	e := editor.NewEditor(nil)
	e.SetText(text)
	return e
}

// setCursor puts e's cursor at (row, col) with nothing selected.
func setCursor(e *editor.Editor, row, col int) {
	e.SelectRange(row, col, row, col)
	e.ClearSelection()
}

// SelectStatementAtCursor selects what sqltext.StatementAt bounds (its rules
// are tested there): this pins the editor side — the selection's text, and a
// no-op that leaves the selection alone.
func TestSelectStatementAtCursor(t *testing.T) {
	const script = "SELECT 1;\n\nCREATE FUNCTION f() RETURNS int AS $$\n  SELECT 1; SELECT 2;\n$$ LANGUAGE sql;\nSELECT 'a;b';"
	for _, tc := range []struct {
		name     string
		row, col int
		want     string
	}{
		{"first statement", 0, 3, "SELECT 1;"},
		{"right after its ';'", 0, 9, "SELECT 1;"},
		{"inside a dollar-quoted body", 3, 4, "CREATE FUNCTION f() RETURNS int AS $$\n  SELECT 1; SELECT 2;\n$$ LANGUAGE sql;"},
		{"';' inside a literal", 5, 9, "SELECT 'a;b';"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestEditor(script)
			setCursor(e, tc.row, tc.col)
			if !SelectStatementAtCursor(e) {
				t.Fatal("no statement selected")
			}
			if got := e.SelectedText(); got != tc.want {
				t.Fatalf("selected %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSelectStatementAtCursorNoOpAfterTheLastStatement(t *testing.T) {
	e := newTestEditor("SELECT 1;\n\n")
	e.SelectRange(0, 0, 2, 0) // the cursor ends on the blank last line
	if row, col := e.CursorPos(); row != 2 || col != 0 {
		t.Fatalf("cursor at (%d,%d), want (2,0)", row, col)
	}
	if SelectStatementAtCursor(e) {
		t.Fatal("selected a statement on the blank line after the last one")
	}
	if got, want := e.SelectedText(), "SELECT 1;\n\n"; got != want {
		t.Fatalf("selection = %q after the no-op, want it untouched (%q)", got, want)
	}
}
