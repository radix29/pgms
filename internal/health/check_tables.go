package health

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
)

func tableObject(u *pgmo.TableUpkeep) Object {
	kind := KindTable
	if u.Kind == pgmo.RelationMaterializedView {
		kind = KindMaterializedView
	}
	return Object{Kind: kind, Schema: u.Schema, Name: u.Name}
}

// noPrimaryKey finds the tables without one; a partition's is its parent's
// to have.
func noPrimaryKey(ctx context.Context, r *reader) ([]Finding, string, error) {
	all, err := r.tableUpkeep(ctx)
	if err != nil {
		return nil, "", err
	}
	var out []Finding
	for _, u := range all {
		if u.PrimaryKey || u.IsPartition || u.Kind == pgmo.RelationMaterializedView {
			continue
		}
		rows := "rows not yet estimated"
		switch {
		case u.Kind == pgmo.RelationPartitionedTable:
			rows = "partitioned"
		case u.Rows >= 0:
			rows = "about " + count(u.Rows) + " rows"
		}
		name := pgsql.QualifiedName(u.Schema, u.Name)
		out = append(out, Finding{Severity: Warning, Object: tableObject(u), Evidence: "no primary key, " + rows,
			Explanation: "Nothing names one row of it: duplicates can creep in, and logical replication refuses its UPDATEs and DELETEs " +
				"unless it has another replica identity. A staging or log table may be meant so.",
			Fix: "-- Choose the columns that name a row; adding the key locks the table while its index is built.\n" +
				"-- ALTER TABLE " + pgsql.CommentSafe(name) + " ADD PRIMARY KEY (<columns>);\n"})
	}
	return out, "", nil
}

// vacuumOverdue finds the tables autovacuum is not keeping up with, by the
// thresholds it applies to each, and those it is off for.
func vacuumOverdue(ctx context.Context, r *reader) ([]Finding, string, error) {
	if err := r.needCounts(ctx); err != nil {
		return nil, "", err
	}
	on, err := r.setting(ctx, "autovacuum")
	if err != nil {
		return nil, "", err
	}
	all, err := r.tableUpkeep(ctx)
	if err != nil {
		return nil, "", err
	}
	var out []Finding
	if on != "on" {
		out = append(out, Finding{Severity: Critical, Object: Object{Kind: KindServer, Name: "autovacuum"}, Evidence: "autovacuum = " + on,
			Explanation: "No table is vacuumed or analyzed by itself, except to prevent wraparound: dead rows pile up and plans go stale.",
			Fix:         "ALTER SYSTEM SET autovacuum = on;\nSELECT pg_catalog.pg_reload_conf();\n"})
	}
	for _, u := range all {
		if u.Kind == pgmo.RelationPartitionedTable {
			continue
		}
		factor := r.lim.Overdue
		if !u.Autovacuum {
			factor = 1
		}
		past := func(n, threshold int64) bool { return threshold >= 0 && float64(n) > factor*float64(threshold) }
		var due, options []string
		if past(u.DeadTuples, u.VacuumThreshold) {
			due = append(due, fmt.Sprintf("%s dead rows (vacuumed past %s)", count(u.DeadTuples), count(u.VacuumThreshold)))
		}
		if past(u.InsertedSinceVacuum, u.InsertThreshold) {
			due = append(due, fmt.Sprintf("%s rows inserted since the last vacuum (vacuumed past %s)", count(u.InsertedSinceVacuum), count(u.InsertThreshold)))
		}
		vacuum := len(due) > 0
		if past(u.ModifiedSinceAnalyze, u.AnalyzeThreshold) {
			due = append(due, fmt.Sprintf("%s rows changed since the last analyze (analyzed past %s)", count(u.ModifiedSinceAnalyze), count(u.AnalyzeThreshold)))
			options = append(options, "ANALYZE")
		}
		if len(due) == 0 {
			continue
		}
		f := Finding{Severity: Warning, Object: tableObject(u), Counted: true,
			Evidence: strings.Join(due, "; ") + "; last vacuum " + when(u.LastVacuum) + ", analyze " + when(u.LastAnalyze)}
		name := pgsql.QualifiedName(u.Schema, u.Name)
		switch {
		case !vacuum:
			f.Fix = "ANALYZE " + name + ";\n"
		case len(options) > 0:
			f.Fix = "VACUUM (ANALYZE) " + name + ";\n"
		default:
			f.Fix = "VACUUM " + name + ";\n"
		}
		if u.Autovacuum {
			f.Explanation = "Autovacuum should have run on it by now, unless the rows were written within the last few minutes. It may be busy with other " +
				"tables, held back by an old transaction (the Old transactions check), or kept off by a lock."
		} else {
			f.Explanation = "Autovacuum is off for this table, so nothing vacuums or analyzes it."
			if on == "on" {
				f.Fix += "-- To have autovacuum look after it again:\n-- ALTER " + strings.ToUpper(string(f.Object.Kind)) + " " +
					pgsql.CommentSafe(name) + " RESET (autovacuum_enabled);\n"
			}
		}
		out = append(out, f)
	}
	return out, "", nil
}

func when(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return t.Local().Format(time.DateTime)
}

// autovacuumScore finds the tables the server itself puts far past their
// thresholds (19's pg_stat_autovacuum_scores).
func autovacuumScore(ctx context.Context, r *reader) ([]Finding, string, error) {
	if err := r.needCounts(ctx); err != nil {
		return nil, "", err
	}
	all, err := r.db.AutovacuumScores(ctx, userObjects())
	if err != nil {
		return nil, "", err
	}
	// The view lists materialized views too and does not say which is which.
	upkeep, err := r.tableUpkeep(ctx)
	if err != nil {
		return nil, "", err
	}
	relations := make(map[pgmo.OID]*pgmo.TableUpkeep, len(upkeep))
	for _, u := range upkeep {
		relations[u.OID] = u
	}
	var out []Finding
	for _, s := range all {
		if !s.NeedsVacuum && !s.NeedsAnalyze || s.Score < r.lim.Score && !s.ForWraparound {
			continue
		}
		var next []string
		if s.NeedsVacuum {
			next = append(next, "vacuum")
		}
		if s.NeedsAnalyze {
			next = append(next, "analyze")
		}
		object := Object{Kind: KindTable, Schema: s.Schema, Name: s.Name}
		if u := relations[s.OID]; u != nil { // nil: created between the reads
			object = tableObject(u)
		}
		f := Finding{Severity: Info, Object: object, Counted: true,
			Evidence: fmt.Sprintf("score %.1f, %s due", s.Score, strings.Join(next, " and ")),
			Explanation: "The server's own order of what autovacuum does next. A score of 1 is a table just due; one that stays well above it " +
				"is waiting for a free worker, or its vacuums are too slow (autovacuum_max_workers, autovacuum_vacuum_cost_limit)."}
		if s.ForWraparound {
			f.Severity = Warning
			f.Evidence += ", to prevent wraparound"
		}
		out = append(out, f)
	}
	return out, "", nil
}

// agePast reports an age autovacuum should not have let come so far, and how
// bad that is.
func (r *reader) agePast(age, freezeMax int64) (Severity, bool) {
	switch {
	case age >= r.lim.CriticalAge:
		return Critical, true
	case float64(age) > r.lim.FreezeOverdue*float64(freezeMax):
		return Warning, true
	}
	return Info, false
}

const ageExplanation = " The server stops taking writes shortly before an age of 2,147,483,648. " +
	"What holds the age up is a vacuum that cannot finish, or a transaction, prepared transaction or replication slot older than it: " +
	"see those checks first."

// tableAge finds the tables autovacuum should have frozen by now.
func tableAge(ctx context.Context, r *reader) ([]Finding, string, error) {
	all, err := r.tableUpkeep(ctx)
	if err != nil {
		return nil, "", err
	}
	var out []Finding
	for _, u := range all {
		sev, evidence, past := r.ages(u.XIDAge, u.FreezeMaxAge, u.MultiXactAge, u.MultiXactFreezeMaxAge)
		if !past {
			continue
		}
		out = append(out, Finding{Severity: sev, Object: tableObject(u), Evidence: evidence,
			Explanation: "Its oldest rows are past the age at which autovacuum freezes them, whether it is on or not." + ageExplanation,
			Fix:         "VACUUM (FREEZE, VERBOSE) " + pgsql.QualifiedName(u.Schema, u.Name) + ";\n"})
	}
	return out, "", nil
}

// ages judges a transaction id age and a multixact age together.
func (r *reader) ages(xid, xidMax, multi, multiMax int64) (sev Severity, evidence string, past bool) {
	var parts []string
	for _, a := range []struct {
		what     string
		age, max int64
	}{{"transaction ID", xid, xidMax}, {"multixact", multi, multiMax}} {
		if s, p := r.agePast(a.age, a.max); p {
			sev, past = max(sev, s), true
			parts = append(parts, fmt.Sprintf("%s age %s (frozen past %s)", a.what, count(a.age), count(a.max)))
		}
	}
	return sev, strings.Join(parts, "; "), past
}

// sequenceLimit finds the sequences that will run out: of their own values,
// or of those the column they fill can hold.
func sequenceLimit(ctx context.Context, r *reader) ([]Finding, string, error) {
	all, err := r.db.SequenceUsage(ctx, userObjects())
	if err != nil {
		return nil, "", err
	}
	var out []Finding
	hidden := 0
	for _, s := range all {
		if s.Hidden {
			hidden++
			continue
		}
		limit, col := s.Limit()
		used := s.Used()
		// One that cycles starts over at its own bound, so only a column that
		// cannot hold that far stops it.
		round := s.Cycle && (col == nil || limit == s.MaxValue || limit == s.MinValue)
		if s.LastValue == nil || used < r.lim.SequenceWarning || round {
			continue
		}
		name := pgsql.QualifiedName(s.Schema, s.Name)
		f := Finding{Severity: Warning, Object: Object{Kind: KindSequence, Schema: s.Schema, Name: s.Name},
			Evidence: fmt.Sprintf("%.1f%% used: at %s of %s", 100*used, count(*s.LastValue), count(limit))}
		if used >= r.lim.SequenceCritical {
			f.Severity = Critical
		}
		if col != nil {
			table := pgsql.QualifiedName(col.Schema, col.Table)
			f.Evidence += fmt.Sprintf(", the most %s.%s (%s) holds", table, pgsql.QuoteIdent(col.Column), col.Type)
			f.Explanation = "Past the limit of the column every INSERT that takes the next value fails, though the sequence itself goes on."
			f.Fix = "-- This rewrites the table and its indexes under an ACCESS EXCLUSIVE lock. Columns that refer to it need the change too.\n" +
				"ALTER TABLE " + table + " ALTER COLUMN " + pgsql.QuoteIdent(col.Column) + " TYPE bigint;\n"
		} else {
			f.Explanation = "Past its limit nextval fails, and with it every INSERT that takes the next value."
		}
		bound := "MAXVALUE"
		if s.Increment < 0 {
			bound = "MINVALUE"
		}
		switch {
		case s.Type != "bigint":
			f.Fix += "ALTER SEQUENCE " + name + " AS bigint NO " + bound + ";\n"
		case col == nil:
			f.Fix += "ALTER SEQUENCE " + name + " NO " + bound + ";\n"
		}
		out = append(out, f)
	}
	partly := ""
	if hidden > 0 {
		partly = fmt.Sprintf("%s could not be read: that needs SELECT or USAGE on the sequence", plural(hidden, "sequence"))
	}
	return out, partly, nil
}

// publicCreate finds the schemas any role may create objects in.
func publicCreate(ctx context.Context, r *reader) ([]Finding, string, error) {
	all, err := r.db.Schemas(ctx, userObjects())
	if err != nil {
		return nil, "", err
	}
	var out []Finding
	for _, s := range all {
		for _, g := range s.Privileges {
			if !g.IsPublic() || g.Privilege != pgmo.PrivilegeCreate {
				continue
			}
			out = append(out, Finding{Severity: Warning, Object: Object{Kind: KindSchema, Name: s.Name}, Evidence: "CREATE granted to PUBLIC",
				Explanation: "Any role that can connect may put a function or table here, and one named like the caller's own runs in its place " +
					"for whoever has the schema in search_path. PostgreSQL 15 stopped granting it on public; an upgraded database keeps the grant.",
				Fix: "REVOKE CREATE ON SCHEMA " + pgsql.QuoteIdent(s.Name) + " FROM PUBLIC;\n"})
			break
		}
	}
	return out, "", nil
}

// bloat measures the larger tables with pgstattuple_approx.
func bloat(ctx context.Context, r *reader) ([]Finding, string, error) {
	if _, err := r.db.ExtensionByName(ctx, "pgstattuple"); errors.Is(err, pgmo.ErrNotFound) {
		return nil, "", notRun("needs the extension pgstattuple in this database (CREATE EXTENSION pgstattuple)")
	} else if err != nil {
		return nil, "", err
	}
	all, err := r.tableUpkeep(ctx)
	if err != nil {
		return nil, "", err
	}
	var out []Finding
	failed, why := 0, ""
	for _, u := range all {
		// One never vacuumed or analyzed has no estimate of its size.
		if u.Kind == pgmo.RelationPartitionedTable || u.Rows >= 0 && u.Bytes < r.lim.BloatBytes {
			continue
		}
		s, err := r.db.ApproxTupleStats(ctx, u.Schema, u.Name)
		switch {
		case err == nil:
		case pgmo.IsUndefinedObject(err) && ctx.Err() == nil:
			continue // dropped meanwhile
		case ctx.Err() != nil || pgmo.IsPermissionDenied(err):
			return out, "", err
		default:
			failed++
			why = fmt.Sprintf("%s: %v", pgsql.QualifiedName(u.Schema, u.Name), err)
			continue
		}
		if s.TableBytes < r.lim.BloatBytes || s.DeadPercent+s.FreePercent < r.lim.BloatPercent {
			continue
		}
		name := pgsql.QualifiedName(u.Schema, u.Name)
		f := Finding{Severity: Warning, Object: tableObject(u),
			Evidence: fmt.Sprintf("%s: %.0f%% free, %.0f%% dead rows", size(s.TableBytes), s.FreePercent, s.DeadPercent),
			Explanation: "Reads go through space that holds nothing. VACUUM makes dead rows' space free for new ones and is enough for a table " +
				"that will grow into it; only a rewrite gives it back to the system."}
		f.Fix = "VACUUM (ANALYZE) " + name + ";\n-- To give the space back. It rewrites the table, locking out reads and writes:\n"
		if r.srv.Version() >= pgmo.PostgreSQL19 {
			f.Fix += "-- REPACK " + pgsql.CommentSafe(name) + ";\n"
		} else {
			f.Fix += "-- VACUUM FULL " + pgsql.CommentSafe(name) + ";\n"
		}
		out = append(out, f)
	}
	if failed > 0 {
		return out, fmt.Sprintf("%s could not be measured, the last %s", plural(failed, "table"), why), nil
	}
	return out, "", nil
}
