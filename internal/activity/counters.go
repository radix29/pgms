package activity

import "time"

// counters.go is the differencing every cumulative reading shares: a
// non-negative delta and the server's seconds between two reads.

// delta is cur - prev as a float, 0 when the counter went backwards: a reset
// (pg_stat_reset*, or a crash) sets it back, and the difference across one
// is no count of anything.
func delta(prev, cur int64) float64 {
	if cur < prev {
		return 0
	}
	return float64(cur - prev)
}

// durDelta is delta for a time counter, in milliseconds.
func durDelta(prev, cur time.Duration) float64 {
	if cur < prev {
		return 0
	}
	return float64(cur-prev) / float64(time.Millisecond)
}

// elapsed is the server's seconds between two reads (their SampledAt); 0
// when either is unknown or time did not move forward, which every rate
// reads as "no interval" rather than divide by it.
func elapsed(prev, cur time.Time) float64 {
	if prev.IsZero() || cur.IsZero() || !cur.After(prev) {
		return 0
	}
	return cur.Sub(prev).Seconds()
}

// sameEpoch reports two reads of one counter row between which no reset
// happened: the same stats_reset. A reset that zeroes the counters and a
// load that refills them past the old reading inside one interval would
// otherwise pass delta's check as a plausible wrong rate.
func sameEpoch(prev, cur time.Time) bool { return prev.Equal(cur) }

// bytesPerMB converts byte counts for display.
const bytesPerMB = 1024 * 1024
