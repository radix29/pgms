package cmd

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/radix29/gokit/fileutil"
	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/cli/spec"
	"github.com/radix29/pgms/internal/explain"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/pgms/internal/sqltext"
)

// The plan commands' options.
const (
	optPlanFormat = "plan-format"
	optPlanFile   = "plan-file"
	optTop        = "top"
	optForce      = "force" // the global option, which also covers --plan-file
)

// --plan-format's values; the first is the default. gossms's xml is json:
// EXPLAIN (FORMAT JSON) is the plan document pgms reads and saves; text is
// the plan as EXPLAIN's own text format writes it.
const (
	planSummary = "summary"
	planTree    = "tree"
	planJSON    = "json"
	planText    = "text"
)

// defaultPlanTop is plan's --top default: the operators set's length, 0 for
// every operator — the whole plan, ranked; --top cuts it to the costliest.
const defaultPlanTop = 0

// planTextWidth is the characters of a statement's text the statements set
// keeps.
const planTextWidth = 200

// planOptions is --plan-format, --top and --plan-file, which both plan
// commands take.
func planOptions() []spec.Option {
	return []spec.Option{
		{Name: optPlanFormat, Type: spec.TypeEnum, Enum: []string{planSummary, planTree, planJSON, planText},
			Default: planSummary, Help: "summary: statements, costliest operators, warnings; tree: every operator; json: the plan document; text: EXPLAIN's text format"},
		{Name: optTop, Type: spec.TypeInt, Default: strconv.Itoa(defaultPlanTop),
			Help: "Operators the summary keeps, costliest first; 0 (default) for every one"},
		{Name: optPlanFile, Type: spec.TypeString,
			Help: "Also write the plan document (EXPLAIN's JSON) to this file, as the plan viewer saves it; --force replaces one"},
	}
}

// PlanCommands is the plan group: its node and its commands.
func PlanCommands(d Deps) []*spec.Command {
	return []*spec.Command{
		{
			Path:    []string{"plan"},
			Summary: "Show execution plans (EXPLAIN)",
			Description: "The query editor's Display Estimated Execution Plan and Include Actual Execution Plan. The " +
				"SQL comes as for query run: exactly one of --sql (-Q), --file (-i; - reads stdin) or --sql-base64. " +
				"Each plan runs on the command's own session in a transaction that is then rolled back.",
			Class: spec.ClassRead,
		},
		{
			Path:    []string{"plan", "estimated"},
			Summary: "Show the estimated plan of SQL without running it (EXPLAIN)",
			Description: "Plans each statement EXPLAIN takes (SELECT, INSERT, UPDATE, DELETE, MERGE, VALUES, WITH, " +
				"TABLE, EXECUTE, DECLARE, CREATE TABLE ... AS) under EXPLAIN, inside a transaction rolled back after, " +
				"and runs nothing: any other statement (CREATE TABLE, SET, PREPARE) is skipped with a message, so no " +
				"--allow is needed whatever the script does. Because nothing runs, a statement that uses a table the " +
				"script creates earlier fails, as in the query editor. The role needs the privileges the statements " +
				"would (exit 9 without them). --param binds $n of a one-statement script as for query run, so the " +
				"plan is the one for those values. --plan-format summary (default) answers sets statements (cost, " +
				"rows), operators (every one, or the --top costliest, by own estimated cost across statements, " +
				"cost_pct its share of its statement) and warnings; tree is every operator in preorder with its " +
				"depth; json is the plan document itself, one entry per statement with its Query Text; text is the " +
				"plan as EXPLAIN's text format writes it. --plan-file writes the JSON document, as the plan viewer's " +
				"Save does, for the plan viewer to open; an existing file needs --force. " +
				"--hypothetical-index and --hide-index plan the script twice, as things are and with those indexes " +
				"there or gone, through the hypopg extension (exit 11 without it): nothing is built or dropped. " +
				"Everything above then describes the second plan, after the sets cost_comparison (stmt, cost_before, " +
				"cost_after, change_pct) and whatif_indexes (kind, index, used, size_bytes, plan_name: the name the " +
				"plan calls it by, extends). --suggest-indexes looks for such indexes itself, for one statement: B-tree " +
				"indexes the plan uses and that take at least 20% off its estimated cost, as rows of kind suggested, " +
				"extends naming the existing indexes each could replace; whatif_indexes is empty when there is none. " +
				"The messages say what an estimate does not: write cost and real run time are not measured.",
			Options: append(append(append(append(sqlInputOptions(), ConnectOptions()...), timeoutOption(), paramOption()),
				planOptions()...), whatIfOptions()...),
			Class: spec.ClassRead,
			Run:   d.planEstimated,
			Examples: []string{
				"pgms plan estimated -p dev --file report.sql",
				"pgms plan estimated -p dev --file - -o json",
				"pgms plan estimated -p dev --file report.sql --plan-format tree",
				"pgms plan estimated -p dev --file by-id.sql --param 1=42:int4",
				"pgms plan estimated -p dev --file report.sql --plan-format text --plan-file report.json",
				`pgms plan estimated -p dev --file report.sql --hypothetical-index "CREATE INDEX ON orders (customer_id)"`,
				"pgms plan estimated -p dev --file report.sql --hide-index sales.orders_status_idx",
				"pgms plan estimated -p dev --file report.sql --suggest-indexes -o json",
			},
		},
		{
			Path:    []string{"plan", "actual"},
			Summary: "Run SQL under EXPLAIN ANALYZE and show its actual plan",
			Description: "Runs the script as query run does — the same --allow check and ceiling, --transaction, " +
				"--param, stop at the first failing statement, --timeout, --dry-run — but sends each statement EXPLAIN " +
				"takes under EXPLAIN (ANALYZE, BUFFERS, TIMING, SUMMARY; IO from PostgreSQL 19) in a transaction rolled back after (a " +
				"savepoint inside --transaction's block): the statement really executes, its plan comes back with " +
				"the actual rows, loops and times, and what it changed is undone. Its rows are not returned (EXPLAIN " +
				"ANALYZE returns the plan instead). Any other statement (CREATE TABLE, SET, DO) runs as query run " +
				"runs it and keeps its effect; set result_sets has the columns and row count of each set those " +
				"return. A write is still classified as one and needs --allow write: a trigger or a function it " +
				"calls can act outside the transaction, and a sequence keeps the values it took. --plan-format, " +
				"--top and --plan-file as for plan estimated; the actual columns (actual_rows, loops, own_ms, " +
				"total_ms, misestimate) are filled. A failed or timed-out run still answers the plans of the " +
				"statements before it.",
			Options: append(append(append(append(sqlInputOptions(), ConnectOptions()...), runOptions()...),
				timeoutOption(), paramOption()), planOptions()...),
			Class: spec.ClassRead,
			Run:   d.planActual,
			Examples: []string{
				"pgms plan actual -p dev --file report.sql",
				"pgms plan actual -p dev --file fix.sql --allow write",
				"pgms plan actual -p dev --file by-id.sql --param 1=42:int4 --plan-format tree",
				"pgms plan actual -p dev --file report.sql --plan-format json --plan-file report.json",
			},
		},
	}
}

// planSettings is a plan command's own options, checked.
type planSettings struct {
	format string
	top    int    // 0: every operator
	file   string // --plan-file; empty when not given
}

func readPlanSettings(inv *spec.Invocation) (planSettings, error) {
	p := planSettings{format: inv.Values[optPlanFormat].(string), top: inv.Values[optTop].(int)}
	if p.top < 0 {
		return p, usageError(fmt.Sprintf("--top: %d is negative", p.top),
			"Give the number of operators to keep, or --top 0 for every one.")
	}
	// Checked before connecting, as --out-file is: a plan the caller cannot
	// keep should not cost a run.
	var err error
	p.file, err = writableFile(inv, optPlanFile)
	return p, err
}

func (d Deps) planEstimated(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	in, err := readScriptInput(inv)
	if err != nil {
		return nil, err
	}
	timeout, err := readTimeout(inv)
	if err != nil {
		return nil, err
	}
	ps, err := readPlanSettings(inv)
	if err != nil {
		return nil, err
	}
	whatIf, err := readWhatIf(inv)
	if err != nil {
		return nil, err
	}
	// Nothing runs, so the class is not checked and the profile's ceiling
	// does not apply.
	inv.Audit.Class = in.sc.Class
	cfg, profile, _, err := d.profileCeiling(inv)
	if err != nil {
		return nil, err
	}
	noteTarget(inv, cfg, profile)
	res := &output.Result{}
	c, err := d.connectSession(ctx, inv, cfg, profile, false, res)
	if err != nil {
		return res, err
	}
	defer c.close()

	rctx, cancel := withTimeout(ctx, timeout)
	defer cancel()
	timedOut := func() bool { return ctx.Err() == nil && errors.Is(rctx.Err(), context.DeadlineExceeded) }
	var opts []query.Option
	if in.params != nil {
		bound, err := bindParams(rctx, c.sess, in.params)
		if err != nil {
			if timedOut() {
				return res, timeoutError(timeout)
			}
			return res, err
		}
		opts = append(opts, query.WithParams(bound))
	}
	var qr *query.Result
	var compared *query.WhatIfResult
	suggest := inv.Values[optSuggestIndexes].(bool)
	if whatIf.Empty() && !suggest {
		qr = c.sess.ExplainEstimated(rctx, in.script, opts...)
	} else {
		if suggest {
			compared = c.sess.SuggestIndexes(rctx, in.script, opts...)
		} else {
			compared = c.sess.ExplainWhatIf(rctx, in.script, whatIf, opts...)
		}
		if refusal := whatIfUnsupported(compared.HypoPG, c.sess.Database()); refusal != nil {
			return res, refusal
		}
		qr = compared.Result
	}
	collect(res, qr, rctx.Err() != nil)
	if compared != nil && compared.NoIndex && len(res.Errors) > 0 {
		res.Errors[0].Code = output.CodeNotFound
		res.Errors[0].Hint = "--" + optHideIndex + " takes an index's name, with its schema when search_path does not reach it."
	}
	if timedOut() {
		res.Errors = append([]*output.Error{timeoutError(timeout)}, res.Errors...)
	}
	hintNothingRan(res, "plan estimated")
	res.Fields = []output.Field{{Key: "planType", Value: "estimated"}, {Key: "detectedClass", Value: string(in.sc.Class)}}
	addRunPlan(res, qr, ps, "The server returned no plan: the script has no statement EXPLAIN takes, or rules rewrite them to nothing.")
	if compared != nil && len(qr.PlanJSON) > 0 {
		addWhatIf(res, compared, suggest)
	}
	return res, nil
}

func (d Deps) planActual(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	in, err := readScriptInput(inv)
	if err != nil {
		return nil, err
	}
	run, err := readRunSettings(inv)
	if err != nil {
		return nil, err
	}
	ps, err := readPlanSettings(inv)
	if err != nil {
		return nil, err
	}
	res, qr, err := d.runScript(ctx, inv, in, run,
		func(ctx context.Context, sess Session, script string, opts []query.Option) *query.Result {
			// Execute, not ExecuteToSink: the executor explains only a run
			// that keeps its sets, and those of the statements it does not
			// explain are counted below, not returned.
			return sess.Execute(ctx, script, append(opts, query.WithActualPlan())...)
		})
	if qr == nil {
		// Refused, a dry run, or the script never reached the server.
		return res, err
	}
	// The record leads with what the plan is; the transaction's outcome, set
	// by the run, follows the plan's fields.
	tx := res.Fields
	res.Fields = []output.Field{{Key: "planType", Value: "actual"}, {Key: "detectedClass", Value: string(in.sc.Class)}}
	addRunPlan(res, qr, ps, "The server returned no plan: the script has no statement EXPLAIN takes, none ran, or rules rewrite them to nothing.")
	res.Sets = append(res.Sets, resultSetsSet(qr.Sets))
	res.Fields = append(res.Fields, tx...)
	return res, err
}

// addRunPlan adds the plans qr captured to res, as addPlan does, or says why
// there are none: none is a warning, unless an error already says why.
func addRunPlan(res *output.Result, qr *query.Result, ps planSettings, none string) {
	if len(qr.PlanJSON) == 0 {
		res.Fields = append(res.Fields, output.Field{Key: "statementCount", Value: "0"})
		if len(res.Errors) == 0 {
			res.Warnings = append(res.Warnings, none)
		}
		planFileNotWritten(res, ps, "there is no plan")
		return
	}
	plan, err := explain.Parse(qr.PlanJSON)
	if err != nil {
		res.Errors = append(res.Errors, output.NewError(output.CodeGeneralError, "the server's plan could not be read: "+err.Error(), ""))
		planFileNotWritten(res, ps, "the plan could not be read")
		return
	}
	addPlan(res, plan, ps)
}

// addPlan adds plan to res in ps's format and writes --plan-file.
func addPlan(res *output.Result, plan *explain.Plan, ps planSettings) {
	res.Fields = append(res.Fields, output.Field{Key: "statementCount", Value: strconv.Itoa(len(plan.Statements))})
	switch ps.format {
	case planJSON:
		res.Fields = append(res.Fields, output.Field{Key: "planJson", Value: plan.JSON, Verbatim: true})
	case planText:
		res.Fields = append(res.Fields, output.Field{Key: "planText", Value: plan.Text(), Verbatim: true})
	case planTree:
		res.Sets = append(res.Sets, treeSet(plan))
	default:
		res.Sets = append(res.Sets, statementsSet(plan), operatorsSet(plan, ps.top), planWarningsSet(plan))
	}
	if ps.file == "" {
		return
	}
	if len(res.Errors) > 0 {
		planFileNotWritten(res, ps, "the command did not succeed")
		return
	}
	// The TUI's plan panel Save writes the same bytes: the document as
	// UTF-8 (app_panel_actions.go).
	if err := fileutil.WriteAtomic(ps.file, []byte(plan.JSON), 0o644); err != nil {
		res.Errors = append(res.Errors, output.NewError(output.CodeGeneralError,
			fmt.Sprintf("writing --plan-file %s: %v", ps.file, err), ""))
		return
	}
	res.Fields = append(res.Fields, output.Field{Key: "planFile", Value: ps.file})
}

func planFileNotWritten(res *output.Result, ps planSettings, why string) {
	if ps.file != "" {
		res.Warnings = append(res.Warnings, fmt.Sprintf("--plan-file %s was not written: %s.", ps.file, why))
	}
}

// resultSetsSet is plan actual's result_sets: one row per set the
// statements it did not explain returned, with its columns and row count.
func resultSetsSet(sets []query.ResultSet) output.Set {
	set := output.Set{Name: "result_sets", Columns: []output.Column{
		{Name: "n", Type: "int4"}, {Name: "rows", Type: "int8"}, {Name: "columns"},
	}}
	for i, s := range sets {
		set.Rows = append(set.Rows, []*string{
			ptr(strconv.Itoa(i + 1)), ptr(strconv.Itoa(len(s.Rows))), ptr(strings.Join(s.Columns, ", ")),
		})
	}
	set.TotalRowCount = len(set.Rows)
	return set
}

// The plan sets' cells.

func floatCell(f float64) *string { return ptr(strconv.FormatFloat(f, 'f', -1, 64)) }

func pctCell(fraction float64) *string { return ptr(fmt.Sprintf("%.1f", fraction*100)) }

func int64Cell(n int64) *string { return ptr(strconv.FormatInt(n, 10)) }

// msCell is a duration in milliseconds, three decimals as EXPLAIN writes
// them.
func msCell(d time.Duration) *string {
	return ptr(strconv.FormatFloat(float64(d)/float64(time.Millisecond), 'f', 3, 64))
}

// statementText is a statement's text on one line, cut to planTextWidth
// characters.
func statementText(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= planTextWidth {
		return s
	}
	return string([]rune(s)[:planTextWidth-1]) + "…"
}

// nodeWarnings counts the warnings of st's nodes.
func nodeWarnings(st *explain.Statement) int {
	n := 0
	for _, node := range st.Nodes() {
		n += len(node.Warnings)
	}
	return n
}

func statementsSet(plan *explain.Plan) output.Set {
	set := output.Set{Name: "statements", Columns: []output.Column{
		{Name: "n", Type: "int4"}, {Name: "leader"}, {Name: "cost", Type: "float8"},
		{Name: "est_rows", Type: "float8", Nullable: true},
		{Name: "actual_rows", Type: "int8", Nullable: true}, {Name: "planning_ms", Type: "float8", Nullable: true},
		{Name: "execution_ms", Type: "float8", Nullable: true}, {Name: "warnings", Type: "int4"}, {Name: "text"},
	}}
	for i, st := range plan.Statements {
		var estimated, actual, planning, execution *string
		if st.Root != nil {
			estimated = floatCell(st.Root.PlanRows)
		}
		if st.Root != nil && st.Root.Analyzed {
			actual = int64Cell(st.Root.ActualRowsTotal())
		}
		if _, ok := st.Properties.Get("Planning Time"); ok {
			planning = msCell(st.PlanningTime)
		}
		if _, ok := st.Properties.Get("Execution Time"); ok {
			execution = msCell(st.ExecutionTime)
		}
		// A utility statement a rule adds has no text of its own.
		leader := sqltext.FirstKeyword(st.Title())
		if leader == "(" {
			leader = "SELECT"
		}
		set.Rows = append(set.Rows, []*string{
			ptr(strconv.Itoa(i + 1)), ptr(leader), floatCell(st.TotalCost()), estimated,
			actual, planning, execution, ptr(strconv.Itoa(nodeWarnings(st))), ptr(statementText(st.Title())),
		})
	}
	set.TotalRowCount = len(set.Rows)
	return set
}

// operatorColumns is the columns an operator row has after its stmt and node
// (and, in the tree, depth and parent).
var operatorColumns = []output.Column{
	{Name: "operation"}, {Name: "label"}, {Name: "relation", Nullable: true}, {Name: "index", Nullable: true},
	{Name: "cost_pct", Type: "float8"}, {Name: "est_rows", Type: "float8"},
	{Name: "actual_rows", Type: "int8", Nullable: true}, {Name: "loops", Type: "int8", Nullable: true},
	{Name: "own_ms", Type: "float8", Nullable: true}, {Name: "total_ms", Type: "float8", Nullable: true},
	{Name: "parallel", Type: "bool"}, {Name: "warnings", Nullable: true},
	{Name: "misestimate", Type: "bool", Nullable: true},
}

// operatorCells is n's operatorColumns.
func operatorCells(n *explain.Node, st *explain.Statement) []*string {
	var relation, actual, loops, own, total *string
	if n.RelationName != "" {
		r := n.RelationName
		if n.Schema != "" {
			r = n.Schema + "." + r
		}
		relation = ptr(r)
	}
	if n.Analyzed {
		actual, loops = int64Cell(n.ActualRowsTotal()), int64Cell(n.ActualLoops)
	}
	if n.Timed() {
		own, total = msCell(n.ExclusiveTime), msCell(n.InclusiveTime)
	}
	return []*string{
		ptr(n.DisplayOp()), ptr(n.Label()), relation, orNull(n.IndexName), pctCell(n.Cost(st.TotalCost())),
		floatCell(n.PlanRows), actual, loops, own, total, boolCell(n.ParallelAware),
		orNull(strings.Join(n.Warnings, "; ")), misestimate(n),
	}
}

// misestimate flags a node that ran whose actual rows per loop are more than
// explain.BadEstimateFactor times the planner's estimate, or less than a
// tenth of it (Node.EstimateFactor); NULL on a node that did not run.
func misestimate(n *explain.Node) *string {
	if !n.Executed() {
		return nil
	}
	return boolCell(n.EstimateFactor() > explain.BadEstimateFactor)
}

// operatorsSet is the top nodes of plan by own cost across statements
// (explain.Plan.Rank), every one when top is 0.
func operatorsSet(plan *explain.Plan, top int) output.Set {
	set := output.Set{Name: "operators", Columns: append([]output.Column{
		{Name: "stmt", Type: "int4"}, {Name: "node", Type: "int4"},
	}, operatorColumns...)}
	ranked := plan.Rank(explain.RankByCost)
	if top > 0 && len(ranked) > top {
		ranked = ranked[:top]
	}
	for _, r := range ranked {
		row := []*string{ptr(strconv.Itoa(r.Stmt + 1)), ptr(strconv.Itoa(r.Node.ID))}
		set.Rows = append(set.Rows, append(row, operatorCells(r.Node, plan.Statements[r.Stmt])...))
	}
	set.TotalRowCount = len(set.Rows)
	return set
}

// treeSet is every node of plan in preorder, statement by statement, with
// its depth and its parent's node id: the text renderer keeps a row on one
// line, so indentation would not survive.
func treeSet(plan *explain.Plan) output.Set {
	set := output.Set{Name: "tree", Columns: append([]output.Column{
		{Name: "stmt", Type: "int4"}, {Name: "node", Type: "int4"}, {Name: "depth", Type: "int4"},
		{Name: "parent", Type: "int4", Nullable: true},
	}, operatorColumns...)}
	for i, st := range plan.Statements {
		for _, n := range st.Nodes() {
			var p *string
			if n.Parent != nil {
				p = ptr(strconv.Itoa(n.Parent.ID))
			}
			row := []*string{ptr(strconv.Itoa(i + 1)), ptr(strconv.Itoa(n.ID)), ptr(strconv.Itoa(n.Depth)), p}
			set.Rows = append(set.Rows, append(row, operatorCells(n, st)...))
		}
	}
	set.TotalRowCount = len(set.Rows)
	return set
}

// planWarningsSet is one row per node warning, statement by statement, each
// statement's nodes in preorder.
func planWarningsSet(plan *explain.Plan) output.Set {
	set := output.Set{Name: "warnings", Columns: []output.Column{
		{Name: "stmt", Type: "int4"}, {Name: "node", Type: "int4"}, {Name: "operation"}, {Name: "warning"},
	}}
	for i, st := range plan.Statements {
		stmt := ptr(strconv.Itoa(i + 1))
		for _, n := range st.Nodes() {
			for _, w := range n.Warnings {
				set.Rows = append(set.Rows, []*string{stmt, ptr(strconv.Itoa(n.ID)), ptr(n.DisplayOp()), ptr(w)})
			}
		}
	}
	set.TotalRowCount = len(set.Rows)
	return set
}
