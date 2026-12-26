package cmd

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/radix29/gokit/slicex"

	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/cli/spec"
	"github.com/radix29/pgms/internal/health"
)

// maint health: the Health Report panel's checks (internal/health) on a
// command line. pgMS's own: gossms has no such report.

const (
	optCheck       = "check"
	optMinSeverity = "min-severity"
)

// healthCheckIDs are the checks --check takes, in the report's order.
func healthCheckIDs() []string {
	return slicex.Map(health.Checks, func(c *health.Check) string { return c.ID })
}

func healthCommands(d Deps) []*spec.Command {
	return []*spec.Command{{
		Path:    []string{"maint", "health"},
		Summary: "Report what is wrong or wasteful in the connection's database and its server",
		Description: "Runs a list of read-only checks on the connection's database (-d) and on the server: invalid, duplicate and " +
			"unused indexes, foreign keys without an index, tables without a primary key, overdue vacuums, transaction ID age, " +
			"sequences near their limit, old transactions, replication slots, cache and checkpoint figures, and security. " +
			"The set findings has a row per finding, the most severe first, with its evidence and, where there is one, the script " +
			"that would fix it: nothing is changed, and the script is yours to read and run. The set checks has a row per check run " +
			"with its status: passed, found, or not_checked with the reason (a privilege, the server's version, a time limit of " +
			"30 seconds). not_checked is not passed: a warning counts them, and a check named with --check that could not run " +
			"ends the command PARTIAL (exit 10). Findings are an answer, not a failure: exit 0. A finding with counted true rests on " +
			"the statistics counted since counted_since (null: never reset), on this server alone. --check runs only those named; " +
			"bloat, which reads the tables (pgstattuple_approx), runs only so. --min-severity keeps the findings at or above it.",
		Options: append(ConnectOptions(),
			spec.Option{Name: optCheck, Type: spec.TypeList, Enum: healthCheckIDs(), Help: "Only these checks"},
			spec.Option{Name: optMinSeverity, Type: spec.TypeEnum, Enum: health.Severities(), Default: health.Info.String(),
				Help: "Only findings at least this severe"},
		),
		Class: spec.ClassRead,
		Run:   d.maintHealth,
		Examples: []string{
			"pgms maint health -p prod-ro -d sales --min-severity warning",
			"pgms maint health -p prod-ro -d sales --check unused-indexes,duplicate-indexes -o json",
			"pgms maint health -p dev -d sales --check bloat",
		},
	}}
}

func (d Deps) maintHealth(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	least, _ := health.ParseSeverity(inv.Values[optMinSeverity].(string))
	ids, _ := inv.Values[optCheck].([]string)
	res := &output.Result{}
	dbase, done, err := d.connectDatabase(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer done()
	rep, err := health.Run(ctx, dbase.Server(), dbase.Name, health.Options{Checks: ids})
	if err != nil && (rep == nil || len(rep.Results) == 0) {
		return res, readError(err)
	}

	all := rep.Findings()
	kept := slices.DeleteFunc(slices.Clone(all), func(f health.Finding) bool { return f.Severity < least })
	res.Fields = []output.Field{
		{Key: "database", Value: dbase.Name},
		{Key: "standby", Value: boolText(rep.Standby)},
		{Key: "statsReset", Value: statsResetText(rep)},
		{Key: "checksPassed", Value: strconv.Itoa(rep.Count(health.Passed))},
		{Key: "checksFound", Value: strconv.Itoa(rep.Count(health.Found))},
		{Key: "checksNotChecked", Value: strconv.Itoa(rep.Count(health.NotChecked))},
	}
	for i := len(health.Severities()) - 1; i >= 0; i-- {
		n := 0
		for _, f := range all {
			if f.Severity == health.Severity(i) {
				n++
			}
		}
		res.Fields = append(res.Fields, output.Field{Key: health.Severity(i).String(), Value: strconv.Itoa(n)})
	}
	res.Sets = []output.Set{findingsSet(rep, kept), healthChecksSet(rep)}
	if err != nil {
		return res, readError(err) // cut short: what ran is kept
	}

	if hidden := len(all) - len(kept); hidden > 0 {
		res.Warnings = append(res.Warnings, fmt.Sprintf("%s below %s not listed", countOf(hidden, "finding"), least))
	}
	var not []string
	for _, r := range rep.Results {
		switch {
		case r.Status == health.NotChecked:
			not = append(not, r.Check.ID)
		case r.Reason != "":
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s saw only part: %s", r.Check.ID, r.Reason))
		}
	}
	if len(not) == 0 {
		return res, nil
	}
	msg := fmt.Sprintf("%d of %d checks were not made: %s", len(not), len(rep.Results), strings.Join(not, ", "))
	const why = "The set checks has the reason for each."
	if len(ids) > 0 {
		return res, output.NewError(output.CodePartial, msg, why)
	}
	res.Warnings = append(res.Warnings, msg+". "+why)
	return res, nil
}

// statsResetText is when the database's statistics were last reset, "never",
// or "unknown".
func statsResetText(rep *health.Report) string {
	switch {
	case rep.StatsUnknown:
		return "unknown"
	case rep.StatsReset.IsZero():
		return "never"
	}
	return *timeCell(rep.StatsReset)
}

func findingsSet(rep *health.Report, findings []health.Finding) output.Set {
	set := output.Set{Name: "findings", Columns: []output.Column{
		{Name: "severity", Type: "text"}, {Name: "check", Type: "text"}, {Name: "kind", Type: "text"},
		{Name: "schema", Type: "text", Nullable: true}, {Name: "name", Type: "text"}, {Name: "table", Type: "text", Nullable: true},
		{Name: "evidence", Type: "text"}, {Name: "counted", Type: "bool"}, {Name: "counted_since", Type: "timestamptz", Nullable: true},
		{Name: "explanation", Type: "text"}, {Name: "fix", Type: "text", Nullable: true},
	}}
	for _, f := range findings {
		var since *string
		if f.Counted {
			since = timeCell(rep.StatsReset)
		}
		set.Rows = append(set.Rows, []*string{ptr(f.Severity.String()), ptr(f.Check), ptr(kindOf(string(f.Object.Kind))),
			nonEmpty(f.Object.Schema), ptr(f.Object.Name), nonEmpty(f.Object.Table), ptr(f.Evidence), boolCell(f.Counted), since,
			ptr(f.Explanation), nonEmpty(f.Fix)})
	}
	set.TotalRowCount = len(set.Rows)
	return set
}

func healthChecksSet(rep *health.Report) output.Set {
	set := output.Set{Name: "checks", Columns: []output.Column{
		{Name: "check", Type: "text"}, {Name: "title", Type: "text"}, {Name: "scope", Type: "text"}, {Name: "status", Type: "text"},
		{Name: "findings", Type: "int4"}, {Name: "reason", Type: "text", Nullable: true}, {Name: "duration_ms", Type: "int8"},
	}}
	for _, r := range rep.Results {
		set.Rows = append(set.Rows, []*string{ptr(r.Check.ID), ptr(r.Check.Title), ptr(string(r.Check.Scope)),
			ptr(kindOf(string(r.Status))), ptr(strconv.Itoa(len(r.Findings))), nonEmpty(r.Reason),
			int64Cell(int64(r.Elapsed / time.Millisecond))})
	}
	set.TotalRowCount = len(set.Rows)
	return set
}

// countOf is "1 thing" or "3 things".
func countOf(n int, thing string) string {
	if n == 1 {
		return "1 " + thing
	}
	return fmt.Sprintf("%d %ss", n, thing)
}
