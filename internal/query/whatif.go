package query

// whatif.go plans a script as if other indexes existed, through the hypopg
// extension: ExplainWhatIf. A hypothetical index, and the hiding of a real
// one, live in the memory of one backend, so both are made on the window's
// own session. No ROLLBACK removes them and no transaction owns them: this
// file does, after an error or a cancel too, and only what it made, since the
// user may have hypothetical indexes of their own there (docs/decisions.md
// § What-If Index).

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/gokit/slicex"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/explain"
	"github.com/radix29/pgms/internal/sqltext"
)

// WhatIf is what ExplainWhatIf changes for its second plan.
type WhatIf struct {
	// Create are CREATE INDEX statements, one each (IndexDefinitions).
	Create []string

	// Hide are existing indexes, each a name as SQL writes it, qualified or
	// resolved through the session's search_path (IndexNames).
	Hide []string
}

// Empty reports that w changes nothing.
func (w WhatIf) Empty() bool { return len(w.Create) == 0 && len(w.Hide) == 0 }

// WhatIfIndex is one index of a what-if run.
type WhatIfIndex struct {
	// Hidden is an existing index left out of the second plan; otherwise the
	// index is hypothetical and only the second plan could use it.
	Hidden bool

	// Text is the CREATE INDEX statement, or the hidden index's name.
	Text string

	// Names are the names a plan gives the index: hypopg's for a
	// hypothetical one, and one for each partition of a hidden partitioned
	// index.
	Names []string

	// Size is hypopg's estimate of a hypothetical index's size in bytes,
	// -1 when there is none: a hidden index, or one on a partitioned table,
	// for which hypopg's figure is of no use.
	Size int64

	// Partitioned reports an index on a partitioned table, which cannot be
	// created CONCURRENTLY.
	Partitioned bool

	// Extends are the existing indexes that a suggested one (SuggestIndexes)
	// starts with all the columns of, and so could replace.
	Extends []string

	oid int64 // a hypothetical index's
}

// UsedIn reports whether st's plan reads the index.
func (x WhatIfIndex) UsedIn(st *explain.Statement) bool {
	return st != nil && slices.ContainsFunc(st.Nodes(), func(n *explain.Node) bool {
		return n.IndexName != "" && slices.Contains(x.Names, n.IndexName)
	})
}

// HypoPGState is what ExplainWhatIf found of the extension.
type HypoPGState int

const (
	HypoPGUsable      HypoPGState = iota
	HypoPGMissing                 // not in the database, but the server has its files
	HypoPGUnavailable             // the server does not have it either
	HypoPGOld                     // before 1.4.0, which cannot hide an index
)

// WhatIfResult is an ExplainWhatIf's outcome.
type WhatIfResult struct {
	// Result is the run's account. Its PlanJSON is the plans with the what-if
	// indexes, nil when the run failed.
	*Result

	// Before is the plans of the session as it is, laid out as PlanJSON.
	Before []byte

	// Indexes are w's, Create's first, each in its order.
	Indexes []WhatIfIndex

	// NoIndex reports that an index to hide does not exist, or is not an
	// index.
	NoIndex bool

	// HypoPG is other than HypoPGUsable when the extension is why the run
	// failed.
	HypoPG HypoPGState
}

// IndexDefinitions splits script into its CREATE INDEX statements, their ';'
// dropped. Any other statement is refused: hypopg only warns of one and goes
// on.
func IndexDefinitions(script string) ([]string, error) {
	var out []string
	for _, st := range sqltext.SplitStatements(script) {
		text := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(st.Text), ";"))
		if !sqltext.IsCreateIndex(text) {
			return nil, fmt.Errorf("not a CREATE INDEX statement: %s", firstLine(text))
		}
		out = append(out, text)
	}
	return out, nil
}

// IndexNames reads list, index names separated by commas as SQL writes them
// (orders_pkey, sales."Q1"), into names quoted where they need it.
func IndexNames(list string) ([]string, error) {
	var out []string
	start, quoted := 0, false
	for i := 0; i <= len(list); i++ {
		if i < len(list) && list[i] == '"' {
			quoted = !quoted
		}
		if i < len(list) && (quoted || list[i] != ',') {
			continue
		}
		name := list[start:i]
		start = i + 1
		if strings.TrimSpace(name) == "" {
			continue
		}
		parts, err := pgsql.SplitIdentifiers(name, '.')
		if err == nil && len(parts) > 2 {
			err = errors.New("too many dots")
		}
		if err != nil {
			return nil, fmt.Errorf("not an index name: %s: %w", strings.TrimSpace(name), err)
		}
		out = append(out, strings.Join(slicex.Map(parts, pgsql.QuoteIdent), "."))
	}
	return out, nil
}

// firstLine is text's first line, cut to what a one-line message holds.
func firstLine(text string) string {
	line, _, more := strings.Cut(text, "\n")
	if r := []rune(line); len(r) > 60 {
		line, more = string(r[:60]), true
	}
	if more {
		line += "…"
	}
	return line
}

// ExplainWhatIf plans script twice as ExplainEstimated does: as the session
// is, and with w's hypothetical indexes there and its hidden ones gone. It
// takes ExplainEstimated's Options. Nothing runs and no index is built;
// EXPLAIN ANALYZE would ignore a hypothetical index, so there is no actual
// form of it. An EXECUTE is planned for its values, never from the generic
// plan the session may have cached, which hypopg does not reach.
//
// Hypothetical indexes and hidden ones the session already has stay, and
// count in both plans.
func (s *Session) ExplainWhatIf(ctx context.Context, script string, w WhatIf, opts ...Option) *WhatIfResult {
	return s.whatIf(ctx, script, len(w.Hide) > 0, opts,
		func(h *hypoPG, _ []Option, out *WhatIfResult) (string, error) { return h.apply(ctx, w, out) })
}

// whatIf plans script, has change make the what-if indexes, plans it again and
// removes them. change records them in out.Indexes and may plan script itself,
// with the options it is given; on an error it names what it failed on. hide
// says that it hides indexes.
func (s *Session) whatIf(ctx context.Context, script string, hide bool, opts []Option,
	change func(h *hypoPG, opts []Option, out *WhatIfResult) (what string, err error)) *WhatIfResult {
	s.busy.Lock()
	defer s.busy.Unlock()
	out := &WhatIfResult{Result: &Result{}}
	if s.lost.Load() {
		out.addError(ErrSessionLost.Error())
		out.SessionLost = true
		return out
	}
	if TxStatus(s.conn.PgConn().TxStatus()) == TxFailed {
		out.addError("The transaction has failed: ROLLBACK first, then try the indexes.")
		out.Tx = TxFailed
		return out
	}
	start := time.Now()
	opts = append(opts[:len(opts):len(opts)], func(o *runOptions) { o.plan, o.customPlans = planEstimated, true })

	h, err := s.openHypoPG(ctx, hide)
	if err != nil {
		if state, ok := errors.AsType[hypoPGError](err); ok {
			out.HypoPG = HypoPGState(state)
		}
		s.failWhatIf(ctx, out, "", err)
		return out
	}
	before := s.executeHeld(ctx, script, nil, opts)
	if before.HasErrors() || len(before.PlanJSON) == 0 {
		before.PlanJSON = nil
		out.Result = before
		return out
	}
	out.Before = before.PlanJSON
	what, err := change(h, opts, out)
	if err != nil {
		s.failWhatIf(ctx, out, what, err)
	} else {
		out.Result = s.executeHeld(ctx, script, nil, opts)
	}
	if err := h.undo(); err != nil && !s.conn.PgConn().IsClosed() {
		out.addError("The what-if indexes could not be removed from the session: " + err.Error() +
			"\nReconnect, or run hypopg_reset() and hypopg_unhide_all_indexes(), which also drop any of your own.")
	}
	if out.HasErrors() {
		out.PlanJSON = nil
	}
	s.noteWhatIfState(out.Result)
	out.Elapsed = time.Since(start)
	return out
}

// failWhatIf records err, which ended the run on what (a definition or a
// name; "" for neither), as the executor records a statement's.
func (s *Session) failWhatIf(ctx context.Context, out *WhatIfResult, what string, err error) {
	pe, server := errors.AsType[*pgconn.PgError](err)
	switch {
	case ctx.Err() != nil:
		out.addError(CancelledMessage)
	case server:
		// Its position is in hypopg's argument, which no line of the editor
		// holds: the context names the definition instead.
		own := &pgconn.PgError{Severity: pe.Severity, SeverityUnlocalized: pe.SeverityUnlocalized, Code: pe.Code,
			Message: pe.Message, Detail: pe.Detail, Hint: pe.Hint, Where: pe.Where}
		if what != "" {
			own.Where = "what-if index " + firstLine(what)
		}
		out.Messages = append(out.Messages, errorMessage(own, sqltext.Statement{}, Origin{}))
	case what != "":
		out.NoIndex = errors.Is(err, errNoIndex)
		out.addError(firstLine(what) + ": " + err.Error())
	default:
		out.addError(err.Error())
	}
	s.noteWhatIfState(out.Result)
}

// errNoIndex is why a name cannot be hidden.
var errNoIndex = errors.New("there is no such index")

// noteWhatIfState sets what res says of the session, after the last of
// pgMS's own statements.
func (s *Session) noteWhatIfState(res *Result) {
	pc := s.conn.PgConn()
	if pc.IsClosed() {
		s.lost.Store(true)
	}
	res.SessionLost = s.lost.Load()
	res.Tx = TxStatus(pc.TxStatus())
}

// hypoPGError is why the extension cannot serve a run.
type hypoPGError HypoPGState

func (e hypoPGError) Error() string {
	switch HypoPGState(e) {
	case HypoPGMissing:
		return "What-if indexes need the hypopg extension, which is not installed in this database: CREATE EXTENSION hypopg."
	case HypoPGOld:
		return "Hiding an index needs hypopg 1.4.0 or later: ALTER EXTENSION hypopg UPDATE, once the server has its files."
	}
	return "What-if indexes need the hypopg extension, which this server does not have: install its package " +
		"(postgresql-NN-hypopg, hypopg_NN) on the server, then CREATE EXTENSION hypopg."
}

// hypoPG is the extension on the session: its functions' schema, and what
// the session held of it before the run.
type hypoPG struct {
	s               *Session
	schema          string // quoted
	hides           bool   // it can hide indexes (1.4.0)
	created, hidden []int64
}

// openHypoPG finds the extension and notes what the session already holds.
// Its views are not used: only its functions are granted to PUBLIC.
func (s *Session) openHypoPG(ctx context.Context, hide bool) (*hypoPG, error) {
	h := &hypoPG{s: s}
	err := s.guarded(func() error {
		var schema string
		err := s.conn.QueryRow(ctx, `SELECT n.nspname::pg_catalog.text, EXISTS (SELECT 1 FROM pg_catalog.pg_proc p
    WHERE p.pronamespace OPERATOR(pg_catalog.=) n.oid AND p.proname OPERATOR(pg_catalog.=) 'hypopg_hide_index')
FROM pg_catalog.pg_extension e
JOIN pg_catalog.pg_namespace n ON n.oid OPERATOR(pg_catalog.=) e.extnamespace
WHERE e.extname OPERATOR(pg_catalog.=) 'hypopg'`, unprepared).Scan(&schema, &h.hides)
		if errors.Is(err, pgx.ErrNoRows) {
			var available bool
			if err := s.conn.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_available_extensions a "+
				"WHERE a.name OPERATOR(pg_catalog.=) 'hypopg')", unprepared).Scan(&available); err != nil {
				return err
			}
			if available {
				return hypoPGError(HypoPGMissing)
			}
			return hypoPGError(HypoPGUnavailable)
		}
		if err != nil {
			return err
		}
		if hide && !h.hides {
			return hypoPGError(HypoPGOld)
		}
		h.schema = pgsql.QuoteIdent(schema)
		h.created, h.hidden, err = h.held(ctx)
		return err
	})
	return h, err
}

// held lists the hypothetical indexes and the hidden ones the session has.
func (h *hypoPG) held(ctx context.Context) (created, hidden []int64, err error) {
	read := func(from string) ([]int64, error) {
		rows, err := h.s.conn.Query(ctx, from, unprepared)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, pgx.RowTo[int64])
	}
	if created, err = read("SELECT h.indexrelid::pg_catalog.int8 FROM " + h.schema + ".hypopg() h"); err != nil || !h.hides {
		return created, nil, err
	}
	hidden, err = read("SELECT h.indexid::pg_catalog.int8 FROM " + h.schema + ".hypopg_hidden_indexes() h")
	return created, hidden, err
}

// apply makes w's indexes and hides, recording each in out.Indexes. On an
// error what is the definition or name it failed on.
func (h *hypoPG) apply(ctx context.Context, w WhatIf, out *WhatIfResult) (what string, err error) {
	for _, def := range w.Create {
		x := WhatIfIndex{Text: def, Size: -1}
		if err := h.s.guarded(func() error { return h.create(ctx, &x) }); err != nil {
			return def, err
		}
		out.Indexes = append(out.Indexes, x)
	}
	for _, name := range w.Hide {
		x := WhatIfIndex{Hidden: true, Text: name, Size: -1}
		if err := h.s.guarded(func() error { return h.hide(ctx, &x) }); err != nil {
			return name, err
		}
		out.Indexes = append(out.Indexes, x)
	}
	return "", nil
}

func (h *hypoPG) create(ctx context.Context, x *WhatIfIndex) error {
	conn := h.s.conn
	var oid int64
	var name string
	err := conn.QueryRow(ctx, "SELECT h.indexrelid::pg_catalog.int8, h.indexname FROM "+h.schema+".hypopg_create_index($1) h",
		unprepared, x.Text).Scan(&oid, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("hypopg made no index of this statement")
	}
	if err != nil {
		return err
	}
	x.oid, x.Names = oid, []string{name}
	if err := conn.QueryRow(ctx, "SELECT c.relkind OPERATOR(pg_catalog.=) 'p', "+h.schema+".hypopg_relation_size(h.indexrelid) FROM "+
		h.schema+".hypopg() h JOIN pg_catalog.pg_class c ON c.oid OPERATOR(pg_catalog.=) h.indrelid "+
		"WHERE h.indexrelid::pg_catalog.int8 OPERATOR(pg_catalog.=) $1", unprepared, oid).Scan(&x.Partitioned, &x.Size); err != nil {
		return err
	}
	if x.Partitioned {
		x.Size = -1
	}
	return nil
}

// hide hides x, and for a partitioned index each partition's: the planner
// reads those, and hiding the parent alone changes nothing.
func (h *hypoPG) hide(ctx context.Context, x *WhatIfIndex) error {
	conn := h.s.conn
	var oid int64
	var kind, name string
	err := conn.QueryRow(ctx, "SELECT c.oid::pg_catalog.int8, c.relkind::pg_catalog.text, c.relname::pg_catalog.text FROM pg_catalog.pg_class c "+
		"WHERE c.oid OPERATOR(pg_catalog.=) pg_catalog.to_regclass($1)", unprepared, x.Text).Scan(&oid, &kind, &name)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errNoIndex
	case err != nil:
		return err
	case kind != "i" && kind != "I":
		return fmt.Errorf("%w: it names another kind of relation", errNoIndex)
	}
	x.Partitioned = kind == "I"
	if !x.Partitioned {
		x.Names = []string{name}
		return h.hideOne(ctx, oid)
	}
	rows, err := conn.Query(ctx, "SELECT c.oid::pg_catalog.int8, c.relname::pg_catalog.text "+
		"FROM pg_catalog.pg_partition_tree($1::pg_catalog.int8::pg_catalog.oid::pg_catalog.regclass) t "+
		"JOIN pg_catalog.pg_class c ON c.oid OPERATOR(pg_catalog.=) t.relid WHERE t.isleaf", unprepared, oid)
	if err != nil {
		return err
	}
	var leaves []int64
	var leaf int64
	if _, err := pgx.ForEachRow(rows, []any{&leaf, &name}, func() error {
		leaves = append(leaves, leaf)
		x.Names = append(x.Names, name)
		return nil
	}); err != nil {
		return err
	}
	for _, leaf := range leaves {
		if err := h.hideOne(ctx, leaf); err != nil {
			return err
		}
	}
	return nil
}

func (h *hypoPG) hideOne(ctx context.Context, oid int64) error {
	err := h.call(ctx, "hypopg_hide_index", oid)
	if errors.Is(err, errDidNothing) {
		return errors.New("this index is hidden already: it is named twice, or the session hid it (hypopg_unhide_index shows it again)")
	}
	return err
}

// errDidNothing is call's answer for a function that returned false.
var errDidNothing = errors.New("hypopg did nothing")

// call runs one of the functions that take an index's OID and answer whether
// they did anything.
func (h *hypoPG) call(ctx context.Context, function string, oid int64) error {
	var did bool
	if err := h.s.conn.QueryRow(ctx, "SELECT "+h.schema+"."+function+"($1::pg_catalog.int8::pg_catalog.oid)", unprepared, oid).
		Scan(&did); err != nil {
		return err
	}
	if !did {
		return fmt.Errorf("%w: %s(%d)", errDidNothing, function, oid)
	}
	return nil
}

// undo removes what the run made: whatever the session holds now and did not
// before, so that an index whose creation was cancelled before its answer
// came is found too. It runs under a context of its own.
func (h *hypoPG) undo() error {
	ctx, cancel := context.WithTimeout(context.Background(), explainEndTimeout)
	defer cancel()
	return h.s.guarded(func() error {
		created, hidden, err := h.held(ctx)
		if err != nil {
			return err
		}
		for _, oid := range created {
			if !slices.Contains(h.created, oid) {
				err = errors.Join(err, h.call(ctx, "hypopg_drop_index", oid))
			}
		}
		for _, oid := range hidden {
			if !slices.Contains(h.hidden, oid) {
				err = errors.Join(err, h.call(ctx, "hypopg_unhide_index", oid))
			}
		}
		return err
	})
}
