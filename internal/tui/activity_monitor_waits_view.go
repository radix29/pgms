package tui

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/activity"
	"github.com/radix29/pgms/internal/tui/dashboard"
	"github.com/radix29/tuikit/charts"
)

// The Waits tab ranks what the History tab plots: one collector, one rate and
// Pause. PostgreSQL keeps no cumulative wait times, so where gossms ranks wait
// types by milliseconds this ranks wait events by sessions: how many were
// working on or waiting for each at the stored samples.

// waitEventStat is one wait event over the stored samples.
type waitEventStat struct {
	name     string  // activity.WaitEvent.Label
	sessions float64 // summed over the samples
	seen     int     // the samples it was in
	now      float64 // sessions at the newest sample
}

// waitEventStats totals every wait event of samples, most sessions first, and
// their sum. A sample is a picture of one instant, so each counts the same
// whatever its interval.
func waitEventStats(samples []activity.Sample) (stats []*waitEventStat, all *waitEventStat) {
	byName := map[string]*waitEventStat{}
	all = &waitEventStat{name: waitsAllEvents}
	for i, s := range samples {
		if len(s.WaitEvents) > 0 {
			all.seen++
		}
		for _, e := range s.WaitEvents {
			name := e.Label()
			st := byName[name]
			if st == nil {
				st = &waitEventStat{name: name}
				byName[name] = st
				stats = append(stats, st)
			}
			n := float64(e.Sessions)
			st.sessions += n
			st.seen++
			all.sessions += n
			if i == len(samples)-1 {
				st.now = n
				all.now += n
			}
		}
	}
	slices.SortFunc(stats, compareWaitStats)
	return stats, all
}

// compareWaitStats orders the ranking: most sessions over the samples first,
// then most now, then by name.
func compareWaitStats(a, b *waitEventStat) int {
	return cmp.Or(cmp.Compare(b.sessions, a.sessions), cmp.Compare(b.now, a.now), cmp.Compare(a.name, b.name))
}

// row is the stat in waitEventColumns, total being the sessions of every event
// over the n samples.
func (st *waitEventStat) row(meaning string, total float64, n int) []string {
	share := func(part, whole float64) string {
		if whole <= 0 {
			return ""
		}
		return fmt.Sprintf("%.1f", part*100/whole)
	}
	avg := st.average(n)
	return []string{st.name, number(st.now), averageSessions(avg), share(st.sessions, total),
		timesAverage(st.now, avg), share(float64(st.seen), float64(n)), meaning}
}

// average is the stat's sessions at a sample, over n of them.
func (st *waitEventStat) average(n int) float64 {
	if n == 0 {
		return 0
	}
	return st.sessions / float64(n)
}

// averageSessions formats an average; a quiet server's are far below one.
func averageSessions(v float64) string {
	if v < 10 {
		return fmt.Sprintf("%.2f", v)
	}
	return decimal(v)
}

// timesAverage is now as a multiple of its average.
func timesAverage(now, avg float64) string {
	if avg <= 0 {
		return ""
	}
	return fmt.Sprintf("%.1fx", now/avg)
}

// buildWaitsView turns the store into the Waits tab's charts, and hands its
// ranking to the pane's grid.
func (am *ActivityMonitor) buildWaitsView() dashboard.WaitsView {
	latest, ok := am.store.Latest()
	if !ok {
		return dashboard.WaitsView{}
	}
	samples := am.store.Samples()
	stats, all := waitEventStats(samples)
	am.waitsPane.setEvents(stats, all, len(samples), spanText(latest.At.Sub(samples[0].At)))

	_, green, _, _, _, _, _ := chartColors()
	avg := all.average(len(samples))
	v := dashboard.WaitsView{
		Times:     am.sampleTimes(),
		Types:     am.waitSeries(),
		TopEvents: am.topWaitSeries(stats),
		Now:       dashboard.BarPanel{Bars: waitBars(latest)},
		CPU: []charts.Series{{Label: "CPU %", Color: green, Values: am.store.Series(func(s activity.Sample) float64 {
			if s.Load() <= 0 {
				return math.NaN() // a share of nothing is no figure: a gap
			}
			return s.Waits[activity.WaitCPU] / s.Load() * 100
		})}},
		CPUKPIs: []charts.KPI{{Label: "CPU % of Working", Value: dashIfEmpty(cpuPctOfLoad(latest))}},
		LoadKPIs: []charts.KPI{
			{Label: "Now", Value: number(all.now)},
			{Label: "Average", Value: averageSessions(avg)},
			{Label: "Now/avg", Value: dashIfEmpty(timesAverage(all.now, avg))},
			{Label: "Blocked", Value: number(latest.Sessions.Blocked)},
		},
	}
	if latest.Sessions.Hidden > 0 {
		v.LoadKPIs = append(v.LoadKPIs, charts.KPI{Label: "Hidden", Value: number(latest.Sessions.Hidden)})
	}
	return v
}

// waitTopEvents is how many wait events the top-events chart names.
const waitTopEvents = 7

// topWaitSeries plots the commonest wait events and the rest as one. An event
// keeps its place and colour while it stays among them: by rank, two events
// trading places would swap colours on every refresh.
func (am *ActivityMonitor) topWaitSeries(stats []*waitEventStat) []charts.Series {
	slots := &am.waitsPane.chartEvents
	top := make([]string, 0, waitTopEvents)
	for _, st := range stats[:min(waitTopEvents, len(stats))] {
		top = append(top, st.name)
	}
	for i, name := range slots {
		if !slices.Contains(top, name) {
			slots[i] = ""
		}
	}
	for _, name := range top {
		if !slices.Contains(slots[:], name) {
			slots[slices.Index(slots[:], "")] = name
		}
	}

	cyan, green, yellow, blue, red, purple, neutral := chartColors()
	colors := [waitTopEvents]tcell.Color{yellow, red, blue, cyan, green, neutral, purple}
	samples := am.store.Samples()
	values := map[string][]float64{}
	for _, name := range top {
		values[name] = make([]float64, len(samples))
	}
	other := make([]float64, len(samples))
	for i, s := range samples {
		for _, e := range s.WaitEvents {
			if v := values[e.Label()]; v != nil {
				v[i] = float64(e.Sessions)
			} else {
				other[i] += float64(e.Sessions)
			}
		}
	}
	var out []charts.Series
	for i, name := range slots {
		if name != "" {
			out = append(out, charts.Series{Label: name, Color: colors[i], Values: values[name]})
		}
	}
	return append(out, charts.Series{Label: "Other events", Color: waitColors()[activity.WaitOther], Values: other})
}

// waitCPUAdvice explains a working session that waits on nothing.
const waitCPUAdvice = "Running on a CPU, or waiting for something the server does not report. More of them than the " +
	"machine has CPUs queue for one: look for the busiest statements in Top Queries."

// waitEventKey is the wait event an activity.WaitEvent.Label names; the zero
// key for CPU.
func waitEventKey(label string) waitKey {
	typ, name, ok := strings.Cut(label, ": ")
	if !ok {
		return waitKey{}
	}
	return waitKey{typ, name}
}

// waitMeaning is the ranking's short text for a wait event: a lock's name, the
// server's description (17+), else the first sentence about its type.
func waitMeaning(label string, descs waitDescs) string {
	k := waitEventKey(label)
	switch w, ok := lockWaits[k.name]; {
	case k == waitKey{}:
		return "Running, or waiting for something not reported"
	case k.typ == "Lock" && ok:
		return "Waiting for " + w.name
	case descs[k] != "":
		return strings.TrimSuffix(descs[k], ".")
	}
	first, _, _ := strings.Cut(waitTypes[k.typ], ". ")
	return strings.TrimSuffix(first, ".")
}

// waitAdvice is the line over the working sessions: what the selected wait event
// means and where to look.
func waitAdvice(label string, descs waitDescs) string {
	k := waitEventKey(label)
	if k == (waitKey{}) {
		return waitCPUAdvice
	}
	text := waitExplanation(k, descs)
	switch {
	case text == "":
		return "Nothing is known here about this wait event."
	case k.typ == "Lock":
		text += " The Blocking tab shows who is in the way."
	}
	return text
}

// readWaitsDescs reads the wait events' descriptions for the showing Waits tab
// where no grid tab's read has brought them (readProcTab). A read that failed is
// tried again with the next sample.
func (am *ActivityMonitor) readWaitsDescs() {
	conn := am.feedConn
	if am.tab != amTabWaits || am.waitDescsBusy || conn == nil || conn.Server == nil || am.waitDescsOf == conn.Server ||
		conn.IsEntra() && !conn.EntraActive() {
		return
	}
	am.waitDescsBusy = true
	am.app.safegoRepair("reading pg_wait_events", func() { am.waitDescsBusy = false }, func() {
		ctx, cancel := context.WithTimeout(conn.Server.Context(), procReadTimeout)
		defer cancel()
		descs, of := readWaitDescs(ctx, conn.Server)
		am.app.postAndWake(func() {
			am.waitDescsBusy = false
			if of == nil || am.feedConn != conn || !am.app.panelHosted(am) {
				return
			}
			am.waitDescs, am.waitDescsOf = descs, of
			am.waitsPane.describe()
		})
	})
}
