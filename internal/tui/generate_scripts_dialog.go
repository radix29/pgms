package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/dump"
	"github.com/radix29/pgms/internal/scripting"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/loop"
	"github.com/radix29/tuikit/propsheet"
	"github.com/radix29/tuikit/widgets"
)

// generate_scripts_dialog.go is a database's "Generate Scripts...": its user
// objects, their rows, or both, as one script that replays into an empty
// database. gossms's script-only sheet (0b3f3c51): General holds the choices,
// Objects a checklist. Everything is ticked, and the Objects page is not read
// unless opened, so Script at once is the whole schema. The script is opened
// or written, never executed; generate_scripts_run.go runs it.
//
// There are two engines. pgMS's own is pgmo's ScriptDatabaseObjectList
// (through scripting.DatabaseObjects), in dependency order, schema only. The
// local pg_dump, offered when one is found that can dump the server
// (internal/dump), is the only one that writes data (--inserts); it can pick
// tables, views and sequences alone (--table).

// Content choices of the Content row, in row order.
const (
	genScriptsSchema = iota
	genScriptsData
	genScriptsBoth
)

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

// The sheet's pages.
const (
	genScriptsGeneralPage = iota
	genScriptsObjectsPage
)

// genScriptsProbeTimeout bounds `pg_dump --version`.
const genScriptsProbeTimeout = 10 * time.Second

// GenerateScriptsDialog is the Generate Scripts dialog.
type GenerateScriptsDialog struct {
	*propsheet.PropertySheet

	app    *App
	sc     *db.ServerConn
	dbName string

	// findPgDump locates the client in dir (Options' client tools
	// directory, empty for PATH) and runPgDump runs it: findPgDump and
	// runPgDump, fakes in tests.
	findPgDump func(ctx context.Context, dir string) (*dump.Client, error)
	runPgDump  func(ctx context.Context, c *dump.Client, sc *db.ServerConn, dbName string, o dump.ScriptOptions, w io.Writer) ([]string, error)
	// pgDump is the client the General page found, nil when none can dump
	// this server.
	pgDump *dump.Client

	// The General page's rows, nil until it has built.
	engine  *propsheet.RadioRow
	content *propsheet.RadioRow
	perms   *propsheet.CheckRow
	output  *propsheet.RadioRow

	// objects is the Objects page; nil until it has loaded.
	objects *genScriptsObjects
	// cancelLoad stops the Objects page's read when the sheet closes; nil when
	// none is running.
	cancelLoad context.CancelFunc
	loadSeq    int
}

// NewGenerateScriptsDialog creates the dialog and wires its callbacks.
func NewGenerateScriptsDialog(app *App) *GenerateScriptsDialog {
	d := &GenerateScriptsDialog{app: app, findPgDump: findPgDump, runPgDump: runPgDump}
	d.PropertySheet = propsheet.NewPropertySheet("Generate Scripts")
	d.SetScriptOnly(true)
	d.OnLoadPage = d.onLoadPage
	d.OnScript = d.script
	d.OnClose = d.stopLoad
	return d
}

// showGenerateScriptsFor opens Generate Scripts on one database.
func (a *App) showGenerateScriptsFor(sc *db.ServerConn, dbName string) {
	if sc != nil && sc.IsEntra() && !sc.EntraActive() {
		a.setStatus(entraRecoveryMessage)
		return
	}
	if !a.requireConn(sc) {
		return
	}
	a.generateScriptsDialog().show(sc, dbName)
}

func (d *GenerateScriptsDialog) show(sc *db.ServerConn, dbName string) {
	d.stopLoad()
	d.sc, d.dbName = sc, dbName
	d.pgDump, d.engine, d.content, d.perms, d.output, d.objects = nil, nil, nil, nil, nil, nil
	d.SetHeader("Database: "+dbName, sc.Label())
	d.SetPages([]string{"General", "Objects"})
	d.Show()
}

func (d *GenerateScriptsDialog) stopLoad() {
	if d.cancelLoad != nil {
		d.cancelLoad()
		d.cancelLoad = nil
	}
}

// onLoadPage builds a page. The General page first looks for pg_dump off
// the UI goroutine.
func (d *GenerateScriptsDialog) onLoadPage(page, seq int) {
	if page == genScriptsObjectsPage {
		d.loadObjects(seq)
		return
	}
	if d.sc.IsEntra() {
		d.SetPageForm(page, seq, d.generalForm(nil, errors.New(entraUnsupportedMessage)))
		return
	}
	find, server, dir := d.findPgDump, d.sc.Server.Version(), d.app.cfg.ClientToolsDir
	d.app.safegoRepair("looking for pg_dump", func() { d.SetPageError(page, seq, loop.ErrTaskPanicked) }, func() {
		ctx, cancel := context.WithTimeout(context.Background(), genScriptsProbeTimeout)
		defer cancel()
		c, err := find(ctx, dir)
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
	if d.sc != nil && d.sc.IsEntra() {
		c, dumpErr = nil, errors.New(entraUnsupportedMessage)
	}
	pgDumpLabel := "pg_dump"
	if dumpErr == nil {
		pgDumpLabel = c.String()
	}
	d.engine = propsheet.Radio("Engine", []string{"pgMS", pgDumpLabel}, genScriptsPgMS)
	d.content = propsheet.Radio("Content", []string{"Schema", "Data", "Schema and data"}, genScriptsSchema)
	d.perms = propsheet.Check("Include privileges", false)
	d.output = propsheet.Radio("Output", []string{"New query window", "File"}, genScriptsToQuery)
	engineNote := "Only pg_dump writes data, as INSERT statements. It can pick tables, views " +
		"and sequences alone, and then writes no schema, type or extension they need."
	if dumpErr != nil {
		d.engine.SetOptionEnabled(genScriptsPgDump, false)
		engineNote = "Data needs pg_dump, which is not offered: " + dumpErr.Error() + "."
	}

	// Data always goes to a file: a query window holds a script whole.
	output := genScriptsToQuery
	d.output.SetOnChange(func(i int) { output = i })
	sync := func() {
		dumping := d.engine.Selected() == genScriptsPgDump
		if !dumping {
			d.content.SetSelected(genScriptsSchema)
		}
		d.content.SetOptionEnabled(genScriptsData, dumping)
		d.content.SetOptionEnabled(genScriptsBoth, dumping)
		d.perms.SetEnabled(d.content.Selected() != genScriptsData)
		data := d.content.Selected() != genScriptsSchema
		d.output.SetOptionEnabled(genScriptsToQuery, !data)
		if data {
			d.output.SetSelected(genScriptsToFile)
		} else {
			d.output.SetSelected(output)
		}
	}
	d.engine.SetOnChange(func(int) { sync() })
	d.content.SetOnChange(func(int) { sync() })
	sync()

	return propsheet.NewForm(
		propsheet.Section("Script"),
		propsheet.Static("Database", d.dbName),
		d.engine,
		propsheet.Note(engineNote),
		d.content,
		d.perms,
		propsheet.Section("Destination"),
		d.output,
		propsheet.Note("A script with data goes to a file."),
		propsheet.Section("Notes"),
		propsheet.Note("Schema: every user object, or those ticked under Objects, in an order a replay into an "+
			"empty database accepts. Privileges add each object's GRANTs and the default privileges. "+
			"Owners are always scripted."),
		propsheet.Note("Not scripted: the database itself, roles and tablespaces, system objects and "+
			"extension members (CREATE EXTENSION makes them). Without data, sequences' current values too. "+
			"Run the script connected to the database to fill."),
	)
}

// loadObjects reads the checklist in the background.
func (d *GenerateScriptsDialog) loadObjects(seq int) {
	d.stopLoad()
	sc, dbName := d.sc, d.dbName
	// No timeout: it is a round trip per table. Closing the sheet cancels it.
	ctx, cancel := context.WithCancel(sc.Server.Context())
	d.objects, d.cancelLoad, d.loadSeq = nil, cancel, seq
	done := func() {
		if d.loadSeq == seq { // not a newer read's
			d.stopLoad()
		}
	}
	d.app.safegoRepair("listing objects to script", func() {
		done()
		d.SetPageError(genScriptsObjectsPage, seq, loop.ErrTaskPanicked)
	}, func() {
		list, err := scripting.SelectableObjects(ctx, sc.Server, dbName)
		d.app.postAndWake(func() {
			done()
			if err != nil {
				d.SetPageError(genScriptsObjectsPage, seq, err)
				return
			}
			p := newGenScriptsObjects(list)
			if d.SetPageForm(genScriptsObjectsPage, seq, p.form()) {
				d.objects = p
			}
		})
	})
}

// genScriptsRequest is the script the pages describe.
type genScriptsRequest struct {
	engine  int
	dump    dump.ScriptOptions
	perms   bool
	objects func(pgmo.ScriptedObject) bool // pgMS's choice, nil for all
}

// request is genScriptsRequest, or a message for what is missing or refused.
func (d *GenerateScriptsDialog) request() (genScriptsRequest, string) {
	content := d.content.Selected()
	r := genScriptsRequest{engine: d.engine.Selected()}
	r.perms = content != genScriptsData && d.perms.Checked()
	r.dump = dump.ScriptOptions{Schema: content != genScriptsData, Data: content != genScriptsSchema,
		NoPrivileges: !r.perms}
	if r.engine == genScriptsPgMS && r.dump.Data {
		return r, "Only pg_dump writes data."
	}
	if d.objects == nil {
		return r, ""
	}
	picked, all := d.objects.picked()
	if all {
		return r, "" // nothing left out: also what was created since the list was read
	}
	if r.engine == genScriptsPgMS {
		if len(picked) == 0 {
			return r, "Tick an object under Objects."
		}
		r.objects = scripting.Selection(picked)
		return r, ""
	}
	rows := false
	for _, o := range picked {
		switch o.Kind {
		case pgmo.ScriptedTable, pgmo.ScriptedMaterializedView:
			rows = true
		case pgmo.ScriptedSequence:
		case pgmo.ScriptedView, pgmo.ScriptedForeignTable:
			if !r.dump.Schema {
				continue // no rows of its own to dump
			}
		default:
			if !r.dump.Schema {
				continue
			}
			return r, "pg_dump picks only tables, views and sequences: untick the " + string(o.Kind) +
				" objects, tick everything, or choose the pgMS engine."
		}
		r.dump.Tables = append(r.dump.Tables, dump.TablePattern(o.Schema, o.Name))
	}
	switch {
	case !r.dump.Schema && !rows:
		return r, "Tick a table under Objects."
	case len(r.dump.Tables) == 0:
		return r, "Tick an object under Objects."
	}
	return r, ""
}

// readyRequest is request once the pages can answer it. It says on the sheet
// why they can't, and reports false.
func (d *GenerateScriptsDialog) readyRequest() (genScriptsRequest, bool) {
	var r genScriptsRequest
	var missing string
	switch {
	// A list being read again would lose the ticks made in the last one.
	case d.engine == nil || d.cancelLoad != nil:
		missing = "Still loading — try again in a moment."
	case d.sc.IsEntra() && d.engine.Selected() == genScriptsPgDump:
		missing = entraUnsupportedMessage
	case d.sc.IsEntra() && !d.sc.EntraActive():
		missing = entraRecoveryMessage
	case d.engine.Selected() == genScriptsPgDump && d.pgDump == nil:
		missing = "pg_dump is not offered: choose the pgMS engine."
	default:
		r, missing = d.request()
	}
	if missing != "" {
		d.SetMessage(missing, true)
		return r, false
	}
	return r, true
}

// script is the Script button: ask for the file, if one is wanted, over the
// sheet, so that Cancel there returns to the choices; then close and run.
func (d *GenerateScriptsDialog) script() {
	if _, ok := d.readyRequest(); !ok {
		return // no file is worth asking for yet
	}
	a, sc, dbName := d.app, d.sc, d.dbName
	run := func(path string) {
		// Read here, not before the prompt: a desktop picker leaves the sheet
		// usable, and what it shows now is what the user expects scripted.
		r, ok := d.readyRequest()
		if !ok {
			return
		}
		d.Dismiss()
		if a.requireConn(sc) {
			d.run(sc, dbName, r, path)
		}
	}
	if d.output.Selected() == genScriptsToFile {
		content := d.content // this showing's: a sheet reopened under the picker has its own
		a.chooseSaveFile("Script To File", scriptFileName(nodeData{Type: NodeDatabase, DBName: dbName, Name: dbName}), run,
			func() bool { return d.Visible() && d.content == content })
		return
	}
	run("")
}

// run scripts r into path, or a query window for "".
func (d *GenerateScriptsDialog) run(sc *db.ServerConn, dbName string, r genScriptsRequest, path string) {
	a := d.app
	if r.engine == genScriptsPgDump {
		c, runDump := d.pgDump, d.runPgDump
		a.runScriptTask(sc, dbName, path, "running "+c.String(),
			func(ctx context.Context, w io.Writer, _ func(int, string)) (scriptResult, error) {
				// psql meta-commands the window would send as SQL; a file
				// keeps them for psql.
				var window strings.Builder
				out := w
				if path == "" {
					out = &window
				}
				warnings, err := runDump(ctx, c, sc, dbName, r.dump, out)
				if err != nil {
					return scriptResult{}, err
				}
				if path == "" {
					if _, err := io.WriteString(w, dump.StripRestrict(window.String())); err != nil {
						return scriptResult{}, err
					}
				}
				res := scriptResult{msg: "Scripted " + dbName + " with " + c.String()}
				if len(warnings) > 0 {
					res.suffix = fmt.Sprintf(" (%d warnings: %s)", len(warnings), warnings[0])
				}
				return res, nil
			})
		return
	}
	a.runScriptTask(sc, dbName, path, "reading the catalog",
		func(ctx context.Context, w io.Writer, progress func(int, string)) (scriptResult, error) {
			res, err := scripting.DatabaseObjects(ctx, sc.Server, dbName, scripting.DatabaseObjectsOptions{
				IncludePermissions: r.perms, Select: r.objects, Progress: func(done, total int) {
					pct := 100
					if total > 0 {
						pct = done * 100 / total
					}
					progress(pct, fmt.Sprintf("%d of %d objects", done, total))
				}})
			if err != nil {
				return scriptResult{}, err
			}
			if _, err := io.WriteString(w, res.Text); err != nil {
				return scriptResult{}, err
			}
			return scriptResult{msg: fmt.Sprintf("Scripted %d objects", res.Objects), suffix: res.StatusSuffix()}, nil
		})
}

// genScriptsObjects is the Objects page: every object that can be picked, a
// filter, and all or none of what the filter shows.
type genScriptsObjects struct {
	items []*genScriptsObject
	grid  *propsheet.FilterGrid[*genScriptsObject]
	kinds *propsheet.SelectRow
	count *propsheet.HintRow
}

type genScriptsObject struct {
	obj    pgmo.ScriptedObject
	ticked bool
}

// name is the object as the list shows it: its Label less the kind, which
// has its own column, so a routine shows its argument types.
func (o *genScriptsObject) name() string {
	return strings.TrimPrefix(o.obj.Label, string(o.obj.Kind)+" ")
}

const genScriptsAllKinds = "All kinds"

func newGenScriptsObjects(list []pgmo.ScriptedObject) *genScriptsObjects {
	p := &genScriptsObjects{count: propsheet.Hint()}
	kinds := []string{genScriptsAllKinds}
	for _, o := range list {
		p.items = append(p.items, &genScriptsObject{obj: o, ticked: true})
		if k := string(o.Kind); !slices.Contains(kinds, k) {
			kinds = append(kinds, k)
		}
	}
	p.kinds = propsheet.Select("Kind", kinds, 0)
	p.kinds.SetDirtyTracked(false)
	p.kinds.SetOnChange(func(string) { p.grid.SetItems(p.items) })
	p.grid = propsheet.NewFilterGrid(propsheet.FilterGridSpec[*genScriptsObject]{
		Headers: []string{"Script", "Kind", "Object"}, Height: 14,
		FilterLabel: "Filter", FilterWidth: 28,
		Match: p.shows,
		Cells: func(o *genScriptsObject) []string {
			tick := "[ ]"
			if o.ticked {
				tick = "[x]"
			}
			return []string{tick, string(o.obj.Kind), o.name()}
		},
	})
	p.grid.BindCellToggle(0, func(o *genScriptsObject) {
		o.ticked = !o.ticked
		p.showCount()
	})
	p.grid.SetItems(p.items)
	p.showCount()
	return p
}

func (p *genScriptsObjects) form() *propsheet.Form {
	return propsheet.NewForm(
		p.kinds,
		p.grid.Filter,
		propsheet.Buttons(
			widgets.NewButton("Tick Shown", func() { p.tickShown(true) }),
			widgets.NewButton("Untick Shown", func() { p.tickShown(false) })),
		p.grid.Row,
		p.count,
		propsheet.Note("Indexes, constraints, triggers and policies follow their table, and a schema what is "+
			"ticked in it. The pgMS script's header warns of what a ticked object needs that is unticked. "+
			"With pg_dump, tick a partitioned table's partitions for their rows."),
	)
}

// shows reports whether the Kind row and the filter term let o through.
func (p *genScriptsObjects) shows(o *genScriptsObject, term string) bool {
	k := p.kinds.Value()
	return (k == genScriptsAllKinds || k == string(o.obj.Kind)) && core.MatchesAny(term, o.name())
}

func (p *genScriptsObjects) tickShown(v bool) {
	for _, o := range p.items {
		if p.shows(o, p.grid.Filter.Value()) {
			o.ticked = v
		}
	}
	p.grid.Refresh()
	p.showCount()
}

func (p *genScriptsObjects) showCount() {
	picked, _ := p.picked()
	p.count.Set(fmt.Sprintf("%d of %d objects ticked", len(picked), len(p.items)))
}

// picked is the ticked objects, and whether that is all of them.
func (p *genScriptsObjects) picked() (out []pgmo.ScriptedObject, all bool) {
	for _, o := range p.items {
		if o.ticked {
			out = append(out, o.obj)
		}
	}
	return out, len(out) == len(p.items)
}

// findPgDump is the pg_dump engine's client.
func findPgDump(ctx context.Context, dir string) (*dump.Client, error) {
	return dump.Find(ctx, dump.PgDump, dir)
}

// runPgDump is the pg_dump engine's run, on the connection's own options.
func runPgDump(ctx context.Context, c *dump.Client, sc *db.ServerConn, dbName string, o dump.ScriptOptions, w io.Writer) ([]string, error) {
	if sc.IsEntra() {
		return nil, errors.New(entraUnsupportedMessage)
	}
	co, err := sc.ToolOptions(ctx, db.RoleExplorer)
	if err != nil {
		return nil, err
	}
	return c.Script(ctx, co, sc.Server.Version(), dbName, o, w)
}
