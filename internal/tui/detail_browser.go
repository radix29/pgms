package tui

import (
	"errors"
	"fmt"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	dbconn "github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
)

// detail_browser.go is Object Explorer Details (P8.4c), gossms's
// detail_browser.go at 765e0891e2a3: the always-present panel showing the
// selected Object Explorer node — a folder as a list of its objects, an
// object as a Property/Value record. What the pane fetches is in
// detail_browser_runs.go and detail_browser_loaders.go; its column sort,
// drill-down and Group by Schema views have files of their own.
//
// Its size columns and chart strip (P8.4c2) are detail_browser_backfill.go
// and detail_browser_charts.go. Left for later phases: the cell menu's
// Delete (P8.7, gossms's detail_browser_ops.go).

// DetailBrowser shows details of the selected Object Explorer node — a Panel
// wrapping controls.DataGrid with a title bar and the loading logic.
type DetailBrowser struct {
	rect   core.Rect
	title  string
	grid   *controls.DataGrid
	active bool

	// OnRefresh runs on a click of the title bar's refresh button. Nil makes
	// the button a no-op.
	OnRefresh func()

	// OnRowEnter opens the selected row's child after the grid declines plain
	// Enter, as a double-click does (gossms 8032d32); false when the row
	// names none.
	OnRowEnter func(row int) bool

	// refreshRect is the title bar's refresh button, positioned by SetBounds;
	// zero-width when the panel is too narrow to fit it.
	refreshRect core.Rect

	// dragZone is what claimed the current gesture's press — the grid, or the
	// panel itself (the refresh button) — and the rest of the gesture goes
	// there until release (the mouseDragging idiom), so a grid drag released
	// over the title bar can't leave the grid latched.
	dragZone core.Gesture[dbDragZone]

	// currentNode is the node ShowNodeDetails last displayed, so Invalidate can
	// tell whether to refetch immediately or just drop the cache entry.
	currentNode *explorerNode

	// cache holds the last successful fetch per node, so reselecting a node
	// already shown doesn't re-hit the network. Only a Refresh or a fresh node
	// forces a refetch (a folder reload replaces its children with new
	// *explorerNode values, which miss the cache). Final results only.
	cache map[*explorerNode]*detailResult

	// rowObjs is the object each grid row describes, parallel to the rows on
	// screen (see detailResult.objs); empty for a view whose rows are not
	// objects. Every path that changes the display resets it, so it never
	// describes the previous node's rows.
	rowObjs []nodeData

	// rowObjsNode is the node rowObjs was installed for: the drill-down
	// trusts rowObjs only for that node, and P8.7's Delete refuses when
	// it is not currentNode, so a reset missed on some new path costs the
	// action, not a DROP of the previous node's objects.
	rowObjsNode *explorerNode

	// charts are the composition bars drawn under the grid for the node on
	// screen (detail_browser_charts.go). Reset like rowObjs.
	charts []detailChart

	// tooltip is the chart readout pinned by the last click on the strip,
	// nil when none shows — see detail_browser_charts.go.
	tooltip *detailTooltip

	// sort is the column order the user picked with a header click
	// (detail_browser_sort.go) for the node on screen, and sorts the order
	// picked for every node, so reselecting one and a Refresh keep it. Keyed
	// by what the node stands for, not its pointer: a folder reload replaces
	// its children with new nodes, and the sort carries over to them. The
	// entries go with their connection (PurgeConn).
	sort  detailSort
	sorts map[nodeSortKey]detailSort

	// base is the list view on screen in its loader's order, and perm[i] the
	// base index of grid row i: what a re-sort reorders and where the cursor's
	// row went. Reset with rowObjs.
	base detailRows
	perm []int

	// reload is where the cursor was when the node on screen was refetched (a
	// Refresh), restored by the first rows the refetch shows (showRows).
	reload detailReload

	// run is the fetch lifecycle: which run's result is still wanted, and the
	// cancel that stops a superseded one's reads.
	run detailRuns

	// objectPane is the object view of a node whose type has one
	// (detail_browser_object_pane.go): a definition in place of the grid,
	// or the grid narrowed to a selector of folders beside a summary, over
	// an embedded browser. nil otherwise.
	objectPane *objectDetailPane

	// embedded marks the browser a composite's objectPane lists the
	// selected folder in: no title bar, no object view of its own, and a
	// double-click drills through the live tree's folder
	// (detail_browser_drill.go).
	embedded bool

	// settingRows is set while showRows installs rows, so the selector's
	// OnSelectRow waits for them all before showing a folder.
	settingRows bool

	// discardMouseGesture swallows the rest of a press held while the
	// object view came or went: the part that took it is gone.
	discardMouseGesture bool
}

// detailResult is a cached or in-flight-result payload for one node.
type detailResult struct {
	cols []string
	rows [][]string
	// objs identifies the object each row describes, for views whose rows
	// are objects: what the drill-down matches a tree child by, since a row is
	// [][]string and its Name cell only a rendering. nil elsewhere.
	objs []nodeData
	// charts are the composition bars drawn under the grid, empty for every
	// view but a database's record.
	charts []detailChart
	// fill is a list view's slow columns, still "…" in rows: the fetch
	// shows the rows, runs it, and caches the result once it has landed
	// (detail_browser_backfill.go). Never set on a cached result.
	fill *detailFill
	// definition is an object view's text (objectDetailConfig): the
	// definition, or why it could not be read.
	definition string
	// properties are a composite's metrics (objectDetailConfig.summary).
	properties [][]string
	err        error
}

// detailTitlePrefix is the panel's title, and its tab's, before a node is
// named in it.
const detailTitlePrefix = "Object Explorer Details"

// NewDetailBrowser creates a detail browser.
func NewDetailBrowser() *DetailBrowser {
	grid := controls.NewDataGrid()
	grid.SetCellCursor(true)
	grid.SetFrameEdges(true, true) // flush in the panel frame: docs/ui-rules.md § Panels
	// Numeric columns right-align.
	grid.SetAutoAlign(listAutoAlign)
	db := new(DetailBrowser{
		title: detailTitlePrefix,
		grid:  grid,
		cache: make(map[*explorerNode]*detailResult),
		sorts: make(map[nodeSortKey]detailSort),
		run:   detailRuns{pending: make(map[*explorerNode]int)},
	})
	// Here, not in App.newDetailBrowser: sorting is the pane's own, needing no app.
	grid.OnHeaderClick = db.sortByColumn
	// A composite's selector shows its selected folder below.
	grid.OnSelectRow = func(int) {
		if db.objectPane != nil && !db.settingRows {
			db.objectPane.selectFolder()
		}
	}
	db.showEmpty()
	return db
}

// listAutoAlign right-aligns a list view's numeric columns; a Property/Value
// record keeps every value left, as a mixed column of text and figures reads
// best.
func listAutoAlign(columns []string) func(cell string) controls.CellClass {
	if isPropertyValueColumns(columns) {
		return nil
	}
	return controls.ClassifyTextCell
}

// Title returns the panel title (Panel interface).
func (db *DetailBrowser) Title() string { return db.title }

// refreshButtonLabel is drawn at the right end of the title bar and
// clicking it runs OnRefresh.
const refreshButtonLabel = "[⟳]"

// SetBounds positions the panel, reserving the first row for the title bar
// and its right-aligned refresh button; an embedded browser has neither.
func (db *DetailBrowser) SetBounds(x, y, w, h int) {
	db.rect = core.Rect{X: x, Y: y, W: w, H: h}
	db.layout()
	db.refreshRect = core.Rect{}
	if !db.embedded {
		db.refreshRect = layout.TitleBarRightRect(db.rect, refreshButtonLabel)
	}
}

// SetActive marks this panel focused: the title bar's colour, and the
// grid's own, so the cursor's row draws as a selection rather than in the
// alternating-row grey an inactive grid falls back to.
func (db *DetailBrowser) SetActive(v bool) {
	db.active = v
	db.grid.Focus(v)
	if db.objectPane != nil {
		db.objectPane.focus(v)
	}
}

// close stops whatever the browser is loading, an embedded one's included:
// for a composite's child leaving with its pane.
func (db *DetailBrowser) close() {
	db.run.supersede()
	if p := db.objectPane; p != nil && p.child != nil {
		p.child.close()
	}
}

// Closable reports false: Object Explorer Details is a fixed, always-present
// panel, so the tab bar's [x] and Ctrl+W can't close it.
func (db *DetailBrowser) Closable() bool { return false }

// ShowNodeDetails loads detail data for node asynchronously: every fetch is a
// network round trip and this fires on every tree-selection change, so running
// it inline would freeze the app on each arrow key against a slow server. A
// node already shown is served from cache. Nil-safe like Invalidate.
//
// Whatever was in flight is cancelled first: this call supersedes it, same
// node or not.
func (db *DetailBrowser) ShowNodeDetails(app *App, node *explorerNode) {
	if db == nil {
		return
	}
	db.run.supersede()
	prev := db.currentNode
	// Before the reset below: a Refresh landing while the last one still
	// loads reads the cursor from db.reload (cursorForReload).
	reload := detailReload{}
	if prev == node {
		reload = db.cursorForReload()
	}
	db.currentNode = node
	db.prepareObjectPane(app, node)
	db.reload = detailReload{}
	db.sort = db.sorts[sortKeyOf(node)]

	if node == nil {
		db.showEmpty()
		return
	}

	db.title = detailTitle(app, node)
	sc := resolveConn(node)

	if !isConnected(sc) {
		// Not showEmpty: that rewrites the title, and this pane is showing a
		// node. Reached when a node outlives its connection's close: a
		// selection change queued behind one. File > Disconnect goes to
		// showEmpty (PurgeConn).
		db.resetForNewNode()
		db.grid.SetFillLastColumn(true)
		db.grid.SetData(propertyValueColumns, [][]string{{"Status", "Not connected"}})
		if db.objectPane != nil {
			db.objectPane.setStatus("-- Not connected.", "Not connected")
		}
		return
	}

	if cached, ok := db.cache[node]; ok {
		db.applyResult(cached)
		return
	}

	// A different node's rows must not stay on screen under "Loading...": the
	// fetch can take childFetchTimeout, and until it lands a double-click
	// would drill from those rows into this node. A Refresh of the node on
	// screen keeps its rows but not their objects, as nothing pins which of
	// them the reload removes.
	if prev == node {
		db.reload = reload
	}
	db.resetForNewNode()
	if prev != node {
		db.grid.SetFillLastColumn(false)
		db.grid.SetData(nil, nil)
	}
	db.grid.SetStatus("Loading...")
	ctx, seq := db.run.begin(sc.Server.Context(), node)
	db.fetch(ctx, app, sc, node, seq)
}

// isConnected reports whether sc is an open connection; nil-safe.
func isConnected(sc *dbconn.ServerConn) bool { return sc != nil && sc.IsOpen() }

// showEmpty resets the panel to its nothing-selected state.
func (db *DetailBrowser) showEmpty() {
	db.prepareObjectPane(nil, nil)
	db.title = detailTitlePrefix
	db.grid.SetFillLastColumn(false)
	db.grid.SetData([]string{"Name", "Type"}, nil)
	db.resetForNewNode()
}

// resetForNewNode drops everything that described the node leaving the
// screen. applyResult and postPartial reset the same fields by installing new
// ones; every path that installs none (showEmpty, and the "Not connected" and
// loading branches of ShowNodeDetails) calls this instead.
//
// setCharts, not `db.charts = nil`: it also re-splits the panel, giving the
// grid the rows the strip held, and drops the pinned tooltip, which nothing
// else clears.
func (db *DetailBrowser) resetForNewNode() {
	db.rowObjs, db.rowObjsNode = nil, nil
	db.clearRows()
	db.setCharts(nil)
}

// applyResult renders a completed (cached or freshly finished) result.
func (db *DetailBrowser) applyResult(r *detailResult) {
	if r.err != nil {
		db.reload = detailReload{}
		db.setRowObjects(nil, nil)
		db.clearRows()
		db.setCharts(nil)
		db.grid.SetError(displayError(r.err))
		if db.objectPane != nil {
			db.objectPane.setStatus(definitionErrorText(r.err), displayError(r.err).Error())
		}
		return
	}
	if p := db.objectPane; p != nil && p.child == nil {
		db.resetForNewNode()
		p.setDefinition(r.definition)
		return
	}
	db.grid.SetFillLastColumn(isPropertyValueColumns(r.cols))
	db.setCharts(r.charts)
	db.showRows(r.cols, r.rows, r.objs)
	if db.objectPane != nil {
		db.objectPane.setResult(r)
	}
}

// setCharts installs the chart strip for what is now on screen and re-splits
// the panel: the strip's presence decides the grid's height, and the two are
// set together so a repaint never draws a grid over it.
func (db *DetailBrowser) setCharts(c []detailChart) {
	db.charts = c
	db.layout()
}

// setRowObjects installs the row-to-object mapping for what is now on screen,
// and refuses one that does not line up with the rows: a mapping one short
// would drill (and, from P8.7, delete) the *next* row's object. Losing the
// mapping is the safe failure.
func (db *DetailBrowser) setRowObjects(rows [][]string, objs []nodeData) {
	if len(objs) != len(rows) {
		db.rowObjs, db.rowObjsNode = nil, nil
		return
	}
	db.rowObjs, db.rowObjsNode = objs, db.currentNode
}

// propertyValueColumns are a single-record detail view's columns.
var propertyValueColumns = []string{"Property", "Value"}

// isPropertyValueColumns reports whether cols is the Property/Value shape of
// a single-record detail view rather than a list of rows, which decides
// whether the Value column stretches to fill the panel.
func isPropertyValueColumns(cols []string) bool {
	return len(cols) == 2 && cols[0] == "Property" && cols[1] == "Value"
}

// detailTitle names node in the pane's title; a server root saved under a
// profile leads with the profile name, as the tree root shows it.
func detailTitle(app *App, node *explorerNode) string {
	label := node.label
	if node.Parent == nil && node.data.Type == NodeServer && node.data.conn != nil {
		if profile := app.profileOf(node.data.conn.Opts); profile != "" {
			label = profile + " (" + label + ")"
		}
	}
	return fmt.Sprintf("%s — %s", detailTitlePrefix, label)
}

// displayError is err as a pane shows it in place of content: a permission
// refusal as the server's own sentence ("permission denied for table t")
// rather than the wrapped string pgmo returns; any other failure keeps its
// full text, because a truncated read reported as a permissions problem
// sends the user after the wrong thing.
func displayError(err error) error {
	if pe, ok := pgmo.AsPgError(err); ok && pgmo.IsPermissionDenied(err) {
		return errors.New(pe.Message)
	}
	return err
}

// Invalidate drops any cached detail data for node, so every Refresh action
// reaches the Details pane and not just the tree. A node on screen is
// refetched at once rather than on reselect. Nil-safe.
func (db *DetailBrowser) Invalidate(app *App, node *explorerNode) {
	if db == nil {
		return
	}
	if p := db.objectPane; p != nil && p.child != nil {
		// The composite's own Refresh refreshes its folders too; a change
		// to one of its folders, its metrics with it (a column dropped).
		if node == db.currentNode {
			p.child.InvalidateWhere(app, func(*explorerNode) bool { return true })
		} else if same := sameDetailNode(node); p.matches(same) {
			p.child.InvalidateWhere(app, same)
			delete(db.cache, db.currentNode)
			db.run.forget(db.currentNode)
			db.ShowNodeDetails(app, db.currentNode)
		}
	}
	delete(db.cache, node)
	db.run.forget(node)
	if db.currentNode == node {
		db.ShowNodeDetails(app, node)
	}
}

// sameDetailNode matches the nodes standing for what node does: the same
// connection and key, a composite's own folder nodes included.
func sameDetailNode(node *explorerNode) func(*explorerNode) bool {
	if node == nil {
		return func(*explorerNode) bool { return false }
	}
	sc, key := resolveConn(node), node.data.key()
	return func(n *explorerNode) bool { return resolveConn(n) == sc && n.data.key() == key }
}

// InvalidateWhere drops every cached and pending entry whose node matches,
// and refetches the one on screen: Invalidate for a change that stales a
// class of nodes.
//
// The predicate runs over cached nodes and over currentNode separately: a
// node whose fetch failed or is in flight has no cache entry and is still
// the one on screen.
func (db *DetailBrowser) InvalidateWhere(app *App, match func(*explorerNode) bool) {
	if db == nil {
		return
	}
	// A composite whose folder changed refetches too, for its metrics.
	folderChanged := false
	if p := db.objectPane; p != nil && p.child != nil {
		folderChanged = p.matches(match)
		p.child.InvalidateWhere(app, match)
	}
	for node := range db.cache {
		if match(node) {
			delete(db.cache, node)
			db.run.forget(node)
		}
	}
	for node := range db.run.pending {
		if match(node) {
			db.run.forget(node)
		}
	}
	if cur := db.currentNode; cur != nil && (match(cur) || folderChanged) {
		delete(db.cache, cur)
		db.run.forget(cur)
		db.ShowNodeDetails(app, cur)
	}
}

// Forget drops every cached and pending entry for nodes that have left the
// tree (the tree's OnRelease, set in NewObjectExplorer, calls it for the
// nodes a Reload replaced or a disconnect removed), so neither map holds
// them alive until the connection closes. Nothing is refetched: a node on
// screen that is among them is about to be reselected away from. Nil-safe.
func (db *DetailBrowser) Forget(nodes []*explorerNode) {
	if db == nil {
		return
	}
	if p := db.objectPane; p != nil && p.child != nil {
		for _, n := range nodes {
			if n == db.currentNode {
				p.child.ShowNodeDetails(p.app, nil)
				break
			}
		}
	}
	for _, n := range nodes {
		if db.run.node == n {
			db.run.stop()
		}
		delete(db.cache, n)
		db.run.forget(n)
	}
}

// RefreshCurrent re-fetches whatever node the panel is showing, independently
// of the tree's selection — what the title bar's refresh button runs.
// Nil-safe.
func (db *DetailBrowser) RefreshCurrent(app *App) {
	if db == nil || db.currentNode == nil {
		return
	}
	db.Invalidate(app, db.currentNode)
}

// PurgeConn drops every cached and pending entry belonging to sc, whose nodes
// are about to leave the tree, so neither map holds a disconnected server's
// nodes and rows for the session's life. Nil-safe.
func (db *DetailBrowser) PurgeConn(sc *dbconn.ServerConn) {
	if db == nil {
		return
	}
	if p := db.objectPane; p != nil && p.child != nil {
		p.child.PurgeConn(sc)
	}
	// supersede, not stop: the run belongs to a connection being torn down,
	// so its result has nowhere to go and must not stay current.
	if db.run.node != nil && resolveConn(db.run.node) == sc {
		db.run.supersede()
	}
	for node := range db.cache {
		if resolveConn(node) == sc {
			delete(db.cache, node)
		}
	}
	for k := range db.sorts {
		if k.conn == sc {
			delete(db.sorts, k)
		}
	}
	for node := range db.run.pending {
		if resolveConn(node) == sc {
			db.run.forget(node)
		}
	}
	if db.currentNode != nil && resolveConn(db.currentNode) == sc {
		// Disconnecting the last server empties the tree and fires no
		// OnSelect, so nothing else repaints the grid and it keeps showing the
		// disconnected server's rows.
		db.currentNode = nil
		db.run.supersede()
		db.showEmpty()
	}
}

// Draw renders the title bar (none when embedded), the data grid and the
// chart strip, or the object view in their place.
func (db *DetailBrowser) Draw(s tcell.Screen) {
	if !db.embedded {
		layout.DrawTitleBar(s, db.rect, db.title, db.active, refreshButtonLabel)
	}
	if db.objectPane != nil {
		db.objectPane.draw(s)
		db.grid.DrawOverlay(s)
		return
	}
	db.grid.SetTrailingSeparator(true)
	db.grid.Draw(s)
	db.drawCharts(s)
	db.drawChartTooltip(s)
	// After the strip: the grid's "Show Value" viewer and cell menu open over
	// the whole panel, chart rows included.
	db.grid.DrawOverlay(s)
}

// HandleKey closes a pinned chart readout on Escape and otherwise delegates
// to the data grid. Escape is claimed only while a box is showing: with none
// it belongs to whatever the panel is inside.
func (db *DetailBrowser) HandleKey(ev *tcell.EventKey) bool {
	if db.objectPane != nil {
		return db.objectPane.handleKey(ev)
	}
	if ev.Key() == tcell.KeyEscape && db.tooltip != nil {
		db.tooltip = nil
		return true
	}
	if db.grid.HandleKey(ev) {
		return true
	}
	if ev.Key() == tcell.KeyEnter && ev.Modifiers() == tcell.ModNone && db.OnRowEnter != nil {
		if row := db.grid.SelectedRow(); row >= 0 {
			return db.OnRowEnter(row)
		}
	}
	return false
}

// dbDragZone names what owns the current mouse gesture.
type dbDragZone int

const (
	dbZoneGrid  dbDragZone = iota
	dbZonePanel            // the panel acted on the press; the rest of the gesture is swallowed
)

// OverlayActive implements layout.OverlayPanel: the grid's cell menu or Show
// Value popup is open, a composite's child grid's included, so a press
// anywhere on screen reaches it first.
func (db *DetailBrowser) OverlayActive() bool {
	if p := db.objectPane; p != nil && p.child != nil && p.child.OverlayActive() {
		return true
	}
	return db.grid.OverlayActive()
}

// HandleMouse fires OnRefresh for a press on the title bar's refresh button,
// pins or dismisses a chart readout for one on the strip, and delegates the
// rest to the grid.
func (db *DetailBrowser) HandleMouse(ev *tcell.EventMouse) bool {
	if db.discardMouseGesture {
		if ev.Buttons() != tcell.ButtonNone {
			return true
		}
		db.discardMouseGesture = false
		db.dragZone.Release()
	}
	if db.objectPane != nil {
		return db.objectPane.handleMouse(ev)
	}
	if ev.Buttons() == tcell.ButtonNone {
		// The release reaches the grid wherever it lands, strip and refresh
		// button included, so its latch can't stick.
		db.dragZone.Release()
		return db.grid.HandleMouse(ev)
	}
	// The grid's "Show Value" viewer and cell menu open over the whole
	// panel, chart rows included, so they get first refusal.
	if db.grid.OverlayActive() {
		return db.grid.HandleMouse(ev)
	}
	if zone, held := db.dragZone.Owner(); held {
		// The grid takes every button mid-gesture, the wheel included.
		return zone == dbZonePanel || db.grid.HandleMouse(ev)
	}
	mx, my := ev.Position()
	strip := db.chartsRect()
	if ev.Buttons() == tcell.Button1 {
		switch {
		case db.tooltip != nil:
			// A showing box is dismissed by the next click wherever it lands,
			// so one click never both closes a box and opens another.
			db.dragZone.Arm(ev, dbZonePanel)
			db.tooltip = nil
			return true
		case strip.Contains(mx, my):
			db.dragZone.Arm(ev, dbZonePanel)
			db.tooltip = db.pinChartTooltip(mx, my)
			return true
		case db.refreshRect.Contains(mx, my):
			db.dragZone.Arm(ev, dbZonePanel)
			if db.OnRefresh != nil {
				db.OnRefresh()
			}
			return true
		}
		db.dragZone.Arm(ev, dbZoneGrid)
		return db.grid.HandleMouse(ev)
	}
	if strip.Contains(mx, my) {
		// The strip is not the grid: a wheel or right-click on it must not
		// scroll or select behind the charts.
		return true
	}
	return db.grid.HandleMouse(ev)
}

// FocusedClipboardTarget implements core.ClipboardHost: the grid, but only
// while its "Show Value" viewer is open — the one time it holds a selection.
// Otherwise nil, so Ctrl+C in Object Explorer Details leaves the clipboard
// alone rather than copying the cell under the cursor.
func (db *DetailBrowser) FocusedClipboardTarget() core.ClipboardTarget {
	if p := db.objectPane; p != nil {
		if p.child != nil && p.child.OverlayActive() {
			return p.child.FocusedClipboardTarget()
		}
		if p.definition != nil && p.definition.Focused() {
			return p.definition
		}
	}
	if db.grid.HasSelection() {
		return db.grid
	}
	return nil
}

// newDetailBrowser builds the Object Explorer Details panel wired to this
// app: the title bar's refresh button, the double-click drill-down
// (detail_browser_drill.go) and the cell menu's sort items
// (detail_browser_sort.go).
func (a *App) newDetailBrowser() *DetailBrowser {
	db := NewDetailBrowser()
	db.OnRefresh = func() { db.RefreshCurrent(a) }
	// A double-click navigates into the row's child node, as in SSMS; a row
	// standing for none shows the clicked cell's value.
	db.grid.OnRowDoubleClick = func(row int) {
		if !a.drillIntoRow(db, row) {
			db.grid.ShowValue()
		}
	}
	// Enter opens the same child; on a row naming none it does nothing.
	db.OnRowEnter = func(row int) bool { return a.drillIntoRow(db, row) }
	db.grid.OnMenuItems = func() []controls.MenuItem {
		items := db.sortMenuItems()
		if ops := a.detailMenuItems(db); len(ops) > 0 {
			if len(items) > 0 {
				items = append(items, controls.MenuItem{Divider: true})
			}
			items = append(items, ops...)
		}
		return items
	}
	return db
}

// showObjectExplorerDetails is View > Object Explorer Details: the panel
// raised and focused.
func (a *App) showObjectExplorerDetails() {
	if idx := a.panels.FindIndex(func(p layout.Panel) bool { return p == layout.Panel(a.detailBrowser) }); idx >= 0 {
		a.panels.SetActiveIndex(idx)
	}
	a.focusPanels()
}
