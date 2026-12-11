package activity

import (
	"context"
	"errors"

	"github.com/radix29/pgmo"
)

// fakeSource answers each reading from its fields. fail names a reading
// (by method name) that errors instead; all makes every reading error.
type fakeSource struct {
	version   pgmo.ServerVersion
	blockSize string
	// ioTiming is track_io_timing's value; empty reads "off".
	ioTiming string

	sessions     []*pgmo.Session
	databases    []*pgmo.DatabaseStats
	io           []*pgmo.IOStats
	bgwriter     *pgmo.BgWriterStats
	checkpointer *pgmo.CheckpointerStats
	wal          *pgmo.WALStats

	fail map[string]error
	all  error

	// calls counts the readings asked for, by method name.
	calls map[string]int
}

var errUnreachable = errors.New("activity_test: server unreachable")

// probeOnceSource fails every reading: an unreachable server with a live
// context.
func probeOnceSource() *fakeSource {
	return &fakeSource{version: pgmo.PostgreSQL18, all: errUnreachable}
}

func (f *fakeSource) err(method string) error {
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	f.calls[method]++
	if f.all != nil {
		return f.all
	}
	return f.fail[method]
}

func (f *fakeSource) Version() pgmo.ServerVersion { return f.version }

func (f *fakeSource) Sessions(_ context.Context, scope pgmo.SessionScope) ([]*pgmo.Session, error) {
	if scope != pgmo.AllSessions {
		// The waits need the server's own processes too.
		return nil, errors.New("activity_test: Sessions asked for client sessions only")
	}
	return f.sessions, f.err("Sessions")
}

func (f *fakeSource) DatabaseStats(context.Context) ([]*pgmo.DatabaseStats, error) {
	return f.databases, f.err("DatabaseStats")
}

func (f *fakeSource) IOStats(context.Context) ([]*pgmo.IOStats, error) {
	if f.version < pgmo.PostgreSQL16 {
		// pgmo refuses it there before sending anything.
		return nil, pgmo.ErrUnsupportedVersion
	}
	return f.io, f.err("IOStats")
}

func (f *fakeSource) BgWriterStats(context.Context) (*pgmo.BgWriterStats, error) {
	return f.bgwriter, f.err("BgWriterStats")
}

func (f *fakeSource) CheckpointerStats(context.Context) (*pgmo.CheckpointerStats, error) {
	return f.checkpointer, f.err("CheckpointerStats")
}

func (f *fakeSource) WALStats(context.Context) (*pgmo.WALStats, error) {
	return f.wal, f.err("WALStats")
}

func (f *fakeSource) SettingByName(_ context.Context, name string) (*pgmo.Setting, error) {
	if err := f.err("SettingByName"); err != nil {
		return nil, err
	}
	f.calls["SettingByName "+name]++
	switch {
	case name == "track_io_timing" && f.ioTiming == "":
		return &pgmo.Setting{Name: name, Value: "off"}, nil
	case name == "track_io_timing":
		return &pgmo.Setting{Name: name, Value: f.ioTiming}, nil
	case name != "block_size" || f.blockSize == "":
		return nil, pgmo.ErrNotFound
	}
	return &pgmo.Setting{Name: name, Value: f.blockSize}, nil
}
