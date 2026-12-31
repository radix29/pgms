package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/gdamore/tcell/v3/vt"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/format"
	"github.com/radix29/pgms/internal/query"
)

// textOf formats set as Results To Text and returns its lines.
func textOf(t *testing.T, set query.ResultSet, maxW int) string {
	t.Helper()
	lb, err := formatResultsAsText(context.Background(), set, maxW, 4)
	if err != nil {
		t.Fatal(err)
	}
	qp := NewQueryPanel(newFrameApp(80, 24), "x")
	qp.resultsText.SetLineBuffer(lb)
	return qp.resultsText.Text()
}

// Results To Text is psql's aligned format, byte for byte: psql -X on pg18
// printed this for the same rows (centred headers, numbers right, the last
// column unpadded, "+" where a cell goes on, the row count).
func TestFormatResultsAsTextIsPsqls(t *testing.T) {
	set := query.ResultSet{
		Columns:    []string{"n", "long header", "ml", "num", "empty"},
		ColumnOIDs: []uint32{23, 25, 25, 1700, 25},
		Rows:       [][]string{{"1", "ab", "x\ny", "1.5", ""}, {"1234", "c", "q", "22.25", "e"}},
	}
	want := strings.Join([]string{
		"  n   | long header | ml |  num  | empty ",
		"------+-------------+----+-------+-------",
		"    1 | ab          | x +|   1.5 | ",
		"      |             | y  |       | ",
		" 1234 | c           | q  | 22.25 | e",
		"(2 rows)",
	}, "\n")
	if got := textOf(t, set, 256); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	set = query.ResultSet{Columns: []string{"one", "last"}, ColumnOIDs: []uint32{23, 25}, Rows: [][]string{{"1", "a\nbb"}}}
	want = " one | last \n-----+------\n   1 | a   +\n     | bb\n(1 row)"
	if got := textOf(t, set, 256); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// A NULL reads NULL (goSSMS's convention, not psql's blank), and a column is
// cut at the cap with no ellipsis.
func TestFormatResultsAsTextNullAndCap(t *testing.T) {
	set := query.ResultSet{Columns: []string{"t"}, ColumnOIDs: []uint32{25}, Rows: [][]string{{"NULL"}, {"abcdefghij"}}}
	set.MarkNull(0, 0)
	want := "    t     \n----------\n NULL\n abcdefgh\n(2 rows)"
	if got := textOf(t, set, 8); got != want {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
}

// PostgreSQL's own text output is full of brackets: an array, a circle and
// a range stay in the popup; a JSON document and an XML one in a text column
// open in a panel.
func TestClassifyCellValue(t *testing.T) {
	for v, want := range map[string]cellValueKind{
		`{1,2,3}`:                   cellPlain,
		`{"a b",c}`:                 cellPlain,
		`{"a b","c"}`:               cellPlain,
		`{}`:                        cellPlain,
		`<(0,0),2>`:                 cellPlain,
		`[1,5)`:                     cellPlain,
		`[2:3]={1,2}`:               cellPlain,
		`{"a": 1}`:                  cellJSON,
		` {"k\"q" : [1]} `:          cellJSON,
		`[{"a":1}]`:                 cellJSON,
		`<a>x</a>`:                  cellXML,
		`<?xml version="1.0"?><a/>`: cellXML,
	} {
		if got := classifyCellValue(v); got != want {
			t.Errorf("classifyCellValue(%q) = %v, want %v", v, got, want)
		}
	}
	// The type wins: a jsonb is JSON whatever its shape, a bool never is.
	if classifyCellKind(query.KindJSON, `"str"`) != cellJSON || classifyCellKind(query.KindBool, `{"a":1}`) != cellPlain ||
		classifyCellKind(query.KindXML, "text node") != cellXML {
		t.Error("type did not win")
	}
}

// Open in New Window on a jsonb cell's tree opens it pretty-printed in a JSON
// panel, not dirty, which refuses to run.
func TestOpenCellValuePanelPrettyJSON(t *testing.T) {
	a := newFrameApp(120, 40)
	if !a.openCellValuePanel(query.KindJSON, "doc", `{"a": [1, 2], "b": {"c": null}}`) {
		t.Fatal("not claimed")
	}
	d := a.valueTreeDialog()
	d.HandleKey(tcell.NewEventKey(tcell.KeyTab, "", tcell.ModNone))
	d.HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	qp := a.activeQueryPanel()
	if qp == nil || qp.Title() != "doc.json" || qp.lang != format.LangJSON || qp.Dirty() {
		t.Fatalf("panel %v", qp)
	}
	if got := qp.editor.Text(); !strings.Contains(got, "\n") || !strings.Contains(got, `"c": null`) {
		t.Errorf("not pretty: %q", got)
	}
	qp.Execute()
	if !strings.Contains(a.statusText, "JSON value, not SQL") {
		t.Errorf("status %q", a.statusText)
	}
	// Text that is not JSON opens as it is.
	if got := prettyJSON("{nope", 4); got != "{nope" {
		t.Errorf("%q", got)
	}
}

// Results To Text shows the active set as text, takes the clipboard, and the
// status line shouts a set cut at Max fetch rows.
func TestQueryResultsModeText(t *testing.T) {
	_, qp := newQueryApp(t)
	res := testResult()
	res.Sets[0].Truncated = true
	qp.setResult(res, false)
	qp.tabs.SetActiveIndex(0)
	qp.SetResultsMode(ResultsModeText)
	if !qp.textTabActive() || qp.gridTabActive() {
		t.Fatal("text tab not active")
	}
	if got := qp.resultsText.Text(); !strings.HasPrefix(got, " n |  t   \n") || !strings.HasSuffix(got, "(2 rows)") {
		t.Errorf("text %q", got)
	}
	qp.setResultsFocused(true)
	if qp.FocusedClipboardTarget() != qp.resultsText {
		t.Error("clipboard target is not the text")
	}
	if got := qp.resultsStatusText(); !strings.HasPrefix(got, "MORE ROWS NOT FETCHED - MAX FETCH ROWS IS 2 | ") {
		t.Errorf("status %q", got)
	}
	qp.SetResultsMode(ResultsModeGrid)
	if qp.textTabActive() {
		t.Error("still text")
	}
}

// The CSV sink writes the NULL convention and replaces the file only on
// close; an abort leaves the old contents.
func TestCSVSink(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.csv")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := newCSVSink(path, true)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.BeginSet([]string{"n", "t"}, []uint32{23, 25})
	_ = s.Row([]string{"-5", "NULL"}, []bool{false, true})
	_ = s.Row([]string{"1", "=SUM(A1)"}, []bool{false, false})
	_ = s.EndSet(2)
	s.st.Abort()
	if b, _ := os.ReadFile(path); string(b) != "old" {
		t.Fatalf("abort changed the file: %q", b)
	}
	s, _ = newCSVSink(path, true)
	_ = s.BeginSet([]string{"n", "t"}, []uint32{23, 25})
	_ = s.Row([]string{"-5", "NULL"}, []bool{false, true})
	_ = s.Row([]string{"1", "=SUM(A1)"}, []bool{false, false})
	_ = s.Row([]string{"2", "NULL"}, []bool{false, false})
	_ = s.EndSet(3)
	if err := s.close(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if want := "n,t\n-5,\n1,'=SUM(A1)\n2,NULL\n"; strings.ReplaceAll(string(b), "\r\n", "\n") != want {
		t.Errorf("file %q, want %q", b, want)
	}
}

// The cell cap must not truncate the last column beside empty grid width.
func TestQueryResultsLastColumnFillsGrid(t *testing.T) {
	a := newTestApp()
	a.cfg.MaxCellLength = config.DefaultMaxCellLength
	qp := NewQueryPanel(a, "Query 1")
	qp.SetBounds(0, 0, 100, 30)
	scr, err := tcell.NewTerminfoScreenFromTty(vt.NewMockTerm(vt.MockOptSize{X: 100, Y: 30}))
	if err != nil {
		t.Fatal(err)
	}
	if err := scr.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(scr.Fini)
	long := strings.Repeat("x", 80)
	qp.setResult(&query.Result{Sets: []query.ResultSet{{
		Columns: []string{"note", "doc"}, ColumnOIDs: []uint32{25, 25},
		Rows: [][]string{{long, long}},
	}}}, false)
	qp.Draw(scr) // the grid is sized by the panel's layout in Draw
	if w, capped := qp.results.ColumnWidth(1), config.DefaultMaxCellLength+2; w <= capped {
		t.Errorf("last column width = %d, want wider than the %d cap", w, capped)
	}
	if w := qp.results.ColumnWidth(0); w > config.DefaultMaxCellLength+2 {
		t.Errorf("first column width = %d, want within the cap", w)
	}
}
