package activity

import "github.com/radix29/pgmo"

// CheckpointActivity is the checkpointer's and the background writer's work
// between two reads, per second: who writes the dirty buffers out. Buffers
// written by backends themselves mean neither kept up.
type CheckpointActivity struct {
	// TimedSec and RequestedSec are the checkpoints started per second
	// because checkpoint_timeout passed, or because something asked
	// (max_wal_size, CHECKPOINT, a backup) — the second climbing is WAL
	// outgrowing max_wal_size. Both count skipped ones too; DoneSec (18;
	// zero before) the ones performed.
	TimedSec, RequestedSec, DoneSec float64

	// BuffersCheckpointSec are the shared buffers checkpoints (and a
	// standby's restartpoints) wrote; WriteMsSec and SyncMsSec the
	// milliseconds per second they spent writing and syncing files.
	BuffersCheckpointSec  float64
	WriteMsSec, SyncMsSec float64

	// BuffersCleanSec are the buffers the background writer wrote,
	// MaxWrittenCleanSec the rounds it stopped at bgwriter_lru_maxpages;
	// BuffersBackendSec the shared buffers other processes wrote themselves
	// (pg_stat_bgwriter's buffers_backend on 15, pg_stat_io from 16);
	// BuffersAllocSec the buffers allocated, by anyone.
	BuffersCleanSec, MaxWrittenCleanSec float64
	BuffersBackendSec                   float64
	BuffersAllocSec                     float64
}

// WALActivity is the write-ahead log generated and written between two
// reads, per second.
type WALActivity struct {
	// RecordsSec are the WAL records generated, FullPageImagesSec the
	// full-page images among them (a burst after each checkpoint), MBSec
	// their size.
	RecordsSec, FullPageImagesSec, MBSec float64

	// BuffersFullSec are the writes forced by full WAL buffers (wal_buffers
	// too small for the load).
	BuffersFullSec float64

	// WritesSec and SyncsSec are the WAL write and sync calls: pg_stat_wal's
	// before 18, pg_stat_io's WAL rows from 18, which moved them there.
	WritesSec, SyncsSec float64
}

// checkpointDeltas differences the checkpointer and background writer reads.
// Before 17 both come from pg_stat_bgwriter and share its reset; from 17
// each view has its own. backendSec is pg_stat_io's figure on 16 and later
// (backendWritesSec), used there instead of pg_stat_bgwriter's.
func checkpointDeltas(prev, cur *Snapshot, backendSec float64) CheckpointActivity {
	var a CheckpointActivity
	if pc, cc := prev.Checkpointer, cur.Checkpointer; pc != nil && cc != nil && sameEpoch(pc.StatsReset, cc.StatsReset) {
		if s := elapsed(pc.SampledAt, cc.SampledAt); s > 0 {
			a.TimedSec = delta(pc.Timed, cc.Timed) / s
			a.RequestedSec = delta(pc.Requested, cc.Requested) / s
			a.DoneSec = delta(pc.Done, cc.Done) / s
			a.BuffersCheckpointSec = delta(pc.BuffersWritten, cc.BuffersWritten) / s
			a.WriteMsSec = durDelta(pc.WriteTime, cc.WriteTime) / s
			a.SyncMsSec = durDelta(pc.SyncTime, cc.SyncTime) / s
		}
	}
	if pb, cb := prev.BgWriter, cur.BgWriter; pb != nil && cb != nil && sameEpoch(pb.StatsReset, cb.StatsReset) {
		if s := elapsed(pb.SampledAt, cb.SampledAt); s > 0 {
			a.BuffersCleanSec = delta(pb.BuffersClean, cb.BuffersClean) / s
			a.MaxWrittenCleanSec = delta(pb.MaxWrittenClean, cb.MaxWrittenClean) / s
			a.BuffersAllocSec = delta(pb.BuffersAlloc, cb.BuffersAlloc) / s
			if cur.Version < pgmo.PostgreSQL16 {
				a.BuffersBackendSec = delta(pb.BuffersBackend, cb.BuffersBackend) / s
			}
		}
	}
	if cur.Version >= pgmo.PostgreSQL16 {
		a.BuffersBackendSec = backendSec
	}
	return a
}

// walDeltas differences pg_stat_wal; from 18 the write and sync counts are
// the caller's, from pg_stat_io (ioDeltas).
func walDeltas(prev, cur *Snapshot, ioWritesSec, ioSyncsSec float64) WALActivity {
	var w WALActivity
	pw, cw := prev.WAL, cur.WAL
	if pw != nil && cw != nil && sameEpoch(pw.StatsReset, cw.StatsReset) {
		if s := elapsed(pw.SampledAt, cw.SampledAt); s > 0 {
			w.RecordsSec = delta(pw.Records, cw.Records) / s
			w.FullPageImagesSec = delta(pw.FullPageImages, cw.FullPageImages) / s
			w.MBSec = delta(pw.Bytes, cw.Bytes) / bytesPerMB / s
			w.BuffersFullSec = delta(pw.BuffersFull, cw.BuffersFull) / s
			w.WritesSec = delta(pw.Writes, cw.Writes) / s
			w.SyncsSec = delta(pw.Syncs, cw.Syncs) / s
		}
	}
	if cur.Version >= pgmo.PostgreSQL18 {
		w.WritesSec, w.SyncsSec = ioWritesSec, ioSyncsSec
	}
	return w
}
