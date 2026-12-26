package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/radix29/gokit/slicex"
	"github.com/radix29/pgmo"
	"github.com/radix29/tuikit/core"
)

// activity_monitor_stats.go is the Activity Monitor's Lock Stats and Recovery
// tabs, of PostgreSQL 19 (visibleTabs): grids over pg_stat_lock and
// pg_stat_recovery, the server's own state rather than a process's, so with no
// process to join and none to signal.

// The Lock Stats tab's columns: pg_stat_lock's, the times in milliseconds as
// the view has them, and the mean derived from them.
const (
	colWaits        = "waits"
	colWaitTime     = "wait_time (ms)"
	colMeanWait     = "mean_wait (ms)"
	colFastPathMiss = "fastpath_exceeded"
	colStatsReset   = "stats_reset"
)

var lockStatColumns = []string{colLockType, colWaits, colWaitTime, colMeanWait, colFastPathMiss, colStatsReset}

// lockStatRows is the Lock Stats tab: a row per lock type, the longest waited
// for first.
func lockStatRows(stats []*pgmo.LockStats) procRows {
	stats = slices.Clone(stats)
	slices.SortStableFunc(stats, func(a, b *pgmo.LockStats) int {
		return cmp.Or(cmp.Compare(b.WaitTime, a.WaitTime), cmp.Compare(b.FastPathExceeded, a.FastPathExceeded))
	})
	r := newRows(lockStatColumns, colWaits, colWaitTime, colMeanWait, colFastPathMiss)
	for _, s := range stats {
		mean := ""
		if s.Waits > 0 {
			mean = msText(s.WaitTime / time.Duration(s.Waits))
		}
		r.addRow([]string{s.LockType, core.FormatThousands(s.Waits), msText(s.WaitTime), mean,
			core.FormatThousands(s.FastPathExceeded), formatTime(s.StatsReset)}, nil, 0)
	}
	return r
}

// msText is d in milliseconds, to a tenth.
func msText(d time.Duration) string {
	return strconv.FormatFloat(float64(d)/float64(time.Millisecond), 'f', 1, 64)
}

// lockStatHints is r's source, r being a Lock Stats read: what a wait for each
// lock type means, on its locktype cell.
func lockStatHints(r procRows) hintGridRows {
	return hintGridRows{ResultSet: r.set, col: 0,
		hints: slicex.Map(r.set.Rows, func(row []string) string { return waitHint(row[0], nil, nil) })}
}

// The Recovery tab's columns: one row of the server's, turned on its side.
var recoveryColumns = []string{"property", "value"}

// recoveryRows is the Recovery tab: where a standby is in the WAL, each
// property by pg_stat_recovery's name where it is that view's. No rows on a
// primary. A role without pg_read_all_stats is shown nothing by the view
// (recoveryHidden), so its columns are NULL.
func recoveryRows(s *pgmo.RecoveryStatus) procRows {
	r := newRows(recoveryColumns)
	if s == nil || !s.InRecovery {
		return r
	}
	add := func(name, value string) { r.addRow([]string{name, value}, nil, 0) }
	view := func(name, value string) {
		if recoveryHidden(s) {
			value = ""
		}
		add(name, value)
	}
	view("promote_triggered", boolText(s.PromoteTriggered))
	add("pause_state", s.ReplayPauseState)
	add("last_wal_receive_lsn", lsnText(s.ReceiveLSN))
	view("last_replayed_read_lsn", lsnText(s.LastRecordLSN))
	add("last_replayed_end_lsn", lsnText(s.ReplayLSN))
	view("last_replayed_tli", strconv.Itoa(int(s.ReplayTimeline)))
	view("replay_end_lsn", lsnText(s.ReplayingLSN))
	view("replay_end_tli", strconv.Itoa(int(s.ReplayingTimeline)))
	// None received since startup is a standby restoring from an archive: its
	// distance from what it has not fetched is unknown.
	pending := ""
	if s.ReceiveLSN != 0 {
		pending = core.FormatBytes(max(int64(s.ReceiveLSN)-int64(s.ReplayLSN), 0))
	}
	add("received, not replayed", pending)
	add("recovery_last_xact_time", formatTime(s.LastReplayTime))
	delay := ""
	if !s.LastReplayTime.IsZero() {
		delay = rdDuration(s.ReplayDelay(), true)
	}
	add("since last transaction", delay)
	view("current_chunk_start_time", formatTime(s.ChunkStartTime))
	return r
}

// recoveryHidden reports a standby whose pg_stat_recovery row the server
// withheld from this role: its timeline is never 0.
func recoveryHidden(s *pgmo.RecoveryStatus) bool { return s.InRecovery && s.ReplayTimeline == 0 }

// lockStatSummary and recoverySummary are the tabs' status lines after a read
// at at.
func lockStatSummary(stats []*pgmo.LockStats, at string) string {
	var waits int64
	for _, s := range stats {
		waits += s.Waits
	}
	return fmt.Sprintf("%s lock(s) taken after waiting longer than deadlock_timeout  %s", core.FormatThousands(waits), at)
}

func recoverySummary(s *pgmo.RecoveryStatus, at string) string {
	switch {
	case s == nil || !s.InRecovery:
		return "Not in recovery: this server is a primary  " + at
	case recoveryHidden(s):
		return "In recovery; NULL needs pg_read_all_stats  " + at
	}
	return "In recovery  " + at
}
