// Package activity collects what the Activity Monitor draws: sessions by
// state, what the working ones wait on, transactions, cache hits, tuples and
// temporary files, I/O, checkpoints and WAL.
//
// It knows nothing about the TUI and sends no statistics query of its own:
// readings are pgmo's (Source, source.go), so pgmo's version sweep runs them
// on every supported major. A Collector ticks against a Source, turns each
// Snapshot into a Sample of per-second rates and gauges against the previous
// one, and appends it to an in-memory Store of the last 30 minutes.
//
// Two kinds of reading, kept apart because mixing them gives plausible wrong
// numbers rather than errors:
//
//   - Cumulative counters (pg_stat_database, pg_stat_io, pg_stat_bgwriter,
//     pg_stat_checkpointer, pg_stat_wal) only grow from their stats_reset on;
//     a rate is the difference of two reads over the server's time between
//     them (each reading's SampledAt), and a counter that went backwards, or
//     a row whose stats_reset moved, contributes nothing for that interval.
//   - pg_stat_activity is a picture of one instant. PostgreSQL keeps no
//     cumulative wait totals, so the waits are a gauge: how many sessions
//     were working at the read, by wait_event_type (waits.go) — the average
//     active sessions of the interval, sampled.
package activity
