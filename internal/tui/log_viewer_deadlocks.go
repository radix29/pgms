package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/gokit/slicex"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/serverlog"
	"github.com/radix29/tuikit/core"
)

// log_viewer_deadlocks.go is the viewer's deadlock reports: PostgreSQL records
// a deadlock only as the log entry of the statement it ended, so they are that
// log narrowed to those entries (Deadlocks, D), one row per deadlock, the
// cycle drawn in the details pane — which shows it for a deadlock's entry in
// the whole log too.

// nameLogDeadlocks names what the deadlocks among rows locked. On the read's
// goroutine; a failure leaves the OIDs.
func nameLogDeadlocks(ctx context.Context, srv *pgmo.Server, rows []logRow) {
	var found []*serverlog.Deadlock
	for _, r := range rows {
		if r.deadlock != nil {
			found = append(found, r.deadlock)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, logReadTimeout)
	defer cancel()
	serverlog.NameDeadlocks(ctx, srv, found)
}

// The columns of the deadlocks alone. Victim is the process that logged the
// entry; the roles and database are its own, as the log has no others.
var (
	logColVictim    = logColumn{header: "Victim", export: "Victim", cell: func(r logRow) string { return logInt(deadlockVictim(r)) }}
	logColProcesses = logColumn{header: "Processes", export: "Processes", cell: func(r logRow) string {
		return strings.Join(slicex.Map(deadlockProcesses(r), func(p pgmo.DeadlockProcess) string { return logInt(p.PID) }), ", ")
	}}
	logColWaits = logColumn{header: "Waited for", export: "Waited for", cell: func(r logRow) string {
		var out []string
		for _, p := range deadlockProcesses(r) {
			out = append(out, p.LockMode+" on "+r.deadlock.Resource(p))
		}
		return strings.Join(out, "; ")
	}}
)

func deadlockProcesses(r logRow) []pgmo.DeadlockProcess {
	if r.deadlock == nil || r.deadlock.Report == nil {
		return nil
	}
	return r.deadlock.Report.Processes
}

func deadlockVictim(r logRow) int {
	if r.deadlock != nil && r.deadlock.Report != nil {
		return r.deadlock.Report.Victim
	}
	return r.entry.PID
}

func (lv *LogViewer) deadlockColumns() []logColumn {
	cols := []logColumn{logColTime}
	if lv.multiFile() {
		cols = append(cols, logColFile)
	}
	cols = append(cols, logColVictim, logColProcesses)
	for _, c := range []logColumn{logColUser, logColDatabase, logColWaits, logColStatement} {
		if !c.optional || slices.ContainsFunc(lv.entries, func(r logRow) bool { return r.deadlock != nil && c.cell(r) != "" }) {
			cols = append(cols, c)
		}
	}
	return cols
}

// narrow shows the deadlocks alone, the audit records alone, or with neither
// the whole log, the cursor kept on its entry where both show it: what led up
// to a deadlock is around it in the log.
func (lv *LogViewer) narrow(deadlocks, audit bool) {
	was, had := lv.selectedLogRow()
	lv.deadlocks, lv.audit = deadlocks, audit
	lv.applyFilter()
	if !had {
		return
	}
	if i := slices.IndexFunc(lv.shown, func(r logRow) bool { return r.entry == was.entry }); i > 0 {
		lv.Grid.SetSelectedRow(i)
	}
}

// deadlockSummary is summary's text for the deadlocks alone. An empty list
// says where else to look: a file covers hours, a deadlock may be days old.
func (lv *LogViewer) deadlockSummary() string {
	n := 0
	for _, r := range lv.entries {
		if r.deadlock != nil {
			n++
		}
	}
	switch {
	case n == 0:
		return fmt.Sprintf("%s — no deadlocks in %d entries (File ▾ > Select Files... reads older ones)", lv.scopeLabel(), len(lv.entries))
	case len(lv.shown) < n:
		return fmt.Sprintf("%s — %d of %d deadlocks match the filter", lv.scopeLabel(), len(lv.shown), n)
	case n == 1:
		return lv.scopeLabel() + " — 1 deadlock"
	}
	return fmt.Sprintf("%s — %d deadlocks", lv.scopeLabel(), n)
}

// deadlockMatches is the filter over what the entry says only as OIDs.
func deadlockMatches(d *serverlog.Deadlock, needle string) bool {
	if d == nil || d.Report == nil {
		return false
	}
	return slices.ContainsFunc(d.Report.Processes, func(p pgmo.DeadlockProcess) bool {
		return strings.Contains(strings.ToLower(d.Resource(p)), needle)
	})
}

// deadlockLines is a deadlock in the details pane, wrapped to w: each process
// of the cycle, what it waited for and whom, and its query under it.
func deadlockLines(d *serverlog.Deadlock, w int) []string {
	lines := []string{"Deadlock"}
	add := func(indent, s string) {
		for _, line := range core.WrapText(s, max(w-len(indent), 1)) {
			lines = append(lines, indent+line)
		}
	}
	for _, p := range d.Report.Processes {
		who := fmt.Sprintf("%d", p.PID)
		if p.Victim {
			who += " (victim: its statement was ended)"
		}
		add("  ", fmt.Sprintf("%s waited for %s on %s, blocked by %d", who, p.LockMode, d.Resource(p), p.BlockedBy))
		if p.Query == "" {
			continue
		}
		for _, q := range splitLogLines(p.Query) {
			add("      ", q)
		}
	}
	return lines
}
