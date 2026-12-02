package db

// The capability probe: gossms's internal/db/capabilities.go at
// 765e0891e2a3, adapted to pgmo's two reads. Capabilities (the cluster
// scope) is probed at connect; DatabasePrivileges is asked on first use, and
// one read answers for every database — pg_database is a shared catalog — so
// the single-flight has one key rather than gossms's one per database.

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/radix29/pgmo"
)

// capabilityProbeTimeout bounds one capability probe (one round trip). It is
// a liveness bound; the server probe runs inside Connect.
const capabilityProbeTimeout = 10 * time.Second

// allDatabases is the one key of the database privileges flight.
type allDatabases struct{}

// capabilityFields is the ServerConn state behind Capabilities and
// DatabasePrivileges.
type capabilityFields struct {
	// caps is probed in Connect and on every server-node Refresh, after the
	// connection is shared — hence atomic. Nil until a probe succeeds, which
	// pgmo's nil-safe methods read as "nothing known".
	caps atomic.Pointer[pgmo.Capabilities]

	mu sync.Mutex
	// dbPrivs is every database's privileges, nil until a probe succeeds.
	dbPrivs map[string]pgmo.DatabasePrivileges
	// dbProbes is the in-flight read. Selecting a node primes it, so arrowing
	// through nodes asks per keystroke; later callers wait for the first.
	dbProbes flights[allDatabases, map[string]pgmo.DatabasePrivileges]
	// dbGen is bumped by ClearCapabilityCache so a pre-clear probe can't
	// cache its answer afterwards.
	dbGen uint64
}

// dbProbe is one in-flight database privileges read; val is nil if it
// failed.
type dbProbe = flight[map[string]pgmo.DatabasePrivileges]

// Capabilities reports what the connected role may do at the cluster scope.
// Nil — pgmo's methods are nil-safe — until a probe succeeds (in Connect or a
// server Refresh, see ProbeCapabilities): an unprobed answer reads false
// everywhere, which is "nothing known", not "may not". The gate fails open:
// check Probed before withholding anything (docs/db-rules.md).
func (sc *ServerConn) Capabilities() *pgmo.Capabilities {
	if sc == nil {
		return nil
	}
	return sc.caps.Load()
}

// ProbeCapabilities fills the cluster-scope capabilities under ctx, bounded
// by capabilityProbeTimeout, best effort: a role that can't be asked may
// still work. Connect passes the dial's ctx so cancelling the Connect dialog
// returns at once instead of waiting out the timeout; everyone else passes
// sc.Server.Context().
//
// A server-node Refresh calls it again off the UI goroutine so later grants
// are seen. A failed re-probe keeps the previous answer rather than
// switching every gate to unknown.
//
// Exported because tests build ServerConns over pgmotest fakes, and an
// unprobed set silently fails open, masking a gate under test.
func (sc *ServerConn) ProbeCapabilities(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, capabilityProbeTimeout)
	defer cancel()

	if c, err := sc.Server.Capabilities(ctx); err == nil {
		sc.caps.Store(c)
	}
}

// unknownDatabasePrivileges is the answer when nothing is known: every
// privilege held, the database open — the fail-open answer, under which the
// server, not pgMS, refuses.
func unknownDatabasePrivileges() pgmo.DatabasePrivileges {
	return pgmo.DatabasePrivileges{Create: true, Connect: true, Temporary: true, AllowConnections: true}
}

// DatabasePrivileges reports what the connected role may do with database
// name, probing every database on first use and caching for the
// connection's life (until ClearCapabilityCache). known is false when the
// probe failed or did not answer for name (a database created since); p is
// then unknownDatabasePrivileges, so a gate reading it fails open. Only a
// real server answer reports a database that cannot be connected to;
// deriving that from a failure would hide databases over a dropped
// connection.
//
// One round trip on first call, none after. Concurrent callers wait for the
// first probe, each bounded by its own ctx.
func (sc *ServerConn) DatabasePrivileges(ctx context.Context, name string) (p pgmo.DatabasePrivileges, known bool) {
	if sc == nil || sc.Server == nil {
		return unknownDatabasePrivileges(), false
	}

	for {
		sc.mu.Lock()
		if sc.dbPrivs != nil {
			p, known = lookupDatabasePrivileges(sc.dbPrivs, name)
			sc.mu.Unlock()
			return p, known
		}
		f, leader := sc.dbProbes.join(allDatabases{})
		if leader {
			gen := sc.dbGen
			sc.mu.Unlock()
			return lookupDatabasePrivileges(sc.probeDatabases(ctx, gen, f), name)
		}
		sc.mu.Unlock()

		if !f.wait(ctx) {
			return unknownDatabasePrivileges(), false
		}
		if f.val != nil {
			return lookupDatabasePrivileges(f.val, name)
		}
		// The probing caller gave up (e.g. a Properties dialog closed
		// mid-load); nothing was learned, so probe again as first in line.
		if f.abandoned && ctx.Err() == nil {
			continue
		}
		return unknownDatabasePrivileges(), false
	}
}

// lookupDatabasePrivileges is name's entry in all, or the fail-open answer
// when all has none (a failed probe passes nil).
func lookupDatabasePrivileges(all map[string]pgmo.DatabasePrivileges, name string) (pgmo.DatabasePrivileges, bool) {
	if p, ok := all[name]; ok {
		return p, true
	}
	return unknownDatabasePrivileges(), false
}

// probeDatabases runs f's read, caches the answer, and releases f's waiters
// — deferred, so a panic still releases them. Nil on failure.
func (sc *ServerConn) probeDatabases(ctx context.Context, gen uint64, f *dbProbe) map[string]pgmo.DatabasePrivileges {
	var all map[string]pgmo.DatabasePrivileges
	var err error
	defer func() {
		sc.mu.Lock()
		sc.dbProbes.forget(allDatabases{}, f)
		if err == nil && all != nil {
			f.val = all
			// A clear since the probe started makes this answer possibly
			// stale: return it, but do not cache it past the Refresh that
			// asked for a re-read.
			if sc.dbGen == gen {
				sc.dbPrivs = all
			}
		} else {
			// Failures aren't cached, or a transient error would answer
			// "unknown" all session.
			f.abandoned = ctx.Err() != nil
		}
		sc.mu.Unlock()
		f.land()
	}()

	pctx, cancel := context.WithTimeout(ctx, capabilityProbeTimeout)
	defer cancel()
	all, err = sc.Server.DatabasePrivileges(pctx)
	if err != nil {
		return nil
	}
	return all
}

// CachedDatabasePrivileges answers from the cache only, never the network —
// for the UI goroutine (menu Enabled predicates), where a probe would block
// the app. Before the first probe every database answers "nothing known",
// which fails open; selecting a node primes the cache off the UI goroutine.
func (sc *ServerConn) CachedDatabasePrivileges(name string) (p pgmo.DatabasePrivileges, known bool) {
	if sc == nil {
		return unknownDatabasePrivileges(), false
	}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return lookupDatabasePrivileges(sc.dbPrivs, name)
}

// ClearCapabilityCache drops the database privileges so the next call
// probes again. A GRANT reaches the connected role's existing sessions, so a
// Refresh re-reads these too (and the cluster scope, through
// ProbeCapabilities).
func (sc *ServerConn) ClearCapabilityCache() {
	if sc == nil {
		return
	}
	sc.mu.Lock()
	sc.dbPrivs = nil
	// A running probe still answers its waiters, but post-clear callers must
	// not join it.
	sc.dbProbes = nil
	sc.dbGen++
	sc.mu.Unlock()
}
