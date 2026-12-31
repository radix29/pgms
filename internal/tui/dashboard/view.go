package dashboard

import (
	"time"

	"github.com/radix29/tuikit/charts"
)

// Header is the identification strip the dashboards carry: the server
// watched, its release, and the moment on screen.
type Header struct {
	Instance   string
	Version    string
	Host       string
	SampleTime string
	// SampleAt supplies the fixed refresh heading's local time and UTC offset;
	// SampleTime stays the chart/pin clock label.
	SampleAt time.Time
	// Resolution names the sampling interval ("2 sec"), shown beside the sample
	// time so it's clear what one column covers.
	Resolution string
	// Status is a non-fatal collector message (a failed tick) shown in the
	// header so collected data stays readable.
	Status string
	// Paused marks the collector stopped: the numbers are retained, not live.
	Paused bool

	SampleTimeLabel string
}

// HistoryView is everything the History dashboard draws: one series set per
// panel, each ordered oldest sample first.
//
// Every field may be empty. A panel with no series renders its frame and axis
// only: one unavailable metric must not blank the dashboard around it.
type HistoryView struct {
	Header Header

	// Interval is the time one bucket covers, which the time scale under each
	// chart counts back in. Zero leaves the sample time alone, no scale.
	Interval time.Duration

	// Times are the buckets' clock times, oldest first, aligned with every
	// series. They label a tooltip's sample; an empty or short slice omits it.
	Times []string

	// SERVER ACTIVITY section, the overview.
	Sessions     []charts.Series // sessions by state — stacked
	Transactions []charts.Series // commits, rollbacks per second — stacked, their sum TPS
	CacheHit     []charts.Series // shared buffer hit percentage
	Tuples       []charts.Series // tuples returned, fetched, written per second
	TempFiles    []charts.Series // temporary file MB per second
	ActivityKPIs []charts.KPI

	// WAITS section, full width: the working sessions by wait_event_type,
	// stacked, so the column height is the active load.
	Waits     []charts.Series
	WaitsKPIs []charts.KPI

	// DATA I/O section.
	IOThroughput []charts.Series // read, write, extend MB/sec
	IOLatency    []charts.Series // ms/read, ms/write
	// IOTimingOff is track_io_timing off: the latency panel says so rather
	// than plot a flat 0 ms that reads as fast storage.
	IOTimingOff          bool
	IOLatencyUnavailable bool            // timing was enabled, but this interval cannot be compared
	BlockLookups         []charts.Series // shared buffer hits, blocks read per second
	IOKPIs               []charts.KPI

	// CHECKPOINTS / WAL section.
	BuffersWritten []charts.Series // by checkpoints, background writer, backends — stacked
	WAL            []charts.Series // WAL MB/sec
	WALWrites      []charts.Series // WAL writes, syncs per second
	CheckpointKPIs []charts.KPI
}

// BarPanel is one group of bars plus the range they are read against. The zero
// Scale auto-scales to the largest bar, meaningful only for comparable bars: a
// single-bar panel needs an explicit range, or the bar fills it at any value.
type BarPanel struct {
	Bars  []charts.Bar
	Scale charts.Scale
}

// WaitsView is what the Waits tab's chart pane draws: the working sessions over
// the retained history by wait type and by wait event, and how many of them ran
// on a CPU. The tab's ranked events and working sessions are grids, not part of
// this view.
//
// Every field may be empty, and an empty one blanks only its own panel.
type WaitsView struct {
	Header Header

	// Interval and Times describe the plotted buckets, as on HistoryView.
	Interval time.Duration
	Times    []string

	// WORKING SESSIONS section.
	Types     []charts.Series // wait types — stacked
	TopEvents []charts.Series // the commonest wait events plus the rest — stacked
	LoadKPIs  []charts.KPI

	// CPU OR WAITING section.
	Now     BarPanel        // the newest sample by wait type
	CPU     []charts.Series // CPU's share of the working sessions
	CPUKPIs []charts.KPI
}

// SampleView is everything the Sample dashboard draws: the current values,
// not a history of them. The figures are pre-formatted: this package draws
// text, number formatting is the caller's.
type SampleView struct {
	Header Header

	// SERVER ACTIVITY section.
	Sessions      string // client sessions counted by state
	Blocked       string
	Hidden        string // sessions whose state the role may not see; empty for none
	TPS           string
	TempMB        string // temporary file MB per second
	SessionStates BarPanel
	Transactions  BarPanel // commits, rollbacks
	CacheHit      BarPanel // hit percentage
	Tuples        BarPanel // returned, fetched, inserted, updated, deleted

	// WAITS section.
	Load       string // working sessions at the read
	CPUPct     string // CPU's share of them
	Waits      BarPanel
	WaitEvents BarPanel // the commonest wait events, labelled rows

	// DATA I/O section.
	ReadMB               string
	WriteMB              string
	IOThroughput         BarPanel // read, write, extend MB/sec
	IOLatency            BarPanel // ms/read, ms/write
	IOTimingOff          bool     // see HistoryView.IOTimingOff
	IOLatencyUnavailable bool
	DatabaseReads        BarPanel // the databases reading most blocks, labelled rows

	// CHECKPOINTS / WAL section.
	TimedCheckpoints     string
	RequestedCheckpoints string
	WALMB                string
	BuffersWritten       BarPanel // by checkpoints, background writer, backends
	WAL                  BarPanel // records, full-page images per second
	WALWrites            BarPanel // writes, syncs per second
}
