package activity

import "github.com/radix29/pgmo"

// SessionStats is pg_stat_activity at the read, counted: the processes that
// report a state (client backends, and parallel workers, autovacuum workers
// and WAL senders, which report one too) by that state, the server's own
// processes, and the sessions whose state the reading role may not see.
// Gauges, as read.
//
// The reading session itself is left out: it is always active, reading.
type SessionStats struct {
	Active                   float64
	Idle                     float64
	IdleInTransaction        float64
	IdleInTransactionAborted float64
	// FastPath is "fastpath function call", Disabled a session whose
	// track_activities is off; both rare.
	FastPath float64
	Disabled float64

	// Background is the server's own processes that report no state
	// (checkpointer, background writer, walwriter, launchers, io workers,
	// extensions' background workers).
	Background float64

	// Hidden is the sessions of roles whose details the reading role may not
	// see (pg_read_all_stats, or the privileges of that role): their state
	// and wait are withheld, so they are in no other count here, nor in the
	// waits. Nonzero means the picture is partial.
	Hidden float64

	// Blocked is the processes waiting on a heavyweight lock another holds
	// (pg_blocking_pids), whatever their state; hidden ones included, since
	// pg_locks is not filtered by privilege.
	Blocked float64
}

// Clients is the sessions counted by state: Active through Disabled.
func (s SessionStats) Clients() float64 {
	return s.Active + s.Idle + s.IdleInTransaction + s.IdleInTransactionAborted + s.FastPath + s.Disabled
}

// countSessions counts the sessions by state and the working ones by what
// they wait on (waits.go). A state this release does not know of is counted
// nowhere but the waits, should the process be working.
func countSessions(sessions []*pgmo.Session) (SessionStats, waitSet) {
	var st SessionStats
	waits := waitSet{}
	for _, s := range sessions {
		if s.IsCurrent {
			continue
		}
		if s.IsBlocked() {
			st.Blocked++
		}
		if s.DetailsHidden {
			st.Hidden++
			continue
		}
		switch s.State {
		case "active":
			st.Active++
		case "idle":
			st.Idle++
		case "idle in transaction":
			st.IdleInTransaction++
		case "idle in transaction (aborted)":
			st.IdleInTransactionAborted++
		case "fastpath function call":
			st.FastPath++
		case "disabled":
			st.Disabled++
		case "":
			st.Background++
		}
		if isWorking(s) {
			waits[waitKey{typ: s.WaitEventType, event: s.WaitEvent}]++
		}
	}
	return st, waits
}
