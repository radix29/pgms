package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/radix29/gokit/export"
	"github.com/radix29/gokit/fileutil"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/health"
	"github.com/radix29/tuikit/controls"
)

// health_panel_actions.go is the Health Report's toolbar and what it does
// with the selected finding: show its object in Object Explorer, open its fix
// in a query window; and Export.

// Toolbar cell indexes, in buildTools' order.
const (
	healthToolRun = iota
	healthToolGoTo
	healthToolFix
	healthToolPassed
	healthToolBloat
	healthToolExport
)

func (p *HealthPanel) buildTools() {
	p.Tools.Cells = []controls.ToolCell{
		// Refresh and Stop are one cell: a press on the one still painted must
		// not do the other.
		{LiveID: func() string { return fmt.Sprintf("run:%t", p.busy) }, Action: func() {
			if p.busy {
				p.stop()
				return
			}
			p.Load()
		}},
		{Label: "Go to Object", LiveID: p.rowID("goto"), Action: p.goToObject},
		{Label: "Open Fix Script", LiveID: p.rowID("fix"), Action: p.openFix},
		{LiveID: func() string { return fmt.Sprintf("passed:%t", p.passed) }, Action: func() {
			p.passed = !p.passed
			p.showRows()
		}},
		{LiveID: func() string { return fmt.Sprintf("bloat:%t", p.bloat) }, Action: func() {
			p.bloat = !p.bloat
			p.Load()
		}},
		{ID: "export", Label: "Export ▾", Action: func() {
			p.Tools.ShowMenu(p.app.contextMenu, healthToolExport, p.Bounds(), p.exportItems())
		}},
	}
	p.Tools.Disabled = func(i int) bool { return p.toolRefusal(i) != "" }
	p.Tools.Reason, p.Tools.Status = p.toolRefusal, p.app.setStatus
	p.Tools.ReasonOnly = true
	p.refreshToolLabels()
}

// rowID names a command and the row it would act on (ToolCell.LiveID).
func (p *HealthPanel) rowID(command string) func() string {
	return func() string {
		if row := p.selected(); row != nil {
			return command + ":" + row.result.Check.ID + ":" + row.object()
		}
		return command + ":none"
	}
}

func (p *HealthPanel) refreshToolLabels() {
	label := func(i int, on bool, yes, no string) {
		p.Tools.Cells[i].Label = no
		if on {
			p.Tools.Cells[i].Label = yes
		}
	}
	label(healthToolRun, p.busy, "Stop", "Refresh")
	label(healthToolPassed, p.passed, "Hide Passed", "Show Passed")
	label(healthToolBloat, p.bloat, "Leave Out Bloat", "Check Bloat")
}

// toolRefusal is why cell i does nothing now, "" when it does.
func (p *HealthPanel) toolRefusal(i int) string {
	switch i {
	case healthToolGoTo:
		return p.goToRefusal()
	case healthToolFix:
		return p.fixRefusal()
	case healthToolBloat:
		if p.busy {
			return "The checks are running: stop them first"
		}
	case healthToolPassed, healthToolExport:
		if p.rep == nil {
			return "There is no report yet"
		}
	}
	return ""
}

// healthNodes are the object kinds Object Explorer can be taken to.
var healthNodes = map[health.ObjectKind]NodeType{
	health.KindTable:            NodeTable,
	health.KindMaterializedView: NodeMaterializedView,
	health.KindIndex:            NodeIndex,
	health.KindSequence:         NodeSequence,
	health.KindSchema:           NodeSchema,
}

func (p *HealthPanel) goToRefusal() string {
	row := p.selected()
	switch {
	case row == nil || row.finding == nil:
		return "Select a finding first"
	case healthNodes[row.finding.Object.Kind] == NodeServer:
		return fmt.Sprintf("Object Explorer cannot be taken to a %s from here", row.finding.Object.Kind)
	}
	return ""
}

func (p *HealthPanel) fixRefusal() string {
	row := p.selected()
	switch {
	case row == nil || row.finding == nil:
		return "Select a finding first"
	case row.finding.Fix == "":
		return "There is no script for this finding: its details say what to do"
	}
	return ""
}

// rowMenuItems are the selected row's actions, in the grid's cell menu.
func (p *HealthPanel) rowMenuItems() []controls.MenuItem {
	item := func(label string, refusal func() string, act func()) controls.MenuItem {
		return controls.MenuItem{Label: label, Action: act, Enabled: func() bool { return refusal() == "" }}
	}
	return []controls.MenuItem{item("Go to Object", p.goToRefusal, p.goToObject), item("Open Fix Script", p.fixRefusal, p.openFix)}
}

// openFix opens the selected finding's script in a query window, in the
// database it is for; the user reads and runs it.
func (p *HealthPanel) openFix() {
	if p.fixRefusal() != "" || !p.app.requireConn(p.conn) {
		return
	}
	row := p.selected()
	dbName := p.dbName
	if o := row.finding.Object; o.Kind == health.KindDatabase {
		dbName = o.Name
	}
	p.app.openQueryWithText(p.conn, dbName, healthFixScript(*row, p.rep))
}

// healthFixScript is a finding's script under what it is for.
func healthFixScript(r healthRow, rep *health.Report) string {
	f := r.finding
	return fmt.Sprintf("-- Health Report, %s: %s %s: %s\n-- %s\n%s", rep.At.Format(time.DateTime), r.result.Check.Title, f.Object.Kind,
		pgsql.CommentSafe(f.Object.String()), pgsql.CommentSafe(r.evidence(rep)), f.Fix)
}

// goToObject selects the finding's object in Object Explorer. Where it is
// listed is read first; a user who has gone elsewhere meanwhile is left
// there.
func (p *HealthPanel) goToObject() {
	if p.goToRefusal() != "" || !p.app.requireConn(p.conn) {
		return
	}
	row, sc, dbName := p.selected(), p.conn, p.dbName
	o := row.finding.Object
	p.app.setStatus("Reading " + o.String() + "...")
	ctx, seq := p.show.BeginTimeout(sc.Server.Context(), childFetchTimeout)
	p.app.safegoRepair("reading a finding's object", func() {
		if p.show.Done(seq) {
			p.app.setStatus("Reading the object failed unexpectedly — see the log for details")
		}
	}, func() {
		steps, template, err := healthObjectSteps(ctx, sc, dbName, o)
		p.app.postAndWake(func() {
			if !p.show.Done(seq) || p.app.panels.ActivePanel() != p || !p.app.panels.Focused() || p.selected() != row {
				return
			}
			if err != nil {
				p.app.setStatus(displayError(err).Error())
				return
			}
			p.app.setStatus("")
			p.app.focusExplorer()
			p.app.explorer.Reveal(sc, dbName, template, steps)
		})
	})
}

// healthObjectSteps is where Object Explorer lists o, and whether its
// database is under Template Databases.
func healthObjectSteps(ctx context.Context, sc *db.ServerConn, dbName string, o health.Object) ([]nodeKey, bool, error) {
	l := loaderCtx{ctx: ctx, sc: sc}
	dbase, err := sc.Server.DatabaseByName(ctx, dbName)
	if err != nil {
		return nil, false, err
	}
	switch o.Kind {
	case health.KindSchema:
		return []nodeKey{{Type: NodeSchemas, DBName: dbName}, {Type: NodeSchema, DBName: dbName, Name: o.Name}}, dbase.IsTemplate, nil
	case health.KindIndex:
		// Under its relation's Indexes.
		rel := nodeData{Type: NodeTable, DBName: dbName, Schema: o.Schema, Name: o.Table}
		if o.OnView {
			rel.Type = NodeMaterializedView
		}
		path, err := locateRelation(l, rel, false)
		if err != nil {
			return nil, false, err
		}
		return append(path.steps, partFolder(rel, NodeIndexes).key(),
			nodeData{Type: NodeIndex, DBName: dbName, Schema: o.Schema, Name: o.Name, Table: o.Table}.key()), dbase.IsTemplate, nil
	}
	path, err := locateRelation(l, nodeData{Type: healthNodes[o.Kind], DBName: dbName, Schema: o.Schema, Name: o.Name}, false)
	if err != nil {
		return nil, false, err
	}
	return path.steps, dbase.IsTemplate, nil
}

// exportItems are Export's formats, Export Results' own.
func (p *HealthPanel) exportItems() []controls.MenuItem {
	items := make([]controls.MenuItem, len(resultsExportFormats))
	for i, f := range resultsExportFormats {
		items[i] = controls.MenuItem{Label: f.label, Action: func() { p.export(f.format, f.ext) }}
	}
	return items
}

// export writes the whole report, the checks that passed or were not made
// included, whatever the grid shows.
func (p *HealthPanel) export(f export.Format, ext string) {
	if p.rep == nil {
		return
	}
	table := newHealthTable(p.rep)
	name := "health-" + strings.Map(fileNameRune, p.dbName) + "-" + p.rep.At.Format("20060102") + "." + ext
	p.app.fileDialog().ShowSave("Export Health Report", name, func(path string) {
		neutralize := !p.app.cfg.ExportKeepFormulas
		p.app.setStatus("Exporting the health report to " + path + "...")
		p.app.safego("exporting the health report", func() {
			err := writeHealthTable(path, f, table, neutralize)
			p.app.postAndWake(func() {
				if err != nil {
					p.app.setStatus(fmt.Sprintf("Export failed: %v", err))
					return
				}
				p.app.setStatus(fmt.Sprintf("Exported %d row(s) to %s", len(table), path))
			})
		})
	})
}

func writeHealthTable(path string, f export.Format, t healthTable, neutralize bool) error {
	st, err := fileutil.CreateStream(path, 0o644)
	if err != nil {
		return err
	}
	kinds := make([]export.Kind, len(healthExportColumns)) // all text
	if err := export.WriteTable(st, f, healthExportColumns, kinds, t, neutralize); err != nil {
		st.Abort()
		return err
	}
	return st.Commit()
}

// fileNameRune keeps a database's name to what every file system takes.
func fileNameRune(r rune) rune {
	if strings.ContainsRune(`/\:*?"<>| `, r) || r < ' ' {
		return '_'
	}
	return r
}
