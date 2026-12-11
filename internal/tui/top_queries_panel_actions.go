package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/format"
	"github.com/radix29/tuikit/core"
)

// top_queries_panel_actions.go is what the selected statement can do: Show
// Plan (EXPLAIN of its normalised text, a generic plan on 16+), Open in a
// query window, and Reset — its counters or every statement's (gossms's
// query_store_panel_plans.go, whose plan actions have no PostgreSQL
// counterpart).

// tqExplainable are the first keywords of the statements EXPLAIN takes
// (pgmo.Database.Explain); WITH and TABLE start a SELECT, and CREATE is
// only CREATE TABLE … AS or CREATE MATERIALIZED VIEW … AS: a CREATE with
// no AS is refused here, and the rest (CREATE FUNCTION … AS) the server
// tells apart.
var tqExplainable = map[string]bool{
	"SELECT": true, "INSERT": true, "UPDATE": true, "DELETE": true, "MERGE": true, "VALUES": true,
	"WITH": true, "TABLE": true, "EXECUTE": true, "DECLARE": true, "CREATE": true,
}

// tqFirstKeyword is text's first word, upper-cased, comments skipped; "("
// for a parenthesised statement, "" for none.
func tqFirstKeyword(text string) string {
	for sp := range pgsql.Spans(text) {
		if sp.IsComment() {
			continue
		}
		if sp.Kind != pgsql.SpanCode {
			return ""
		}
		code := strings.TrimLeftFunc(text[sp.Start:sp.End], unicode.IsSpace)
		if code == "" {
			continue
		}
		if code[0] == '(' {
			return "("
		}
		end := strings.IndexFunc(code, func(r rune) bool { return !unicode.IsLetter(r) && r != '_' })
		if end < 0 {
			end = len(code)
		}
		return strings.ToUpper(code[:end])
	}
	return ""
}

// tqHasWord reports word (upper case) as a keyword of text's code, outside
// every literal, quoted identifier and comment.
func tqHasWord(text, word string) bool {
	for sp := range pgsql.Spans(text) {
		if sp.Kind != pgsql.SpanCode {
			continue
		}
		for f := range strings.FieldsFuncSeq(text[sp.Start:sp.End], func(r rune) bool {
			return !unicode.IsLetter(r) && r != '_'
		}) {
			if strings.EqualFold(f, word) {
				return true
			}
		}
	}
	return false
}

// tqHasParams reports a $N parameter outside any literal: a normalised
// statement whose constants pg_stat_statements replaced.
func tqHasParams(text string) bool {
	for sp := range pgsql.Spans(text) {
		if sp.Kind == pgsql.SpanParam {
			return true
		}
	}
	return false
}

// planRefusal is why Show Plan cannot plan st, "" when it can.
func (p *TopQueriesPanel) planRefusal(st *pgmo.StatementStats) string {
	switch kw := tqFirstKeyword(st.Query); {
	case st.DetailsHidden:
		return "The server withholds this statement's text from your role (it needs that role's privileges or pg_read_all_stats)"
	case st.Database == "":
		return "The statement's database no longer exists"
	case kw != "(" && !tqExplainable[kw], kw == "CREATE" && !tqHasWord(st.Query, "AS"):
		return fmt.Sprintf("EXPLAIN takes SELECT, INSERT, UPDATE, DELETE, MERGE, VALUES, EXECUTE, DECLARE and CREATE TABLE … AS; this is %s",
			strings.TrimSpace(strings.ToUpper(kw)+" …"))
	case tqHasParams(st.Query) && p.conn != nil && p.conn.Server != nil && p.conn.Server.Version() < pgmo.PostgreSQL16:
		return fmt.Sprintf("Planning a statement with parameters ($1 …) needs EXPLAIN (GENERIC_PLAN), PostgreSQL 16 or later; the server is %s",
			p.conn.Server.Version())
	}
	return ""
}

// showPlan EXPLAINs the selected statement's normalised text in the
// statement's own database — a generic plan when it has parameters, which
// only GENERIC_PLAN can plan unbound (docs/decisions.md § EXPLAIN) — and
// opens the server's JSON plan in a panel of its own. Nothing is executed:
// no ANALYZE, and pgmo rolls the EXPLAIN back besides. The plan viewer is
// P12; until then the JSON is the plan.
func (p *TopQueriesPanel) showPlan() {
	st := p.selected()
	if st == nil || !p.app.requireConn(p.conn) {
		return
	}
	if why := p.planRefusal(st); why != "" {
		p.setStatus(why)
		return
	}
	sc, dbName, text, id := p.conn, st.Database, st.Query, st.QueryID
	opts := pgmo.ExplainOptions{GenericPlan: tqHasParams(text)}
	ctx, seq := p.plan.BeginTimeout(sc.Server.Context(), tqReadTimeout)
	p.setStatus(fmt.Sprintf("Planning query %d in %s...", id, dbName))
	p.app.safegoRepair("planning a pg_stat_statements query", func() { p.planPanicked(seq) }, func() {
		res, err := sc.Server.DatabaseRef(dbName).Explain(ctx, text, opts)
		p.app.postAndWake(func() {
			if !p.plan.Done(seq) || !p.app.panelHosted(p) {
				return
			}
			if err != nil {
				p.setStatus(fmt.Sprintf("Show Plan failed: %v", displayError(err)))
				return
			}
			p.setStatus(p.summary())
			p.app.openValuePanel(tqPlanTitle(id, opts.GenericPlan), format.LangJSON,
				prettyJSON(string(res.JSON), p.app.cfg.IndentWidth))
		})
	})
}

// tqPlanTitle names a plan's panel: the query, and whether its plan is the
// generic one.
func tqPlanTitle(id int64, generic bool) string {
	if generic {
		return "Generic plan " + strconv.FormatInt(id, 10)
	}
	return "Plan " + strconv.FormatInt(id, 10)
}

// planPanicked reports a panic on Show Plan's goroutine.
func (p *TopQueriesPanel) planPanicked(seq int) {
	if p.plan.Done(seq) {
		p.setStatus("Show Plan stopped unexpectedly — see the log for details")
	}
}

// openRefusal is why Open in Query Window cannot open st, "" when it can.
func openRefusal(st *pgmo.StatementStats) string {
	switch {
	case st.DetailsHidden:
		return "The server withholds this statement's text from your role (it needs that role's privileges or pg_read_all_stats)"
	case st.Database == "":
		return "The statement's database no longer exists"
	}
	return ""
}

// openInQueryWindow opens the statement's normalised text in a query window
// on its database, to fill in its $N and run, or edit.
func (p *TopQueriesPanel) openInQueryWindow() {
	st := p.selected()
	if st == nil || openRefusal(st) != "" || !p.app.requireConn(p.conn) {
		return
	}
	p.app.openQueryWithText(p.conn, st.Database, st.Query)
}

// resetDenied reports the role may not call pg_stat_statements_reset, as
// the last read found (pgmo's StatStatements.CanReset); unknown before one.
func (p *TopQueriesPanel) resetDenied() bool { return p.info == nil || !p.info.CanReset }

// resetDeniedReason is the toolbar's reason for a dimmed Reset.
func (p *TopQueriesPanel) resetDeniedReason() string {
	if p.info == nil || p.info.Available() != nil {
		return "pg_stat_statements is not readable in " + p.dbName
	}
	return fmt.Sprintf("Resetting needs a superuser, or EXECUTE on %s",
		pgsql.QualifiedName(p.info.Schema, "pg_stat_statements_reset"))
}

// reset asks, then clears the selected statement's counters (one) or every
// statement's, of every database: the counters are the cluster's. A
// statement is its role, database and query id together, so a one-statement
// reset names all three — a zero query id would reset every statement.
func (p *TopQueriesPanel) reset(one bool) {
	info := p.info
	if info == nil || !info.CanReset || !p.app.requireConn(p.conn) {
		return
	}
	var r pgmo.StatementReset
	title := "Reset All Statements"
	msg := "Reset the counters of every statement pg_stat_statements holds, of every database?\n\n" +
		"Every ranking starts again from nothing; the time of the reset is kept."
	if one {
		st := p.selected()
		if st == nil || st.DetailsHidden || st.QueryID == 0 {
			return
		}
		r = pgmo.StatementReset{RoleOID: st.RoleOID, DatabaseOID: st.DatabaseOID, QueryID: st.QueryID}
		title = "Reset Statement"
		msg = fmt.Sprintf("Reset the counters of query %d (role %s, database %s)?\n\n%s\n\n"+
			"The statement leaves the ranking until it runs again.",
			st.QueryID, tqName(st.Role), tqName(st.Database), cutStatement(st.Query, 60))
	}
	sc := p.conn
	// Latched before the question, as gossms's setPlanForced: F5 under the
	// confirmation must not start a read the write knows nothing about.
	p.busy = true
	p.app.confirmDialog().ShowConfirmDefaultNo(title, msg, func(confirmed bool) {
		if !confirmed {
			p.busy = false
			return
		}
		p.app.runWithProgress(progressJob{
			title:   title,
			message: "Resetting pg_stat_statements...",
			what:    "resetting pg_stat_statements",
			sc:      sc,
		}, func(ctx context.Context, _ progressReport) error {
			return info.Reset(ctx, r)
		}, func(err error, cancelled bool) {
			p.busy = false
			switch {
			case cancelled:
				p.app.setStatus("Reset cancelled")
			case err != nil:
				p.setStatus(fmt.Sprintf("Reset failed: %v", displayError(err)))
				return
			default:
				p.app.setStatus("pg_stat_statements reset")
			}
			p.Refresh()
		})
	})
}

// cutStatement is text's first line, cut to n columns, " …" marking more.
func cutStatement(text string, n int) string {
	q, _, cut := strings.Cut(strings.TrimSpace(text), "\n")
	if cut {
		q += " …"
	}
	return core.Truncate(q, n)
}
