package tui

import (
	"context"
	"fmt"
	"time"

	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/dump"
	"github.com/radix29/pgms/internal/scripting"
	"github.com/radix29/tuikit/loop"
	"github.com/radix29/tuikit/propsheet"
	"github.com/radix29/tuikit/widgets"
)

// generate_scripts_dialog.go is a database's "Generate Scripts...": its user
// objects as one script that replays into an empty database, in dependency
// order (pgmo's ScriptDatabaseObjectList, through scripting.DatabaseObjects —
// what the command line will call). gossms's script-only sheet
// (1613e24866d7, generate_scripts_dialog.go), with two PostgreSQL additions:
// an Objects page limiting the script to some kinds of object (pgmo's
// ObjectScriptOptions.Kinds, scripting.ObjectGroups), and a second engine,
// the local `pg_dump --schema-only`, offered when one is found on PATH that
// can dump the server (internal/dump). The script is opened or written,
// never executed.
//
// The script is at least one round trip per object, so a large database
// takes minutes. The dialog closes at Script and the run is a Background
// Task with progress and Cancel, under no timeout (gossms learned that a
// 30 s one threw large databases' work away).

// Output choices of the Output row, in row order.
const (
	genScriptsToQuery = iota
	genScriptsToFile
)

// Engine choices of the Engine row, in row order.
const (
	genScriptsPgMS = iota
	genScriptsPgDump
)

// genScriptsProbeTimeout bounds `pg_dump --version`.
const genScriptsProbeTimeout = 10 * time.Second

// GenerateScriptsDialog is the Generate Scripts dialog.
type GenerateScriptsDialog struct {
	*propsheet.PropertySheet

	app    *App
	sc     *db.ServerConn
	dbName string

	// findPgDump locates the client and runPgDump runs it: dump.FindPgDump
	// and runPgDump, fakes in tests.
	findPgDump func(context.Context) (*dump.Client, error)
	runPgDump  func(ctx context.Context, c *dump.Client, sc *db.ServerConn, dbName string, o dump.SchemaOptions) (string, error)
	// pgDump is the client the General page found, nil when none can dump
	// this server.
	pgDump *dump.Client

	// The General page's rows, nil until it has built; kinds is the Objects
	// page's grid, nil until that page is first shown (every group).
	engine *propsheet.RadioRow
	perms  *propsheet.CheckRow
	output *propsheet.RadioRow
	kinds  *propsheet.ToggleGridRow
}

// The sheet's pages.
const (
	genScriptsGeneralPage = iota
	genScriptsObjectsPage
)

// NewGenerateScriptsDialog creates the dialog and wires its callbacks.
func NewGenerateScriptsDialog(app *App) *GenerateScriptsDialog {
	d := &GenerateScriptsDialog{app: app, findPgDump: dump.FindPgDump, runPgDump: runPgDump}
	d.PropertySheet = propsheet.NewPropertySheet("Generate Scripts")
	d.SetScriptOnly(true)
	d.OnLoadPage = d.onLoadPage
	d.OnScript = d.script
	return d
}

// showGenerateScriptsFor opens Generate Scripts on one database.
func (a *App) showGenerateScriptsFor(sc *db.ServerConn, dbName string) {
	if !a.requireConn(sc) {
		return
	}
	a.generateScriptsDialog().show(sc, dbName)
}

func (d *GenerateScriptsDialog) show(sc *db.ServerConn, dbName string) {
	d.sc, d.dbName = sc, dbName
	d.pgDump, d.engine, d.perms, d.output, d.kinds = nil, nil, nil, nil, nil
	d.SetHeader("Database: "+dbName, sc.Label())
	d.SetPages([]string{"General", "Objects"})
	d.Show()
}

// onLoadPage builds a page. The General page first looks for pg_dump off
// the UI goroutine; the Objects page has nothing to read.
func (d *GenerateScriptsDialog) onLoadPage(page, seq int) {
	if page == genScriptsObjectsPage {
		d.SetPageForm(page, seq, d.objectsForm())
		return
	}
	find, server := d.findPgDump, d.sc.Server.Version()
	d.app.safegoRepair("looking for pg_dump", func() { d.SetPageError(page, seq, loop.ErrTaskPanicked) }, func() {
		ctx, cancel := context.WithTimeout(context.Background(), genScriptsProbeTimeout)
		defer cancel()
		c, err := find(ctx)
		if err == nil {
			err = c.CheckServer(server)
		}
		d.app.postAndWake(func() {
			form := d.generalForm(c, err)
			if d.SetPageForm(page, seq, form) && err == nil {
				d.pgDump = c
			}
		})
	})
}

// generalForm is the General page: c is the pg_dump found, or why none can
// be used (dumpErr).
func (d *GenerateScriptsDialog) generalForm(c *dump.Client, dumpErr error) *propsheet.Form {
	pgDumpLabel := "pg_dump --schema-only"
	if dumpErr == nil {
		pgDumpLabel = c.String() + " --schema-only"
	}
	d.engine = propsheet.Radio("Engine", []string{"pgMS", pgDumpLabel}, genScriptsPgMS)
	engineNote := "pg_dump writes its own script of the same objects: every kind, " +
		"in its order, with the session settings it needs."
	if dumpErr != nil {
		d.engine.SetOptionEnabled(genScriptsPgDump, false)
		engineNote = "pg_dump is not offered: " + dumpErr.Error() + "."
	}
	d.perms = propsheet.Check("Include privileges", false)
	d.output = propsheet.Radio("Output", []string{"New query window", "File"}, genScriptsToQuery)
	return propsheet.NewForm(
		propsheet.Section("Objects"),
		propsheet.Static("Database", d.dbName),
		propsheet.Note("Every user object, or the kinds chosen on Objects, in an order a replay into an "+
			"empty database accepts: schemas, extensions, types, functions and procedures, sequences, "+
			"tables without their foreign keys, views and materialized views by dependency, then "+
			"indexes, triggers, foreign keys and policies; event triggers last."),
		propsheet.Section("Engine"),
		d.engine,
		propsheet.Note(engineNote),
		propsheet.Section("Options"),
		d.perms,
		propsheet.Note("Adds each object's GRANTs and the database's default privileges. "+
			"Owners are always scripted."),
		propsheet.Section("Destination"),
		d.output,
		propsheet.Note("Not scripted: data, the database itself, roles and tablespaces, system objects, "+
			"extension members (CREATE EXTENSION makes them) and sequences' current values. "+
			"Run the script connected to the database to fill."),
	)
}

// objectsForm is the Objects page: one row per scripting.ObjectGroups
// entry, every one ticked.
func (d *GenerateScriptsDialog) objectsForm() *propsheet.Form {
	d.kinds = propsheet.NewToggleGrid([]string{"Script", "Object type"}, []int{0}, 16)
	setAll := func(on bool) {
		text := make([][]string, len(scripting.ObjectGroups))
		values := make([][]bool, len(scripting.ObjectGroups))
		for i, g := range scripting.ObjectGroups {
			text[i], values[i] = []string{g.Label}, []bool{on}
		}
		d.kinds.SetRows(text, values)
	}
	setAll(true)
	return propsheet.NewForm(
		propsheet.Section("Object types"),
		propsheet.Note("The pgMS engine scripts the kinds ticked; a kind left out still takes its "+
			"place in the order of the rest. Run a partial script where what it names already exists."),
		d.kinds,
		propsheet.Buttons(
			widgets.NewButton("Select All", func() { setAll(true) }),
			widgets.NewButton("Clear All", func() { setAll(false) })),
	)
}

// groups is the Objects page's choice: nil for every group, as when the
// page was never shown.
func (d *GenerateScriptsDialog) groups() []string {
	if d.kinds == nil {
		return nil
	}
	out := []string{}
	for i, v := range d.kinds.Values() {
		if v[0] {
			out = append(out, scripting.ObjectGroups[i].Label)
		}
	}
	if len(out) == len(scripting.ObjectGroups) {
		return nil
	}
	return out
}

// script is the Script button: check the choices, close, script as a
// Background Task, then open or save the result.
func (d *GenerateScriptsDialog) script() {
	if d.engine == nil || d.perms == nil || d.output == nil {
		d.SetMessage("Still loading — try again in a moment.", true)
		return
	}
	groups := d.groups()
	usePgDump := d.engine.Selected() == genScriptsPgDump && d.pgDump != nil
	switch {
	case groups != nil && len(groups) == 0:
		d.SetMessage("Tick at least one object type on Objects.", true)
		return
	case groups != nil && usePgDump:
		d.SetMessage("pg_dump scripts every object type: tick them all on Objects, or choose the pgMS engine.", true)
		return
	}
	sc, dbName, pgDump, run := d.sc, d.dbName, d.pgDump, d.runPgDump
	perms, toFile := d.perms.Checked(), d.output.Selected() == genScriptsToFile
	d.Dismiss()
	a := d.app
	if !a.requireConn(sc) {
		return
	}

	// Parented on the connection, so a disconnect cancels it.
	task, ctx := a.tasks.Start(sc.Server.Context(), "Generate Scripts: "+dbName)
	a.setStatus(task.Label + " started — Tools > Background Tasks to follow or cancel it")
	deliver := func(text, msg string) {
		if toFile {
			a.saveScriptAs(nodeData{Type: NodeDatabase, DBName: dbName, Name: dbName}, text)
			a.setStatus(msg)
			return
		}
		a.openQueryWithTextThen(sc, dbName, text, func() { a.setStatus(msg) })
	}
	// safegoRepair: only the posted tasks.Finish finishes the task, and a
	// panic past it would leave one the status bar counts as running forever.
	repair := func() { a.tasks.Finish(task, loop.ErrTaskPanicked) }
	if usePgDump {
		task.Progress, task.Message = -1, "running "+pgDump.String()
		a.safegoRepair("running pg_dump", repair, func() {
			text, err := run(ctx, pgDump, sc, dbName, dump.SchemaOptions{NoPrivileges: !perms})
			a.postAndWake(func() {
				a.tasks.Finish(task, err)
				if err != nil {
					return
				}
				if !toFile {
					// psql meta-commands the window would send as SQL; a file
					// keeps them for psql.
					text = dump.StripRestrict(text)
				}
				deliver(text, "Scripted "+dbName+" with "+pgDump.String())
			})
		})
		return
	}
	task.Message = "reading the catalog"
	a.safegoRepair("generating scripts", repair, func() {
		// Whole-percent steps only: one postAndWake per object would queue
		// thousands of redraws on a large database.
		last := -1
		progress := func(done, total int) {
			pct := 100
			if total > 0 {
				pct = done * 100 / total
			}
			if pct != last {
				last = pct
				a.tasks.Progress(task, pct, fmt.Sprintf("%d of %d objects", done, total))
			}
		}
		r, err := scripting.DatabaseObjects(ctx, sc.Server, dbName, scripting.DatabaseObjectsOptions{
			IncludePermissions: perms, Groups: groups, Progress: progress})
		a.postAndWake(func() {
			a.tasks.Finish(task, err)
			if err != nil {
				return
			}
			deliver(r.Text, fmt.Sprintf("Scripted %d objects", r.Objects)+r.StatusSuffix())
		})
	})
}

// runPgDump is the pg_dump engine's run, on the connection's own options.
func runPgDump(ctx context.Context, c *dump.Client, sc *db.ServerConn, dbName string, o dump.SchemaOptions) (string, error) {
	co, err := db.ToOptions(sc.Opts, db.RoleExplorer)
	if err != nil {
		return "", err
	}
	return c.SchemaOnly(ctx, co, sc.Server.Version(), dbName, o)
}
