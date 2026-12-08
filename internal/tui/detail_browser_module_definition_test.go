package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo/pgmotest"
	dbconn "github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/core"
)

// The rows pgmo's event trigger, trigger and function reads return, in
// SELECT order (pgmo's own tests hold the full shapes).
var (
	eventTriggerTypes = []uint32{pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID, pgtype.BoolOID, pgtype.TextOID,
		pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextArrayOID, pgtype.TextOID}
	triggerTypes = []uint32{pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.BoolOID, pgtype.TextOID,
		pgtype.TextOID, pgtype.TextOID, pgtype.Int4OID, pgtype.TextArrayOID,
		pgtype.TextOID, pgtype.TextOID, pgtype.TextArrayOID,
		pgtype.TextOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.BoolOID,
		pgtype.TextOID, pgtype.TextOID, pgtype.BoolOID, pgtype.TextOID}
	functionTypes = []uint32{pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.OIDArrayOID, pgtype.TextOID,
		pgtype.BoolOID, pgtype.TextOID, pgtype.TextOID,
		pgtype.TextArrayOID, pgtype.TextArrayOID, pgtype.OIDArrayOID, pgtype.TextArrayOID, pgtype.TextArrayOID,
		pgtype.TextOID, pgtype.TextOID, pgtype.BoolOID, pgtype.TextOID,
		pgtype.TextOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.TextOID, pgtype.Float8OID, pgtype.Float8OID,
		pgtype.TextArrayOID, pgtype.TextArrayOID, pgtype.TextOID, pgtype.BoolOID,
		pgtype.BoolOID, pgtype.TextArrayOID, pgtype.TextArrayOID, pgtype.TextArrayOID, pgtype.BoolArrayOID, pgtype.TextOID}
)

// eventTriggerRow is the event trigger name on ddl_command_end running
// app.log_ddl, for the tags given.
func eventTriggerRow(name string, tags ...string) []any {
	return []any{uint32(70001), name, "own", false, "", "ddl_command_end", "app", "log_ddl", "O", tags, ""}
}

// triggerRow is the trigger name on app.orders with definition def.
func triggerRow(name, def string) []any {
	return []any{uint32(60001), "app", "orders", "r", false, "",
		name, def, int32(5), nil,
		"app", "touch", nil,
		"O", false, false, false, false,
		"", "", false, ""}
}

// functionRow is the function app.f(integer).
func functionRow() []any {
	return []any{uint32(41001), "app", "f", "f", []uint32{23}, "a integer",
		false, "", "own",
		[]string{"i"}, []string{"a"}, []uint32{23}, []string{"integer"}, []string{""},
		"sql", "integer", false, "integer", "i", false, false, false, "s", float64(100), float64(0),
		nil, nil, "", false,
		true, nil, nil, nil, nil, ""}
}

const evtDefinition = "CREATE EVENT TRIGGER audit ON ddl_command_end\n    WHEN TAG IN ('CREATE TABLE')\n    EXECUTE FUNCTION app.log_ddl()"

// A function, a trigger and an event trigger each show their definition in
// a read-only editor over the whole panel body, read from their own
// database; the grid takes no room, the editor takes the focus and the
// clipboard, Tab is left to the App, a panel of any size draws inside its
// bounds, and leaving the object drops the editor.
func TestObjectDetailsShowTheDefinition(t *testing.T) {
	const funcDef = "CREATE OR REPLACE FUNCTION app.f(a integer)\n RETURNS integer\n LANGUAGE sql\nAS $function$SELECT a$function$\n"
	for _, tc := range []struct {
		name  string
		data  nodeData
		rules func(*pgmotest.Fake)
		want  string
	}{
		{"event trigger", nodeData{Type: NodeEventTrigger, Name: "audit"}, func(f *pgmotest.Fake) {
			f.On("FROM pg_catalog.pg_event_trigger et", rowsOf(eventTriggerTypes, eventTriggerRow("audit", "CREATE TABLE")))
		}, evtDefinition},
		{"trigger", nodeData{Type: NodeTrigger, Schema: "app", Table: "orders", Name: "touch_orders"}, func(f *pgmotest.Fake) {
			f.On("FROM pg_catalog.pg_trigger tg", rowsOf(triggerTypes,
				triggerRow("touch_orders", "CREATE TRIGGER touch_orders BEFORE INSERT ON app.orders FOR EACH ROW EXECUTE FUNCTION app.touch()")))
		}, "CREATE TRIGGER touch_orders BEFORE INSERT ON app.orders FOR EACH ROW EXECUTE FUNCTION app.touch()"},
		{"function", nodeData{Type: NodeFunction, Schema: "app", Name: "f", Args: "integer"}, func(f *pgmotest.Fake) {
			f.On("WHERE p.prokind IN ('f', 'w')", rowsOf(functionTypes, functionRow()))
			f.On("pg_catalog.pg_get_functiondef(p.oid)", rowsOf([]uint32{pgtype.TextOID, pgtype.TextOID}, []any{"SELECT a", funcDef}))
		}, strings.TrimRight(funcDef, "\n")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := pgmotest.New(t)
			tc.rules(f.Database("appdb"))
			a, db, sc := detailsApp(f)
			db.SetBounds(3, 3, 90, 25)
			data := tc.data
			data.DBName, data.conn = "appdb", sc
			node := &explorerNode{label: data.Name, data: data}

			db.ShowNodeDetails(a, node)
			drainUntil(t, a, func() bool { return db.run.Idle() }, "the definition")
			p := db.objectPane
			if p == nil {
				t.Fatal("no object view")
			}
			body := core.Rect{X: 3, Y: 4, W: 90, H: 24}
			if got := p.definition.Text(); got != tc.want {
				t.Errorf("definition =\n%q\nwant\n%q", got, tc.want)
			}
			if !p.definition.ReadOnly() || p.definition.Bounds() != body {
				t.Errorf("editor read-only %v, bounds %v; want read-only over %v", p.definition.ReadOnly(), p.definition.Bounds(), body)
			}
			if r := db.grid.Bounds(); r.W != 0 || r.H != 0 || len(db.rowObjs) != 0 {
				t.Errorf("grid bounds %v, %d row objects; want none", r, len(db.rowObjs))
			}

			db.SetActive(true)
			if db.FocusedClipboardTarget() != p.definition || db.grid.Focused() {
				t.Error("the editor is not the panel's only focus and clipboard target")
			}
			p.definition.SelectAll()
			db.HandleKey(tcell.NewEventKey(tcell.KeyRune, "x", tcell.ModNone))
			p.definition.Paste("y")
			if p.definition.Text() != tc.want || p.definition.SelectedText() != tc.want {
				t.Error("the read-only definition took an edit or lost its selection")
			}
			if db.HandleKey(tcell.NewEventKey(tcell.KeyTab, "", tcell.ModNone)) {
				t.Error("the object view kept Tab")
			}

			for _, size := range [][2]int{{90, 25}, {1, 2}, {0, 0}} {
				db.SetBounds(3, 3, size[0], size[1])
				scr := core.NewBuffer(100, 35)
				core.FillRect(scr, core.Rect{W: 100, H: 35}, '#', tcell.StyleDefault)
				db.Draw(scr)
				for y := range 35 {
					for x := range 100 {
						if text, _, _ := scr.Get(x, y); !db.rect.Contains(x, y) && text != "#" {
							t.Fatalf("a %v panel drew outside its bounds at (%d,%d)", size, x, y)
						}
					}
				}
			}

			db.ShowNodeDetails(a, nil)
			if db.objectPane != nil || db.FocusedClipboardTarget() == p.definition {
				t.Error("leaving the object kept its editor")
			}
		})
	}
}

// Through the App: the editor is the clipboard target once the panel has
// the focus; F5 refetches, an unchanged definition keeping the selection and
// caret, a changed one replacing the text, a failed read its reason as
// comments; Tab returns the focus to Object Explorer.
func TestObjectDefinitionThroughTheApp(t *testing.T) {
	f := pgmotest.New(t)
	def := "CREATE TRIGGER t BEFORE INSERT ON app.orders FOR EACH ROW EXECUTE FUNCTION app.touch()"
	var fail error
	f.Database("appdb").On("FROM pg_catalog.pg_trigger tg", func(pgmotest.Query) pgmotest.Result {
		if fail != nil {
			return pgmotest.Result{Err: fail}
		}
		return pgmotest.Result{Types: triggerTypes, Rows: [][]any{triggerRow("t", def)}}
	})
	a := newFrameApp(100, 30)
	sc := &dbconn.ServerConn{Server: f.Server()}
	db := a.detailBrowser
	node := &explorerNode{label: "t", data: nodeData{Type: NodeTrigger, DBName: "appdb", Schema: "app", Table: "orders", Name: "t", conn: sc}}
	db.ShowNodeDetails(a, node)
	drainUntil(t, a, func() bool { return db.run.Idle() }, "the trigger's definition")
	ed := db.objectPane.definition

	a.focusPanels()
	a.handleKey(key(tcell.KeyCtrlA))
	if a.activeClipboardTarget() != ed || ed.SelectedText() != def {
		t.Fatal("Ctrl+A did not select the definition through the App")
	}
	row, col := ed.CursorPos()

	a.handleKey(key(tcell.KeyF5))
	drainUntil(t, a, func() bool { return db.run.Idle() }, "the unchanged refetch")
	if r, c := ed.CursorPos(); db.objectPane.definition != ed || ed.SelectedText() != def || r != row || c != col {
		t.Error("an unchanged Refresh lost the editor, its selection or its caret")
	}

	def = "CREATE TRIGGER t AFTER INSERT ON app.orders FOR EACH ROW EXECUTE FUNCTION app.touch()"
	db.RefreshCurrent(a)
	drainUntil(t, a, func() bool { return db.run.Idle() }, "the changed refetch")
	if ed.Text() != def || ed.HasSelection() {
		t.Errorf("changed definition = %q, selection %v", ed.Text(), ed.HasSelection())
	}

	fail = errors.New("permission denied for table orders")
	db.RefreshCurrent(a)
	drainUntil(t, a, func() bool { return db.run.Idle() }, "the failed refetch")
	if got := ed.Text(); !strings.HasPrefix(got, "-- Definition unavailable: ") || !strings.Contains(got, fail.Error()) {
		t.Errorf("failed read shows %q", got)
	}

	a.handleKey(key(tcell.KeyTab))
	if a.focus != focusOnExplorer || ed.Focused() {
		t.Error("Tab did not return the focus to Object Explorer")
	}
}

// Every line of a failure's message stays a SQL comment, whatever its line
// breaks, and none is added (gossms 959fac1).
func TestDefinitionErrorLinesStayCommented(t *testing.T) {
	for name, nl := range map[string]string{"LF": "\n", "CRLF": "\r\n", "CR": "\r"} {
		got := definitionErrorText(errors.New("read failed" + nl + "second" + nl + "third"))
		if want := "-- Definition unavailable: read failed\n-- second\n-- third"; got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

// One event trigger name in two databases shows each database's own; a
// reselected one is served from the cache.
func TestObjectDefinitionStaysInItsDatabase(t *testing.T) {
	f := pgmotest.New(t)
	f.Database("one").On("FROM pg_catalog.pg_event_trigger et", rowsOf(eventTriggerTypes, eventTriggerRow("audit", "CREATE TABLE")))
	f.Database("two").On("FROM pg_catalog.pg_event_trigger et", rowsOf(eventTriggerTypes, eventTriggerRow("audit")))
	a, db, sc := detailsApp(f)
	db.SetBounds(0, 0, 80, 20)
	first := &explorerNode{label: "audit", data: nodeData{Type: NodeEventTrigger, DBName: "one", Name: "audit", conn: sc}}
	second := &explorerNode{label: "audit", data: first.data}
	second.data.DBName = "two"
	want := map[string]string{
		"one": evtDefinition,
		"two": "CREATE EVENT TRIGGER audit ON ddl_command_end\n    EXECUTE FUNCTION app.log_ddl()",
	}
	for _, n := range []*explorerNode{first, second, first} {
		db.ShowNodeDetails(a, n)
		drainUntil(t, a, func() bool { return db.run.Idle() }, "the definition")
		if got := db.objectPane.definition.Text(); got != want[n.data.DBName] {
			t.Errorf("%s shows %q", n.data.DBName, got)
		}
	}
	if n := len(f.Database("one").Queries()); n != 1 {
		t.Errorf("database one read %d times, want 1 (the reselect from the cache)", n)
	}
}

// A definition still in flight when the selection moves on — to another
// object, to nothing — never reaches the editor or the cache.
func TestObjectDefinitionDropsASupersededRead(t *testing.T) {
	for _, next := range []string{"another object", "nothing"} {
		t.Run(next, func(t *testing.T) {
			f := pgmotest.New(t)
			gate := make(chan struct{})
			f.Database("appdb").On("FROM pg_catalog.pg_event_trigger et", func(q pgmotest.Query) pgmotest.Result {
				if q.Arg(0) == "slow" {
					<-gate
				}
				name, _ := q.Arg(0).(string)
				return pgmotest.Result{Types: eventTriggerTypes, Rows: [][]any{eventTriggerRow(name)}}
			})
			a, db, sc := detailsApp(f)
			db.SetBounds(0, 0, 80, 20)
			slow := &explorerNode{data: nodeData{Type: NodeEventTrigger, DBName: "appdb", Name: "slow", conn: sc}}
			db.ShowNodeDetails(a, slow)
			ed := db.objectPane.definition
			switch next {
			case "another object":
				db.ShowNodeDetails(a, &explorerNode{data: nodeData{Type: NodeEventTrigger, DBName: "appdb", Name: "fast", conn: sc}})
				drainUntil(t, a, func() bool { return db.run.Idle() }, "the second definition")
			case "nothing":
				db.ShowNodeDetails(a, nil)
			}
			close(gate)
			settleDetails(a)
			if _, cached := db.cache[slow]; cached || strings.Contains(ed.Text(), "slow") {
				t.Error("the superseded read reached the cache or its editor")
			}
			switch {
			case next == "another object" && !strings.Contains(db.objectPane.definition.Text(), "fast"):
				t.Errorf("the second object shows %q", db.objectPane.definition.Text())
			case next == "nothing" && db.objectPane != nil:
				t.Error("a superseded read brought the object view back")
			}
		})
	}
}
