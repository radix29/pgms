package tui

import (
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
)

// A lock wait's hint says what is awaited and names the processes in the
// way, with the state of each the read returned; a lock event the table
// lacks and a process not waiting get none, and a wait that is not a
// heavyweight lock its type's.
func TestLockWaitHint(t *testing.T) {
	byPID := map[int]*pgmo.Session{
		100: {PID: 100, State: "idle in transaction"},
		102: {PID: 102, State: "active"},
	}
	waiting := func(event string, blockedBy ...int) *pgmo.Session {
		return &pgmo.Session{PID: 101, WaitEventType: "Lock", WaitEvent: event, BlockedBy: blockedBy}
	}
	for _, tc := range []struct {
		name string
		s    *pgmo.Session
		want []string // substrings; nil for no hint
	}{
		{"row held", waiting("transactionid", 100),
			[]string{"Waiting for another transaction to end.", "FOR UPDATE", "Blocked by PID 100 (idle in transaction)."}},
		{"relation, two blockers, one not read", waiting("relation", 102, 999),
			[]string{"Waiting for a lock on a table or other relation.", "ACCESS EXCLUSIVE",
				"Blocked by PIDs 102 (active), 999."}},
		{"no blockers listed", waiting("advisory"), []string{"pg_advisory_lock()", "survives COMMIT"}},
		{"unknown event", waiting("someday", 100), nil},
		{"not a lock wait", &pgmo.Session{WaitEventType: "LWLock", WaitEvent: "WALWrite"},
			[]string{"lightweight lock"}},
		{"not waiting", &pgmo.Session{State: "active"}, nil},
		{"no process", nil, nil},
	} {
		got := sessionWaitHint(tc.s, byPID, nil)
		if tc.want == nil {
			if got != "" {
				t.Errorf("%s: hint %q, want none", tc.name, got)
			}
			continue
		}
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: hint %q lacks %q", tc.name, got, w)
			}
		}
		if strings.Contains(got, "Blocked by") != (tc.s.BlockedBy != nil) {
			t.Errorf("%s: hint %q names blockers it should not, or misses them", tc.name, got)
		}
	}
}

// longBlockedBy, with longBlockers' states, are three blockers as long as
// a hint has to make room for within the preview's 400-character cap,
// which would cut the list off.
var (
	longBlockedBy = []int{1234567, 1234568, 1234569}
	longBlockers  = map[int]*pgmo.Session{
		1234567: {State: "idle in transaction (aborted)"}, 1234568: {State: "idle in transaction"},
		1234569: {State: "idle in transaction"}}
)

// Every Lock wait event PostgreSQL 15-18 reports has a hint (pg_wait_events'
// type 'Lock' on 17 and 18; 15 and 16 have the same names, applytransaction
// from 16), and each reads as a sentence of its own.
func TestLockWaitsCoverEveryLockEvent(t *testing.T) {
	events := []string{"advisory", "applytransaction", "extend", "frozenid", "object", "page",
		"relation", "spectoken", "transactionid", "tuple", "userlock", "virtualxid"}
	for _, e := range events {
		w, ok := lockWaits[e]
		if !ok {
			t.Errorf("no hint for Lock wait event %q", e)
			continue
		}
		hint := sessionWaitHint(&pgmo.Session{WaitEventType: "Lock", WaitEvent: e,
			BlockedBy: longBlockedBy}, longBlockers, nil)
		if w.name == "" || !strings.HasSuffix(w.explanation, ".") || utf8.RuneCountInString(hint) > 400 {
			t.Errorf("%q: hint %q is empty, unfinished, or over the preview's 400-character cap", e, hint)
		}
	}
	if len(lockWaits) != len(events) {
		t.Errorf("lockWaits has %d events, want the %d PostgreSQL reports", len(lockWaits), len(events))
	}
}

// A wait other than a heavyweight lock's is explained by the server's
// description of its event where the server has pg_wait_events (17+),
// then by what its type means; before 17 by its type alone. An event name
// under two types takes its own type's description, and a type nothing
// explains gets no hint.
func TestSessionWaitHintOtherTypes(t *testing.T) {
	descs := newWaitDescs([]*pgmo.WaitEvent{
		{Type: "IO", Name: "DataFileRead", Description: "Waiting for a read from a relation data file"},
		{Type: "IPC", Name: "SyncRep", Description: "Waiting for confirmation from a remote server during synchronous replication"},
		{Type: "LWLock", Name: "SyncRep", Description: "Waiting to read or update information about the state of synchronous replication"},
		{Type: "Lock", Name: "someday", Description: "Waiting for a lock a later release added."},
		{Type: "Mystery", Name: "Thing", Description: "Waiting for a thing"},
	})
	byPID := map[int]*pgmo.Session{100: {PID: 100, State: "active"}}
	wait := func(typ, event string, blockedBy ...int) *pgmo.Session {
		return &pgmo.Session{WaitEventType: typ, WaitEvent: event, BlockedBy: blockedBy}
	}
	for _, tc := range []struct {
		name  string
		s     *pgmo.Session
		descs waitDescs
		want  string // "" for no hint
	}{
		{"IO on 17+", wait("IO", "DataFileRead"), descs,
			"DataFileRead: Waiting for a read from a relation data file. " + waitTypes["IO"]},
		{"IO before 17", wait("IO", "DataFileRead"), nil, waitTypes["IO"]},
		{"event 17 lacks", wait("IO", "SomethingNew"), descs, waitTypes["IO"]},
		{"SyncRep as IPC", wait("IPC", "SyncRep", 100), descs,
			"SyncRep: Waiting for confirmation from a remote server during synchronous replication. " +
				waitTypes["IPC"] + " Blocked by PID 100 (active)."},
		{"SyncRep as LWLock", wait("LWLock", "SyncRep"), descs,
			"SyncRep: Waiting to read or update information about the state of synchronous replication. " + waitTypes["LWLock"]},
		{"lock event lockWaits lacks", wait("Lock", "someday"), descs, "someday: Waiting for a lock a later release added."},
		{"type nothing explains, event described", wait("Mystery", "Thing"), descs, "Thing: Waiting for a thing."},
		{"type nothing explains", wait("Mystery", "Other"), descs, ""},
		{"not waiting", &pgmo.Session{State: "active"}, descs, ""},
	} {
		if got := sessionWaitHint(tc.s, byPID, tc.descs); got != tc.want {
			t.Errorf("%s: hint\n%q\nwant\n%q", tc.name, got, tc.want)
		}
	}
}

// Every wait type PostgreSQL 15-19 reports but Lock has an explanation
// (pg_wait_events' types on 18; InjectionPoint is 17's, listed in the
// documentation though no lab server reports one), and each fits the
// preview with the longest description (124 characters on 18) and a long
// blocker — pg_blocking_pids names blockers of a heavyweight-lock wait
// only, so one here is a read that caught the process between waits.
func TestWaitTypesCoverEveryType(t *testing.T) {
	types := []string{"Activity", "Buffer", "BufferPin", "Client", "Extension", "InjectionPoint", "IO", "IPC", "LWLock", "Timeout"}
	desc := strings.Repeat("d", 124)
	for _, typ := range types {
		e, ok := waitTypes[typ]
		if !ok {
			t.Errorf("no explanation for wait type %q", typ)
			continue
		}
		hint := sessionWaitHint(&pgmo.Session{WaitEventType: typ, WaitEvent: "SomeLongWaitEventName",
			BlockedBy: longBlockedBy[:1]}, longBlockers, waitDescs{{typ, "SomeLongWaitEventName"}: desc})
		if !strings.HasSuffix(e, ".") && !strings.HasSuffix(e, "…") || utf8.RuneCountInString(hint) > 400 {
			t.Errorf("%q: hint %q is unfinished, or over the preview's 400-character cap", typ, hint)
		}
	}
	if len(waitTypes) != len(types) {
		t.Errorf("waitTypes has %d types, want %d", len(waitTypes), len(types))
	}
}

// The Blocking grid's source serves the hint on a lock wait's wait_event
// cell only, and keeps the read's NULLs.
func TestBlockingWaitHints(t *testing.T) {
	all := ptrs(amSessions())
	r := blockingRows(all, amT0)
	src := sessionWaitHints(r, all, nil)
	wait := slices.Index(r.set.Columns, colWaitEvent)
	row101 := slices.Index(r.pids, 101)
	if hint := src.CellTooltip(row101, wait); !strings.Contains(hint, "Blocked by PID 100 (idle in transaction).") {
		t.Errorf("101's wait_event hint = %q", hint)
	}
	if hint := src.CellTooltip(row101, slices.Index(r.set.Columns, colQuery)); hint != "" {
		t.Errorf("a hint on the query cell: %q", hint)
	}
	row100 := slices.Index(r.pids, 100)
	if hint := src.CellTooltip(row100, wait); hint != "" {
		t.Errorf("a hint for the head blocker, which waits on nothing: %q", hint)
	}
	if !src.IsNull(row100, wait) {
		t.Error("the source lost the head blocker's NULL wait_event")
	}
}

// Processes hints its lock waits as Blocking does, naming a blocker with
// its state even when the tab's idle filter leaves the blocker out: an idle
// session holding a session-level advisory lock.
func TestProcessesWaitHints(t *testing.T) {
	sessions := amSessions()
	sessions = append(sessions, pgmo.Session{PID: 104, Database: "app", Role: "bob", ClientPort: -1,
		WaitEventType: "Lock", WaitEvent: "advisory", State: "active", Query: "SELECT pg_advisory_lock(1)",
		BackendType: "client backend", BlockedBy: []int{200}})
	all := ptrs(sessions)
	r := processRows(all, false, amT0)
	if slices.Contains(r.pids, 200) {
		t.Fatal("fixture: the idle blocker 200 is on the tab")
	}
	src := sessionWaitHints(r, all, nil)
	wait := slices.Index(r.set.Columns, colWaitEvent)
	if hint := src.CellTooltip(slices.Index(r.pids, 104), wait); !strings.Contains(hint, "pg_advisory_lock()") ||
		!strings.Contains(hint, "Blocked by PID 200 (idle).") {
		t.Errorf("104's hint = %q, want the advisory hint naming 200 (idle)", hint)
	}
	if hint := src.CellTooltip(slices.Index(r.pids, 102), wait); !strings.Contains(hint, "relation") {
		t.Errorf("102's hint = %q, want the relation hint", hint)
	}
}

// Locks hints an awaited lock on its locktype cell, by the lock's own type
// and its process's blockers; a granted lock and a column but locktype get
// none.
func TestLocksWaitHints(t *testing.T) {
	all := ptrs(amSessions())
	locks := []*pgmo.Lock{
		{PID: 100, LockType: "transactionid", Mode: "ExclusiveLock", Granted: true},
		{PID: 101, LockType: "transactionid", Mode: "ShareLock"},
		{PID: 102, LockType: "relation", Mode: "AccessExclusiveLock"},
	}
	r := lockRows(locks, all, nil, false, amT0)
	src := lockWaitHints(r, all)
	typ := slices.Index(r.set.Columns, colLockType)
	if hint := src.CellTooltip(0, typ); hint != "" {
		t.Errorf("a hint on 100's granted lock: %q", hint)
	}
	if hint := src.CellTooltip(1, typ); !strings.Contains(hint, "Waiting for another transaction to end.") ||
		!strings.Contains(hint, "Blocked by PID 100 (idle in transaction).") {
		t.Errorf("101's awaited lock: hint %q", hint)
	}
	if hint := src.CellTooltip(2, typ); !strings.Contains(hint, "a lock on a table or other relation") {
		t.Errorf("102's awaited lock: hint %q", hint)
	}
	if hint := src.CellTooltip(1, slices.Index(r.set.Columns, colMode)); hint != "" {
		t.Errorf("a hint on the mode cell: %q", hint)
	}
}

// Progress hints a command's lock wait on its wait_event cell: a CREATE
// INDEX CONCURRENTLY waiting out a transaction older than it.
func TestProgressWaitHints(t *testing.T) {
	sessions := append(amSessions(), pgmo.Session{PID: 105, Database: "app", Role: "bob", ClientPort: -1,
		WaitEventType: "Lock", WaitEvent: "virtualxid", State: "active",
		Query: "CREATE INDEX CONCURRENTLY ON t (a)", BackendType: "client backend", BlockedBy: []int{100}})
	all := ptrs(sessions)
	p := &pgmo.Progress{CreateIndex: []*pgmo.CreateIndexProgress{{
		ProgressTarget: pgmo.ProgressTarget{PID: 105, Database: "app", RelationOID: 16400},
		Command:        "CREATE INDEX CONCURRENTLY", Phase: "waiting for old snapshots"}}}
	r := progressRows(p, all, nil, amT0)
	src := sessionWaitHints(r, all, nil)
	row := slices.Index(r.pids, 105)
	hint := src.CellTooltip(row, slices.Index(r.set.Columns, colWaitEvent))
	if !strings.Contains(hint, "CREATE INDEX CONCURRENTLY") || !strings.Contains(hint, "Blocked by PID 100 (idle in transaction).") {
		t.Errorf("105's hint = %q, want the virtualxid hint naming 100", hint)
	}
	if hint := src.CellTooltip(row, slices.Index(r.set.Columns, colWaitType)); hint != "" {
		t.Errorf("a hint on wait_event_type: %q", hint)
	}
}

// hoverDraws lands res on pt's tab, hovers row's cell in column name, and
// reports whether want draws.
func hoverDraws(t *testing.T, am *ActivityMonitor, pt *amProcTab, res procResult, row func(procRows) int, name, want string) bool {
	t.Helper()
	const w, h = 320, 30
	pt.applyResult(res, nil, amT0)
	i := row(pt.rows)
	if i < 0 {
		t.Fatal("fixture: the row is not on the tab")
	}
	rows := amRender(am, w, h)
	hy := pt.grid.Bounds().Y
	// The whole name: "| wait_event" also starts wait_event_type's header.
	x := strings.Index(rows[hy], "| "+name+" ")
	if x < 0 {
		x = strings.Index(rows[hy], "| "+name+"|")
	}
	if x < 0 {
		t.Fatalf("no %s header in %q", name, rows[hy])
	}
	x = len([]rune(rows[hy][:x])) + 3
	am.HandleMouse(tcell.NewEventMouse(x, hy+2+i, tcell.ButtonNone, 0))
	return amRowsContain(amRender(am, w, h), want)
}

// Through a read landing on each tab: hovering the hinted cell draws the
// hint, though the value fits its column.
func TestGridTabsDrawWaitHints(t *testing.T) {
	am := hostedActivityMonitor(t, 320, 30)
	defer am.Close()
	am.app.cfg.MaxCellLength = config.DefaultMaxCellLength
	am.SetActive(true)
	// amProgress has a VACUUM by 101, which the fixture's sessions show
	// waiting on a transaction.
	res := procResult{sessions: ptrs(amSessions()), progress: amProgress(), locks: []*pgmo.Lock{
		{PID: 101, LockType: "transactionid", Mode: "ShareLock"}}}
	pid := func(p int) func(procRows) int { return func(r procRows) int { return slices.Index(r.pids, p) } }
	const want = "Waiting for another transaction to end."
	for _, tc := range []struct {
		tab amTab
		pt  *amProcTab
		col string
	}{
		{amTabProcesses, am.procs, colWaitEvent},
		{amTabBlocking, am.blk, colWaitEvent},
		{amTabLocks, am.locks, colLockType},
		{amTabProgress, am.prog, colWaitEvent},
	} {
		am.setTab(tc.tab)
		if !hoverDraws(t, am, tc.pt, res, pid(101), tc.col, want) {
			t.Errorf("%s: no hint drawn over 101's transactionid wait", amTabLabels[tc.tab])
		}
	}
}

// The wait events' descriptions are read once per server, with the first
// tab read: on 17+ every later read and every tab hints from that one
// read; before 17 nothing is sent, nor asked again.
func TestWaitDescsReadOncePerServer(t *testing.T) {
	for _, v := range []pgmo.ServerVersion{pgmo.PostgreSQL16, pgmo.PostgreSQL17} {
		sessions := append(amSessions(), pgmo.Session{PID: 106, Database: "app", Role: "bob", ClientPort: -1,
			WaitEventType: "IO", WaitEvent: "DataFileRead", State: "active", Query: "SELECT count(*) FROM big",
			BackendType: "client backend"})
		f, srv := newAMProcFake(t, sessions)
		f.Version = v
		srv.waitEvents = [][]any{{"IO", "DataFileRead", "Waiting for a read from a relation data file"}}
		am := hostedActivityMonitor(t, 140, 30)
		am.app.cfg.MaxCellLength = config.DefaultMaxCellLength
		am.feedConn = &db.ServerConn{Server: f.Server()}

		read := func(pt *amProcTab, tab amTab) {
			t.Helper()
			pt.sampleAt = time.Time{}
			if am.tab != tab {
				am.setTab(tab)
			} else {
				pt.refresh()
			}
			drainUntil(t, am.app, func() bool { return !pt.sampleAt.IsZero() }, "a read")
		}
		read(am.procs, amTabProcesses)
		read(am.procs, amTabProcesses)
		read(am.blk, amTabBlocking)

		row := slices.Index(am.procs.rows.pids, 106)
		hint := sessionWaitHints(am.procs.rows, nil, am.waitDescs).CellTooltip(row,
			slices.Index(am.procs.rows.set.Columns, colWaitEvent))
		const desc = "DataFileRead: Waiting for a read from a relation data file."
		switch v {
		case pgmo.PostgreSQL16:
			if n := srv.descReads.Load(); n != 0 {
				t.Errorf("%s: pg_wait_events read %d times, want never", v, n)
			}
			if am.waitDescsOf != am.feedConn.Server || strings.Contains(hint, desc) || !strings.Contains(hint, waitTypes["IO"]) {
				t.Errorf("%s: descs of %p (want the server, not to ask again), hint %q (want the type's alone)",
					v, am.waitDescsOf, hint)
			}
		default:
			if n := srv.descReads.Load(); n != 1 {
				t.Errorf("%s: pg_wait_events read %d times, want once", v, n)
			}
			if !strings.HasPrefix(hint, desc) {
				t.Errorf("%s: hint %q, want the server's description first", v, hint)
			}
		}
		am.Close()
	}
}
