package tui

import (
	"fmt"
	"strings"

	"github.com/radix29/gokit/export"
	"github.com/radix29/pgms/internal/health"
	"github.com/radix29/tuikit/core"
)

// health_panel_rows.go is the Health Report's rows: the findings by severity,
// then the checks that could not be made, then on request those that passed;
// the details of one; and the same as an export's table.

// healthColumns are the grid's.
var healthColumns = []string{"Severity", "Check", "Object", "Evidence"}

// healthRow is a finding, or with finding nil a check without one: not made,
// made in part, or passed.
type healthRow struct {
	result  *health.Result
	finding *health.Finding
}

// healthRows are rep's: findings, the most severe first; what was not looked
// at, which a report without findings must not hide; and with passed the
// checks that found nothing.
func healthRows(rep *health.Report, passed bool) []healthRow {
	if rep == nil {
		return nil
	}
	byID := map[string]*health.Result{}
	for i := range rep.Results {
		byID[rep.Results[i].Check.ID] = &rep.Results[i]
	}
	var rows []healthRow
	found := rep.Findings()
	for i := range found {
		rows = append(rows, healthRow{byID[found[i].Check], &found[i]})
	}
	add := func(keep func(*health.Result) bool) {
		for i := range rep.Results {
			if r := &rep.Results[i]; keep(r) {
				rows = append(rows, healthRow{result: r})
			}
		}
	}
	add(func(r *health.Result) bool { return r.Reason != "" })
	if passed {
		add(func(r *health.Result) bool { return r.Status == health.Passed })
	}
	return rows
}

// same reports that r and o are about one thing: a check's finding on one
// object, or the check itself.
func (r healthRow) same(o healthRow) bool {
	switch {
	case o.result == nil || r.result.Check != o.result.Check || (r.finding == nil) != (o.finding == nil):
		return false
	case r.finding == nil:
		return true
	}
	return r.finding.Object == o.finding.Object
}

// state is the row's Severity column: the finding's, or how the check ended.
func (r healthRow) state() string {
	switch {
	case r.finding != nil:
		s := r.finding.Severity.String()
		return strings.ToUpper(s[:1]) + s[1:]
	case r.result.Status == health.Found:
		return "Partly checked"
	case r.result.Status == health.NotChecked:
		return "Not checked"
	}
	return "Passed"
}

// evidence is the figures, with since when they count for a finding that
// rests on the statistics; or why the check was not made.
func (r healthRow) evidence(rep *health.Report) string {
	if r.finding == nil {
		return r.result.Reason
	}
	s := r.finding.Evidence
	if r.finding.Counted {
		s += " · statistics " + rep.Counted()
	}
	return s
}

func (r healthRow) object() string {
	if r.finding == nil {
		return ""
	}
	return r.finding.Object.String()
}

func (r healthRow) cells(rep *health.Report) []string {
	return []string{r.state(), r.result.Check.Title, oneLine(r.object()), oneLine(r.evidence(rep))}
}

// healthLabelW is the width of the details pane's labels.
const healthLabelW = 10

// detailLines are r in full, wrapped to w.
func (p *HealthPanel) detailLines(r *healthRow, w int) []string {
	if r == nil || w < 3 { // the texts are indented by two
		return nil
	}
	var lines []string
	field := func(label, v string) {
		if v != "" {
			lines = append(lines, fmt.Sprintf("%-*s%s", healthLabelW, label, oneLine(v)))
		}
	}
	text := func(label, v string, wrap bool) {
		if v == "" {
			return
		}
		lines = append(lines, label)
		for _, para := range strings.Split(strings.TrimRight(v, "\n"), "\n") {
			if !wrap {
				lines = append(lines, "  "+para)
				continue
			}
			for _, line := range core.WrapText(para, w-2) {
				lines = append(lines, "  "+line)
			}
		}
	}
	field("Check", fmt.Sprintf("%s (%s, the %s's)", r.result.Check.Title, r.result.Check.ID, r.result.Check.Scope))
	if r.finding == nil {
		field("Result", r.state())
		text("Reason", r.result.Reason, true)
		return lines
	}
	f := r.finding
	field("Severity", r.state())
	field("Object", string(f.Object.Kind)+" "+f.Object.String())
	if f.Object.Table != "" {
		field("On", f.Object.Schema+"."+f.Object.Table)
	}
	text("Evidence", f.Evidence, true)
	if f.Counted {
		since := "Statistics " + p.rep.Counted()
		if p.rep.Standby {
			since += ", on this standby alone"
		}
		text("", since, true)
	}
	text("What it means", f.Explanation, true)
	text("Fix script (nothing runs until you run it)", f.Fix, false)
	return lines
}

// healthExportColumns are an export's, which has every check, passed or not.
var healthExportColumns = []string{"severity", "check", "scope", "kind", "object", "evidence", "statistics", "explanation", "fix"}

// healthTable is a report as an export.Table.
type healthTable [][]string

func (t healthTable) Len() int                 { return len(t) }
func (t healthTable) Row(i int) []string       { return t[i] }
func (t healthTable) IsNull(row, col int) bool { return t[row][col] == "" }

var _ export.Table = healthTable(nil)

func newHealthTable(rep *health.Report) healthTable {
	var t healthTable
	for _, r := range healthRows(rep, true) {
		row := []string{strings.ToLower(r.state()), r.result.Check.ID, string(r.result.Check.Scope), "", r.object(), r.result.Reason, "", "", ""}
		if f := r.finding; f != nil {
			row[3], row[5], row[7], row[8] = string(f.Object.Kind), f.Evidence, f.Explanation, f.Fix
			if f.Counted {
				row[6] = rep.Counted()
			}
		}
		t = append(t, row)
	}
	return t
}
