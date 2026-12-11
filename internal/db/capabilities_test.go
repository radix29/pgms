package db

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
	"github.com/radix29/pgms/internal/config"
)

// capTestScript answers the two capability reads of a pgmotest fake: what
// they return, whether they fail, and how often they ran.
type capTestScript struct {
	mu       sync.Mutex
	dbReads  int  // how many database privileges reads happened
	dbFail   bool // make that read fail
	srvReads int  // how many cluster-scope reads happened
	srvFail  bool // make the cluster-scope read fail
	srvBlock bool // make the cluster-scope read wait for its context
	monitor  bool // whether the role holds pg_monitor

	// started, if set, is signalled when a database privileges read begins,
	// which then waits for release.
	started chan struct{}
	release chan struct{}
}

func (s *capTestScript) set(f func(*capTestScript)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(s)
}

var errReset = errors.New("connection reset by peer")

// capabilitiesAnswer is the cluster-scope read (pgmo's capabilitiesQuery, in
// its SELECT order: role, five attributes, the defined and the held
// predefined roles, the role names with their usage and admin answers).
func (s *capTestScript) capabilitiesAnswer(q pgmotest.Query) pgmotest.Result {
	s.mu.Lock()
	s.srvReads++
	fail, block, monitor := s.srvFail, s.srvBlock, s.monitor
	s.mu.Unlock()
	if block {
		<-q.Ctx.Done()
		return pgmotest.Result{Err: pgmotest.Canceled()}
	}
	if fail {
		return pgmotest.Result{Err: errReset}
	}
	held := []string{}
	if monitor {
		held = append(held, "pg_monitor")
	}
	return pgmotest.Result{Rows: [][]any{{"app", false, false, true, false, false,
		[]string{"pg_monitor", "pg_signal_backend"}, held,
		[]string{"app"}, []bool{true}, []bool{false}, []bool{false}}}}
}

// privilegesAnswer is the database privileges read (pgmo's
// databasePrivilegesQuery: name, CREATE, CONNECT, TEMPORARY, datallowconn,
// invalid).
func (s *capTestScript) privilegesAnswer(q pgmotest.Query) pgmotest.Result {
	s.mu.Lock()
	s.dbReads++
	fail, started, release := s.dbFail, s.started, s.release
	s.mu.Unlock()
	if started != nil {
		started <- struct{}{}
		select {
		case <-release:
		case <-q.Ctx.Done():
			return pgmotest.Result{Err: pgmotest.Canceled()}
		}
	}
	if fail {
		return pgmotest.Result{Err: errReset}
	}
	return pgmotest.Result{Rows: [][]any{
		{"postgres", false, true, true, true, false},
		{"app", true, true, true, true, false},
		{"template0", false, true, false, false, false},
	}}
}

func (s *capTestScript) reads() (db, srv int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dbReads, s.srvReads
}

// capTestServer is a pgmo.Server over a fake answering from s.
func capTestServer(t *testing.T, s *capTestScript) *pgmo.Server {
	t.Helper()
	f := pgmotest.New(t)
	f.On("pg_has_role", s.capabilitiesAnswer)
	f.On("has_database_privilege", s.privilegesAnswer)
	srv := f.Server()
	t.Cleanup(srv.Close)
	return srv
}

// capTestConnection is an Object Explorer connection over a fake answering
// from s, probed as Connect probes it.
func capTestConnection(t *testing.T, s *capTestScript) *ServerConn {
	t.Helper()
	return newServerConn(context.Background(), config.Connection{}, capTestServer(t, s), RoleExplorer)
}

// An unprobed connection must answer "nothing known" — not "may not" — or a
// gate would hide the app from a possible superuser.
func TestCapabilitiesFailOpenWithoutAProbe(t *testing.T) {
	for name, sc := range map[string]*ServerConn{
		"nil":        nil,
		"zero value": {},
	} {
		if c := sc.Capabilities(); c.Probed() {
			t.Errorf("%s: Probed = true without a probe", name)
		}
		for _, get := range []func() (pgmo.DatabasePrivileges, bool){
			func() (pgmo.DatabasePrivileges, bool) { return sc.DatabasePrivileges(context.Background(), "app") },
			func() (pgmo.DatabasePrivileges, bool) { return sc.CachedDatabasePrivileges("app") },
		} {
			p, known := get()
			if known {
				t.Errorf("%s: known = true without an answer from the server", name)
			}
			if p != unknownDatabasePrivileges() || !p.CanConnect() || !p.Create {
				t.Errorf("%s: %+v, want the fail-open answer — a database that cannot be "+
					"connected to is a server's answer, not a probe that did not run", name, p)
			}
		}
	}
}

// The connect-time probe must keep its answer.
func TestServerCapabilitiesAreProbedAtConnect(t *testing.T) {
	sc := capTestConnection(t, &capTestScript{monitor: true})

	c := sc.Capabilities()
	if !c.Probed() || !c.InRole("pg_monitor") || c.InRole("pg_signal_backend") || !c.CreateDB {
		t.Errorf("Capabilities = %+v, want the probe's answer", c)
	}
}

// Only Object Explorer's connection reads the cluster-scope capabilities;
// the other roles never consult them.
func TestOnlyExplorerConnectionsProbeServerCapabilities(t *testing.T) {
	for _, role := range []Role{RoleExplorer, RoleQuery, RoleActivityMonitor} {
		s := &capTestScript{}
		newServerConn(context.Background(), config.Connection{}, capTestServer(t, s), role)
		want := 0
		if role == RoleExplorer {
			want = 1
		}
		if _, srv := s.reads(); srv != want {
			t.Errorf("%s: %d cluster-scope probes, want %d", role.ApplicationName(), srv, want)
		}
	}
}

// A failed re-probe keeps the previous answer instead of failing every gate
// open.
func TestFailedReprobeKeepsPreviousServerCapabilities(t *testing.T) {
	s := &capTestScript{monitor: true}
	sc := capTestConnection(t, s)

	s.set(func(s *capTestScript) { s.srvFail = true })
	sc.ProbeCapabilities(sc.Server.Context())

	if c := sc.Capabilities(); !c.InRole("pg_monitor") {
		t.Errorf("after a failed re-probe Capabilities = %+v, want the earlier answer", c)
	}
}

// A re-probe that succeeds replaces the answer: a Refresh sees a GRANT.
func TestReprobeSeesAGrant(t *testing.T) {
	s := &capTestScript{}
	sc := capTestConnection(t, s)

	s.set(func(s *capTestScript) { s.monitor = true })
	sc.ProbeCapabilities(sc.Server.Context())

	if c := sc.Capabilities(); !c.InRole("pg_monitor") {
		t.Error("the re-probe's answer was not kept")
	}
}

// Connect probes under the dial's ctx: cancelling it during the probe must
// return at once, not wait out capabilityProbeTimeout, and keep the earlier
// answer.
func TestProbeCapabilitiesStopsAtTheCallersCancel(t *testing.T) {
	s := &capTestScript{monitor: true}
	sc := capTestConnection(t, s)

	s.set(func(s *capTestScript) { s.srvBlock = true })
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	start := time.Now()
	sc.ProbeCapabilities(ctx)
	if d := time.Since(start); d > capabilityProbeTimeout/2 {
		t.Errorf("probe returned after %v; the caller's cancel was ignored", d)
	}
	if c := sc.Capabilities(); !c.InRole("pg_monitor") {
		t.Errorf("after a cancelled probe Capabilities = %+v, want the earlier answer", c)
	}
}

// One read answers for every database, and is cached until a clear.
func TestDatabasePrivilegesAreProbedOnceAndCached(t *testing.T) {
	s := &capTestScript{}
	sc := capTestConnection(t, s)
	ctx := context.Background()

	if p, known := sc.CachedDatabasePrivileges("app"); known {
		t.Errorf("cached before any probe: %+v", p)
	}
	p, known := sc.DatabasePrivileges(ctx, "app")
	if !known || !p.Create || !p.CanConnect() {
		t.Fatalf("app = %+v, %v; want the probe's answer", p, known)
	}
	if p, known := sc.DatabasePrivileges(ctx, "postgres"); !known || p.Create {
		t.Errorf("postgres = %+v, %v; want its own answer, CREATE not held", p, known)
	}
	for range 4 {
		sc.DatabasePrivileges(ctx, "app")
	}
	if p, known := sc.CachedDatabasePrivileges("postgres"); !known || p.Create {
		t.Errorf("cached postgres = %+v, %v; want the probe's answer", p, known)
	}
	if n, _ := s.reads(); n != 1 {
		t.Errorf("privileges read %d times, want 1 — one read answers every database", n)
	}

	sc.ClearCapabilityCache()
	if _, known := sc.CachedDatabasePrivileges("app"); known {
		t.Error("still cached after ClearCapabilityCache")
	}
	sc.DatabasePrivileges(ctx, "app")
	if n, _ := s.reads(); n != 2 {
		t.Errorf("privileges read %d times after ClearCapabilityCache, want 2", n)
	}
}

// The tree must tell "cannot be connected to" from "not asked".
func TestADatabaseRefusingConnectionsIsReportedAsSuch(t *testing.T) {
	sc := capTestConnection(t, &capTestScript{})

	p, known := sc.DatabasePrivileges(context.Background(), "template0")
	if !known || p.CanConnect() {
		t.Errorf("template0 = %+v, %v; want a known answer that cannot connect", p, known)
	}
}

// A database the probe did not see (created since) fails open, and does not
// re-probe on every ask: a Refresh clears the cache.
func TestADatabaseTheProbeDidNotSeeFailsOpen(t *testing.T) {
	s := &capTestScript{}
	sc := capTestConnection(t, s)
	ctx := context.Background()

	for range 3 {
		p, known := sc.DatabasePrivileges(ctx, "created_since")
		if known || p != unknownDatabasePrivileges() {
			t.Errorf("created_since = %+v, %v; want the fail-open answer", p, known)
		}
	}
	if n, _ := s.reads(); n != 1 {
		t.Errorf("privileges read %d times, want 1", n)
	}
}

// A failed probe isn't cached: unknown fails open, so caching would silently
// disable every gate for the session.
func TestAFailedDatabaseProbeIsNotCached(t *testing.T) {
	s := &capTestScript{dbFail: true}
	sc := capTestConnection(t, s)
	ctx := context.Background()

	if p, known := sc.DatabasePrivileges(ctx, "template0"); known || !p.CanConnect() {
		t.Errorf("a failed probe answered %+v, %v; want the fail-open answer", p, known)
	}
	if _, known := sc.CachedDatabasePrivileges("template0"); known {
		t.Error("a failed probe reads as cached, so nothing would ever retry it")
	}

	s.set(func(s *capTestScript) { s.dbFail = false })
	if _, known := sc.DatabasePrivileges(ctx, "template0"); !known {
		t.Error("the failure was cached: the retry did not reach the server")
	}
}

// holdProbes makes every privileges read in s wait for release, and returns
// the channel each read announces on. Cleanup releases and drains, so a
// failed test doesn't leave probes blocked.
func holdProbes(t *testing.T, s *capTestScript) (started <-chan struct{}, release func()) {
	t.Helper()
	st, rel := make(chan struct{}), make(chan struct{})
	s.set(func(s *capTestScript) { s.started, s.release = st, rel })
	var once sync.Once
	release = func() { once.Do(func() { close(rel) }) }
	t.Cleanup(func() {
		release()
		go func() {
			for range st {
			}
		}()
	})
	return st, release
}

// nextProbe waits for the next privileges read to start.
func nextProbe(t *testing.T, started <-chan struct{}, why string) {
	t.Helper()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatalf("no probe started: %s", why)
	}
}

// noProbe asserts no further privileges read starts.
func noProbe(t *testing.T, started <-chan struct{}, why string) {
	t.Helper()
	select {
	case <-started:
		t.Fatalf("a second probe started: %s", why)
	case <-time.After(100 * time.Millisecond):
	}
}

// waitForWaiters blocks until n callers have joined the in-flight probe.
func waitForWaiters(t *testing.T, sc *ServerConn, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		sc.mu.Lock()
		got := 0
		if f := sc.dbProbes[allDatabases{}]; f != nil {
			got = f.waiters
		}
		sc.mu.Unlock()
		if got >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d callers joined the probe, want %d — each ran its own", got, n)
		}
		time.Sleep(time.Millisecond)
	}
}

// A probe from before ClearCapabilityCache must not cache after it; its
// answer may predate the GRANT.
func TestProbeInFlightAcrossAClearIsNotCached(t *testing.T) {
	s := &capTestScript{}
	sc := capTestConnection(t, s)
	started, release := holdProbes(t, s)
	ctx := context.Background()

	done := make(chan bool)
	go func() {
		_, known := sc.DatabasePrivileges(ctx, "app")
		done <- known
	}()
	nextProbe(t, started, "the first caller should probe")
	sc.ClearCapabilityCache()
	release()
	if !<-done {
		t.Error("the pre-clear caller did not get its probe's answer")
	}
	if _, known := sc.CachedDatabasePrivileges("app"); known {
		t.Error("the pre-clear answer was cached")
	}
}

// Callers after the first must wait for its probe, not duplicate the round
// trip — whichever database each asks about.
func TestConcurrentDatabaseProbesShareOneRoundTrip(t *testing.T) {
	s := &capTestScript{}
	sc := capTestConnection(t, s)
	started, release := holdProbes(t, s)
	ctx := context.Background()

	names := []string{"app", "postgres", "app", "template0", "postgres"}
	results := make(chan bool, len(names))
	for _, name := range names {
		go func() {
			_, known := sc.DatabasePrivileges(ctx, name)
			results <- known
		}()
	}
	nextProbe(t, started, "the first caller should probe")
	waitForWaiters(t, sc, len(names)-1)
	release()

	for range names {
		if !<-results {
			t.Error("a caller that waited did not get the probe's answer")
		}
	}
	noProbe(t, started, "the answer is cached now")
	if n, _ := s.reads(); n != 1 {
		t.Errorf("privileges read %d times by %d concurrent callers, want 1", n, len(names))
	}
}

// A waiter on an abandoned probe must ask again rather than inherit the
// failure.
func TestAWaiterOutlivesAnAbandonedProbe(t *testing.T) {
	s := &capTestScript{}
	sc := capTestConnection(t, s)
	started, release := holdProbes(t, s)

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	leader := make(chan bool, 1)
	go func() {
		_, known := sc.DatabasePrivileges(leaderCtx, "app")
		leader <- known
	}()
	nextProbe(t, started, "the first caller should probe")

	waiter := make(chan bool, 1)
	go func() {
		_, known := sc.DatabasePrivileges(context.Background(), "app")
		waiter <- known
	}()
	waitForWaiters(t, sc, 1)

	cancelLeader()
	if <-leader {
		t.Error("the cancelled caller got an answer its probe never received")
	}
	nextProbe(t, started, "the waiter should re-probe after the leader gave up")
	release()
	if !<-waiter {
		t.Error("the waiter inherited the abandoned probe's failure")
	}
	if _, known := sc.CachedDatabasePrivileges("app"); !known {
		t.Error("the waiter's own probe was not cached")
	}
}

// A waiter stops at its own context, not the probe's timeout.
func TestAWaiterStopsAtItsOwnContext(t *testing.T) {
	s := &capTestScript{}
	sc := capTestConnection(t, s)
	started, release := holdProbes(t, s)

	leader := make(chan struct{})
	go func() {
		sc.DatabasePrivileges(context.Background(), "app")
		close(leader)
	}()
	nextProbe(t, started, "the first caller should probe")

	ctx, cancel := context.WithCancel(context.Background())
	waiter := make(chan bool, 1)
	go func() {
		_, known := sc.DatabasePrivileges(ctx, "app")
		waiter <- known
	}()
	waitForWaiters(t, sc, 1)
	cancel()

	select {
	case known := <-waiter:
		if known {
			t.Error("a cancelled waiter should get the fail-open unknown answer")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a cancelled waiter stayed blocked on someone else's probe")
	}
	release()
	<-leader
}

// A post-clear caller must not join a pre-clear probe.
func TestACallerAfterAClearDoesNotJoinAPreClearProbe(t *testing.T) {
	s := &capTestScript{}
	sc := capTestConnection(t, s)
	started, release := holdProbes(t, s)
	ctx := context.Background()

	pre := make(chan struct{})
	go func() {
		sc.DatabasePrivileges(ctx, "app")
		close(pre)
	}()
	nextProbe(t, started, "the first caller should probe")
	sc.ClearCapabilityCache()

	post := make(chan struct{})
	go func() {
		sc.DatabasePrivileges(ctx, "app")
		close(post)
	}()
	nextProbe(t, started, "a post-clear caller should run its own probe")
	release()
	<-pre
	<-post
	if _, known := sc.CachedDatabasePrivileges("app"); !known {
		t.Error("the post-clear probe's answer was not cached")
	}
}
