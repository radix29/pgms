package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/controls/editor"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/propsheet"
	"github.com/radix29/tuikit/widgets"
)

// FindObjectDialog is Tools > Find Object... (Ctrl+P): the objects of one
// database by name, by a column's name or by their definition's text, to show
// in Object Explorer, script or open the Properties of. pgMS's own: gossms has
// none. Names and columns are searched as the text is typed, definitions,
// which the server renders one by one, on Enter alone.
//
// Enter is one rule in every mode: hits that do not answer the form yet are
// searched for; hits that do, the selected one is acted on (the first button).
type FindObjectDialog struct {
	*propsheet.FormDialog
	app *App
	sc  *db.ServerConn

	fText          *widgets.InputField
	ddDatabase     *widgets.DropDown
	databaseChoice *widgets.DropDownBinding[string]
	ddMode         *widgets.DropDown
	modeChoice     *widgets.DropDownBinding[findMode]
	ddKind         *widgets.DropDown
	kindChoice     *widgets.DropDownBinding[NodeType]
	cbSystem       *widgets.CheckBox
	grid           *controls.DataGrid

	// hits are the grid's rows, the answer to found; nil found means the grid
	// is empty for want of a search.
	hits  []foundObject
	found *findQuery
	total int

	// typed counts the form's changes, so a debounced search runs only if
	// nothing changed since.
	typed                  int
	search, dbList, locate latest
}

const (
	findObjectW, findObjectH = 78, 22
	findObjectGridH          = 12
	// findDebounce is how long the text rests before a search follows it.
	findDebounce = 250 * time.Millisecond
)

// findAction is what is done with the selected hit.
type findAction int

const (
	findShow findAction = iota
	findOpen
	findScript
	findProperties
	findClose
)

var findActionLabels = map[findAction]string{
	findShow: "Show in Tree", findOpen: "Open Definition", findScript: "Script As", findProperties: "Properties", findClose: "Close",
}

// findActions are the buttons of each mode, Enter's first.
func findActions(m findMode) []findAction {
	if m == findDefinitions {
		return []findAction{findOpen, findShow, findScript, findProperties, findClose}
	}
	return []findAction{findShow, findScript, findProperties, findClose}
}

// NewFindObjectDialog creates the dialog; show aims it at a database.
func NewFindObjectDialog(app *App) *FindObjectDialog {
	d := &FindObjectDialog{app: app}
	d.fText = widgets.NewInputField("Find:     ", findObjectW, false)
	d.ddDatabase = widgets.NewDropDown("Database: ", nil, 24)
	d.databaseChoice = widgets.BindDropDown[string](d.ddDatabase, nil, nil)
	d.ddMode = widgets.NewDropDown("Look in: ", nil, 14)
	d.modeChoice = widgets.BindDropDown(d.ddMode, findModes, findMode.String)
	d.ddKind = widgets.NewDropDown("Kind:     ", nil, 24)
	d.kindChoice = widgets.BindDropDown(d.ddKind, findNames.kinds(), findKindLabel)
	d.cbSystem = widgets.NewCheckBox("Include system objects")

	d.fText.OnChange = func(string) { d.changed() }
	d.databaseChoice.OnChange = func(string) { d.changed() }
	d.modeChoice.OnChange = func(findMode) { d.modeChanged() }
	d.kindChoice.OnChange = func(NodeType) { d.changed() }
	d.cbSystem.OnChange = func(bool) { d.changed() }

	d.grid = controls.NewDataGrid()
	d.grid.OnCopyRequest = app.copyWithStatus
	d.grid.OnRowDoubleClick = func(int) { d.act(findActions(d.mode())[0]) }
	d.grid.OnMenuItems = d.menuItems

	form := propsheet.NewForm(
		propsheet.NewFieldRow(d.fText),
		besideRow(d.ddDatabase, 2, d.ddMode),
		besideRow(d.ddKind, 2, d.cbSystem),
		propsheet.NewGridRow(d.grid, findObjectGridH),
	)
	d.FormDialog = propsheet.NewFormDialog("Find Object", findObjectW, findObjectH, form, nil)
	d.PaddingTop = 0
	d.StatusLine = true
	d.OnCancel = d.Hide
	d.OnButton = func(i int) { d.press(findActions(d.mode())[i]) }
	d.setButtons()
	d.clearHits()
	return d
}

// showFindObject opens Find Object on sc's database dbName, "" for sc's own.
func (a *App) showFindObject(sc *db.ServerConn, dbName string) {
	if !a.requireConn(sc) {
		return
	}
	if dbName == "" {
		dbName = sc.Server.CurrentDatabase()
	}
	a.findObjectDialog().show(sc, dbName)
}

// show keeps the last text and choices, selected to type over. The hits of a
// definition search stay with them, to walk through; the others are read
// again.
func (d *FindObjectDialog) show(sc *db.ServerConn, dbName string) {
	if d.sc != sc {
		d.sc = sc
		d.clearHits()
	}
	d.databaseChoice.SetValues([]string{dbName})
	d.databaseChoice.Select(dbName)
	d.Show()
	d.fText.SelectAll() // after Show, which resets the fields
	d.loadDatabases()
	if d.mode() != findDefinitions {
		d.found = nil
	}
	d.changed()
}

// Hide closes the dialog and abandons its reads.
func (d *FindObjectDialog) Hide() {
	d.typed++
	d.search.Abandon()
	d.dbList.Abandon()
	d.locate.Abandon()
	d.FormDialog.Hide()
}

func (d *FindObjectDialog) mode() findMode {
	m, _ := d.modeChoice.Selected()
	return m
}

// query is what the form asks now.
func (d *FindObjectDialog) query() findQuery {
	q := findQuery{mode: d.mode(), text: d.fText.Value(), system: d.cbSystem.Checked()}
	q.database, _ = d.databaseChoice.Selected()
	q.kind, _ = d.kindChoice.Selected()
	return q
}

// current reports whether the hits answer the form.
func (d *FindObjectDialog) current() bool { return d.found != nil && *d.found == d.query() }

func (d *FindObjectDialog) setStatus(msg string, isErr bool) { d.Status, d.StatusError = msg, isErr }

func (d *FindObjectDialog) setButtons() {
	d.Buttons = nil
	for _, act := range findActions(d.mode()) {
		d.Buttons = append(d.Buttons, findActionLabels[act])
	}
}

func (d *FindObjectDialog) clearHits() {
	d.hits, d.total, d.found = nil, 0, nil
	d.grid.SetData(d.mode().columns(), nil)
}

// modeChanged offers the kinds the mode finds, keeping the one chosen where it
// is among them.
func (d *FindObjectDialog) modeChanged() {
	kind, _ := d.kindChoice.Selected()
	d.kindChoice.SetValues(d.mode().kinds())
	d.kindChoice.Select(kind)
	d.setButtons()
	d.clearHits()
	d.changed()
}

// changed follows every change of the form. The hits of a name search stay on
// screen until the next ones land; the reads for what the form asked before
// are cancelled.
func (d *FindObjectDialog) changed() {
	d.typed++
	d.search.Abandon()
	d.locate.Abandon()
	switch q := d.query(); {
	case d.current():
		d.restingStatus()
	case q.blank():
		d.clearHits()
		d.restingStatus()
	case q.mode == findDefinitions:
		d.clearHits()
		d.setStatus("Enter searches the definitions, matched as written, case included", false)
	default:
		typed := d.typed
		time.AfterFunc(findDebounce, func() {
			d.app.postAndWake(func() {
				if d.typed == typed && d.Visible() {
					d.run()
				}
			})
		})
	}
}

// restingStatus says what the grid holds, or how the text is read.
func (d *FindObjectDialog) restingStatus() {
	switch {
	case d.found == nil && d.mode() == findDefinitions:
		d.setStatus("Text of a view, function or procedure, as written", false)
	case d.found == nil:
		hint := `; schema.name too`
		if d.mode() == findColumns {
			hint = `; table.column too`
		}
		d.setStatus(filterHint(NodeTables)+hint, false)
	case d.total == 0:
		d.setStatus("Nothing found", false)
	case d.total > len(d.hits):
		d.setStatus(fmt.Sprintf("The first %d of %d found: type more, or pick a kind", len(d.hits), d.total), true)
	default:
		d.setStatus(fmt.Sprintf("%d found", d.total), false)
	}
}

// run searches for what the form asks.
func (d *FindObjectDialog) run() {
	q, sc, app := d.query(), d.sc, d.app
	if q.blank() {
		return
	}
	if !isConnected(sc) {
		d.setStatus(notConnectedMessage, true)
		return
	}
	d.typed++ // a debounced run still waiting is this one
	d.setStatus("Searching "+q.database+"...", false)
	ctx, seq := d.search.BeginTimeout(sc.Server.Context(), childFetchTimeout)
	app.safegoRepair("finding objects", func() {
		if d.search.Done(seq) {
			d.setStatus("The search failed unexpectedly — see the log for details", true)
		}
	}, func() {
		hits, total, err := q.run(ctx, sc.Server.DatabaseRef(q.database))
		rows := make([][]string, len(hits))
		for i, h := range hits {
			rows[i] = h.cells(q.mode)
		}
		app.postAndWake(func() {
			if !d.search.Done(seq) || !d.Visible() {
				return
			}
			if err != nil {
				d.clearHits()
				d.setStatus(displayError(err).Error(), true)
				return
			}
			d.hits, d.total, d.found = hits, total, &q
			d.grid.SetData(q.mode.columns(), rows)
			d.restingStatus()
		})
	})
}

// loadDatabases fills the Database dropdown with those a session can open,
// keeping the selection.
func (d *FindObjectDialog) loadDatabases() {
	app, sc := d.app, d.sc
	ctx, seq := d.dbList.BeginTimeout(sc.Server.Context(), childFetchTimeout)
	app.safego("loading Find Object's database list", func() {
		dbs, err := sc.Server.Databases(ctx, pgmo.ObjectFilter{})
		app.postAndWake(func() {
			if !d.dbList.Done(seq) || !d.Visible() || err != nil {
				return // the database asked for is there to search
			}
			cur, _ := d.databaseChoice.Selected()
			names := backupDatabases(dbs)
			if !slices.Contains(names, cur) {
				names = append([]string{cur}, names...)
			}
			d.databaseChoice.SetValues(names)
			d.databaseChoice.Select(cur)
		})
	})
}

// HandleKey lets the text field's Up, Down, PgUp and PgDn move through the
// hits, so typing, choosing and Enter need no Tab.
func (d *FindObjectDialog) HandleKey(ev *tcell.EventKey) bool {
	if d.Visible() && !d.ButtonsFocused() && d.fText.Focused() && len(d.hits) > 0 && ev.Modifiers() == 0 {
		switch ev.Key() {
		case tcell.KeyUp, tcell.KeyDown, tcell.KeyPgUp, tcell.KeyPgDn:
			d.grid.HandleKey(ev)
			return true
		}
	}
	return d.FormDialog.HandleKey(ev)
}

// press is a button, or Enter in the form: the first one's.
func (d *FindObjectDialog) press(act findAction) {
	if act == findClose {
		d.Hide()
		return
	}
	if !d.current() && !d.ButtonsFocused() {
		if d.search.Idle() { // else it is on its way
			d.run()
		}
		return
	}
	d.act(act)
}

// selected is the hit under the grid's cursor.
func (d *FindObjectDialog) selected() (foundObject, bool) {
	i := d.grid.SelectedRow()
	if d.found == nil || i < 0 || i >= len(d.hits) {
		return foundObject{}, false
	}
	return d.hits[i], true
}

// menuItems is a hit's part of the grid's cell menu.
func (d *FindObjectDialog) menuItems() []controls.MenuItem {
	h, ok := d.selected()
	if !ok {
		return nil
	}
	item := func(label string, act findAction) controls.MenuItem {
		return controls.MenuItem{Label: label, Action: func() { d.act(act) }}
	}
	items := []controls.MenuItem{item("Show in Object Explorer", findShow)}
	if hasDefinition(h.typ) {
		items = append(items, item("Open Definition", findOpen))
	}
	return append(items, item("Script As...", findScript), item(propertiesMenuLabel, findProperties))
}

// hasDefinition reports a type whose definition Open Definition can read.
func hasDefinition(t NodeType) bool {
	switch t {
	case NodeView, NodeMaterializedView, NodeFunction, NodeProcedure, NodeTrigger:
		return true
	}
	return false
}

// act finds the selected hit's node off the UI goroutine, then does act with
// it. The dialog stays until then, saying why if the object is gone.
func (d *FindObjectDialog) act(act findAction) {
	h, ok := d.selected()
	if !ok {
		d.setStatus("Find an object first", true)
		return
	}
	app, sc, q := d.app, d.sc, *d.found
	if !isConnected(sc) {
		d.setStatus(notConnectedMessage, true)
		return
	}
	d.setStatus("Reading "+pgsql.QualifiedName(h.schema, h.name)+"...", false)
	ctx, seq := d.locate.BeginTimeout(sc.Server.Context(), childFetchTimeout)
	app.safegoRepair("reading a found object", func() {
		if d.locate.Done(seq) {
			d.setStatus("Reading the object failed unexpectedly — see the log for details", true)
		}
	}, func() {
		r, err := readFound(ctx, sc, q.database, h, act)
		app.postAndWake(func() {
			if !d.locate.Done(seq) || !d.Visible() {
				return
			}
			if now, ok := d.selected(); !ok || now != h {
				d.restingStatus() // the user moved on to another
				return
			}
			if err != nil {
				d.setStatus(displayError(err).Error(), true)
				return
			}
			d.finish(act, q, r)
		})
	})
}

// foundTarget is what readFound brings back for an action.
type foundTarget struct {
	path       *objectPath
	template   bool   // the database is under Template Databases
	definition string // findOpen's
}

func readFound(ctx context.Context, sc *db.ServerConn, dbName string, h foundObject, act findAction) (foundTarget, error) {
	var r foundTarget
	path, err := locateObject(loaderCtx{ctx: ctx, sc: sc}, dbName, h)
	if err != nil {
		return r, err
	}
	r.path = path
	switch act {
	case findShow:
		dbase, err := sc.Server.DatabaseByName(ctx, dbName)
		if err != nil {
			return r, err
		}
		r.template = dbase.IsTemplate
	case findOpen:
		read := moduleDefinitionText
		if h.typ == NodeView || h.typ == NodeMaterializedView {
			read = viewDefinitionText
		}
		r.definition, err = read(ctx, sc, path.node)
	}
	return r, err
}

// finish does act with the object read.
func (d *FindObjectDialog) finish(act findAction, q findQuery, r foundTarget) {
	app, sc := d.app, d.sc
	d.restingStatus()
	switch act {
	case findShow:
		d.Hide()
		app.focusExplorer()
		app.explorer.Reveal(sc, q.database, r.template, r.path.steps)
	case findOpen:
		d.Hide()
		qp := app.openQueryWithText(sc, q.database, r.definition)
		if q.mode == findDefinitions {
			app.selectDefinitionMatch(qp.editor, q.text)
		}
	case findScript:
		d.showScriptMenu(r.path.node)
	case findProperties:
		show := app.propertiesAction(r.path.node)
		if show == nil {
			d.setStatus("A "+strings.ToLower(nodeTypeName(r.path.node.data.Type))+" has no Properties dialog", true)
			return
		}
		d.Hide()
		show()
	}
}

// showScriptMenu opens the node's Script As verbs over the dialog, which a
// choice closes.
func (d *FindObjectDialog) showScriptMenu(node *explorerNode) {
	items := d.app.scriptMenuItems(node)
	if len(items) == 0 {
		d.setStatus("A system "+strings.ToLower(nodeTypeName(node.data.Type))+" has no script", true)
		return
	}
	if len(items[0].Sub) == 0 {
		d.setStatus("No script: "+items[0].Note, true)
		return
	}
	menu := d.app.contextMenu
	menu.Show(d.InnerRect().X+2, d.ButtonRowY(), d.closingItems(items[0].Sub))
	hoverFirstItem(menu)
}

// closingItems is items, each closing the dialog before it acts.
func (d *FindObjectDialog) closingItems(items []controls.MenuItem) []controls.MenuItem {
	out := slices.Clone(items)
	for i := range out {
		out[i].Sub = d.closingItems(out[i].Sub)
		if run := out[i].Action; run != nil {
			out[i].Action = func() { d.Hide(); run() }
		}
	}
	return out
}

// selectDefinitionMatch selects the first match of text in ed's definition,
// after its header: a name there is not what the search matched. It becomes
// the editor's search, so F3 goes to the next.
func (a *App) selectDefinitionMatch(ed *editor.Editor, text string) {
	script := ed.Text()
	body := definitionBody(script)
	i := strings.Index(script[body:], text)
	if i < 0 {
		// The server renders a view's names by the session's search_path.
		a.setStatus("The match is not in the definition as scripted: its names are written out in full here")
		return
	}
	before := script[:body+i]
	row := strings.Count(before, "\n")
	col := len([]rune(before[strings.LastIndex(before, "\n")+1:]))
	opts := editor.SearchOptions{Query: text, Replace: a.findDialog().Fields().Replace, MatchCase: true}
	_ = ed.SetSearch(opts) // literal: no error
	a.findDialog().AdoptSearch(opts)
	ed.SelectRange(row, col, row, col+len([]rune(text)))
}

// definitionBody is where a CREATE statement's body starts: after its AS, or
// at a SQL-standard body's BEGIN ATOMIC or RETURN; 0 if there is none.
func definitionBody(script string) int {
	for sp := range pgsql.Spans(script) {
		if sp.Kind != pgsql.SpanCode {
			continue
		}
		code := script[sp.Start:sp.End]
		for i := 0; i < len(code); {
			if !core.IsWordRune(rune(code[i])) {
				i++
				continue
			}
			end := i
			for end < len(code) && core.IsWordRune(rune(code[end])) {
				end++
			}
			switch strings.ToLower(code[i:end]) {
			case "as":
				return sp.Start + end
			case "begin", "return":
				return sp.Start + i
			}
			i = end
		}
	}
	return 0
}
