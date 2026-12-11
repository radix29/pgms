//go:build livedb

package activity

import (
	"context"
	"flag"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/radix29/pgmo"
)

// livedb is a libpq connection string naming a lab cluster by service
// (docs/verification.md § Credentials in tests): -livedb 'service=pg18'.
var livedb = flag.String("livedb", "", "libpq connection string of a live cluster (service=NAME)")

// TestLiveCollectReadsEverything collects two snapshots through a real
// pgmo.Server around a known load, and checks Derive sees it:
//
//   - transactions and buffer hits from a burst of statements;
//   - a temporary file from a sort past work_mem;
//   - WAL and inserted tuples from a temporary table's creation;
//   - a session blocked on an advisory lock, counted as Blocked, in the Lock
//     category and as "Lock: advisory", and its holder idle;
//   - the server's own idle processes counted as background, never as work
//     (no Activity wait among the working sessions, no wait type outside
//     the categories);
//   - pg_stat_io's rows on 16+, PostgreSQL 15's blocks before;
//   - track_io_timing as the server reports it.
func TestLiveCollectReadsEverything(t *testing.T) {
	if *livedb == "" {
		t.Skip("no -livedb")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	// A cleanup, not a defer: the waiter's statement must outlive the test
	// body until the cleanups below release its lock.
	t.Cleanup(cancel)
	srv, err := pgmo.Connect(ctx, pgmo.ConnectionOptions{ConnString: *livedb})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	connect := func() *pgx.Conn {
		t.Helper()
		c, err := pgx.Connect(ctx, *livedb)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close(context.Background()) })
		return c
	}
	holder, waiter, load := connect(), connect(), connect()

	// A key of the test's own, so parallel runs on one cluster do not meet.
	key := time.Now().UnixNano()
	if _, err := holder.Exec(ctx, "SELECT pg_catalog.pg_advisory_lock($1)", key); err != nil {
		t.Fatal(err)
	}
	waitDone := make(chan error, 1)
	go func() {
		_, err := waiter.Exec(ctx, "SELECT pg_catalog.pg_advisory_lock($1)", key)
		waitDone <- err
	}()
	t.Cleanup(func() {
		if _, err := holder.Exec(context.Background(), "SELECT pg_catalog.pg_advisory_unlock($1)", key); err != nil {
			t.Error(err)
		}
		if err := <-waitDone; err != nil {
			t.Error(err)
		}
	})

	r := new(reader)
	prev, err := r.collect(ctx, srv)
	if err != nil {
		t.Fatal(err)
	}
	// track_io_timing as the server says it (off on the lab clusters).
	var ioTiming string
	if err := load.QueryRow(ctx, "SELECT pg_catalog.current_setting('track_io_timing')").Scan(&ioTiming); err != nil {
		t.Fatal(err)
	}
	if prev.IOTiming != (ioTiming == "on") {
		t.Errorf("IOTiming = %v, track_io_timing is %s", prev.IOTiming, ioTiming)
	}

	for range 200 {
		if _, err := load.Exec(ctx, "SELECT 1"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := load.Exec(ctx, "SET work_mem = '64kB'"); err != nil {
		t.Fatal(err)
	}
	if _, err := load.Exec(ctx, "SELECT count(*) FROM (SELECT g FROM pg_catalog.generate_series(1, 200000) g ORDER BY g DESC OFFSET 0) s"); err != nil {
		t.Fatal(err)
	}
	if _, err := load.Exec(ctx, "CREATE TEMP TABLE activity_live AS SELECT g FROM pg_catalog.generate_series(1, 1000) g"); err != nil {
		t.Fatal(err)
	}
	// Counters reach shared memory when the backend goes idle, at most once
	// a second; this makes the next idle flush them.
	if _, err := load.Exec(ctx, "SELECT pg_catalog.pg_stat_force_next_flush()"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)

	cur, err := r.collect(ctx, srv)
	if err != nil {
		t.Fatal(err)
	}
	s := Derive(prev, cur)
	t.Logf("%s: sessions %+v, load %v, waits %+v", srv.Version(), s.Sessions, s.Load(), s.Detail.WaitEvents)
	t.Logf("databases %+v", s.Databases)
	t.Logf("io %+v (from blocks %v), checkpoints %+v, wal %+v", s.IO, s.IOFromBlocks, s.Checkpoints, s.WAL)

	if cur.BlockSize <= 0 {
		t.Errorf("block size %d", cur.BlockSize)
	}
	if s.Databases.CommitsSec <= 0 || s.Databases.BlocksHitSec <= 0 || s.Databases.TuplesReturnedSec <= 0 {
		t.Errorf("the statement burst is missing: %+v", s.Databases)
	}
	if s.Databases.TempFilesSec <= 0 || s.Databases.TempMBSec <= 0 {
		t.Errorf("the sort's temporary file is missing: files %v/s, %v MB/s", s.Databases.TempFilesSec, s.Databases.TempMBSec)
	}
	if s.Sessions.Blocked < 1 || s.Waits[WaitLock] < 1 || s.Sessions.Idle < 1 || s.Sessions.Background < 3 {
		t.Errorf("sessions %+v, lock waits %v: want the waiter blocked, its holder idle, the server's own processes", s.Sessions, s.Waits[WaitLock])
	}
	var advisory bool
	for _, w := range s.Detail.WaitEvents {
		if w.Type == "Activity" {
			t.Errorf("an idle main loop counted as work: %+v", w)
		}
		if w.Category == WaitOther {
			t.Errorf("wait type %q falls outside the categories", w.Type)
		}
		advisory = advisory || w.Label() == "Lock: advisory"
	}
	if !advisory {
		t.Errorf("no Lock: advisory wait in %+v", s.Detail.WaitEvents)
	}
	if s.WAL.RecordsSec <= 0 || s.WAL.MBSec <= 0 || s.Databases.TuplesInsertedSec <= 0 {
		t.Errorf("the temporary table's creation is missing: WAL %+v, %v tuples inserted/s", s.WAL, s.Databases.TuplesInsertedSec)
	}
	hasIO := srv.Version() >= pgmo.PostgreSQL16
	if s.IOFromBlocks == hasIO || (len(s.Detail.IOByProcess) > 0) != hasIO {
		t.Errorf("IOFromBlocks %v, %d pg_stat_io rows on %s", s.IOFromBlocks, len(s.Detail.IOByProcess), srv.Version())
	}
	if s.IO.HitsSec <= 0 {
		t.Errorf("no buffer hits in the data I/O: %+v", s.IO)
	}
}
