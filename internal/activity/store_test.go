package activity

import (
	"testing"
	"time"

	"github.com/radix29/pgmo"
)

func sampleAt(t time.Time, commits float64) Sample {
	return Sample{At: t, Databases: DatabaseActivity{CommitsSec: commits},
		WaitEvents: []WaitEvent{{Category: WaitIO, Type: "IO", Event: "DataFileRead", Sessions: 1}},
		Processes:  []*pgmo.Session{{PID: 1, Query: "SELECT 1"}},
		Detail:     &SampleDetail{PerDatabase: []DatabaseActivity{{Database: "app"}}}}
}

// Retention is time-based: the refresh rate changes how many samples fit, not
// how far back.
func TestStorePrunesByAge(t *testing.T) {
	var s Store
	start := time.Date(2026, 8, 6, 12, 0, 0, 0, time.UTC)

	// One sample every 2 seconds for 45 minutes.
	for i := range 45 * 30 {
		s.Append(sampleAt(start.Add(time.Duration(i)*2*time.Second), float64(i)))
	}

	if s.Len() > int(Retention/(2*time.Second))+1 {
		t.Errorf("store holds %d samples, more than %v at a 2-second rate", s.Len(), Retention)
	}
	oldest := s.Samples()[0]
	newest, _ := s.Latest()
	if newest.At.Sub(oldest.At) > Retention {
		t.Errorf("oldest sample is %v old, past the %v window", newest.At.Sub(oldest.At), Retention)
	}
}

// Only the newest samples keep Detail; History's aggregate fields stay on all.
func TestStoreKeepsDetailOnlyForTheNewestSamples(t *testing.T) {
	var s Store
	start := time.Date(2026, 8, 6, 12, 0, 0, 0, time.UTC)
	for i := range DetailWindow * 3 {
		s.Append(sampleAt(start.Add(time.Duration(i)*2*time.Second), float64(i)))
	}

	samples := s.Samples()
	withDetail := 0
	for _, sample := range samples {
		if sample.Detail != nil {
			withDetail++
		}
	}
	if withDetail > DetailWindow+1 {
		t.Errorf("%d samples still carry Detail, want at most %d", withDetail, DetailWindow+1)
	}
	if latest, _ := s.Latest(); latest.Detail == nil {
		t.Error("the newest sample lost its Detail — a dashboard's current figures draw exactly that one")
	}
	for _, sample := range samples {
		if len(sample.WaitEvents) != 1 || sample.Processes != nil {
			t.Fatal("a stored sample lost its wait events or keeps the processes' statements")
		}
	}
	if samples[0].Detail != nil {
		t.Error("the oldest sample still carries its full-fidelity Detail")
	}
	// Dropping Detail must not touch what History plots.
	if samples[0].Databases.CommitsSec == 0 && samples[1].Databases.CommitsSec == 0 {
		t.Error("pruning Detail also cleared the aggregate series")
	}
}

func TestStoreSeriesIsOldestFirst(t *testing.T) {
	var s Store
	start := time.Date(2026, 8, 6, 12, 0, 0, 0, time.UTC)
	for i := range 5 {
		s.Append(sampleAt(start.Add(time.Duration(i)*time.Second), float64(i*10)))
	}

	got := s.Series(func(sample Sample) float64 { return sample.Databases.CommitsSec })
	want := []float64{0, 10, 20, 30, 40}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("series = %v, want %v", got, want)
		}
	}
}

func TestStoreEmptyAndReset(t *testing.T) {
	var s Store
	if _, ok := s.Latest(); ok {
		t.Error("an empty store reported a latest sample")
	}
	if len(s.Series(func(Sample) float64 { return 1 })) != 0 {
		t.Error("an empty store produced a non-empty series")
	}

	s.Append(sampleAt(time.Now(), 1))
	s.Reset()
	if s.Len() != 0 {
		t.Error("Reset left samples behind")
	}
}
