package activity

import (
	"context"

	"github.com/radix29/pgmo"
)

// Source is what the collectors read: the statistics readings pgmo's
// *Server provides, where pgmo's version sweep runs them on every supported
// major. The app passes a *pgmo.Server; tests pass a fake.
//
// Every reading is raw — cumulative counters and current states. Turning two
// of them into rates is this package's work (Derive).
type Source interface {
	// Version gates IOStats, which PostgreSQL 15 lacks.
	Version() pgmo.ServerVersion

	Sessions(ctx context.Context, scope pgmo.SessionScope) ([]*pgmo.Session, error)
	DatabaseStats(ctx context.Context) ([]*pgmo.DatabaseStats, error)
	IOStats(ctx context.Context) ([]*pgmo.IOStats, error)
	BgWriterStats(ctx context.Context) (*pgmo.BgWriterStats, error)
	CheckpointerStats(ctx context.Context) (*pgmo.CheckpointerStats, error)
	WALStats(ctx context.Context) (*pgmo.WALStats, error)

	// SettingByName reads block_size once (buffer counts, and PostgreSQL
	// 15's I/O, are in blocks: io.go) and track_io_timing every tick.
	SettingByName(ctx context.Context, name string) (*pgmo.Setting, error)
}

var _ Source = (*pgmo.Server)(nil)
