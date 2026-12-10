package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/pgmo/pgmotest"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/dump"
	"github.com/radix29/pgms/internal/scripting"
	"github.com/radix29/tuikit/propsheet"
)

// Generate Scripts (P10.3, gossms generate_scripts_dialog.go): the menu
// item, the two pages, the two engines and the Background Task each run is.

// genScriptsFixture is a dialog on a fake connection whose General page has
// built, pg_dump found (or not, by findErr).
func genScriptsFixture(t *testing.T, findErr error) (*App, *GenerateScriptsDialog, *pgmotest.Fake, *db.ServerConn) {
	t.Helper()
	sc, f := opFake(t)
	a := newTestApp()
	d := NewGenerateScriptsDialog(a)
	d.findPgDump = func(context.Context) (*dump.Client, error) {
		if findErr != nil {
			return nil, findErr
		}
		return &dump.Client{Path: "/fake/pg_dump", Major: 99, Version: "99.1"}, nil
	}
	d.show(sc, pgmotest.DefaultDatabase)
	drainUntil(t, a, func() bool { return d.engine != nil }, "the General page")
	return a, d, f, sc
}

// The database menu offers Generate Scripts..., ungated, after Script
// Database as.
func TestDatabaseMenuOffersGenerateScripts(t *testing.T) {
	sc, _ := opFake(t)
	a := newTestApp()
	node := &explorerNode{label: "appdb", data: nodeData{Type: NodeDatabase, DBName: "appdb", Name: "appdb", conn: sc}}
	labels := menuLabels(a.contextMenuItemsForNode(node))
	i := slices.Index(labels, "Generate Scripts...")
	if i < 0 || i == 0 || labels[i-1] != "Script Database as" {
		t.Fatalf("menu = %v, want Generate Scripts... after Script Database as", labels)
	}
	for _, it := range a.contextMenuItemsForNode(node) {
		if it.Label == "Generate Scripts..." && it.Enabled != nil {
			t.Error("Generate Scripts... is gated; it only reads the catalog")
		}
	}
}

// The defaults: the pgMS engine, no privileges, a new query window, pg_dump
// offered when found.
func TestGenerateScriptsDefaults(t *testing.T) {
	_, d, _, _ := genScriptsFixture(t, nil)
	if d.engine.Selected() != genScriptsPgMS || d.perms.Checked() || d.output.Selected() != genScriptsToQuery {
		t.Error("defaults are not pgMS, no privileges, new query window")
	}
	if !d.engine.OptionEnabled(genScriptsPgDump) || d.engine.Options()[genScriptsPgDump] != "pg_dump 99.1 --schema-only" {
		t.Errorf("pg_dump option = %q enabled %v", d.engine.Options()[genScriptsPgDump], d.engine.OptionEnabled(genScriptsPgDump))
	}
	if d.groups() != nil {
		t.Errorf("an unvisited Objects page chose %v, want every group", d.groups())
	}
}

// No usable pg_dump: its option is greyed and the page says why.
func TestGenerateScriptsWithoutPgDump(t *testing.T) {
	_, d, _, _ := genScriptsFixture(t, dump.ErrNotFound)
	if d.engine.OptionEnabled(genScriptsPgDump) {
		t.Error("pg_dump offered though none was found")
	}
	if d.pgDump != nil {
		t.Error("a client was kept")
	}
	found := false
	for _, line := range formText(d.PageForm(genScriptsGeneralPage)) {
		found = found || strings.Contains(line, "pg_dump was not found on PATH")
	}
	if !found {
		t.Error("the page does not say why pg_dump is not offered")
	}
}

// formText is the text of each of f's notes.
func formText(f *propsheet.Form) []string {
	var out []string
	for _, r := range f.Rows() {
		if n, ok := r.(*propsheet.NoteRow); ok {
			out = append(out, n.Text())
		}
	}
	return out
}

// The Objects page: every group ticked; a subset is passed on, none is
// refused, and pg_dump refuses a subset.
func TestGenerateScriptsObjectsPage(t *testing.T) {
	a, d, _, _ := genScriptsFixture(t, nil)
	d.SelectPage(genScriptsObjectsPage)
	if d.kinds == nil {
		t.Fatal("the Objects page did not build")
	}
	if len(d.kinds.Values()) != len(scripting.ObjectGroups) || d.groups() != nil {
		t.Fatalf("rows %d, groups %v", len(d.kinds.Values()), d.groups())
	}
	d.kinds.Toggle(0, 0) // Schemas off
	if g := d.groups(); len(g) != len(scripting.ObjectGroups)-1 || slices.Contains(g, "Schemas") {
		t.Errorf("groups = %v", g)
	}

	d.engine.SetSelected(genScriptsPgDump)
	d.script()
	if !d.Visible() || len(a.tasks.All()) != 0 {
		t.Error("pg_dump ran on a subset")
	}

	d.engine.SetSelected(genScriptsPgMS)
	for i := range scripting.ObjectGroups {
		if d.kinds.Values()[i][0] {
			d.kinds.Toggle(i, 0)
		}
	}
	d.script()
	if !d.Visible() || len(a.tasks.All()) != 0 {
		t.Error("an empty selection ran")
	}
}

// Script closes the dialog and runs as a Background Task; on a failed read
// the task fails, the status line says so and no window opens.
func TestGenerateScriptsReportsAFailedRead(t *testing.T) {
	a, d, f, _ := genScriptsFixture(t, nil)
	f.On("", pgmotest.Fail(errors.New("catalog read refused")))
	d.script()
	if d.Visible() {
		t.Error("Script left the dialog open")
	}
	if len(a.tasks.All()) != 1 || a.tasks.All()[0].Label != "Generate Scripts: "+pgmotest.DefaultDatabase {
		t.Fatalf("tasks = %v", a.tasks.All())
	}
	task := a.tasks.All()[0]
	drainUntil(t, a, func() bool { return task.Done }, "the task to finish")
	if task.Err == nil || !strings.Contains(task.Err.Error(), "catalog read refused") || task.Cancelled {
		t.Errorf("task = err %v, cancelled %v; want failed on the read", task.Err, task.Cancelled)
	}
	if !strings.HasPrefix(a.statusText, task.Label+" failed:") {
		t.Errorf("status = %q", a.statusText)
	}
	if a.panels.Count() != 0 {
		t.Errorf("a failed script opened %d window(s)", a.panels.Count())
	}
}

// The run's reads have no deadline, Cancel reaches the read in flight, and
// a cancelled run is reported as cancelled and opens no window.
func TestGenerateScriptsCancelStopsTheRun(t *testing.T) {
	a, d, f, _ := genScriptsFixture(t, nil)
	gate := make(chan struct{})
	defer close(gate)
	seen := make(chan context.Context, 1)
	f.On("", func(q pgmotest.Query) pgmotest.Result {
		select {
		case seen <- q.Ctx:
		default:
		}
		return pgmotest.Hold(gate, pgmotest.Rows())(q)
	})
	d.script()
	task := a.tasks.All()[0]
	var ctx context.Context
	drainUntil(t, a, func() bool {
		select {
		case ctx = <-seen:
			return true
		default:
			return false
		}
	}, "a read to reach the server")
	if _, ok := ctx.Deadline(); ok {
		t.Error("the scripting read has a deadline")
	}
	task.Cancel()
	drainUntil(t, a, func() bool { return task.Done }, "the task to finish")
	if !task.Cancelled {
		t.Errorf("task err %v, cancelled %v; want cancelled", task.Err, task.Cancelled)
	}
	if a.statusText != task.Label+" cancelled" {
		t.Errorf("status = %q", a.statusText)
	}
	if a.panels.Count() != 0 {
		t.Errorf("a cancelled script opened %d window(s)", a.panels.Count())
	}
}

// The pg_dump engine runs the client with the privileges choice, and the
// window gets its script without the \restrict lines it could not run.
func TestGenerateScriptsThroughPgDump(t *testing.T) {
	a, d, _, sc := genScriptsFixture(t, nil)
	gotOpts := dump.SchemaOptions{NoPrivileges: true}
	d.runPgDump = func(_ context.Context, c *dump.Client, got *db.ServerConn, dbName string, o dump.SchemaOptions) (string, error) {
		if c != d.pgDump || got != sc || dbName != pgmotest.DefaultDatabase {
			t.Errorf("ran %v on %v/%s", c, got, dbName)
		}
		gotOpts = o
		return "\\restrict k\nCREATE TABLE t ();\n\\unrestrict k\n", nil
	}
	d.engine.SetSelected(genScriptsPgDump)
	d.perms.SetChecked(true)
	d.script()
	task := a.tasks.All()[0]
	drainUntil(t, a, func() bool { return task.Done }, "the task to finish")
	if task.Err != nil || gotOpts.NoPrivileges {
		t.Fatalf("err %v, options %+v; want privileges kept", task.Err, gotOpts)
	}
	qp := a.activeQueryPanel()
	if qp == nil || qp.editor.Text() != "CREATE TABLE t ();\n" {
		t.Fatalf("window = %v", qp)
	}
	// The status line's "Scripted … with pg_dump 99.1" waits for the window's
	// connection, which the fake connection cannot dial.
}

// The Tasks dialog's wording, as gossms's tasks_test.go pins it.
func TestTaskStatusText(t *testing.T) {
	for _, c := range []struct {
		task Task
		want string
	}{
		{Task{Label: "Dump", Progress: -1}, "Dump — running..."},
		{Task{Label: "Dump", Progress: -1, Message: "running pg_dump 18.7"}, "Dump — running pg_dump 18.7"},
		{Task{Label: "Script", Progress: 40, Message: "4 of 10 objects"}, "Script — 40% — 4 of 10 objects"},
		{Task{Label: "Script", Done: true}, "Script — done"},
		{Task{Label: "Script", Done: true, Err: errors.New("boom")}, "Script — failed: boom"},
		{Task{Label: "Script", Done: true, Cancelled: true, Err: context.Canceled}, "Script — cancelled"},
	} {
		if got := taskStatusText(&c.task); got != c.want {
			t.Errorf("taskStatusText = %q, want %q", got, c.want)
		}
	}
}
