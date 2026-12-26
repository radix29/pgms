// Package health is the health report without a screen: a list of checks,
// each reading the server through pgmo and returning what it found wrong,
// with the figures that say so and, where there is one, a script that would
// put it right. Nothing here changes the server: a fix is text the user
// runs.
//
// A check that could not run is NotChecked with the reason, and one that saw
// only part of what it asked about says so (Result.Reason): neither ever
// reads as passed.
//
// Headless: pgmo and the standard library only, never tcell or tui, so the
// Health Report panel and `maint health` run the same checks.
package health

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
)

// Severity is how much a finding matters.
type Severity int

const (
	// Info is worth knowing: an improvement, or something that may be meant.
	Info Severity = iota
	// Warning costs performance, space or safety now, or will.
	Warning
	// Critical threatens the server's data or its running.
	Critical
)

var severityNames = [...]string{Info: "info", Warning: "warning", Critical: "critical"}

func (s Severity) String() string { return severityNames[s] }

// Severities are the names ParseSeverity takes, the least first.
func Severities() []string { return severityNames[:] }

// ParseSeverity is the severity of that name.
func ParseSeverity(name string) (Severity, bool) {
	i := slices.Index(severityNames[:], name)
	return Severity(max(i, 0)), i >= 0
}

// Scope is whose health a check is about.
type Scope string

const (
	ScopeDatabase Scope = "database"
	ScopeServer   Scope = "server"
)

// Check is one thing the report looks at.
type Check struct {
	// ID names it on a command line, Title in the report, whose grid cuts one
	// longer than maxTitle.
	ID, Title string
	Scope     Scope

	// MinVersion is the oldest server it can run on, 0 for any.
	MinVersion pgmo.ServerVersion

	// Needs is the privilege without which the server refuses it, "" when any
	// role may run it.
	Needs string

	// PrimaryOnly is why it says nothing on a standby, "" when it does.
	PrimaryOnly string

	// OnRequest leaves it out unless it is asked for by ID: it reads the
	// tables themselves.
	OnRequest bool

	// timeout replaces Options.Timeout, for a check known to be slow.
	timeout time.Duration

	// run returns what it found, and in partly why it could not see
	// everything it asked about.
	run func(ctx context.Context, r *reader) (found []Finding, partly string, err error)
}

// maxTitle is the longest a Title may be.
const maxTitle = 24

// ObjectKind is what a finding is about.
type ObjectKind string

const (
	KindTable            ObjectKind = "table"
	KindMaterializedView ObjectKind = "materialized view"
	KindIndex            ObjectKind = "index"
	KindSequence         ObjectKind = "sequence"
	KindSchema           ObjectKind = "schema"
	KindDatabase         ObjectKind = "database"
	KindSession          ObjectKind = "session"
	KindTransaction      ObjectKind = "prepared transaction"
	KindSlot             ObjectKind = "replication slot"
	KindRole             ObjectKind = "role"
	KindRule             ObjectKind = "authentication rule"
	KindServer           ObjectKind = "server"
)

// Object is what a finding is about.
type Object struct {
	Kind ObjectKind
	// Schema is a schema object's. Name is the object's; a session's is its
	// process id, a rule's its file and line.
	Schema, Name string
	// Table is an index's relation, in the same schema; OnView reports it a
	// materialized view.
	Table  string
	OnView bool
}

// String is the object's name as SQL writes it, where SQL can.
func (o Object) String() string {
	switch o.Kind {
	case KindTable, KindMaterializedView, KindIndex, KindSequence:
		return pgsql.QualifiedName(o.Schema, o.Name)
	case KindSchema, KindDatabase, KindRole:
		return pgsql.QuoteIdent(o.Name)
	}
	return o.Name
}

// Finding is one thing a check found wrong.
type Finding struct {
	// Check is the check's ID.
	Check    string
	Severity Severity
	Object   Object

	// Evidence is the figures, Explanation what they mean and what to do.
	Evidence, Explanation string

	// Fix is a script that puts it right, "" when there is none to offer. It
	// may leave a choice to the user, in comments.
	Fix string

	// Counted reports that the finding rests on the cumulative statistics,
	// so on what happened since they were last reset (Report.StatsReset).
	Counted bool
}

// Status is how a check ended.
type Status string

const (
	// Passed: it saw everything it asked about and found nothing.
	Passed Status = "passed"
	// Found: it has findings. Reason says if it could not see everything.
	Found Status = "found"
	// NotChecked: it could not run, or found nothing in the part it could
	// see. Reason says why.
	NotChecked Status = "not checked"
)

// Result is one check's outcome.
type Result struct {
	Check    *Check
	Status   Status
	Reason   string
	Findings []Finding
	Elapsed  time.Duration
}

// Report is one run.
type Report struct {
	Database string
	Version  pgmo.ServerVersion
	// Standby reports the server in recovery: the usage counters are its own,
	// not the primary's.
	Standby bool
	// At is when the run started, by this machine's clock.
	At time.Time
	// StatsReset is when the database's statistics were last reset; zero for
	// never, StatsUnknown when that could not be read.
	StatsReset   time.Time
	StatsUnknown bool
	// Results are the checks run, in Checks' order.
	Results []Result
}

// Counted says what the database's statistics have counted, to follow
// "statistics": since their last reset, or ever.
func (r *Report) Counted() string {
	switch {
	case r.StatsUnknown:
		return "counted since an unknown time"
	case r.StatsReset.IsZero():
		return "never reset"
	}
	return "counted since " + r.StatsReset.Local().Format(time.DateTime)
}

// Findings are every check's, the most severe first, then in the checks'
// order.
func (r *Report) Findings() []Finding {
	var out []Finding
	for _, res := range r.Results {
		out = append(out, res.Findings...)
	}
	slices.SortStableFunc(out, func(a, b Finding) int { return cmp.Compare(b.Severity, a.Severity) })
	return out
}

// Count is how many results have status s.
func (r *Report) Count(s Status) int {
	n := 0
	for _, res := range r.Results {
		if res.Status == s {
			n++
		}
	}
	return n
}

// Options are what a run is asked for.
type Options struct {
	// Checks are the IDs to run, nil for every one not OnRequest.
	Checks []string
	// Limits are the thresholds; the zero value is DefaultLimits.
	Limits Limits
	// Timeout bounds each check, 0 for DefaultTimeout.
	Timeout time.Duration
	// Progress is told of each check as it starts; nil for no one.
	Progress func(done, of int, c *Check)
}

// DefaultTimeout is how long one check may take.
const DefaultTimeout = 30 * time.Second

// Select returns the checks ids name, in the report's order, or with none
// every check not OnRequest. unknown is the first id that names none.
func Select(ids []string) (checks []*Check, unknown string) {
	for _, id := range ids {
		if !slices.ContainsFunc(Checks, func(c *Check) bool { return c.ID == id }) {
			return nil, id
		}
	}
	for _, c := range Checks {
		if slices.Contains(ids, c.ID) || len(ids) == 0 && !c.OnRequest {
			checks = append(checks, c)
		}
	}
	return checks, ""
}

// Run runs the checks on database of srv, one after another. A check that
// fails is NotChecked and the rest go on; Run itself fails when the server
// cannot be asked at all, or when ctx ends, with the report so far.
func Run(ctx context.Context, srv *pgmo.Server, database string, opts Options) (*Report, error) {
	checks, unknown := Select(opts.Checks)
	if unknown != "" {
		return nil, fmt.Errorf("no health check is named %q", unknown)
	}
	if opts.Limits == (Limits{}) {
		opts.Limits = DefaultLimits
	}
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultTimeout
	}
	rep := &Report{Database: database, Version: srv.Version(), At: time.Now()}
	r := &reader{srv: srv, db: srv.DatabaseRef(database), lim: opts.Limits, rep: rep}

	first, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()
	info, err := srv.Info(first)
	if err != nil {
		return rep, err
	}
	rep.Standby = info.InRecovery
	if st, err := r.ownStats(first); err != nil {
		rep.StatsUnknown = true
	} else {
		rep.StatsReset = st.StatsReset
	}
	for i, c := range checks {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		if opts.Progress != nil {
			opts.Progress(i, len(checks), c)
		}
		res := r.check(ctx, c, opts.Timeout)
		if err := ctx.Err(); err != nil {
			return rep, err // c was cut short, not refused
		}
		rep.Results = append(rep.Results, res)
	}
	return rep, nil
}

// check runs c under its own time limit.
func (r *reader) check(ctx context.Context, c *Check, limit time.Duration) (res Result) {
	res = Result{Check: c, Status: NotChecked}
	switch {
	case c.MinVersion != 0 && r.srv.Version() < c.MinVersion:
		res.Reason = fmt.Sprintf("needs %s or later; the server is %s", c.MinVersion, r.srv.Version())
		return res
	case r.rep.Standby && c.PrimaryOnly != "":
		res.Reason = "the server is a standby: " + c.PrimaryOnly
		return res
	}
	if c.timeout > 0 {
		limit = c.timeout
	}
	start := time.Now()
	defer func() { res.Elapsed = time.Since(start) }()
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	found, partly, err := c.run(ctx, r)
	if err != nil {
		partly = r.reason(ctx, c, err, limit)
	}
	for i := range found {
		found[i].Check = c.ID
	}
	res.Findings, res.Reason = found, partly
	switch {
	case len(found) > 0:
		res.Status = Found
	case partly == "":
		res.Status = Passed
	}
	return res
}

// notRun is a check's own reason for not running.
type notRun string

func (n notRun) Error() string { return string(n) }

// reason is why err kept c from running, for the report.
func (r *reader) reason(ctx context.Context, c *Check, err error, limit time.Duration) string {
	var own notRun
	switch {
	case errors.As(err, &own):
		return string(own)
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fmt.Sprintf("stopped after %s, its time limit", limit)
	case pgmo.IsPermissionDenied(err) && c.Needs != "":
		return "needs " + c.Needs
	}
	if pe, ok := pgmo.AsPgError(err); ok {
		return "the server refused it: " + pe.Message
	}
	return strings.TrimPrefix(err.Error(), "pgmo: ")
}

// reader is what the checks of one run read through. A read more than one
// check needs is made once.
type reader struct {
	srv *pgmo.Server
	db  *pgmo.Database
	lim Limits
	rep *Report

	indexes memo[[]*pgmo.IndexInfo]
	tables  memo[[]*pgmo.TableUpkeep]
	stats   memo[*pgmo.DatabaseStats]
}

// memo is one read's outcome, kept for the checks after the first.
type memo[T any] struct {
	done bool
	v    T
	err  error
}

func (m *memo[T]) get(read func() (T, error)) (T, error) {
	if !m.done {
		m.v, m.err = read()
		m.done = true
	}
	return m.v, m.err
}

// userObjects leaves out the system's objects and the extensions': neither is
// the user's to change.
func userObjects() pgmo.ObjectFilter {
	no := false
	return pgmo.ObjectFilter{System: &no, ExtensionMember: &no}
}

func (r *reader) indexInventory(ctx context.Context) ([]*pgmo.IndexInfo, error) {
	return r.indexes.get(func() ([]*pgmo.IndexInfo, error) { return r.db.IndexInventory(ctx, userObjects()) })
}

func (r *reader) tableUpkeep(ctx context.Context) ([]*pgmo.TableUpkeep, error) {
	return r.tables.get(func() ([]*pgmo.TableUpkeep, error) { return r.db.TableUpkeep(ctx, userObjects()) })
}

// ownStats is the database's row of pg_stat_database.
func (r *reader) ownStats(ctx context.Context) (*pgmo.DatabaseStats, error) {
	return r.stats.get(func() (*pgmo.DatabaseStats, error) {
		all, err := r.srv.DatabaseStats(ctx)
		if err != nil {
			return nil, err
		}
		for _, s := range all {
			if s.Database == r.db.Name {
				return s, nil
			}
		}
		return nil, notRun("the server keeps no statistics of the database")
	})
}

// setting is a parameter's value in the server's own unit.
func (r *reader) setting(ctx context.Context, name string) (string, error) {
	s, err := r.srv.SettingByName(ctx, name)
	if err != nil {
		return "", err
	}
	return s.Value, nil
}

// needCounts refuses a check that rests on the statistics when the server
// does not collect them: every count would read 0.
func (r *reader) needCounts(ctx context.Context) error {
	v, err := r.setting(ctx, "track_counts")
	if err == nil && v != "on" {
		return notRun("track_counts is off: the server counts nothing")
	}
	return err
}
