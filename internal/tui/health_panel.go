package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/health"
	"github.com/radix29/tuikit/containers"
	"github.com/radix29/tuikit/layout"
)

// health_panel.go is the Health Report, pgMS's own: the checks of
// internal/health (the command line's `maint health`) run on one database and
// its server, their findings in a grid, the most severe first, over the
// selected one in full. Its shell is the Server Log viewer's
// (viewer_panel.go). It only reads: a fix is a script opened in a query
// window for the user to run. This file is state, the run and drawing; see
// health_panel_rows.go (the rows and details) and _actions.go.

// HealthPanel is the Health Report of one database. Reads go through the
// Object Explorer connection's pool for it.
type HealthPanel struct {
	*containers.GridDetailView

	app    *App
	conn   *db.ServerConn
	dbName string

	// rep is the last report, nil before the first; rows what the grid shows
	// of it.
	rep  *health.Report
	rows []healthRow
	// bloat adds the check that reads the tables, once it has been asked for;
	// passed lists the checks that found nothing too.
	bloat, passed bool

	// run is the report being made, show the reading of an object to go to.
	run  latest
	show latest
	busy bool
}

// NewHealthPanel creates the panel. Nothing is read until Load runs.
func NewHealthPanel(app *App, sc *db.ServerConn, dbName string) *HealthPanel {
	p := new(HealthPanel{
		GridDetailView: newViewerPanel(app, "─── Selected finding ─── "+layout.ResizeHint, 0.55),
		app:            app, conn: sc, dbName: dbName,
	})
	p.Details.Empty = "Nothing selected"
	p.Details.Key = func() any {
		if row := p.selected(); row != nil {
			return row
		}
		return nil
	}
	p.Details.Lines = func(width int) []string { return p.detailLines(p.selected(), width) }
	p.Grid.SetFillLastColumn(true)
	p.Grid.OnMenuItems = p.rowMenuItems
	p.buildTools()
	return p
}

// Title returns the panel's tab title (Panel interface).
func (p *HealthPanel) Title() string { return "Health Report — " + p.dbName }

// SetActive marks this panel focused (Activatable interface).
func (p *HealthPanel) SetActive(v bool) { p.Focus(v) }

// Close ends the run and any reading for an action (layout.Disposable).
func (p *HealthPanel) Close() {
	p.CancelMouseDrag()
	p.run.Abandon()
	p.show.Abandon()
}

// Draw renders the panel (Panel interface).
func (p *HealthPanel) Draw(s tcell.Screen) {
	p.DrawContent(s)
	p.DrawOverlay(s)
}

func (p *HealthPanel) DrawContent(s tcell.Screen) {
	p.refreshToolLabels()
	p.GridDetailView.DrawContent(s)
}

// HandleKey runs F5 through the Run cell's gate, then the composition's keys.
func (p *HealthPanel) HandleKey(ev *tcell.EventKey) bool {
	if !p.OverlayActive() && ev.Key() == tcell.KeyF5 {
		if !p.busy { // the cell reads Stop meanwhile
			p.Tools.RunCell(healthToolRun)
		}
		return true
	}
	return p.GridDetailView.HandleKey(ev)
}

func (p *HealthPanel) setStatus(s string) { p.Grid.SetStatus(s) }

// Load runs the checks in the background. The report on screen stays until
// the new one is whole.
func (p *HealthPanel) Load() {
	if !isConnected(p.conn) {
		p.setStatus(notConnectedMessage)
		return
	}
	p.show.Abandon()
	var opts health.Options
	if p.bloat {
		// Naming any check leaves out the ones not named.
		for _, c := range health.Checks {
			opts.Checks = append(opts.Checks, c.ID)
		}
	}
	ctx, seq := p.run.Begin(p.conn.Server.Context())
	p.busy = true
	p.setStatus("Checking...")
	opts.Progress = func(done, of int, c *health.Check) {
		p.app.postAndWake(func() {
			if p.busy && p.run.Current(seq) {
				p.setStatus(fmt.Sprintf("Checking %d of %d: %s...", done+1, of, c.Title))
			}
		})
	}
	srv, dbName := p.conn.Server, p.dbName
	p.app.safegoRepair("making the health report", func() {
		if p.run.Done(seq) {
			p.busy = false
			p.setStatus("The health report stopped unexpectedly — see the log for details")
		}
	}, func() {
		rep, err := health.Run(ctx, srv, dbName, opts)
		p.app.postAndWake(func() {
			stopped := ctx.Err() != nil // before Done, which ends ctx itself
			if !p.run.Done(seq) {
				return
			}
			p.busy = false
			p.landed(rep, err, stopped)
		})
	})
}

// landed shows a finished run. One cut short replaces no whole report: with
// one on screen that stays, and without one what ran is shown and called so.
func (p *HealthPanel) landed(rep *health.Report, err error, stopped bool) {
	if err == nil {
		p.setReport(rep)
		p.setStatus(p.summary())
		return
	}
	why := "Stopped"
	if !stopped {
		why = "The health report failed: " + displayError(err).Error()
	}
	switch {
	case p.rep != nil:
		p.setStatus(why + " — showing the report of " + p.rep.At.Format(time.TimeOnly))
	case rep != nil && len(rep.Results) > 0:
		p.setReport(rep)
		p.setStatus(fmt.Sprintf("%s after %d checks: the rest were not made", why, len(rep.Results)))
	default:
		p.setStatus(why)
	}
}

// stop ends the run; its result says so.
func (p *HealthPanel) stop() {
	p.setStatus("Stopping...")
	p.run.Cancel()
}

// summary is the status line: what was found, what was not looked at, and
// since when the statistics count.
func (p *HealthPanel) summary() string {
	found := p.rep.Findings()
	var parts []string
	for i := len(health.Severities()) - 1; i >= 0; i-- {
		n := 0
		for _, f := range found {
			if f.Severity == health.Severity(i) {
				n++
			}
		}
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, health.Severity(i)))
		}
	}
	s := strings.Join(parts, ", ")
	if len(found) == 0 {
		s = "Nothing found"
	}
	s += fmt.Sprintf(" · %d checks passed", p.rep.Count(health.Passed))
	if n := p.rep.Count(health.NotChecked); n > 0 {
		s += fmt.Sprintf(", %d NOT CHECKED", n)
	}
	s += " · statistics " + p.rep.Counted()
	if p.rep.Standby {
		s += ", on this standby alone"
	}
	return s
}

// setReport puts rep on screen, the cursor kept on its finding if that is
// still there.
func (p *HealthPanel) setReport(rep *health.Report) {
	p.rep = rep
	p.showRows()
}

func (p *HealthPanel) showRows() {
	var was healthRow
	if row := p.selected(); row != nil {
		was = *row
	}
	p.rows = healthRows(p.rep, p.passed)
	at := 0
	cells := make([][]string, len(p.rows))
	for i := range p.rows {
		cells[i] = p.rows[i].cells(p.rep)
		if p.rows[i].same(was) {
			at = i
		}
	}
	resetGrid(p.Grid, healthColumns, cells, at)
	p.Details.Scroll = 0
}

// selected is the grid's row, nil for none.
func (p *HealthPanel) selected() *healthRow {
	if i := p.Grid.SelectedRow(); i >= 0 && i < len(p.rows) {
		return &p.rows[i]
	}
	return nil
}

// showHealthReport runs Tools > Health Report on the selected node's
// database, or the connection's own.
func (a *App) showHealthReport() {
	sc, dbName := a.selectedConnTarget()
	if sc == nil {
		a.setStatus(notConnectedMessage)
		return
	}
	a.showHealthReportFor(sc, dbName)
}

// showHealthReportFor opens the Health Report of dbName ("": the connection's
// own). One panel per (connection, database): asking again raises it.
func (a *App) showHealthReportFor(sc *db.ServerConn, dbName string) {
	if !a.requireConn(sc) {
		return
	}
	if dbName == "" {
		dbName = sc.Server.CurrentDatabase()
	}
	idx := a.panels.FindIndex(func(lp layout.Panel) bool {
		p, ok := lp.(*HealthPanel)
		return ok && p.conn == sc && p.dbName == dbName
	})
	if idx < 0 {
		p := NewHealthPanel(a, sc, dbName)
		idx = a.panels.AddPanel(p)
		p.Load()
	}
	a.panels.SetActiveIndex(idx)
	a.focusPanels()
}
