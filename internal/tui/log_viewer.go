package tui

import (
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
	"github.com/radix29/tuikit/widgets"
)

// log_viewer.go is the Server Log viewer: gossms's Log File Viewer
// (log_viewer*.go at 1613e24866d7) ported over pgmo's server log (P6.4) —
// one panel per connection showing one file of the log directory, or several
// merged into one time-sorted grid, and following the current file as the
// collector writes it. This file holds state, construction and layout; see
// log_viewer_toolbar.go, _load.go (the read, follow and rotate), _rows.go
// (grid rows), _files.go (file selection and export), _draw.go and
// _input.go.
//
// gossms's families (SQL Server, Agent, Database Mail) are the log's file
// formats here: the collector writes the same entries once per format in
// log_destination, so a format is chosen and its files listed, and files of
// two formats are never merged (every entry would appear twice). Its Search
// dialog has no counterpart: xp_readerrorlog searched server-side, while
// pg_read_binary_file returns bytes, so the file is read and the Filter
// field narrows it (docs/decisions.md § Server Log viewer).

// logReadTimeout bounds one listing or one file's read.
const logReadTimeout = 60 * time.Second

// logReadChunk is one pg_read_binary_file call's length, and logReadLimit
// how much of one file is read: its last logReadLimit bytes, the parser
// resynchronising on the first whole entry. log_rotation_size defaults to
// 10 MB, so a file the collector rotates by size is read whole.
const (
	logReadChunk = 1 << 20
	logReadLimit = 16 << 20
)

// logFollowInterval is how often Follow reads what the collector wrote
// since.
const logFollowInterval = 2 * time.Second

// logFilterLabel and logFilterWidth size the toolbar's filter field, the only
// editable control on the row: it takes whatever the selectors and buttons
// leave, down to this floor.
const (
	logFilterLabel = "Filter:"
	logFilterWidth = 24
)

// logFormats are the file formats the panel offers, in the order its Format
// selector lists them; logFormatPreference the order the first read picks
// one in: csvlog and jsonlog carry every field of an entry, stderr only what
// log_line_prefix writes.
var (
	logFormats          = []pgmo.LogFormat{pgmo.LogStderr, pgmo.LogCSV, pgmo.LogJSON}
	logFormatPreference = []pgmo.LogFormat{pgmo.LogCSV, pgmo.LogJSON, pgmo.LogStderr}
)

// logRow is one entry together with the file it was read from, which a
// merged grid has to name (File column, details pane). at is what it sorts
// by: the entry's time, or for a line the server did not format (a child
// process's output, no prefix) the time of the entry before it in its file,
// so it stays where it was written.
type logRow struct {
	entry *pgmo.LogEntry
	file  string
	at    time.Time
}

// logFileError is one selected file that could not be read. A merged read
// reports these beside what did come back.
type logFileError struct {
	file string
	err  error
}

// logClip is a file read from past its start: its last logReadLimit bytes
// of size.
type logClip struct {
	file string
	size int64
}

// logTail is where Follow continues a file: the parser the read left, which
// holds a partial line or a stderr entry still taking continuation lines,
// and whether the bytes fed so far ended at a line's end (only then may an
// entry it holds be flushed: the collector writes an entry whole, so at a
// line's end no continuation line is still to come).
type logTail struct {
	file   *pgmo.LogFile
	parser *pgmo.LogParser
	atEOL  bool
	last   time.Time // the last row's at, for a following unformatted line
}

// LogViewer is the Server Log panel: a grid of one or more log files'
// entries over a details pane showing the selected entry in full.
//
// Reads run on the Object Explorer connection's pool, each a one-shot query
// bounded by logReadTimeout, as gossms's on its host connection.
type LogViewer struct {
	viewerPanel

	app  *App
	conn *db.ServerConn

	// format is the file format the selectors address: the one whose files
	// the file selector lists. formatSet reports it chosen — by the user or
	// by the first read (logFormatPreference among the formats written).
	format    pgmo.LogFormat
	formatSet bool

	// sel is the set of files on screen by name, all of format, newest
	// first; empty means the current file of format, which the next read
	// resolves.
	sel []string

	// pending is the file checklist's working copy, applied as a set.
	pending []string

	// readErrs are the selected files the last read could not fetch; clips
	// the ones read from past their start.
	readErrs []logFileError
	clips    []logClip

	// info is how the server logs and what the role may do, from the last
	// read; files the log directory's listing (every format), newest first.
	info  *pgmo.ServerLog
	files []*pgmo.LogFile

	// entries is everything read, merged and sorted newest first; shown is
	// the filtered subset the grid is built from.
	entries []logRow
	shown   []logRow

	// follow reads what the collector writes to the current file every
	// logFollowInterval; tail is where (nil while the selection is not the
	// single current file). followGen stops a superseded tick chain.
	follow    bool
	tail      *logTail
	followGen int
	closed    bool

	filter *widgets.InputField

	// filterFocused sends keys to the filter field instead of the grid. Tab
	// toggles it, a click in either claims it.
	filterFocused bool

	// toolsEnd is the column just past the last laid-out cell, where the
	// filter field starts.
	toolsEnd int

	// detailCache is the last detailLines result, valid for the entry and
	// width it was built at.
	detailCache      []string
	detailCacheEntry *pgmo.LogEntry
	detailCacheWidth int

	// read guards the in-flight read or follow step: a superseded result
	// applies only if still the most recent, and Close cancels it.
	read latest
	busy bool

	dragZone core.Gesture[logDragZone]
}

// logDragZone names the LogViewer sub-region that owns the in-progress mouse
// gesture; see QueryPanel.dragZone.
type logDragZone int

const (
	lZoneSplitter logDragZone = iota
	lZoneGrid
	lZoneFilter
	lZoneToolbar
	// lZoneUnclaimed is a press no sub-region wanted. It still owns the
	// gesture, so tcell's repeats while the button is held are swallowed.
	lZoneUnclaimed
)

// NewLogViewer creates the panel for one server connection, pointed at the
// current file of the preferred format. Nothing is read until Load runs.
func NewLogViewer(app *App, sc *db.ServerConn) *LogViewer {
	lv := new(LogViewer{
		viewerPanel: newViewerPanel(app, "─── Selected entry ─── "+layout.ResizeHint, 0.6),
		app:         app,
		conn:        sc,
		filter:      widgets.NewInputField(logFilterLabel, logFilterWidth, false),
	})
	// Message takes whatever the other columns leave.
	lv.grid.SetFillLastColumn(true)
	lv.buildTools()
	return lv
}

// Title returns the panel's tab title (Panel interface).
func (lv *LogViewer) Title() string { return "Server Log — " + lv.conn.Address() }

// SetActive marks this panel focused (Activatable interface).
func (lv *LogViewer) SetActive(v bool) {
	lv.active = v
	lv.grid.Focus(v && !lv.filterFocused)
	lv.filter.Focus(v && lv.filterFocused)
	lv.splitter.Focus(v)
}

// Close cancels any in-flight read and stops Follow. Called from
// App.closePanelAt; the connection belongs to App.
func (lv *LogViewer) Close() {
	lv.closed = true
	lv.followGen++
	lv.read.Cancel()
}

// SetBounds positions the panel: toolbar row, then grid and details pane
// either side of the splitter.
func (lv *LogViewer) SetBounds(x, y, w, h int) {
	lv.setShellBounds(x, y, w, h)
	lv.layoutTools()
}

// layoutTools places the toolbar cells, collapsing what does not fit into the
// "More ▾" menu, then the filter field in what is left. Unlike gossms's, the
// field's width is reserved while the row is at least twice as wide: a file
// name fills the File selector, and the buttons going behind More costs less
// than the filter going altogether.
func (lv *LogViewer) layoutTools() {
	// The field's width excludes its label and brackets, so the fit test adds
	// them back (widgets.InputField.Draw).
	need := core.DisplayWidth(logFilterLabel) + 1 + logFilterWidth + 2
	cells := lv.toolRect
	if cells.W >= 2*need {
		cells.W -= need + 1 // Layout's end is a column past its rect's last cell
	}
	x := lv.tools.Layout(cells, "")
	lv.toolsEnd = x
	if lv.toolRect.W > 0 && x+need <= lv.toolRect.Right() {
		lv.filter.SetBounds(x, lv.toolRect.Y)
		return
	}
	lv.filter.SetBounds(-1, -1)
	// A field parked off-screen must not keep focus: HandleKey routes on
	// filterFocused alone.
	if lv.filterFocused {
		lv.setFilterFocused(false)
	}
}

// filterVisible reports whether the filter field found room on the toolbar.
func (lv *LogViewer) filterVisible() bool { return lv.filter.Bounds().X >= 0 }
