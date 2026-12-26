package query

// suggest.go proposes indexes for one statement: SuggestIndexes. The
// candidates come from its plan and the catalog (internal/indexadvice); each is
// tested as a hypothetical index, through ExplainWhatIf's machinery and on the
// window's own session (docs/decisions.md § Index suggestions).

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/gokit/slicex"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/explain"
	"github.com/radix29/pgms/internal/indexadvice"
	"github.com/radix29/pgms/internal/sqltext"
)

const (
	// maxSuggestions is how many candidates one statement is given at most.
	maxSuggestions = 3

	// maxCandidates bounds the plans a run asks for: each candidate is
	// planned once for every suggestion, and once more.
	maxCandidates = 40
)

// SuggestionLimits is what a suggestion does not say, a sentence each, for
// whoever shows one.
var SuggestionLimits = []string{
	"The costs are the planner's estimates. What an index costs each write, and how long the statement really takes, are not measured.",
	"The answer is for the values in this statement: other values may do better with another index, or with none.",
	"Only B-tree indexes on plain columns are tried: no expression (lower(email)), partial or trigram (ILIKE '%…%') index.",
	"Columns compared with = stand in the plan's order, after those of an index the new one extends; another order may suit your other queries better.",
}

// SuggestIndexes looks for B-tree indexes that would lower the estimated cost
// of script, one statement EXPLAIN takes. The outcome is ExplainWhatIf's, with
// the suggested indexes as the hypothetical ones: every one of them is read by
// the second plan, and took at least indexadvice.Margin off the cost. With
// none worth it Indexes is empty and the two plans are the same; Messages says
// what was found and, of a suggestion, SuggestionLimits. Nothing is built.
func (s *Session) SuggestIndexes(ctx context.Context, script string, opts ...Option) *WhatIfResult {
	n := 0
	for _, st := range sqltext.SplitStatements(script) {
		if sqltext.FirstKeyword(st.Text) == "" {
			continue
		}
		if n++; !Explainable(st.Text) {
			n = -1
			break
		}
	}
	if n != 1 {
		out := &WhatIfResult{Result: &Result{Tx: TxStatus(s.conn.PgConn().TxStatus())}}
		out.addError("Indexes are suggested for one statement at a time, one that EXPLAIN takes: " +
			"SELECT, INSERT, UPDATE, DELETE, MERGE, VALUES, EXECUTE, DECLARE or CREATE TABLE … AS.")
		return out
	}
	a := &adviser{ctx: ctx, script: script}
	out := s.whatIf(ctx, script, false, opts, a.suggest)
	if out.HasErrors() {
		return out
	}
	for _, note := range a.notes(out) {
		out.addNote(note)
	}
	return out
}

// adviser is one SuggestIndexes in progress.
type adviser struct {
	ctx    context.Context
	script string
	h      *hypoPG
	opts   []Option

	found      int      // candidates, before maxCandidates
	tried      int      // those HypoPG took
	refused    string   // why it did not take the first of the others
	unanalyzed []string // tables without statistics
}

// suggest leaves the suggested indexes on the session and in out.Indexes.
func (a *adviser) suggest(h *hypoPG, opts []Option, out *WhatIfResult) (string, error) {
	a.h, a.opts = h, opts
	plan, err := a.plan(true)
	if err != nil {
		return "", err
	}
	var tables map[indexadvice.Relation]*indexadvice.Table
	if err := h.s.guarded(func() error {
		tables, err = readTables(a.ctx, h.s.conn, indexadvice.Relations(plan))
		return err
	}); err != nil {
		return "", err
	}
	for _, rel := range indexadvice.Relations(plan) {
		if t := tables[rel]; t != nil && t.Rows < 0 {
			a.unanalyzed = append(a.unanalyzed, pgsql.QuoteIdent(rel.Schema)+"."+pgsql.QuoteIdent(rel.Name))
		}
	}
	left := indexadvice.Candidates(plan, tables)
	a.found = len(left)
	left = left[:min(len(left), maxCandidates)]

	cost := planCost(plan)
	for range maxSuggestions {
		var trials []indexadvice.Trial
		for _, c := range left {
			t, ok, err := a.try(c)
			if err != nil {
				return "", err
			}
			if ok {
				trials = append(trials, t)
			}
		}
		if a.tried == 0 {
			a.tried = len(trials)
		}
		best := indexadvice.Best(cost, trials)
		if best < 0 {
			break
		}
		made, err := a.create(trials[best].Candidate)
		if err != nil {
			return "", err
		}
		out.Indexes = append(out.Indexes, made...)
		cost = trials[best].Cost
		// What HypoPG refused is not in trials, and is not asked for again.
		trials = slices.Delete(trials, best, best+1)
		left = slicex.Map(trials, func(t indexadvice.Trial) indexadvice.Candidate { return t.Candidate })
	}
	return "", a.dropUnused(out)
}

// plan plans the statement as the session now is.
func (a *adviser) plan(verbose bool) (*explain.Plan, error) {
	res := a.h.s.executeHeld(a.ctx, a.script, nil,
		append(a.opts[:len(a.opts):len(a.opts)], func(o *runOptions) { o.verbose = verbose }))
	if a.ctx.Err() != nil {
		return nil, a.ctx.Err()
	}
	for _, m := range res.Messages {
		switch {
		case m.Err != nil:
			return nil, m.Err
		case m.IsError:
			return nil, errors.New(m.Text)
		}
	}
	return explain.Parse(res.PlanJSON)
}

func planCost(plan *explain.Plan) (cost float64) {
	for _, st := range plan.Statements {
		cost += st.TotalCost()
	}
	return cost
}

func usedInPlan(x WhatIfIndex, plan *explain.Plan) bool {
	return slices.ContainsFunc(plan.Statements, x.UsedIn)
}

// try plans the statement with c there too, and takes c away again. ok is
// false when HypoPG refuses it: a type without a B-tree, a table the role may
// not read.
func (a *adviser) try(c indexadvice.Candidate) (t indexadvice.Trial, ok bool, err error) {
	made, err := a.create(c)
	if pe, server := errors.AsType[*pgconn.PgError](err); server && a.ctx.Err() == nil {
		if a.refused == "" {
			a.refused = pe.Message
		}
		return t, false, a.drop(made)
	}
	if err != nil {
		return t, false, err
	}
	plan, err := a.plan(false)
	if err != nil {
		return t, false, err
	}
	t = indexadvice.Trial{Candidate: c, Cost: planCost(plan), Used: true}
	for _, x := range made {
		t.Used = t.Used && usedInPlan(x, plan)
	}
	return t, true, a.drop(made)
}

// create makes c's indexes; on an error it returns those made before it.
func (a *adviser) create(c indexadvice.Candidate) (made []WhatIfIndex, err error) {
	for _, p := range c {
		x := WhatIfIndex{Text: p.DDL(), Size: -1, Extends: p.Extends}
		if err := a.h.s.guarded(func() error { return a.h.create(a.ctx, &x) }); err != nil {
			return made, err
		}
		made = append(made, x)
	}
	return made, nil
}

func (a *adviser) drop(made []WhatIfIndex) error {
	for _, x := range made {
		if err := a.h.s.guarded(func() error { return a.h.call(a.ctx, "hypopg_drop_index", x.oid) }); err != nil {
			return err
		}
	}
	return nil
}

// dropUnused drops the suggestions a later one made needless.
func (a *adviser) dropUnused(out *WhatIfResult) error {
	if len(out.Indexes) == 0 {
		return nil
	}
	plan, err := a.plan(false)
	if err != nil {
		return err
	}
	var used, unused []WhatIfIndex
	for _, x := range out.Indexes {
		if usedInPlan(x, plan) {
			used = append(used, x)
		} else {
			unused = append(unused, x)
		}
	}
	out.Indexes = used
	return a.drop(unused)
}

// notes are the Messages of a finished run.
func (a *adviser) notes(out *WhatIfResult) []string {
	var notes []string
	margin := fmt.Sprintf("%.0f%%", indexadvice.Margin*100)
	switch {
	case len(out.Indexes) > 0:
		notes = append(notes, fmt.Sprintf("%d index(es) suggested after %d trial(s): the plan uses each, and the estimated cost falls by at least %s.",
			len(out.Indexes), a.tried, margin))
	case a.found == 0:
		notes = append(notes, "No index to suggest: the plan has no selective filter, join or sort on a table column that an index does not serve already.")
	case a.tried > 0:
		notes = append(notes, fmt.Sprintf("No index to suggest: none of %d trial(s) gave one the plan uses and that takes %s off the estimated cost.", a.tried, margin))
	default:
		notes = append(notes, "No index to suggest: HypoPG could make none of the candidates.")
	}
	for _, x := range out.Indexes {
		note := "Suggested: " + x.Text
		if len(x.Extends) > 0 {
			note += " — it starts with the columns of " + strings.Join(slicex.Map(x.Extends, pgsql.QuoteIdent), ", ") + ", which it could replace"
		}
		notes = append(notes, note)
	}
	if a.refused != "" {
		notes = append(notes, "Some candidates could not be tried: "+a.refused)
	}
	if a.found > maxCandidates {
		notes = append(notes, fmt.Sprintf("Only the first %d of %d candidates were tried.", maxCandidates, a.found))
	}
	if len(a.unanalyzed) > 0 {
		notes = append(notes, "Never analyzed, so the estimates are guesses (run ANALYZE): "+strings.Join(a.unanalyzed, ", "))
	}
	return append(notes, SuggestionLimits...)
}

// readTables reads what the catalog says of rels; a system catalog, and what
// is no table, are left out. An index belongs on a partitioned table, not on
// the partition a plan scans.
func readTables(ctx context.Context, conn *pgx.Conn, rels []indexadvice.Relation) (map[indexadvice.Relation]*indexadvice.Table, error) {
	names := slicex.Map(rels, func(r indexadvice.Relation) string {
		return pgsql.QuoteIdent(r.Schema) + "." + pgsql.QuoteIdent(r.Name)
	})
	rows, err := conn.Query(ctx, `SELECT r.ord::pg_catalog.int4, n.nspname::pg_catalog.text, root.relname::pg_catalog.text,
    root.relpersistence OPERATOR(pg_catalog.=) 't', c.reltuples::pg_catalog.float8, root.oid::pg_catalog.int8
FROM ROWS FROM (pg_catalog.unnest($1::pg_catalog.text[])) WITH ORDINALITY r(name, ord)
JOIN pg_catalog.pg_class c ON c.oid OPERATOR(pg_catalog.=) pg_catalog.to_regclass(r.name)
JOIN pg_catalog.pg_class root ON root.oid OPERATOR(pg_catalog.=) COALESCE(pg_catalog.pg_partition_root(c.oid)::pg_catalog.oid, c.oid)
JOIN pg_catalog.pg_namespace n ON n.oid OPERATOR(pg_catalog.=) root.relnamespace
WHERE root.relkind OPERATOR(pg_catalog.=) ANY ('{r,p,m}'::pg_catalog."char"[])
  AND n.nspname OPERATOR(pg_catalog.<>) ALL ('{pg_catalog,information_schema,pg_toast}'::pg_catalog.name[])`, unprepared, names)
	if err != nil {
		return nil, err
	}
	out := map[indexadvice.Relation]*indexadvice.Table{}
	byOID := map[int64][]*indexadvice.Table{}
	var oids []int64
	var ord int
	var oid int64
	var temp bool
	var t indexadvice.Table
	if _, err := pgx.ForEachRow(rows, []any{&ord, &t.Schema, &t.Name, &temp, &t.Rows, &oid}, func() error {
		own := t
		if temp {
			own.Schema = "pg_temp"
		}
		out[rels[ord-1]] = &own
		byOID[oid] = append(byOID[oid], &own)
		oids = append(oids, oid)
		return nil
	}); err != nil {
		return nil, err
	}

	rows, err = conn.Query(ctx, `SELECT i.indrelid::pg_catalog.int8, ic.relname::pg_catalog.text, i.indisunique, i.indpred IS NOT NULL,
    i.indnatts OPERATOR(pg_catalog.=) i.indnkeyatts
      AND 0 OPERATOR(pg_catalog.=) ALL (i.indoption::pg_catalog.int2[])
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_opclass o
        WHERE o.oid OPERATOR(pg_catalog.=) ANY (i.indclass::pg_catalog.oid[]) AND NOT o.opcdefault)
      AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_constraint k WHERE k.conindid OPERATOR(pg_catalog.=) i.indexrelid),
    ARRAY(SELECT COALESCE(a.attname::pg_catalog.text, '') FROM pg_catalog.generate_series(1, i.indnkeyatts::pg_catalog.int4) g(k)
      LEFT JOIN pg_catalog.pg_attribute a ON a.attrelid OPERATOR(pg_catalog.=) i.indrelid
        AND a.attnum OPERATOR(pg_catalog.=) i.indkey[g.k OPERATOR(pg_catalog.-) 1] AND a.attnum OPERATOR(pg_catalog.>) 0
      ORDER BY g.k)
FROM pg_catalog.pg_index i
JOIN pg_catalog.pg_class ic ON ic.oid OPERATOR(pg_catalog.=) i.indexrelid
JOIN pg_catalog.pg_am am ON am.oid OPERATOR(pg_catalog.=) ic.relam
WHERE i.indrelid::pg_catalog.int8 OPERATOR(pg_catalog.=) ANY ($1::pg_catalog.int8[]) AND i.indisvalid
  AND am.amname OPERATOR(pg_catalog.=) 'btree'
ORDER BY ic.relname`, unprepared, oids)
	if err != nil {
		return nil, err
	}
	var x indexadvice.Index
	_, err = pgx.ForEachRow(rows, []any{&oid, &x.Name, &x.Unique, &x.Partial, &x.Plain, &x.Columns}, func() error {
		for _, t := range byOID[oid] {
			own := x
			own.Columns = slices.Clone(x.Columns)
			t.Indexes = append(t.Indexes, own)
		}
		return nil
	})
	return out, err
}
