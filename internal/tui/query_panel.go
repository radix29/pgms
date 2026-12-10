package tui

import (
	"path/filepath"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/gokit/textenc"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/format"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/pgms/internal/tui/sqledit"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/controls/editor"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
	"github.com/radix29/tuikit/theme"
)

// query_panel.go is the query window (P9.4): gossms's QueryPanel at
// 1613e24866d7 adapted. A SQL editor above a results area, separated by a
// resizable Splitter; once a query has run, the results area grows a tab
// bar, one tab per result set plus Messages (command tags, notices,
// errors). The run itself is query_panel_exec.go, drawing
// query_panel_draw.go, input query_panel_input.go, the tabs
// query_panel_tabs.go, Results To Text query_panel_text.go, Results To File
// query_panel_export.go, a grid's sort query_panel_sort.go. Files are
// app_panel_actions.go, Format Document format_document.go; plans come with
// P12.

// ResultsMode selects how a query panel shows a run's result sets, as
// SSMS's Query > Results To Grid/Text/File.
type ResultsMode int

const (
	ResultsModeGrid ResultsMode = iota
	ResultsModeText
	ResultsModeFile
)

// QueryPanel holds a SQL editor and its results, on a session of its own.
// It implements layout.Panel.
type QueryPanel struct {
	rect     core.Rect
	title    string
	editor   *editor.Editor
	results  *controls.DataGrid
	messages *editor.Editor // read-only; backs the Messages tab
	// resultsText is read-only and backs a result set's tab under Results To
	// Text (textTabActive).
	resultsText *editor.Editor
	splitter    *layout.Splitter
	active      bool
	app         *App
	// lang is what the editor's text is written in: it picks the highlighter
	// and Edit > Format Document's formatter, and only SQL runs. Set only
	// through setLanguage, so the two never disagree; the zero value, SQL,
	// matches NewQueryPanel's editor.
	lang format.Language
	// resultsMode is Query > Results To Grid/Text/File's choice for this
	// panel; runMode is the one the run in flight or the last run started
	// with, which the menu can change mid-run.
	resultsMode, runMode ResultsMode

	// resultsShown is false until the first run, or the first notice a run
	// attempt leaves (showResultsPane): until then the editor takes the
	// whole panel, as in SSMS. Once shown, the pane stays.
	resultsShown bool

	// conn is the panel's own connection (db.RoleQuery), dialled from the
	// Object Explorer connection it was opened on: IntelliSense reads
	// through its pool. nil = never connected; it may outlive a disconnect,
	// so Reconnect has its options to redial with.
	conn *db.ServerConn
	// session is the one session every run of this panel executes on,
	// opened on conn; nil exactly when conn is nil or closed.
	session *query.Session
	// database is the session's current_database(). Fixed by the
	// connection: PostgreSQL has no USE (docs/ui-rules.md), so the
	// toolbar's picker opens a new one (changeDatabase).
	database string
	// pid is the session's backend process id, shown in the connection bar.
	pid uint32
	// settings is the session's search_path, statement_timeout and
	// current_schemas as last read (after every run), shown on the session
	// toolbar; pins are the settings chosen there, set again on the tab's
	// next session (query_panel_session.go).
	settings query.Settings
	pins     []sessionPin
	// manualCommit is the toolbar's Autocommit off: each run opens a
	// transaction block as psql's AUTOCOMMIT off does.
	manualCommit bool
	// sessionTools is the session settings toolbar, on row toolRect under
	// the connection bar.
	sessionTools controls.ToolRow
	toolRect     core.Rect
	// tx is the session's transaction state after its last statement,
	// read from pgconn, never guessed (docs/ui-rules.md). It decides whether
	// closing, reconnecting or quitting asks to commit first.
	tx query.TxStatus

	// connectingTo is the server connectForQueryPanel is still dialling for
	// this panel, "" when none; connectingDB the database it asked for.
	connectingTo, connectingDB string
	// profile is the saved profile conn was opened from, "" for none: the
	// connection bar's name for the server.
	profile string

	filePath  string // last path opened or saved; "" if never saved
	savedText string // editor text as of the last save/load; compared by Dirty; set only by markSaved
	// fileEnc and fileEOL are how the opened file was encoded on disk, so
	// Save writes it back in the same shape rather than converting to
	// LF-separated UTF-8. Zero values suit a panel with no file
	// (decodeTextFile).
	fileEnc textenc.Encoding
	fileEOL textenc.EOL
	// dirty caches Dirty's answer for document version dirtyVer; dirtyValid
	// false forces a recompute (markSaved clears it).
	dirty      bool
	dirtyVer   uint64
	dirtyValid bool

	// sorts is the column order picked for each grid tab of result, with a
	// header click or the cell menu (query_panel_sort.go).
	sorts resultSorts

	// sortRun sorts a set too large to sort on the UI goroutine, and
	// sortRunKey is the order it is producing.
	sortRun    latest
	sortRunKey sortRunKey

	// formatRun is a Format Document too large for the UI goroutine, and
	// formatJob what it read (format_document.go); nil when none is running.
	formatRun latest
	formatJob *formatJob

	result    *query.Result // last run's result; nil until the first
	activeTab int           // 0..len(result.Sets)-1 = grids; len(result.Sets) = Messages
	tabRect   core.Rect     // the results tab bar's row; zero while hidden

	// statusRect is the results area's bottom row, where drawResultsStatus
	// paints the status line on the Messages tab (the grid draws its own).
	statusRect core.Rect

	// execStart is when the run in flight began, for the elapsed timer the
	// execDone ticker repaints.
	execStart time.Time
	// progress is the run in flight's live row counter, nil otherwise.
	progress *query.Progress
	// resultsNotice is a one-shot message ("No query to execute") outranking
	// the computed status line until the next run starts.
	resultsNotice string

	// messageErrorLines, messageLines and messageCols are, per rendered
	// line of the Messages tab, whether it belongs to an error, the 1-based
	// editor line that error points at (0 for none) and the 0-based column
	// on it. messageNotices is the notice the line belongs to, nil for any
	// other message.
	messageErrorLines []bool
	messageLines      []int
	messageCols       []int
	messageNotices    []*pgconn.Notice
	// wentToLine is set by goToMessageLine, so the click that called it
	// leaves focus in the editor.
	wentToLine bool

	// resultsFocused tracks which sub-region gets keyboard input: the
	// editor (false) or the results area (true).
	resultsFocused bool

	// dragZone is the sub-region that claimed the Button1 press being held.
	dragZone core.Gesture[queryDragZone]

	// textMemo is the last Results To Text rendering and what it was
	// rendered from, so switching tabs back does not format again.
	textMemo struct {
		key   textKey
		lines *editor.LineBuffer
	}
	// textRun formats a set too large to format on the UI goroutine, and
	// textRunKey is the rendering it is formatting.
	textRun    latest
	textRunKey textKey
	executing  bool
	cancel     func()
	// ending is "Committing" or "Rolling back" while endTransaction holds
	// the latch with no cancel, "" otherwise.
	ending string
	// execDone is closed when the run's goroutine exits, stopping the
	// elapsed-time ticker.
	execDone chan struct{}
}

// queryDragZone names the QueryPanel sub-region owning a mouse gesture.
type queryDragZone int

const (
	qZoneSplitter queryDragZone = iota
	qZoneTools
	qZoneTabs
	qZoneEditor
	qZoneResults
	qZoneUnclaimed
)

// NewQueryPanel creates an unconnected query panel titled title.
func NewQueryPanel(app *App, title string) *QueryPanel {
	results := controls.NewDataGrid()
	results.SetCellCursor(true)
	results.SetRowNumbers(true)
	results.SetTrailingSeparator(theme.Active().ShowGridTrailingSeparator)
	results.OnCopyRequest = app.copyWithStatus
	results.OnRowDoubleClick = func(int) { results.ShowValue() }
	p := &QueryPanel{
		app:      app,
		title:    title,
		editor:   editor.NewEditor(sqledit.Highlighter(theme.Active())),
		results:  results,
		splitter: layout.NewStackSplitter("─── Results ─── " + layout.ResizeHint),
	}
	results.SetStatusStyle(p.resultsStatusStyle)
	p.buildSessionTools()
	p.editor.SetIndentWidth(app.cfg.IndentWidth)
	p.editor.SetIndentRule(sqledit.IndentRule)
	sqledit.Configure(p.editor)
	p.editor.SetCurrentLineHighlight(true)
	p.messages = editor.NewEditor(p.messagesHighlighter)
	p.messages.SetReadOnly(true)
	p.messages.OnDoubleClick = p.goToMessageLine
	p.messages.OnRightClick = func(x, y int) { app.showClipboardMenu(p.messages, x, y) }
	p.resultsText = editor.NewEditor(nil)
	p.resultsText.SetReadOnly(true)
	p.resultsText.SetIndentWidth(app.cfg.IndentWidth)
	p.resultsText.OnRightClick = func(x, y int) { app.showClipboardMenu(p.resultsText, x, y) }
	// A json, xml or picture cell opens in a panel of its own instead of the
	// grid's popup, decided by the column's type OID (cell_value.go).
	results.OnShowValue = func(col int, column, value string) bool {
		return app.openCellValuePanel(p.columnKind(col), column, value)
	}
	results.OnHeaderClick = p.sortResultsByColumn
	results.OnMenuItems = p.resultMenuItems
	results.OnGridMenuItems = p.gridExportMenuItems
	p.editor.OnRightClick = func(x, y int) { app.showClipboardMenu(p.editor, x, y) }
	app.installCompletion(p.editor, func() (*db.ServerConn, string) { return p.conn, p.database }).path = p.sessionPath
	return p
}

// Title returns the panel's tab title: the file's base name once associated
// with one, otherwise the counter-based "Query N".
func (p *QueryPanel) Title() string {
	if p.filePath != "" {
		return filepath.Base(p.filePath)
	}
	return p.title
}

// FilePath returns the path this panel was last opened from or saved to, ""
// if never.
func (p *QueryPanel) FilePath() string { return p.filePath }

// markSaved records the editor's current text as the saved state. Every
// write of savedText goes through here, so the Dirty cache never answers for
// the old baseline.
func (p *QueryPanel) markSaved() {
	p.savedText = p.editor.Text()
	p.dirtyValid = false
}

// Text is the editor's text, for EmergencySave (recoverablePanel).
func (p *QueryPanel) Text() string { return p.editor.Text() }

// Dirty reports whether the editor holds changes not yet saved to filePath,
// or any content at all for a panel never saved (layout.Dirty, the tab's
// "*"). Cached per document version: the tab bar asks every frame, and a
// recompute walks the document rather than building Text(). Text, not
// versions: undoing back to the saved text reads as clean.
func (p *QueryPanel) Dirty() bool {
	doc := p.editor.Document()
	if v := doc.Version(); !p.dirtyValid || v != p.dirtyVer {
		p.dirty = !docEquals(doc, p.savedText)
		p.dirtyVer, p.dirtyValid = v, true
	}
	return p.dirty
}

// docEquals reports whether doc's text is s (doc's lines joined by '\n', as
// Editor.Text builds it) without building that string.
func docEquals(doc *editor.Document, s string) bool {
	pos := 0
	for i := range doc.Len() {
		if i > 0 {
			if pos >= len(s) || s[pos] != '\n' {
				return false
			}
			pos++
		}
		for _, r := range doc.Line(i) {
			if !utf8.ValidRune(r) {
				r = utf8.RuneError // what string(line) writes for it
			}
			c, n := utf8.DecodeRuneInString(s[pos:])
			if n == 0 || c != r {
				return false
			}
			pos += n
		}
	}
	return pos == len(s)
}

// SetBounds positions the panel and lays out the editor, splitter and
// results.
func (p *QueryPanel) SetBounds(x, y, w, h int) {
	p.rect = core.Rect{X: x, Y: y, W: w, H: h}
	// Row 0 is the connection bar, row 1 the session toolbar; the splitter
	// manages everything below them.
	p.toolRect = core.Rect{X: x, Y: y + 1, W: w, H: 1}
	p.splitter.SetBounds(x, y+queryPanelHeaderRows, w, h-queryPanelHeaderRows)
	p.layoutChildren()
	p.layoutSessionTools()
}

// queryPanelHeaderRows is the connection bar and the session toolbar.
const queryPanelHeaderRows = 2

// layoutSessionTools places the toolbar's cells for their current labels.
func (p *QueryPanel) layoutSessionTools() {
	p.refreshSessionLabels()
	p.sessionTools.Layout(p.toolRect, "")
}

func (p *QueryPanel) layoutChildren() {
	if !p.resultsShown {
		p.editor.SetBounds(p.rect.X, p.rect.Y+queryPanelHeaderRows, p.rect.W, p.rect.H-queryPanelHeaderRows)
		p.tabRect, p.statusRect = core.Rect{}, core.Rect{}
		return
	}
	top := p.splitter.FirstRect()
	bottom := p.splitter.SecondRect()
	p.editor.SetBounds(top.X, top.Y, top.W, top.H)
	// Once a result exists, the results area's first row is its tab bar.
	respY, respH := bottom.Y, bottom.H
	if p.result != nil && bottom.H > 1 {
		p.tabRect = core.Rect{X: bottom.X, Y: bottom.Y, W: bottom.W, H: 1}
		respY, respH = bottom.Y+1, bottom.H-1
	} else {
		p.tabRect = core.Rect{}
	}
	// The grid draws its own status line on its last row; Messages gets one
	// row less and drawResultsStatus paints the same line there.
	p.statusRect = core.Rect{}
	msgH := respH
	if respH > 1 {
		msgH = respH - 1
		p.statusRect = core.Rect{X: bottom.X, Y: respY + respH - 1, W: bottom.W, H: 1}
	}
	p.results.SetBounds(bottom.X, respY, bottom.W, respH)
	p.messages.SetBounds(bottom.X, respY, bottom.W, msgH)
	p.resultsText.SetBounds(bottom.X, respY, bottom.W, msgH)
}

// SetResultsMode changes how results show (Query > Results To …); the
// active tab re-renders at once, so Grid and Text apply to the result on
// screen. File applies from the next run.
func (p *QueryPanel) SetResultsMode(m ResultsMode) {
	p.resultsMode = m
	label := map[ResultsMode]string{
		ResultsModeGrid: "Results To Grid",
		ResultsModeText: "Results To Text",
		ResultsModeFile: "Results To File",
	}[m]
	p.renderActiveTab()
	p.app.setStatus(label + " selected for " + p.Title())
}

// showResultsPane lays out the results area below the editor; see
// resultsShown.
func (p *QueryPanel) showResultsPane() {
	if p.resultsShown {
		return
	}
	p.resultsShown = true
	p.layoutChildren()
}

// SetActive marks this panel as focused.
func (p *QueryPanel) SetActive(v bool) {
	p.active = v
	p.syncFocusVisuals()
}

// editorHasFocus and resultsHasFocus report whether that sub-region holds
// keyboard focus; both need the panel itself focused.
func (p *QueryPanel) editorHasFocus() bool  { return p.active && !p.resultsFocused }
func (p *QueryPanel) resultsHasFocus() bool { return p.active && p.resultsFocused }

// syncFocusVisuals applies editorHasFocus/resultsHasFocus to the editor's
// cursor, the grid's selection and the Messages cursor, so at most one
// sub-region shows as focused.
func (p *QueryPanel) syncFocusVisuals() {
	p.editor.Focus(p.editorHasFocus())
	p.results.Focus(p.resultsHasFocus())
	p.messages.Focus(p.resultsHasFocus())
	p.resultsText.Focus(p.resultsHasFocus())
}

// setResultsFocused moves keyboard focus between the editor and results.
func (p *QueryPanel) setResultsFocused(v bool) {
	p.resultsFocused = v
	p.syncFocusVisuals()
}

// activeResultSet returns the result set the active tab shows, or ok false
// when the active tab is Messages or there is no result.
func (p *QueryPanel) activeResultSet() (query.ResultSet, bool) {
	if p.result == nil || p.activeTab < 0 || p.activeTab >= len(p.result.Sets) {
		return query.ResultSet{}, false
	}
	return p.result.Sets[p.activeTab], true
}

// FocusedClipboardTarget implements core.ClipboardHost: Copy/Cut/Paste act
// on the editor, or on the results area's widget showing.
func (p *QueryPanel) FocusedClipboardTarget() core.ClipboardTarget {
	if !p.resultsFocused {
		return p.editor
	}
	if p.onMessagesTab() {
		return p.messages
	}
	if p.textTabActive() {
		return p.resultsText
	}
	if _, ok := p.activeResultSet(); ok {
		return p.results
	}
	return nil
}
