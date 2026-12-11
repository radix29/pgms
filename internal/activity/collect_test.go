package activity

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/radix29/pgmo"
)

// t0 is the fixtures' first server read; reads differ by ten seconds.
var t0 = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

// fixtureSessions is one of every kind countSessions tells apart, as pg15
// and pg18 show them.
func fixtureSessions() []*pgmo.Session {
	return []*pgmo.Session{
		// The reader itself: always active, left out.
		{PID: 1, BackendType: "client backend", State: "active", IsCurrent: true},
		// Working: on nothing (CPU), on I/O, on a lock (blocked).
		{PID: 2, BackendType: "client backend", State: "active"},
		{PID: 3, BackendType: "client backend", State: "active", WaitEventType: "IO", WaitEvent: "DataFileRead"},
		{PID: 4, BackendType: "client backend", State: "active", WaitEventType: "Lock", WaitEvent: "transactionid", BlockedBy: []int{5}},
		// Idle ones: waiting on their client, no load.
		{PID: 5, BackendType: "client backend", State: "idle in transaction", WaitEventType: "Client", WaitEvent: "ClientRead"},
		{PID: 6, BackendType: "client backend", State: "idle", WaitEventType: "Client", WaitEvent: "ClientRead"},
		{PID: 7, BackendType: "client backend", State: "idle in transaction (aborted)", WaitEventType: "Client", WaitEvent: "ClientRead"},
		// The server's own, idle in their main loop or an extension's wait.
		{PID: 8, BackendType: "checkpointer", WaitEventType: "Activity", WaitEvent: "CheckpointerMain"},
		{PID: 9, BackendType: "pg_cron launcher", WaitEventType: "Extension", WaitEvent: "Extension"},
		// The background writer at work: no wait, so CPU.
		{PID: 10, BackendType: "background writer"},
		// A WAL sender reports active while idle in its main loop.
		{PID: 11, BackendType: "walsender", State: "active", WaitEventType: "Activity", WaitEvent: "WalSenderMain"},
		// Another role's session, hidden; blocked all the same.
		{PID: 12, DetailsHidden: true, Role: "app", BlockedBy: []int{5}},
	}
}

// snapshotSource answers every Collect reading on version v, its counters at
// read n (0 or 1) — distinct enough that a field mapped from the wrong one
// shows as a wrong number.
func snapshotSource() *fakeSource { return counterSource(pgmo.PostgreSQL18, 0) }

func counterSource(v pgmo.ServerVersion, n int64) *fakeSource {
	at := t0.Add(time.Duration(n) * 10 * time.Second)
	k := n + 1 // counters grow linearly with the read
	f := &fakeSource{
		version:   v,
		blockSize: "8192",
		sessions:  fixtureSessions(),
		databases: []*pgmo.DatabaseStats{
			{DatabaseOID: 0, BlocksRead: 10 * k, BlocksHit: 90 * k, SampledAt: at},
			{DatabaseOID: 5, Database: "app", Backends: 4,
				XactCommit: 1000 * k, XactRollback: 10 * k,
				BlocksRead: 100 * k, BlocksHit: 900 * k,
				TuplesReturned: 5000 * k, TuplesFetched: 4000 * k,
				TuplesInserted: 300 * k, TuplesUpdated: 200 * k, TuplesDeleted: 100 * k,
				TempFiles: 2 * k, TempBytes: 20 * bytesPerMB * k,
				Deadlocks: k, Conflicts: 0, Sessions: 50 * k,
				BlockReadTime:  time.Duration(k) * 220 * time.Millisecond,
				BlockWriteTime: time.Duration(k) * 40 * time.Millisecond,
				SampledAt:      at},
			{DatabaseOID: 1, Database: "postgres", Backends: 1, XactCommit: 100 * k, SampledAt: at},
		},
		bgwriter: &pgmo.BgWriterStats{BuffersClean: 30 * k, MaxWrittenClean: k, BuffersAlloc: 500 * k, SampledAt: at},
		checkpointer: &pgmo.CheckpointerStats{Timed: k, Requested: 2 * k, BuffersWritten: 70 * k,
			WriteTime: time.Duration(k) * time.Second, SyncTime: time.Duration(k) * 100 * time.Millisecond, SampledAt: at},
		wal: &pgmo.WALStats{Records: 10000 * k, FullPageImages: 100 * k, Bytes: 5 * bytesPerMB * k, BuffersFull: 3 * k,
			Writes: 40 * k, Syncs: 20 * k, SampledAt: at},
	}
	if v < pgmo.PostgreSQL16 {
		f.bgwriter.BuffersBackend, f.bgwriter.BuffersBackendFsync = 10*k, k
	}
	if v >= pgmo.PostgreSQL16 {
		f.io = []*pgmo.IOStats{
			{BackendType: "client backend", Object: "relation", Context: "normal",
				Reads: 100 * k, ReadBytes: 100 * 8192 * k, Writes: 20 * k, WriteBytes: 20 * 8192 * k,
				Extends: 5 * k, ExtendBytes: 5 * 8192 * k, Hits: 900 * k, Evictions: 7 * k,
				ReadTime: time.Duration(k) * 200 * time.Millisecond, WriteTime: time.Duration(k) * 60 * time.Millisecond, SampledAt: at},
			{BackendType: "client backend", Object: "temp relation", Context: "normal",
				Reads: 10 * k, ReadBytes: 10 * 8192 * k, Writes: 10 * k, WriteBytes: 10 * 8192 * k, SampledAt: at},
			{BackendType: "checkpointer", Object: "relation", Context: "normal",
				Writes: 70 * k, WriteBytes: 70 * 8192 * k, Fsyncs: 4 * k, SampledAt: at},
		}
		if v >= pgmo.PostgreSQL18 {
			f.wal.Writes, f.wal.Syncs = 0, 0 // moved to pg_stat_io
			f.io = append(f.io, &pgmo.IOStats{BackendType: "walwriter", Object: "wal", Context: "normal",
				Writes: 60 * k, WriteBytes: 5 * bytesPerMB * k, Fsyncs: 30 * k, SampledAt: at})
		}
	}
	return f
}

// TestCollectReadsEveryPartOfASnapshot drives Collect against a fake source.
func TestCollectReadsEveryPartOfASnapshot(t *testing.T) {
	src := snapshotSource()
	snap, err := Collect(context.Background(), src)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if snap.At.IsZero() {
		t.Error("snapshot has no time: the store cannot prune it")
	}
	if snap.BlockSize != 8192 {
		t.Errorf("BlockSize = %d, want 8192", snap.BlockSize)
	}
	if len(snap.Databases) != 3 || len(snap.IO) != 4 || snap.BgWriter == nil || snap.Checkpointer == nil || snap.WAL == nil {
		t.Errorf("snapshot is missing a reading: %+v", snap)
	}
	want := SessionStats{Active: 4, Idle: 1, IdleInTransaction: 1, IdleInTransactionAborted: 1,
		Background: 3, Hidden: 1, Blocked: 2}
	if snap.Sessions != want {
		t.Errorf("SessionStats = %+v, want %+v", snap.Sessions, want)
	}
	if snap.Sessions.Clients() != 7 {
		t.Errorf("Clients = %v, want 7", snap.Sessions.Clients())
	}
}

// PostgreSQL 15 has no pg_stat_io: Collect must not ask, or every tick
// fails there.
func TestCollectSkipsIOStatsBefore16(t *testing.T) {
	src := counterSource(pgmo.PostgreSQL15, 0)
	snap, err := Collect(context.Background(), src)
	if err != nil {
		t.Fatalf("Collect on 15: %v", err)
	}
	if snap.IO != nil || src.calls["IOStats"] != 0 {
		t.Error("Collect read pg_stat_io on PostgreSQL 15")
	}
}

// The block size is read once per collector, not per tick.
func TestCollectorReadsTheBlockSizeOnce(t *testing.T) {
	src := snapshotSource()
	r := new(reader)
	for range 3 {
		if _, err := r.collect(context.Background(), src); err != nil {
			t.Fatal(err)
		}
	}
	if n := src.calls["SettingByName block_size"]; n != 1 {
		t.Errorf("block_size read %d times over 3 ticks, want 1", n)
	}
	// track_io_timing is read every tick: a reload can change it.
	if n := src.calls["SettingByName track_io_timing"]; n != 3 {
		t.Errorf("track_io_timing read %d times over 3 ticks, want 3", n)
	}
}

// track_io_timing reaches the sample, so the dashboard can say why the
// latencies read 0.
func TestCollectReadsIOTiming(t *testing.T) {
	for _, value := range []string{"on", "off"} {
		src := snapshotSource()
		src.ioTiming = value
		snap, err := Collect(context.Background(), src)
		if err != nil {
			t.Fatal(err)
		}
		if got := Derive(nil, snap).IOTiming; got != (value == "on") {
			t.Errorf("track_io_timing %s: Sample.IOTiming = %v", value, got)
		}
	}
}

// A failed reading fails the tick; a zero-valued part would look like a
// genuinely idle server.
func TestCollectStopsAtAFailedRead(t *testing.T) {
	boom := errors.New("activity_test: view unavailable")
	for _, method := range []string{
		"SettingByName", "Sessions", "DatabaseStats", "IOStats",
		"BgWriterStats", "CheckpointerStats", "WALStats",
	} {
		t.Run(method, func(t *testing.T) {
			src := snapshotSource()
			src.fail = map[string]error{method: boom}
			snap, err := Collect(context.Background(), src)
			if err == nil {
				t.Fatalf("Collect returned a snapshot with %s failing: %+v", method, snap)
			}
			if !errors.Is(err, boom) {
				t.Errorf("Collect error = %v, want the reading's own error", err)
			}
		})
	}
}

// A block_size that is no size fails the tick rather than scale every I/O
// figure by zero.
func TestCollectRefusesAnUnreadableBlockSize(t *testing.T) {
	src := snapshotSource()
	src.blockSize = "8kB"
	if _, err := Collect(context.Background(), src); err == nil {
		t.Error("Collect accepted block_size 8kB")
	}
}

// WaitCategoryNames labels the chart series; a blank entry empties the legend.
func TestWaitCategoryNames(t *testing.T) {
	for i := range waitCategoryCount {
		if WaitCategoryNames[i] == "" {
			t.Errorf("WaitCategory(%d) has no name; the chart legend would be blank", i)
		}
	}
}
