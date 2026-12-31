package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/pgmo"
)

// log_viewer_audit.go is the viewer's audit records: what the pgaudit
// extension writes to the log, narrowed to (Audit, A) as Deadlocks narrows to
// the deadlocks, its fields in columns of their own. What it writes is set by
// its parameters: Server Settings, and Database and Role Properties'
// Parameters.

// auditColumn is a column of an audit record's field, left out when no record
// read has it.
func auditColumn(name string, field func(*pgmo.AuditRecord) string) logColumn {
	return logColumn{header: name, export: name, optional: true, cell: func(r logRow) string {
		if r.audit == nil {
			return ""
		}
		return flattenLogText(field(r.audit))
	}}
}

var (
	logColAuditStatement = auditColumn("Statement", func(a *pgmo.AuditRecord) string { return a.Statement })
	logAuditColumns      = []logColumn{logColUser, logColDatabase,
		auditColumn("Type", func(a *pgmo.AuditRecord) string { return a.Type }),
		auditColumn("Class", func(a *pgmo.AuditRecord) string { return a.Class }),
		auditColumn("Command", func(a *pgmo.AuditRecord) string { return a.Command }),
		auditColumn("Object", func(a *pgmo.AuditRecord) string { return a.ObjectName }),
		auditColumn("Rows", auditRows),
		logColAuditStatement,
	}
)

// auditRows is a record's row count, "" when it was not logged.
func auditRows(a *pgmo.AuditRecord) string {
	if !a.HasRows {
		return ""
	}
	return fmt.Sprint(a.Rows)
}

func (lv *LogViewer) auditColumns() []logColumn {
	cols := []logColumn{logColTime}
	if lv.multiFile() {
		cols = append(cols, logColFile)
	}
	for _, c := range logAuditColumns {
		if slices.ContainsFunc(lv.entries, func(r logRow) bool { return r.audit != nil && c.cell(r) != "" }) {
			cols = append(cols, c)
		}
	}
	return cols
}

// auditSummary is summary's text for the audit records alone. An empty list
// says what makes the server write them.
func (lv *LogViewer) auditSummary() string {
	n := 0
	for _, r := range lv.entries {
		if r.audit != nil {
			n++
		}
	}
	switch {
	case n == 0:
		return fmt.Sprintf("%s — no audit records in %d entries (pgaudit writes them, as pgaudit.log and pgaudit.role say)", lv.scopeLabel(), len(lv.entries))
	case len(lv.shown) < n:
		return fmt.Sprintf("%s — %d of %d audit records match the filter", lv.scopeLabel(), len(lv.shown), n)
	case n == 1:
		return lv.scopeLabel() + " — 1 audit record"
	}
	return fmt.Sprintf("%s — %d audit records", lv.scopeLabel(), n)
}

// auditFields are a record's lines in the details pane, but for its texts.
func auditFields(a *pgmo.AuditRecord) [][2]string {
	number := fmt.Sprint(a.StatementID)
	if a.SubstatementID > 1 {
		number += fmt.Sprintf(", inside it %d", a.SubstatementID)
	}
	return [][2]string{
		{"Audit", strings.ToLower(a.Type) + "  statement " + number},
		{"Class", joinNonEmpty([]string{a.Class, a.Command}, "  ")},
		{"Object", joinNonEmpty([]string{a.ObjectType, a.ObjectName}, " ")},
		{"Rows", auditRows(a)},
	}
}

// auditMatches is the filter over a record's texts as shown: the message has
// them as CSV, its quotes doubled.
func auditMatches(a *pgmo.AuditRecord, needle string) bool {
	return a != nil && slices.ContainsFunc([]string{a.ObjectName, a.Statement, a.Parameters},
		func(s string) bool { return strings.Contains(strings.ToLower(s), needle) })
}
