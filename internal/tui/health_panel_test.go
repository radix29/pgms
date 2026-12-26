package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/gokit/export"
	"github.com/radix29/pgmo/pgmotest"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/health"
)

// healthCheck is the check of that ID.
func healthCheck(t *testing.T, id string) *health.Check {
	t.Helper()
	c, unknown := health.Select([]string{id})
	if unknown != "" {
		t.Fatalf("no check %s", id)
	}
	return c[0]
}

// healthTestReport has a finding of each severity, one resting on the
// statistics, a check not made, one made in part and one that passed.
func healthTestReport(t *testing.T) *health.Report {
	index := health.Finding{Check: "unused-indexes", Severity: health.Info, Evidence: "0 scans", Counted: true, Explanation: "Unused.",
		Object: health.Object{Kind: health.KindIndex, Schema: "app", Name: "Odd", Table: "t"}, Fix: "DROP INDEX CONCURRENTLY app.\"Odd\";\n"}
	slot := health.Finding{Check: "replication-slots", Severity: health.Critical, Evidence: "lost", Explanation: "Gone.",
		Object: health.Object{Kind: health.KindSlot, Name: "s\n1"}}
	seq := health.Finding{Check: "sequence-limit", Severity: health.Warning, Evidence: "80% used", Explanation: "Soon.",
		Object: health.Object{Kind: health.KindSequence, Schema: "app", Name: "q"}, Fix: "ALTER SEQUENCE app.q AS bigint;\n"}
	return &health.Report{Database: "app", At: time.Date(2026, 12, 26, 9, 0, 0, 0, time.Local),
		StatsReset: time.Date(2026, 12, 1, 8, 0, 0, 0, time.Local),
		Results: []health.Result{
			{Check: healthCheck(t, "invalid-indexes"), Status: health.Passed},
			{Check: healthCheck(t, "unused-indexes"), Status: health.Found, Findings: []health.Finding{index}},
			{Check: healthCheck(t, "sequence-limit"), Status: health.Found, Findings: []health.Finding{seq}, Reason: "2 sequences could not be read"},
			{Check: healthCheck(t, "replication-slots"), Status: health.Found, Findings: []health.Finding{slot}},
			{Check: healthCheck(t, "md5-passwords"), Status: health.NotChecked, Reason: "needs a superuser"},
		}}
}

func healthTestPanel(t *testing.T) *HealthPanel {
	t.Helper()
	a := newTestApp()
	p := NewHealthPanel(a, nil, "app")
	a.panels.AddPanel(p)
	p.SetBounds(0, 0, 140, 40)
	p.setReport(healthTestReport(t))
	return p
}

// states are the rows' Severity and Check columns.
func healthStates(p *HealthPanel) []string {
	var out []string
	for i := range p.rows {
		c := p.rows[i].cells(p.rep)
		out = append(out, c[0]+": "+c[1])
	}
	return out
}

// What was found comes first, the worst at the top; what was not looked at is
// always listed, and what passed only when asked.
func TestHealthPanelRows(t *testing.T) {
	p := healthTestPanel(t)
	want := []string{"Critical: Replication slots", "Warning: Sequences near limit", "Info: Unused indexes",
		"Partly checked: Sequences near limit", "Not checked: MD5 passwords"}
	if got := healthStates(p); !slices.Equal(got, want) {
		t.Errorf("rows %q, want %q", got, want)
	}
	p.Grid.SetSelectedRow(2)
	p.Tools.RunCell(healthToolPassed)
	if got := healthStates(p); !slices.Equal(got, append(want, "Passed: Invalid indexes")) {
		t.Errorf("with the passed: %q", got)
	}
	if row := p.selected(); row == nil || row.finding == nil || row.finding.Object.Name != "Odd" {
		t.Error("the cursor left its finding")
	}
	if got := p.rows[2].cells(p.rep); got[2] != `app."Odd"` || got[3] != "0 scans · statistics counted since 2026-12-01 08:00:00" {
		t.Errorf("a finding resting on the statistics reads %q", got)
	}
	if got := p.rows[0].cells(p.rep)[3]; strings.Contains(got, "statistics") {
		t.Errorf("one that does not reads %q", got)
	}
	if s := p.summary(); s != "1 critical, 1 warning, 1 info · 1 checks passed, 1 NOT CHECKED · statistics counted since 2026-12-01 08:00:00" {
		t.Errorf("summary %q", s)
	}
	text := strings.Join(p.detailLines(&p.rows[2], 80), "\n")
	for _, part := range []string{"unused-indexes", "On        app.t", "Statistics counted since 2026-12-01", "Unused.", `  DROP INDEX CONCURRENTLY app."Odd";`} {
		if !strings.Contains(text, part) {
			t.Errorf("details lack %q:\n%s", part, text)
		}
	}
	if text := strings.Join(p.detailLines(&p.rows[4], 80), "\n"); !strings.Contains(text, "needs a superuser") {
		t.Errorf("details of a check not made:\n%s", text)
	}
}

// An action a finding has no use for is refused with the reason, and a cell
// painted for one row does not act on another.
func TestHealthPanelActionGates(t *testing.T) {
	p := healthTestPanel(t)
	for _, c := range []struct {
		row       int
		goTo, fix string
	}{
		{0, "Object Explorer cannot be taken to a replication slot from here", "There is no script for this finding: its details say what to do"},
		{1, "", ""}, {2, "", ""},
		{4, "Select a finding first", "Select a finding first"},
	} {
		p.Grid.SetSelectedRow(c.row)
		if g, f := p.toolRefusal(healthToolGoTo), p.toolRefusal(healthToolFix); g != c.goTo || f != c.fix {
			t.Errorf("row %d: %q, %q; want %q, %q", c.row, g, f, c.goTo, c.fix)
		}
		for i, item := range p.rowMenuItems() {
			if want := []string{c.goTo, c.fix}[i] == ""; item.Enabled() != want {
				t.Errorf("row %d: %s enabled %v", c.row, item.Label, !want)
			}
		}
	}
	p.Grid.SetSelectedRow(1)
	was := p.Tools.Cells[healthToolFix].LiveID()
	p.Grid.SetSelectedRow(2)
	if p.Tools.Cells[healthToolFix].LiveID() == was {
		t.Error("the Fix cell has one ID for two findings")
	}
	was = p.Tools.Cells[healthToolRun].LiveID()
	p.busy = true
	if p.Tools.Cells[healthToolRun].LiveID() == was {
		t.Error("Refresh and Stop have one ID")
	}
	if p.toolRefusal(healthToolRun) != "" || p.toolRefusal(healthToolBloat) == "" {
		t.Error("while running, Stop is live and Check Bloat is not")
	}
}

// A script says what it is for in comments no name can break out of.
func TestHealthFixScript(t *testing.T) {
	p := healthTestPanel(t)
	row := p.rows[1]
	f := *row.finding
	f.Object.Name, f.Evidence = "x\nDROP TABLE t;", "a\nb"
	row.finding = &f
	lines := strings.Split(healthFixScript(row, p.rep), "\n")
	if len(lines) != 4 || !strings.HasPrefix(lines[0], "-- Health Report, 2026-12-26 09:00:00: ") || !strings.HasPrefix(lines[1], "-- ") ||
		lines[2] != "ALTER SEQUENCE app.q AS bigint;" {
		t.Errorf("%q", lines)
	}
}

// An export has every check, whatever the grid shows.
func TestHealthExport(t *testing.T) {
	p := healthTestPanel(t)
	path := filepath.Join(t.TempDir(), "r.csv")
	if err := writeHealthTable(path, export.FormatCSV, newHealthTable(p.rep), true); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"severity,check,scope,kind,object,evidence,statistics,explanation,fix", "not checked,md5-passwords,server,,,needs a superuser",
		"passed,invalid-indexes,database", "info,unused-indexes,database,index", "counted since 2026-12-01 08:00:00"} {
		if !strings.Contains(string(b), part) {
			t.Errorf("no %q in\n%s", part, b)
		}
	}
}

// A run stopped or failed says so, and never replaces a whole report.
func TestHealthPanelRunStoppedAndFailed(t *testing.T) {
	f := pgmotest.New(t)
	hold := make(chan struct{})
	f.OnRegexp("pg_postmaster_start_time", pgmotest.Hold(hold, pgmotest.Fail(&pgconn.PgError{Severity: "ERROR", Code: "57P03", Message: "starting up"})))
	a := newTestApp()
	p := NewHealthPanel(a, &db.ServerConn{Server: f.Server()}, pgmotest.DefaultDatabase)
	a.panels.AddPanel(p)
	p.SetBounds(0, 0, 140, 40)

	p.Load()
	p.refreshToolLabels()
	if !p.busy || p.Tools.Cells[healthToolRun].Label != "Stop" {
		t.Fatalf("busy %v, label %q", p.busy, p.Tools.Cells[healthToolRun].Label)
	}
	p.HandleKey(tcell.NewEventKey(tcell.KeyF5, "", tcell.ModNone)) // not a Stop
	if p.Grid.Status() != "Checking..." {
		t.Errorf("F5 under a run: %q", p.Grid.Status())
	}
	p.Tools.RunCell(healthToolRun)
	drainUntil(t, a, func() bool { return !p.busy }, "the stop")
	if p.Grid.Status() != "Stopped" || p.rep != nil {
		t.Errorf("status %q", p.Grid.Status())
	}

	rep := healthTestReport(t)
	p.setReport(rep)
	close(hold)
	p.HandleKey(tcell.NewEventKey(tcell.KeyF5, "", tcell.ModNone))
	drainUntil(t, a, func() bool { return !p.busy }, "the failure")
	if s := p.Grid.Status(); p.rep != rep || !strings.Contains(s, "starting up") || !strings.Contains(s, "showing the report of 09:00:00") {
		t.Errorf("status %q", s)
	}

	part := healthTestReport(t)
	p.rep = nil
	p.landed(part, os.ErrDeadlineExceeded, true)
	if s := p.Grid.Status(); p.rep != part || s != "Stopped after 5 checks: the rest were not made" {
		t.Errorf("part of a first report: %q", s)
	}
}
