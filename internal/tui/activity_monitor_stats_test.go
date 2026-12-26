package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/tuikit/controls"
)

// Lock Stats and Recovery are 19's: the tab bar has them there and not on 18,
// nor on a connection whose version is not known.
func TestServerStateTabsOfferedFrom19(t *testing.T) {
	am := newTestActivityMonitor(120, 30)
	defer am.Close()
	offered := func() bool {
		tabs := am.visibleTabs()
		lock, rec := slices.Contains(tabs, amTabLockStats), slices.Contains(tabs, amTabRecovery)
		if lock != rec || !slices.Contains(tabs, amTabProgress) {
			t.Errorf("tabs %v", tabs)
		}
		return lock
	}
	if offered() {
		t.Error("offered with no server")
	}
	am.conn = probedConn(t, pgmo.PostgreSQL18)
	if offered() {
		t.Error("offered on 18")
	}
	am.setTab(amTabLockStats)
	if am.tab == amTabLockStats {
		t.Error("an unoffered tab was selected")
	}
	am.conn = probedConn(t, pgmo.PostgreSQL19)
	if !offered() {
		t.Error("not offered on 19")
	}
	am.setTab(amTabRecovery)
	if am.procTab() != am.recovery || am.recovery.grid == nil {
		t.Error("the Recovery tab did not open its grid")
	}
	if am.recovery.grid.OnMenuItems != nil {
		t.Error("Recovery offers to signal a process")
	}
}

func TestLockStatRows(t *testing.T) {
	reset := time.Date(2026, 12, 26, 10, 0, 0, 0, time.Local)
	stats := []*pgmo.LockStats{
		{LockType: "advisory", StatsReset: reset},
		{LockType: "relation", FastPathExceeded: 32570, StatsReset: reset},
		{LockType: "tuple", Waits: 2000, WaitTime: 3 * time.Second, StatsReset: reset},
	}
	r := lockStatRows(stats)
	want := [][]string{
		{"tuple", "2,000", "3000.0", "1.5", "0", formatTime(reset)},
		{"relation", "0", "0.0", "NULL", "32,570", formatTime(reset)},
		{"advisory", "0", "0.0", "NULL", "0", formatTime(reset)},
	}
	if !slices.EqualFunc(r.set.Rows, want, slices.Equal) {
		t.Errorf("rows = %q\nwant   %q", r.set.Rows, want)
	}
	if stats[0].LockType != "advisory" {
		t.Error("the read was reordered")
	}
	if got := lockStatSummary(stats, "10:00"); !strings.HasPrefix(got, "2,000 lock(s) ") {
		t.Errorf("summary = %q", got)
	}
	var src controls.CellTooltipSource = lockStatHints(r)
	if tip := src.CellTooltip(0, 0); !strings.HasPrefix(tip, "Waiting for ") {
		t.Errorf("tuple's hint = %q", tip)
	}
	if tip := src.CellTooltip(0, 1); tip != "" {
		t.Errorf("a hint on waits: %q", tip)
	}
}

func TestRecoveryRows(t *testing.T) {
	at := time.Date(2026, 12, 26, 10, 0, 0, 0, time.Local)
	if r := recoveryRows(&pgmo.RecoveryStatus{CurrentLSN: 5}); len(r.set.Rows) != 0 {
		t.Errorf("a primary has rows %q", r.set.Rows)
	}
	if got := recoverySummary(&pgmo.RecoveryStatus{}, ""); !strings.Contains(got, "primary") {
		t.Errorf("a primary's summary = %q", got)
	}
	s := &pgmo.RecoveryStatus{InRecovery: true, ReceiveLSN: 0x3000800, ReplayLSN: 0x3000400, ReplayPauseState: "paused",
		LastReplayTime: at.Add(-90 * time.Second), LastRecordLSN: 0x3000300, ReplayTimeline: 2, ReplayingLSN: 0x3000500, ReplayingTimeline: 3,
		PromoteTriggered: true, ChunkStartTime: at, SampledAt: at}
	value := func(name string) string {
		t.Helper()
		for _, row := range recoveryRows(s).set.Rows {
			if row[0] == name {
				return row[1]
			}
		}
		t.Fatalf("no %s row", name)
		return ""
	}
	for name, want := range map[string]string{
		"promote_triggered": "t", "pause_state": "paused", "last_wal_receive_lsn": "0/3000800",
		"last_replayed_read_lsn": "0/3000300", "last_replayed_end_lsn": "0/3000400", "last_replayed_tli": "2",
		"replay_end_lsn": "0/3000500", "replay_end_tli": "3", "received, not replayed": "1.0 KB",
		"recovery_last_xact_time": formatTime(s.LastReplayTime), "since last transaction": "1m 30s",
		"current_chunk_start_time": formatTime(at),
	} {
		if got := value(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	// What the view withholds is NULL, never "f" or 0; what the functions
	// answer stays.
	*s = pgmo.RecoveryStatus{InRecovery: true, ReplayLSN: 0x3000400, ReplayPauseState: "not paused", SampledAt: at}
	for _, name := range []string{"promote_triggered", "last_replayed_tli", "replay_end_tli", "received, not replayed", "since last transaction"} {
		if got := value(name); got != "NULL" {
			t.Errorf("withheld %s = %q, want NULL", name, got)
		}
	}
	if value("last_replayed_end_lsn") != "0/3000400" || !strings.Contains(recoverySummary(s, ""), "pg_read_all_stats") {
		t.Errorf("a hidden standby: %q", recoverySummary(s, ""))
	}
}
