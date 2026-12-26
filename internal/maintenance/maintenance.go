// Package maintenance is the Maintenance menu without a screen: VACUUM,
// ANALYZE, REINDEX, CLUSTER, REPACK (19) and REFRESH MATERIALIZED VIEW on a
// database, a relation or an index, run through pgmo's write methods on a session of
// its own, with the command's progress read from pg_stat_progress_* as it
// runs (P10.4).
//
// The session is the run's own (pgmo.Server.OpenSession) for two reasons:
// its backend PID is what picks the command's row out of the
// cluster-wide progress views, which an autovacuum or another session's
// command on the same relation would otherwise answer; and its notices are
// the run's — a VACUUM the role may not run on a relation is a WARNING
// ("skipping"), not an error, so the notices are how the caller learns
// nothing was done.
//
// Headless: pgmo and the standard library only, never tcell or tui, so
// the command line (P16) runs the same statements.
package maintenance

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
)

// Command is one of the maintenance statements.
type Command int

const (
	Vacuum Command = iota
	Analyze
	Reindex
	Cluster
	Refresh
	// Repack is PostgreSQL 19's; pgmo refuses it on an older server.
	Repack
)

// Scope is what a command acts on.
type Scope int

const (
	// ScopeDatabase is every relation in the database the role may
	// maintain: VACUUM, ANALYZE, REINDEX DATABASE.
	ScopeDatabase Scope = iota
	// ScopeRelation is one table or materialized view.
	ScopeRelation
	// ScopeIndex is one index: REINDEX INDEX, or CLUSTER or REPACK its
	// relation USING it.
	ScopeIndex
)

// Target is the object a command acts on.
type Target struct {
	Scope Scope
	// DBName is the database the command runs in: the session is opened
	// there, since VACUUM and REINDEX DATABASE act on the database they run
	// in and PostgreSQL has no USE.
	DBName string
	// Schema and Relation name the table or materialized view (the index's,
	// for ScopeIndex); Index the index, in Schema. Empty for ScopeDatabase.
	Schema, Relation, Index string
	// MaterializedView is a Relation that is one: REFRESH needs it, and
	// pgmo's errors name the kind.
	MaterializedView bool
}

// Op is one maintenance run: the command, its options and its target.
// Options a command does not take are ignored.
type Op struct {
	Command Command
	Target  Target

	// Full, Freeze and Analyze are VACUUM's FULL, FREEZE and ANALYZE; Analyze
	// is REPACK's too.
	Full, Freeze, Analyze bool
	// Concurrently is REINDEX's, REFRESH's and REPACK's CONCURRENTLY.
	Concurrently bool
	// UsingIndex is REPACK's USING INDEX with no index named: each relation in
	// the order of the index it was last clustered on. ScopeIndex names one.
	UsingIndex bool
}

// Statement is the op as a person reads it: "VACUUM (FULL)", "REINDEX
// CONCURRENTLY", "REFRESH MATERIALIZED VIEW" — the dialogs' wording.
func (o Op) Statement() string {
	switch o.Command {
	case Vacuum:
		var opts []string
		for _, f := range []struct {
			on   bool
			name string
		}{{o.Full, "FULL"}, {o.Freeze, "FREEZE"}, {o.Analyze, "ANALYZE"}} {
			if f.on {
				opts = append(opts, f.name)
			}
		}
		if len(opts) == 0 {
			return "VACUUM"
		}
		return "VACUUM (" + strings.Join(opts, ", ") + ")"
	case Analyze:
		return "ANALYZE"
	case Reindex:
		if o.Concurrently {
			return "REINDEX CONCURRENTLY"
		}
		return "REINDEX"
	case Cluster:
		return "CLUSTER"
	case Refresh:
		if o.Concurrently {
			return "REFRESH MATERIALIZED VIEW CONCURRENTLY"
		}
		return "REFRESH MATERIALIZED VIEW"
	case Repack:
		s := "REPACK"
		switch {
		case o.Analyze && o.Concurrently:
			s += " (ANALYZE, CONCURRENTLY)"
		case o.Analyze:
			s += " (ANALYZE)"
		case o.Concurrently:
			s += " (CONCURRENTLY)"
		}
		if o.UsingIndex {
			s += " USING INDEX"
		}
		return s
	}
	return "?"
}

// Object is the target as SQL names it: the database's name quoted, the
// relation schema-qualified, an index schema-qualified.
func (t Target) Object() string {
	switch t.Scope {
	case ScopeDatabase:
		return pgsql.QuoteIdent(t.DBName)
	case ScopeIndex:
		return pgsql.QualifiedName(t.Schema, t.Index)
	}
	return pgsql.QualifiedName(t.Schema, t.Relation)
}

// errNotOffered is an op whose command does not apply to its scope: a
// caller's mistake, which the menus never make.
var errNotOffered = errors.New("not offered for this object")

// write runs (or, under pgmo.WithScript, collects) the op through pgmo's
// own write method on srv: the statement is pgmo's, so what Script shows
// is what Run sends. Handles, not lookups: a missing object is the
// server's error, and nothing is read before the statement.
func (o Op) write(ctx context.Context, srv *pgmo.Server) error {
	t := o.Target
	d := srv.DatabaseRef(t.DBName)
	vac := pgmo.VacuumOptions{Full: o.Full, Freeze: o.Freeze, Analyze: o.Analyze}
	reidx := pgmo.ReindexOptions{Concurrently: o.Concurrently}
	repack := pgmo.RepackOptions{Analyze: o.Analyze, Concurrently: o.Concurrently, UsingIndex: o.UsingIndex}
	switch t.Scope {
	case ScopeDatabase:
		switch o.Command {
		case Vacuum:
			return d.Vacuum(ctx, vac)
		case Analyze:
			return d.Analyze(ctx, pgmo.AnalyzeOptions{})
		case Reindex:
			return d.Reindex(ctx, reidx)
		case Repack:
			return d.Repack(ctx, repack)
		}
	case ScopeRelation:
		if t.MaterializedView {
			m := d.MaterializedViewRef(t.Schema, t.Relation)
			switch o.Command {
			case Refresh:
				return m.Refresh(ctx, pgmo.RefreshMaterializedViewOptions{Concurrently: o.Concurrently})
			case Vacuum:
				return m.Vacuum(ctx, vac)
			case Analyze:
				return m.Analyze(ctx, pgmo.AnalyzeOptions{})
			case Reindex:
				return m.Reindex(ctx, reidx)
			case Repack:
				return m.Repack(ctx, repack)
			}
			break
		}
		tb := d.TableRef(t.Schema, t.Relation)
		switch o.Command {
		case Vacuum:
			return tb.Vacuum(ctx, vac)
		case Analyze:
			return tb.Analyze(ctx, pgmo.AnalyzeOptions{})
		case Reindex:
			return tb.Reindex(ctx, reidx)
		case Repack:
			return tb.Repack(ctx, repack)
		}
	case ScopeIndex:
		var rel interface {
			ReindexIndex(context.Context, string, pgmo.ReindexOptions) error
			Cluster(context.Context, pgmo.ClusterOptions) error
			Repack(context.Context, pgmo.RepackOptions) error
		} = d.TableRef(t.Schema, t.Relation)
		if t.MaterializedView {
			rel = d.MaterializedViewRef(t.Schema, t.Relation)
		}
		switch o.Command {
		case Reindex:
			return rel.ReindexIndex(ctx, t.Index, reidx)
		case Cluster:
			return rel.Cluster(ctx, pgmo.ClusterOptions{Index: t.Index})
		case Repack:
			repack.Index = t.Index
			return rel.Repack(ctx, repack)
		}
	}
	return fmt.Errorf("%s on %s: %w", o.Statement(), t.Object(), errNotOffered)
}

// Exec sends the op through pgmo's write method on srv, on whatever
// connection srv uses: under pgmo.WithScript it is collected, not sent. Run
// is the form with a session, notices and progress.
func Exec(ctx context.Context, srv *pgmo.Server, o Op) error {
	return o.write(ctx, srv)
}

// Script is the statement Run would send, collected through pgmo.WithScript
// on srv (no session is opened and nothing is sent).
func Script(ctx context.Context, srv *pgmo.Server, o Op) (string, error) {
	scriptCtx, script := pgmo.WithScript(ctx)
	if err := o.write(scriptCtx, srv); err != nil {
		return "", err
	}
	return script.String(), nil
}

// Result is what a finished run reports besides its error.
type Result struct {
	// Notices are the server's WARNING and NOTICE messages, in order: a
	// relation VACUUM skipped for want of a privilege, a table REINDEX found
	// no index on. INFO and below are left out (VERBOSE is not sent).
	Notices []string
}

// PollInterval is how often Run reads the command's progress: the views
// are six statements on another connection, cheap but not free.
const PollInterval = time.Second

// Run opens a session of its own on srv in the op's database, runs the op
// there, and while it runs reads its progress every interval, handing
// report a sentence (Describe) whenever there is one. report may be nil;
// it is called from a goroutine Run starts and waits for, never after Run
// returns.
//
// ctx ends the statement through a cancel request (pgmo's), the session
// surviving until Run closes it. The progress reads go through srv's own
// pool for the database: the run's session is busy with the statement.
func Run(ctx context.Context, srv *pgmo.Server, o Op, interval time.Duration, report func(string)) (Result, error) {
	var (
		mu  sync.Mutex
		res Result
	)
	onNotice := func(n *pgconn.Notice) {
		if n.Severity != "WARNING" && n.Severity != "NOTICE" {
			return
		}
		mu.Lock()
		res.Notices = append(res.Notices, n.Message)
		mu.Unlock()
	}
	conn, err := srv.OpenSession(ctx, o.Target.DBName, pgmo.SessionHandlers{OnNotice: onNotice})
	if err != nil {
		return Result{}, err
	}
	pid := int(conn.PgConn().PID())
	// A Server over the session alone: every pgmo write on it runs on this
	// connection, whose database is the op's. Closing it closes conn.
	own, err := pgmo.NewServer(ctx, conn)
	if err != nil {
		_ = conn.Close(context.Background())
		return Result{}, err
	}
	defer own.Close()

	pollCtx, stopPoll := context.WithCancel(ctx)
	var wg sync.WaitGroup
	if report != nil && interval > 0 {
		wg.Go(func() { poll(pollCtx, srv, o, pid, interval, report) })
	}
	err = o.write(ctx, own)
	stopPoll()
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	return res, err
}

// poll reads the progress of the command on backend pid until ctx ends.
// A failed read is skipped: the dialog keeps its last sentence, and the
// run's own error is what matters.
func poll(ctx context.Context, srv *pgmo.Server, o Op, pid int, interval time.Duration, report func(string)) {
	d := srv.DatabaseRef(o.Target.DBName)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		p, err := d.Progress(ctx)
		if err != nil {
			continue
		}
		var s *pgmo.Session
		if ss, err := srv.SessionByPID(ctx, pid); err == nil {
			s = ss
		}
		if ctx.Err() != nil {
			return
		}
		if msg := Describe(o, p, s, pid); msg != "" {
			report(msg)
		}
	}
}
