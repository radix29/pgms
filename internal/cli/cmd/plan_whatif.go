package cmd

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/radix29/gokit/slicex"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/cli/spec"
	"github.com/radix29/pgms/internal/explain"
	"github.com/radix29/pgms/internal/query"
)

// plan_whatif.go is plan estimated's what-if indexes, the TUI's What-If Index
// (query.Session.ExplainWhatIf): --hypothetical-index and --hide-index; and
// its Suggest Indexes (query.Session.SuggestIndexes): --suggest-indexes.

const (
	optHypotheticalIndex = "hypothetical-index"
	optHideIndex         = "hide-index"
	optSuggestIndexes    = "suggest-indexes"
)

func whatIfOptions() []spec.Option {
	return []spec.Option{
		{Name: optHypotheticalIndex, Type: spec.TypeRepeat, Audit: spec.AuditHash,
			Help: "A CREATE INDEX statement to plan with as if the index existed (needs the hypopg extension)"},
		{Name: optHideIndex, Type: spec.TypeRepeat,
			Help: "An existing index, schema.name or resolved by search_path, to plan without (needs hypopg 1.4.0)"},
		{Name: optSuggestIndexes, Type: spec.TypeBool,
			Help: "Look for B-tree indexes that would lower the statement's estimated cost, and plan with them (one statement; needs hypopg)"},
	}
}

// readWhatIf checks the what-if options, before connecting.
func readWhatIf(inv *spec.Invocation) (query.WhatIf, error) {
	var w query.WhatIf
	ddl, _ := inv.Values[optHypotheticalIndex].([]string)
	for _, raw := range ddl {
		defs, err := query.IndexDefinitions(raw)
		if err == nil && len(defs) == 0 {
			err = fmt.Errorf("it holds no statement")
		}
		if err != nil {
			return w, usageError("--"+optHypotheticalIndex+": "+err.Error(),
				`Give a CREATE INDEX statement, e.g. "CREATE INDEX ON orders (customer_id)"; repeat the option for another.`)
		}
		w.Create = append(w.Create, defs...)
	}
	names, _ := inv.Values[optHideIndex].([]string)
	for _, raw := range names {
		hide, err := query.IndexNames(raw)
		if err == nil && len(hide) == 0 {
			err = fmt.Errorf("the name is empty")
		}
		if err != nil {
			return w, usageError("--"+optHideIndex+": "+err.Error(), "Give an index's name as SQL writes it: orders_pkey, sales.orders_pkey.")
		}
		w.Hide = append(w.Hide, hide...)
	}
	if suggest, _ := inv.Values[optSuggestIndexes].(bool); suggest && !w.Empty() {
		return w, usageError("--"+optSuggestIndexes+" cannot go with --"+optHypotheticalIndex+" or --"+optHideIndex,
			"Ask for suggestions first, then test your own variant of them with --"+optHypotheticalIndex+".")
	}
	return w, nil
}

// whatIfUnsupported is the refusal of a run the extension could not serve,
// nil when it could.
func whatIfUnsupported(state query.HypoPGState, database string) *output.Error {
	switch state {
	case query.HypoPGMissing:
		return output.NewError(output.CodeUnsupported,
			fmt.Sprintf("the extension hypopg is not installed in database %s", pgsql.QuoteIdent(database)),
			"What-if indexes need it: CREATE EXTENSION hypopg in this database (a superuser).")
	case query.HypoPGUnavailable:
		return output.NewError(output.CodeUnsupported, "the server does not have the extension hypopg",
			"What-if indexes need it: install its package on the server, then CREATE EXTENSION hypopg in this database (a superuser).")
	case query.HypoPGOld:
		return output.NewError(output.CodeUnsupported, "--"+optHideIndex+" needs hypopg 1.4.0 or later; this database has an older one",
			"ALTER EXTENSION hypopg UPDATE, once the server has the newer files, or leave --"+optHideIndex+" out.")
	}
	return nil
}

// addWhatIf adds the sets cost_comparison, a row per statement, and
// whatif_indexes, a row per index, to res.
func addWhatIf(res *output.Result, r *query.WhatIfResult, suggested bool) {
	before, err := explain.Parse(r.Before)
	if err != nil {
		res.Errors = append(res.Errors, output.NewError(output.CodeGeneralError, "the server's plan could not be read: "+err.Error(), ""))
		return
	}
	after, err := explain.Parse(r.PlanJSON)
	if err != nil {
		return // addRunPlan has said so
	}
	costs := output.Set{Name: "cost_comparison", Columns: []output.Column{
		{Name: "stmt", Type: "int4"}, {Name: "cost_before", Type: "float8"}, {Name: "cost_after", Type: "float8"},
		{Name: "change_pct", Type: "float8", Nullable: true},
	}}
	for i, st := range after.Statements {
		if i >= len(before.Statements) {
			break
		}
		a, b := before.Statements[i].TotalCost(), st.TotalCost()
		var pct *string
		if a > 0 {
			pct = ptr(fmt.Sprintf("%.1f", (b-a)/a*100))
		}
		costs.Rows = append(costs.Rows, []*string{ptr(strconv.Itoa(i + 1)), floatCell(a), floatCell(b), pct})
	}
	costs.TotalRowCount = len(costs.Rows)

	indexes := output.Set{Name: "whatif_indexes", Columns: []output.Column{
		{Name: "n", Type: "int4"}, {Name: "kind"}, {Name: "index"}, {Name: "used", Type: "bool"},
		{Name: "size_bytes", Type: "int8", Nullable: true}, {Name: "plan_name"},
		{Name: "extends", Nullable: true},
	}}
	for i, x := range r.Indexes {
		// A hypothetical index can be used by the plan with it only, and a
		// hidden one by the plan before.
		kind, plan := "hypothetical", after
		switch {
		case x.Hidden:
			kind, plan = "hidden", before
		case suggested:
			kind = "suggested"
		}
		used := false
		for _, st := range plan.Statements {
			used = used || x.UsedIn(st)
		}
		var size *string
		if x.Size >= 0 {
			size = int64Cell(x.Size)
		}
		name := ""
		if len(x.Names) > 0 {
			name = x.Names[0]
		}
		indexes.Rows = append(indexes.Rows, []*string{ptr(strconv.Itoa(i + 1)), ptr(kind), ptr(x.Text), boolCell(used), size, ptr(name),
			orNull(strings.Join(slicex.Map(x.Extends, pgsql.QuoteIdent), ", "))})
	}
	indexes.TotalRowCount = len(indexes.Rows)
	res.Sets = append([]output.Set{costs, indexes}, res.Sets...)
}
