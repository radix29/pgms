package tui

import (
	"testing"

	"github.com/radix29/pgmo"
)

func TestAutovacuumPriority(t *testing.T) {
	for want, s := range map[string]pgmo.AutovacuumScore{
		"0.00: nothing due":                                            {},
		"0.42 (modified rows): nothing due":                            {Score: 0.42, Analyze: 0.42, Vacuum: 0.1},
		"3.10 (dead rows): vacuum and analyze due":                     {Score: 3.1, Vacuum: 3.1, Analyze: 2, NeedsVacuum: true, NeedsAnalyze: true},
		"1.50 (inserted rows): vacuum due":                             {Score: 1.5, VacuumInsert: 1.5, NeedsVacuum: true},
		"1.20 (modified rows): analyze due":                            {Score: 1.2, Analyze: 1.2, NeedsAnalyze: true},
		"5.00 (dead rows): nothing due":                                {Score: 5, Vacuum: 5}, // autovacuum off for the table
		"1.01 (transaction ID age): vacuum due, to prevent wraparound": {Score: 1.01, XID: 1.01, NeedsVacuum: true, ForWraparound: true},
		"1.01 (multixact age): vacuum due, to prevent wraparound":      {Score: 1.01, MultiXactID: 1.01, NeedsVacuum: true, ForWraparound: true},
	} {
		if got := autovacuumPriority(&s); got != want {
			t.Errorf("%+v = %q, want %q", s, got, want)
		}
	}
}
