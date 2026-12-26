package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/gokit/slicex"
	"github.com/radix29/pgmo/pgmotest"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/controls/editor"
	"github.com/radix29/tuikit/tuikittest"
)

func TestRankHits(t *testing.T) {
	hits := []foundObject{
		{name: "my_orders"}, {name: "orders", system: true}, {name: "orders_old"}, {name: "orders"},
		{name: "x", column: "orders"}, {name: "orders", column: "id_orders"},
	}
	rankHits(hits, "orders")
	got := slicex.Map(hits, func(h foundObject) string { return h.name + "/" + h.column })
	want := []string{"orders/", "x/orders", "orders/", "orders_old/", "my_orders/", "orders/id_orders"}
	if !slices.Equal(got, want) || !hits[2].system {
		t.Errorf("ranked %v, want %v, the system one third", got, want)
	}
}

func TestIdentityArgs(t *testing.T) {
	for identity, want := range map[string]string{
		`public.f(integer,pg_catalog.text)`: "(integer, text)",
		`"odd (x)"."f(""q"")"(app.mood)`:    "(app.mood)",
		`public.p()`:                        "()",
		`public.t`:                          "",
	} {
		if got := identityArgs(identity); got != want {
			t.Errorf("identityArgs(%s) = %q, want %q", identity, got, want)
		}
	}
}

func TestFindQueryBlank(t *testing.T) {
	for _, c := range []struct {
		mode findMode
		text string
		want bool
	}{{findNames, "  ", true}, {findNames, `""`, true}, {findColumns, `""`, true}, {findDefinitions, `""`, false}, {findNames, "a", false},
		{findNames, ".", true}, {findNames, "app.", false}} {
		if got := (findQuery{mode: c.mode, text: c.text}).blank(); got != c.want {
			t.Errorf("%v %q blank = %v", c.mode, c.text, got)
		}
	}
}

// The header names the object and may hold the text too: the match selected
// is the body's, and one the script renders otherwise selects nothing.
func TestSelectDefinitionMatch(t *testing.T) {
	for _, c := range []struct {
		name, script, text string
		row, col           int // -1: none
	}{
		{"dollar body", "CREATE FUNCTION app.orders(a int)\n RETURNS int\nAS $f$\nSELECT é, orders\n$f$", "orders", 3, 10},
		{"view", `CREATE VIEW "x AS orders" AS` + "\n SELECT orders", "orders", 1, 8},
		{"standard body", "CREATE FUNCTION f_id()\n RETURNS int\n RETURN id", "id", 2, 8},
		{"not in the body", "CREATE VIEW orders AS\n SELECT 1", "orders", -1, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := newTestApp()
			ed := editor.NewEditor(nil)
			ed.SetText(c.script)
			a.selectDefinitionMatch(ed, c.text)
			if c.row < 0 {
				if ed.HasSelection() || a.statusText == "" {
					t.Errorf("selected %q, status %q; want none, said", ed.SelectionText(), a.statusText)
				}
				return
			}
			row, col := ed.CursorPos()
			if ed.SelectionText() != c.text || row != c.row || col != c.col+len(c.text) {
				t.Errorf("selected %q to %d,%d; want %q from %d,%d", ed.SelectionText(), row, col, c.text, c.row, c.col)
			}
		})
	}
}

// revealTree is a root over a loaded Databases folder with db1, whose Tables
// folder holds children; loads are recorded, the test's to land.
func revealTree(a *App, children ...*explorerNode) (sc *db.ServerConn, tables *explorerNode, loads *[]*explorerNode) {
	sc = addTestConn(a, "srv")
	loads = new([]*explorerNode)
	a.explorer.tree.Load = func(n *explorerNode) { *loads = append(*loads, n) }
	root := a.explorer.tree.Roots()[0]
	dbs := &explorerNode{label: "Databases", data: nodeData{Type: NodeDatabases, conn: sc}}
	db1 := &explorerNode{label: "db1", data: nodeData{Type: NodeDatabase, DBName: "db1", Name: "db1", conn: sc}}
	tables = &explorerNode{label: "Tables", data: nodeData{Type: NodeTables, DBName: "db1", conn: sc}}
	a.explorer.SetChildren(root, []*explorerNode{dbs})
	a.explorer.SetChildren(dbs, []*explorerNode{db1})
	a.explorer.SetChildren(db1, []*explorerNode{tables})
	a.explorer.SetChildren(tables, children)
	return sc, tables, loads
}

func tableSteps(name string) []nodeKey {
	return []nodeKey{{Type: NodeTables, DBName: "db1"}, obj(NodeTable, "s1", name).data.key()}
}

func TestRevealBothLayouts(t *testing.T) {
	for _, grouped := range []bool{false, true} {
		a := newTestApp()
		a.groupBySchema = grouped
		want := obj(NodeTable, "s1", "b")
		sc, tables, _ := revealTree(a, obj(NodeTable, "s0", "b"), obj(NodeTable, "s1", "a"), want)
		a.explorer.Reveal(sc, "db1", false, tableSteps("b"))
		if got := a.explorer.Selected(); got != want || !tables.Expanded || !want.Parent.Expanded {
			t.Errorf("grouped %v: selected %q", grouped, FormatNodePath(got))
		}
	}
}

// A table created since its folder was listed is found by reading the folder
// once more; one that is then still absent is said to be.
func TestRevealReadsAStaleFolderAgain(t *testing.T) {
	for _, there := range []bool{true, false} {
		a := newTestApp()
		sc, tables, loads := revealTree(a, obj(NodeTable, "s1", "a"))
		a.explorer.Reveal(sc, "db1", false, tableSteps("new"))
		if !slices.Equal(*loads, []*explorerNode{tables}) {
			t.Fatalf("loads = %v, want the Tables folder's alone", labels(*loads))
		}
		children := []*explorerNode{obj(NodeTable, "s1", "a")}
		if there {
			children = append(children, obj(NodeTable, "s1", "new"))
		}
		a.explorer.SetChildren(tables, children)
		if there && a.explorer.Selected() != children[1] {
			t.Errorf("selected %q, want the new table", FormatNodePath(a.explorer.Selected()))
		}
		if !there && (a.explorer.Selected() != tables || a.statusText != "s1.new is no longer in Tables" || len(*loads) != 1) {
			t.Errorf("selected %q, status %q, %d loads", FormatNodePath(a.explorer.Selected()), a.statusText, len(*loads))
		}
	}
}

// A filter that hides the object is named, and its folder selected for
// Remove Filter, without another read.
func TestRevealSaysAFilterHidesTheObject(t *testing.T) {
	a := newTestApp()
	sc, tables, loads := revealTree(a, obj(NodeTable, "s1", "a"))
	tables.data.Filter = nameFilter("a")
	a.explorer.Reveal(sc, "db1", false, tableSteps("b"))
	if a.explorer.Selected() != tables || !strings.Contains(a.statusText, "Name contains a") || len(*loads) != 0 {
		t.Errorf("selected %q, status %q, %d loads", FormatNodePath(a.explorer.Selected()), a.statusText, len(*loads))
	}
}

// A selection the user makes while a folder loads ends the reveal.
func TestRevealEndsWhenTheUserMovesOn(t *testing.T) {
	a := newTestApp()
	sc, tables, _ := revealTree(a, obj(NodeTable, "s1", "a"))
	a.explorer.Reveal(sc, "db1", false, tableSteps("new"))
	root := a.explorer.tree.Roots()[0]
	a.explorer.tree.Select(root)
	a.explorer.SetChildren(tables, []*explorerNode{obj(NodeTable, "s1", "new")})
	if a.explorer.Selected() != root {
		t.Errorf("selected %q, want the user's", FormatNodePath(a.explorer.Selected()))
	}
}

const (
	findNameSQL = "strpos(o.name"
	findDefSQL  = "pg_get_viewdef(o.oid)"
)

func findDialog(t *testing.T, rules ...func(*pgmotest.Fake)) (*App, *pgmotest.Fake, *FindObjectDialog) {
	t.Helper()
	a := newTestApp()
	f := pgmotest.New(t)
	for _, add := range rules { // ahead of the usual answers
		add(f)
	}
	types := []uint32{25, 26, 25, 25, 25, 25, 25, 16, 25}
	row := func(typ, name string) []any {
		return []any{"pg_class", uint32(1), typ, "app", name, "", "app." + name, false, ""}
	}
	f.On(findDefSQL, rowsOf(types, row("view", "v")))
	f.On(findNameSQL, rowsOf(types, row("sequence", "my_orders"), row("table", "orders")))
	f.On("pg_catalog.pg_database", rowsOf(nil))
	sc := &db.ServerConn{Server: f.Server()}
	a.connections = append(a.connections, sc)
	a.explorer.AddRoot(sc)
	a.setScreen(tuikittest.NewScreen(100, 30))
	a.showFindObject(sc, "")
	d := a.findObjectDialog()
	if !d.Visible() {
		t.Fatal("the dialog did not open")
	}
	return a, f, d
}

func searches(f *pgmotest.Fake, match string) (n int) {
	for _, q := range f.Queries() {
		if strings.Contains(q.Text, match) {
			n++
		}
	}
	return n
}

// Typing searches once it rests, and Down in the text field moves through the
// hits, ranked.
func TestFindObjectSearchesNamesAsTyped(t *testing.T) {
	a, f, d := findDialog(t)
	for _, r := range "orders" {
		d.HandleKey(tcell.NewEventKey(tcell.KeyRune, string(r), 0))
		time.Sleep(20 * time.Millisecond) // so each letter's timer would fire apart
	}
	drainUntil(t, a, func() bool { return !d.search.Idle() }, "the search to start")
	drainUntil(t, a, d.current, "the search")
	settled := time.Now().Add(200 * time.Millisecond)
	drainUntil(t, a, func() bool { return time.Now().After(settled) }, "the other letters' timers")
	if n := searches(f, findNameSQL); n != 1 {
		t.Errorf("%d searches for one word typed, want 1", n)
	}
	if h, _ := d.selected(); h.name != "orders" || d.Status != "2 found" {
		t.Errorf("first hit %+v, status %q", h, d.Status)
	}
	d.HandleKey(key(tcell.KeyDown))
	if h, _ := d.selected(); h.name != "my_orders" || !d.fText.Focused() {
		t.Errorf("Down went to %+v, text focused %v", h, d.fText.Focused())
	}
}

// Definitions are searched on Enter alone, and hits the form no longer asks
// for are dropped.
func TestFindObjectSearchesDefinitionsOnEnter(t *testing.T) {
	a, f, d := findDialog(t)
	d.modeChoice.Select(findDefinitions)
	d.modeChanged()
	typed := d.typed
	d.HandleKey(tcell.NewEventKey(tcell.KeyRune, "x", 0))
	if d.typed != typed+1 || !strings.HasPrefix(d.Status, "Enter searches") {
		t.Errorf("status %q", d.Status)
	}
	if d.Buttons[0] != "Open Definition" {
		t.Errorf("buttons %v", d.Buttons)
	}
	d.HandleKey(key(tcell.KeyEnter))
	if d.search.Idle() {
		t.Fatal("Enter started no search")
	}
	drainUntil(t, a, d.current, "the search")
	if n := searches(f, findDefSQL); n != 1 || len(d.hits) != 1 {
		t.Errorf("%d searches, hits %+v", n, d.hits)
	}
	d.HandleKey(tcell.NewEventKey(tcell.KeyRune, "y", 0))
	if len(d.hits) != 0 || !d.search.Idle() {
		t.Errorf("hits for the old text stayed: %+v", d.hits)
	}
}

// Closing cancels the search on its way.
func TestFindObjectHideAbandonsTheSearch(t *testing.T) {
	hold := make(chan struct{})
	a, f, d := findDialog(t, func(f *pgmotest.Fake) {
		f.On(findNameSQL, func(q pgmotest.Query) pgmotest.Result {
			<-q.Ctx.Done()
			close(hold)
			return pgmotest.Result{Err: q.Ctx.Err()}
		})
	})
	d.fText.SetValue("orders")
	d.run()
	drainUntil(t, a, func() bool { return searches(f, findNameSQL) > 0 }, "the search to be sent")
	d.HandleKey(key(tcell.KeyEscape))
	<-hold
	if d.Visible() || !d.search.Idle() || len(d.hits) != 0 {
		t.Errorf("visible %v, idle %v, hits %v", d.Visible(), d.search.Idle(), d.hits)
	}
}
