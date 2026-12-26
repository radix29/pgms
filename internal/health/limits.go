package health

import (
	"fmt"
	"time"
)

// Limits are the thresholds past which something is a finding.
type Limits struct {
	// UnusedIndexBytes is the size under which an unused index is not worth
	// a finding, UnusedIndexLarge that from which it is a warning, and
	// UnusedIndexDays how long the statistics must have counted for one.
	UnusedIndexBytes, UnusedIndexLarge int64
	UnusedIndexDays                    int

	// ForeignKeyBytes is the size of the referencing table from which a
	// missing index is a warning.
	ForeignKeyBytes int64

	// Overdue is how many times past autovacuum's threshold a table is when
	// autovacuum is not keeping up with it: it is past it once, for up to
	// autovacuum_naptime, before every run.
	Overdue float64

	// FreezeOverdue is the same of autovacuum_freeze_max_age;
	// CriticalAge the age from which wraparound is near, the default of
	// vacuum_failsafe_age.
	FreezeOverdue float64
	CriticalAge   int64

	// SequenceWarning and SequenceCritical are the shares of a sequence used.
	SequenceWarning, SequenceCritical float64

	// Transaction and Prepared are how old a transaction may be, IdleInTransaction
	// how long one may sit idle; Ancient is when either is critical.
	Transaction, IdleInTransaction, Prepared, Ancient time.Duration

	// SlotBytes and SlotCriticalBytes are the WAL a replication slot may
	// hold back.
	SlotBytes, SlotCriticalBytes int64

	// CacheHit is the lowest good cache hit ratio, once CacheBlocks have been
	// asked for.
	CacheHit    float64
	CacheBlocks int64

	// Checkpoints is how many there must have been to judge the share of
	// requested ones by.
	Checkpoints int64

	// TempBytesPerDay is the temporary files a day the database may write.
	TempBytesPerDay int64

	// BloatBytes is the size from which a table is measured, BloatPercent
	// the share of it dead or free that is a finding.
	BloatBytes   int64
	BloatPercent float64

	// Score is the autovacuum score that is a finding.
	Score float64
}

const (
	mib = 1 << 20
	gib = 1 << 30
)

// DefaultLimits are the report's own.
var DefaultLimits = Limits{
	UnusedIndexBytes: mib, UnusedIndexLarge: 100 * mib, UnusedIndexDays: 7,
	ForeignKeyBytes: 10 * mib,
	Overdue:         2,
	FreezeOverdue:   1.5, CriticalAge: 1_600_000_000,
	SequenceWarning: 0.75, SequenceCritical: 0.9,
	Transaction: time.Hour, IdleInTransaction: 15 * time.Minute, Prepared: time.Hour, Ancient: 24 * time.Hour,
	SlotBytes: gib, SlotCriticalBytes: 10 * gib,
	CacheHit: 0.9, CacheBlocks: 1_000_000,
	Checkpoints:     10,
	TempBytesPerDay: gib,
	BloatBytes:      10 * mib, BloatPercent: 40,
	Score: 2,
}

// size is n bytes for a reader: "1.5 GB", in the server's units of 1024.
func size(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d bytes", n)
	}
	v := float64(n)
	for _, u := range []string{"kB", "MB", "GB"} {
		v /= unit
		if v < unit {
			return fmt.Sprintf("%.1f %s", v, u)
		}
	}
	return fmt.Sprintf("%.1f TB", v/unit)
}

// count is n with thousands separators.
func count(n int64) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// age is d in its two largest units: "3 d 4 h", "12 min".
func age(d time.Duration) string {
	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%d d %d h", d/(24*time.Hour), d%(24*time.Hour)/time.Hour)
	case d >= time.Hour:
		return fmt.Sprintf("%d h %d min", d/time.Hour, d%time.Hour/time.Minute)
	case d >= time.Minute:
		return fmt.Sprintf("%d min", d/time.Minute)
	}
	return fmt.Sprintf("%d s", d/time.Second)
}

// plural is "1 thing" or "3 things".
func plural(n int, thing string) string {
	if n == 1 {
		return "1 " + thing
	}
	return fmt.Sprintf("%d %ss", n, thing)
}
