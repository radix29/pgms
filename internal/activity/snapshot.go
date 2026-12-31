package activity

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/radix29/pgmo"
)

// Snapshot is one tick's raw readings, before rate conversion; meaningful
// only in pairs (see Derive). The counters are pgmo's rows as read; the
// sessions are already counted, being a gauge.
type Snapshot struct {
	// At is the client's clock at the read, for the store's pruning; rates
	// use each reading's own SampledAt, the server's.
	At time.Time

	Version pgmo.ServerVersion
	// BlockSize is block_size in bytes: PostgreSQL 15's I/O, and every
	// release's buffer counts, are in blocks.
	BlockSize int64
	// IOTiming is the monitoring session setting; it does not establish
	// timing coverage in other sessions.
	IOTiming bool

	Sessions SessionStats
	Waits    waitSet
	// Processes are the rows both were counted from.
	Processes []*pgmo.Session

	Databases    []*pgmo.DatabaseStats
	IO           []*pgmo.IOStats // nil before 16
	BgWriter     *pgmo.BgWriterStats
	Checkpointer *pgmo.CheckpointerStats
	WAL          *pgmo.WALStats
}

// reader is what a collector keeps between ticks: the block size, which no
// running server changes, read on the first tick that needs it.
type reader struct {
	blockSize int64
}

// Collect reads a full snapshot, one reading after another: concurrent reads
// would each need a connection, and would describe different instants.
func Collect(ctx context.Context, src Source) (*Snapshot, error) {
	return new(reader).collect(ctx, src)
}

// collect is Collect with the block size kept across ticks.
func (r *reader) collect(ctx context.Context, src Source) (*Snapshot, error) {
	s := &Snapshot{At: time.Now(), Version: src.Version()}
	if r.blockSize == 0 {
		bs, err := readBlockSize(ctx, src)
		if err != nil {
			return nil, err
		}
		r.blockSize = bs
	}
	s.BlockSize = r.blockSize

	sessions, err := src.Sessions(ctx, pgmo.AllSessions)
	if err != nil {
		return nil, err
	}
	s.Sessions, s.Waits = countSessions(sessions)
	s.Processes = sessions

	if s.Databases, err = src.DatabaseStats(ctx); err != nil {
		return nil, err
	}
	if s.Version >= pgmo.PostgreSQL16 {
		if s.IO, err = src.IOStats(ctx); err != nil {
			return nil, err
		}
	}
	if s.BgWriter, err = src.BgWriterStats(ctx); err != nil {
		return nil, err
	}
	if s.Checkpointer, err = src.CheckpointerStats(ctx); err != nil {
		return nil, err
	}
	if s.WAL, err = src.WALStats(ctx); err != nil {
		return nil, err
	}
	// Every tick, unlike block_size: a reload can turn it on.
	set, err := src.SettingByName(ctx, "track_io_timing")
	if err != nil {
		return nil, err
	}
	s.IOTiming = set.Value == "on"
	return s, nil
}

// readBlockSize reads block_size, a read-only parameter fixed when the
// server was built (8192 unless configured otherwise).
func readBlockSize(ctx context.Context, src Source) (int64, error) {
	set, err := src.SettingByName(ctx, "block_size")
	if err != nil {
		return 0, err
	}
	n, err := strconv.ParseInt(set.Value, 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("activity: block_size reads %q, not a size in bytes", set.Value)
	}
	return n, nil
}
