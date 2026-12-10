package tui

import (
	"context"

	"github.com/gdamore/tcell/v3"
	dbconn "github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/tui/sqledit"
	"github.com/radix29/tuikit/controls/editor"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
	"github.com/radix29/tuikit/theme"
)

// detail_browser_object_pane.go is the Details pane's object view (gossms's
// detail_browser_object_pane.go at 1613e24866d7): for an object whose type
// has an objectDetailConfig, the record grid gives way to one of two
// layouts.
//
//   - Definition only (d049b49): a read-only SQL editor over the whole
//     panel body holding a function's, procedure's, trigger's or event
//     trigger's definition (detail_browser_module_definition.go).
//   - Composite (7a4eea0, with 30c4947 and 15bcb18): a table's, view's or
//     materialized view's folders in a narrow selector grid — the panel's
//     own grid — beside its metrics (detail_browser_table_summary.go) or
//     its definition (detail_browser_view_summary.go), and under a splitter
//     an embedded DetailBrowser listing the selected folder, as the folder's
//     own Details would. Tab cycles selector, definition, child grid, then
//     on to Object Explorer.
//
// gossms hides the selector of a view with only a Columns folder; a pgms
// view always has three (explorer_relations.go), so there is no such case.
// The definition is not highlighted until P9.2's sqledit exists, as the
// Properties sheets' Definition pages are not, and its wrap waits for P9's
// Edit > Word Wrap.

// objectDetailConfig is what an object type's Details view reads.
type objectDetailConfig struct {
	// definition reads the node's definition text, an unreadable one's
	// reason as SQL comments; never fails. Called off the UI goroutine
	// with a snapshot.
	definition func(context.Context, *dbconn.ServerConn, *explorerNode) string
	// summary reads a composite's metrics as Property/Value rows, shown in
	// place of a definition; never fails. Called as definition is.
	summary func(context.Context, *dbconn.ServerConn, *explorerNode) [][]string
	// folders makes the view composite: the node's folders (its tree
	// loader's children) in the selector, the selected one's listing in the
	// embedded grid.
	folders bool
}

// objectDetailConfigs are the node types whose Details is an object view.
var objectDetailConfigs = map[NodeType]objectDetailConfig{
	NodeFunction:     {definition: moduleDefinitionText},
	NodeProcedure:    {definition: moduleDefinitionText},
	NodeTrigger:      {definition: moduleDefinitionText},
	NodeEventTrigger: {definition: moduleDefinitionText},

	NodeTable:            {summary: tableSummaryRows, folders: true},
	NodeView:             {definition: viewDefinitionText, folders: true},
	NodeMaterializedView: {definition: viewDefinitionText, folders: true},
}

// objectDetailConfigFor is typ's config, and whether it has one.
func objectDetailConfigFor(typ NodeType) (objectDetailConfig, bool) {
	config, ok := objectDetailConfigs[typ]
	return config, ok && (config.definition != nil || config.summary != nil)
}

// Composite geometry: the selector's width at most (a third of the panel
// on a narrow one) and the top half's share of the body.
const (
	objectSelectorWidth = 14
	objectTopRatio      = 0.4
)

// loadObjectDetails reads node's object view in the background: a
// definition-only view's text as the run's final result; a composite's
// folders first, shown at once so the embedded grid starts on the first,
// then its definition or metrics, cached with them. Cached as any other
// result, so reselecting the node shows it without a read.
func (db *DetailBrowser) loadObjectDetails(fetchCtx context.Context, app *App, sc *dbconn.ServerConn, node *explorerNode, seq int, config objectDetailConfig) {
	snap := node.snapshot()
	app.safegoRepair("loading object details", db.panicRepair(node, seq), func() {
		ctx, cancel := context.WithTimeout(fetchCtx, childFetchTimeout)
		defer cancel()
		if !config.folders {
			db.postFinalResult(app, node, seq, &detailResult{definition: config.definition(ctx, sc, snap)})
			return
		}
		r := objectFolderDetails(loaderCtx{ctx: ctx, sc: sc}, snap)
		if r.err != nil {
			db.postFinalResult(app, node, seq, r)
			return
		}
		db.postPartial(app, seq, r)
		full := *r
		if config.summary != nil {
			full.properties = config.summary(ctx, sc, snap)
		} else {
			full.definition = config.definition(ctx, sc, snap)
		}
		// A read the timeout cut short is shown, not cached: the next
		// selection reads again.
		expired := ctx.Err() != nil
		app.postAndWake(func() {
			if expired {
				db.run.end(seq)
				db.run.evict(node, seq)
			} else {
				db.cacheIfCurrent(node, seq, &full)
			}
			if db.run.Current(seq) && db.objectPane != nil {
				db.objectPane.setResult(&full)
			}
		})
	})
}

// objectFolderDetails is a composite's selector: node's folders as its tree
// loader builds them, one Name row each, the rows' objects the folders.
// Called off the UI goroutine with a snapshot.
func objectFolderDetails(l loaderCtx, node *explorerNode) *detailResult {
	cols := []string{"Name"}
	load, ok := childLoaders[node.data.Type]
	if !ok {
		return &detailResult{cols: cols}
	}
	children, err := load(l, node)
	if err != nil {
		return &detailResult{err: err}
	}
	r := &detailResult{cols: cols}
	for _, c := range children {
		if c.data.Type != NodeError {
			r.rows = append(r.rows, []string{c.label})
			r.objs = append(r.objs, c.data)
		}
	}
	return r
}

// objectDetailPane is the object view on screen: one per node shown, made
// by prepareObjectPane and dropped when the selection leaves the node.
type objectDetailPane struct {
	app    *App
	db     *DetailBrowser
	node   *explorerNode
	key    nodeKey
	config objectDetailConfig

	// definition is the SQL editor: the whole body of a definition-only
	// view, the top right of a view's composite; nil for a table's.
	definition *editor.Editor
	// definitionSource is the text last given to the editor, as read: an
	// unchanged Refresh compares against it rather than the editor's text,
	// which the editor normalizes (CRLF, tabs), and so keeps the selection,
	// caret and scroll (gossms 15bcb18).
	definitionSource string

	// The composite's parts, unset in a definition-only view. child lists
	// the selected folder; folders are the folder nodes it was shown,
	// reused so its cache serves a folder selected again; split divides the
	// selector and summary from child; properties are a table's metrics,
	// drawn in propsRect from row propsScroll.
	child       *DetailBrowser
	folders     map[nodeKey]*explorerNode
	split       *layout.Splitter
	properties  [][]string
	propsRect   core.Rect
	propsScroll int

	// focused is what holds the panel's keys: the selector, the definition
	// or the child grid.
	focused objectDetailZone

	// gesture is what claimed the current press: the rest of it goes there
	// until release, wherever the pointer moves.
	gesture core.Gesture[objectDetailZone]
}

// objectDetailZone names a part of the pane, for the focus and for what
// owns the current mouse gesture.
type objectDetailZone int

const (
	objectSelector objectDetailZone = iota
	objectDefinition
	objectChild
	objectSplitter
	objectActed // the pane acted on the press; the rest is swallowed
)

// definitionLoading is the editor's text until the first read lands.
const definitionLoading = "-- Loading definition..."

// propertiesLoading is a composite's metrics until they land.
var propertiesLoading = [][]string{{"Status", "Loading..."}}

// prepareObjectPane installs the object view node's type calls for, or
// removes the one on screen when it calls for none. The same node keeps its
// pane, and with it the editor's selection and scroll and the selected
// folder, across a Refresh. An embedded browser never has one: it lists
// folders.
func (db *DetailBrowser) prepareObjectPane(app *App, node *explorerNode) {
	if db.embedded {
		return
	}
	var config objectDetailConfig
	enabled := false
	if node != nil {
		config, enabled = objectDetailConfigFor(node.data.Type)
	}
	if p := db.objectPane; p != nil && enabled && p.node == node && p.key == node.data.key() {
		return
	}
	if db.objectPane == nil && !enabled {
		return
	}
	// A press still held over the layout going away cannot be handed to
	// the new one: the rest of it is swallowed (HandleMouse).
	_, held := db.dragZone.Owner()
	if p := db.objectPane; p != nil {
		_, paneHeld := p.gesture.Owner()
		held = held || paneHeld
		if p.child != nil {
			p.child.close()
		}
	}
	db.discardMouseGesture = db.discardMouseGesture || held
	db.objectPane = nil
	if enabled {
		p := &objectDetailPane{app: app, db: db, node: node, key: node.data.key(), config: config}
		if config.definition != nil {
			p.definition = editor.NewEditor(sqledit.Highlighter(theme.Active()))
			sqledit.Configure(p.definition)
			p.definition.SetReadOnly(true)
			// Against the panel frame's side, above the child pane's splitter bar
			// (or, definition only, the frame's bottom): docs/ui-rules.md § Panels.
			p.definition.SetFrameEdges(true, true)
			p.definition.SetText(definitionLoading)
			p.definition.OnRightClick = func(x, y int) { app.showClipboardMenu(p.definition, x, y) }
		}
		if config.folders {
			p.child = app.newDetailBrowser()
			p.child.embedded = true
			p.child.sorts = db.sorts
			p.folders = make(map[nodeKey]*explorerNode)
			p.split = layout.NewStackSplitter("")
			p.split.SetRatio(objectTopRatio)
			p.properties = propertiesLoading
		} else {
			p.focused = objectDefinition
		}
		db.objectPane = p
	}
	db.layout()
	db.SetActive(db.active)
}

// layout places the view in body: the editor over all of it when
// definition-only, the grid given none so nothing draws or takes a click
// behind it; else the selector, summary and child around the splitter.
func (p *objectDetailPane) layout(body core.Rect) {
	db := p.db
	if !p.config.folders {
		db.grid.SetBounds(body.X, body.Y, 0, 0)
		p.propsRect = body
		p.definition.SetBounds(body.X, body.Y, body.W, body.H)
		return
	}
	p.split.SetBounds(body.X, body.Y, body.W, body.H)
	top, bottom := p.split.FirstRect(), p.split.SecondRect()
	leftW := min(objectSelectorWidth, max(top.W/3, 0))
	// The selector's right edge is the │ draw puts before the summary
	// (propsRect.X-1), which stands in for a frame there: no column bar or │
	// scrollbar track beside it. Its last column's bar is dropped too (draw),
	// since a narrow column puts it short of the edge.
	db.grid.SetFrameBottom(true) // the child pane's splitter bar is below
	db.grid.SetBounds(top.X, top.Y, leftW, top.H)
	// One column between the selector and the summary for its rule.
	p.propsRect = core.Rect{X: top.X + leftW + 1, Y: top.Y, W: max(top.W-leftW-1, 0), H: top.H}
	p.propsScroll = min(p.propsScroll, max(len(p.properties)-p.propsRect.H, 0))
	if p.definition != nil {
		p.definition.SetBounds(p.propsRect.X, p.propsRect.Y, p.propsRect.W, p.propsRect.H)
	}
	p.child.SetBounds(bottom.X, bottom.Y, bottom.W, bottom.H)
}

// focus gives the panel's focus, while it has it, to the focused part
// alone; the splitter's bar draws as the panel's.
func (p *objectDetailPane) focus(active bool) {
	p.db.grid.Focus(active && p.focused == objectSelector)
	if p.definition != nil {
		p.definition.Focus(active && p.focused == objectDefinition)
	}
	if p.child != nil {
		p.child.SetActive(active && p.focused == objectChild)
		p.split.Focus(active)
	}
}

// setFocus moves the focus to zone.
func (p *objectDetailPane) setFocus(zone objectDetailZone) {
	p.focused = zone
	p.focus(p.db.active)
}

// setDefinition shows text, unless it is what the editor already holds.
func (p *objectDetailPane) setDefinition(text string) {
	if p.definition == nil || text == p.definitionSource {
		return
	}
	p.definitionSource = text
	p.definition.SetText(text)
}

// setResult shows r's definition or metrics. A composite's partial result
// has neither yet and leaves the loading text up.
func (p *objectDetailPane) setResult(r *detailResult) {
	if r.definition != "" {
		p.setDefinition(r.definition)
	}
	if r.properties != nil {
		p.properties, p.propsScroll = r.properties, 0
	}
}

// setStatus shows why the view has nothing to show (not connected, a read
// that failed): in the editor as SQL comments, in the summary as a Status
// row, and the child emptied.
func (p *objectDetailPane) setStatus(comment, status string) {
	p.setDefinition(comment)
	if p.child != nil {
		p.properties, p.propsScroll = [][]string{{"Status", status}}, 0
		p.child.ShowNodeDetails(p.app, nil)
	}
}

// selectFolder shows the selector's selected folder in the child: on a
// selection change, and once the selector's rows land.
func (p *objectDetailPane) selectFolder() {
	db := p.db
	if p.child == nil || db.currentNode == nil || db.currentNode.Retired() || db.rowObjsNode != db.currentNode {
		return
	}
	row := db.grid.SelectedRow()
	if row < 0 || row >= len(db.rowObjs) {
		return
	}
	data := db.rowObjs[row]
	key := data.key()
	if cur := p.child.currentNode; cur != nil {
		if cur.data.key() == key {
			return
		}
		// A double-click in the folder leaving waits on no more.
		p.app.explorer.drill = nil
	}
	node := p.folders[key]
	if node == nil {
		node = &explorerNode{label: db.grid.Row(row)[0], Parent: db.currentNode, data: data}
		p.folders[key] = node
	}
	p.split.SetLabel("─── " + node.label + " ─── " + layout.ResizeHint)
	p.child.ShowNodeDetails(p.app, node)
}

// matches reports whether match accepts one of the composite's folders:
// one the child was shown, or one the selector lists.
func (p *objectDetailPane) matches(match func(*explorerNode) bool) bool {
	if p.child == nil {
		return false
	}
	for _, n := range p.folders {
		if match(n) {
			return true
		}
	}
	for _, data := range p.db.rowObjs {
		if match(&explorerNode{Parent: p.db.currentNode, data: data}) {
			return true
		}
	}
	return false
}

// draw renders the view, each part clipped to its bounds: a panel too
// small for it draws nothing outside.
func (p *objectDetailPane) draw(s tcell.Screen) {
	if !p.config.folders {
		drawClipped(s, p.definition.Bounds(), p.definition.Draw)
		return
	}
	body := p.db.bodyRect()
	if body.W <= 0 || body.H <= 0 {
		return
	}
	p.split.Draw(s)
	if r := p.db.grid.Bounds(); r.W > 0 && r.H > 0 {
		p.db.grid.SetTrailingSeparator(false)
		p.db.grid.Draw(s)
	}
	r := p.propsRect
	if r.W > 0 && r.H > 0 {
		for y := range r.H {
			p.drawDivider(s, r.X-1, r.Y+y)
		}
		if p.definition != nil {
			drawClipped(s, r, p.definition.Draw)
		} else {
			p.drawProperties(s)
		}
	}
	p.child.Draw(s)
}

// drawDivider draws one cell of the │ between the selector and the summary:
// ┤ where a line the selector drew runs into it (its header separator), so
// the line meets the divider as it meets the panel frame.
func (p *objectDetailPane) drawDivider(s tcell.Screen, x, y int) {
	divider := "│"
	switch left, _, _ := s.Get(x-1, y); left {
	case "─", "┼", "├", "┬", "┴", "┌", "└":
		divider = "┤"
	}
	core.DrawTextClipped(s, x, y, 1, theme.StyleGridRow(), divider)
}

// drawProperties draws the metrics as label: value lines, the labels in a
// column as wide as the widest, up to half the summary.
func (p *objectDetailPane) drawProperties(s tcell.Screen) {
	r := p.propsRect
	style := theme.StyleGridRow()
	core.FillRect(s, r, ' ', style)
	labelW := 0
	for _, row := range p.properties {
		if len(row) >= 2 {
			labelW = max(labelW, core.DisplayWidth(row[0])+1)
		}
	}
	labelW = min(labelW, max(r.W/2, 0))
	for y := range r.H {
		i := p.propsScroll + y
		if i >= len(p.properties) || len(p.properties[i]) < 2 {
			continue
		}
		row := p.properties[i]
		core.DrawTextClipped(s, r.X, r.Y+y, labelW, style, row[0]+":")
		core.DrawTextClipped(s, r.X+labelW+1, r.Y+y, max(r.W-labelW-1, 0), style, row[1])
	}
}

// drawClipped runs draw on a screen clipped to r; nothing for an empty r.
func drawClipped(s tcell.Screen, r core.Rect, draw func(tcell.Screen)) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	clip := core.NewClipScreen(s)
	clip.SetClip(r)
	draw(clip)
}

// handleKey routes a key: an open cell menu or value viewer first, F5 for
// a Refresh, Tab and Shift+Tab across the parts, Ctrl+Up/Down to the
// splitter, the rest to the focused part.
//
// A definition-only view declines Tab and Shift+Tab: with nothing else in
// the panel to move to, they belong to the App's focus cycle. A composite
// declines Tab from its last part while Object Explorer shows, so the App
// moves the focus there, and starts again at the selector (gossms 30c4947).
func (p *objectDetailPane) handleKey(ev *tcell.EventKey) bool {
	db := p.db
	if p.child != nil && p.child.OverlayActive() {
		return p.child.HandleKey(ev)
	}
	if db.grid.OverlayActive() {
		return db.grid.HandleKey(ev)
	}
	switch ev.Key() {
	case tcell.KeyF5:
		if db.OnRefresh != nil {
			db.OnRefresh()
		}
		return true
	case tcell.KeyTab, tcell.KeyBacktab:
		if p.child == nil {
			return false
		}
		zones := []objectDetailZone{objectSelector, objectChild}
		if p.definition != nil {
			zones = []objectDetailZone{objectSelector, objectDefinition, objectChild}
		}
		i := 0
		for k, z := range zones {
			if z == p.focused {
				i = k
			}
		}
		if ev.Key() == tcell.KeyBacktab {
			p.setFocus(zones[(i+len(zones)-1)%len(zones)])
			return true
		}
		if i == len(zones)-1 && !p.app.explorerHidden() {
			p.setFocus(objectSelector)
			return false
		}
		p.setFocus(zones[(i+1)%len(zones)])
		return true
	}
	if p.focused == objectDefinition {
		return p.definition.HandleKey(ev)
	}
	if p.split.HandleKey(ev) {
		p.layout(db.bodyRect())
		return true
	}
	if p.focused == objectChild {
		return p.child.HandleKey(ev)
	}
	return db.grid.HandleKey(ev)
}

// routeMouse hands an event to the part zone names.
func (p *objectDetailPane) routeMouse(ev *tcell.EventMouse, zone objectDetailZone) bool {
	switch zone {
	case objectSelector:
		return p.db.grid.HandleMouse(ev)
	case objectChild:
		return p.child.HandleMouse(ev)
	case objectSplitter:
		p.split.HandleMouse(ev)
		p.layout(p.db.bodyRect())
	case objectDefinition:
		return p.definition.HandleMouse(ev)
	}
	return true
}

// handleMouse routes a gesture to the part it starts on, or to the title
// bar's refresh button; a press or right-click on a part focuses it. A
// release reaches every part wherever it lands, so none's latch sticks —
// the grid's included, for a press it took before this pane replaced it.
func (p *objectDetailPane) handleMouse(ev *tcell.EventMouse) bool {
	db := p.db
	if ev.Buttons() == tcell.ButtonNone {
		p.gesture.Release()
		db.dragZone.Release()
		db.grid.HandleMouse(ev)
		if p.child != nil {
			p.child.HandleMouse(ev)
			p.split.HandleMouse(ev)
		}
		if p.definition != nil {
			p.definition.HandleMouse(ev)
		}
		return true
	}
	if p.child != nil && p.child.OverlayActive() {
		return p.child.HandleMouse(ev)
	}
	if db.grid.OverlayActive() {
		return db.grid.HandleMouse(ev)
	}
	if zone, held := p.gesture.Owner(); held {
		return p.routeMouse(ev, zone)
	}
	x, y := ev.Position()
	press := ev.Buttons() == tcell.Button1
	if press && db.refreshRect.Contains(x, y) {
		p.gesture.Arm(ev, objectActed)
		if db.OnRefresh != nil {
			db.OnRefresh()
		}
		return true
	}
	if p.propsRect.Contains(x, y) {
		if p.definition != nil {
			if press || ev.Buttons() == tcell.Button2 {
				p.setFocus(objectDefinition)
			}
			if press {
				p.gesture.Arm(ev, objectDefinition)
			}
			return p.definition.HandleMouse(ev)
		}
		switch ev.Buttons() {
		case tcell.WheelDown:
			p.propsScroll = min(p.propsScroll+1, max(len(p.properties)-p.propsRect.H, 0))
		case tcell.WheelUp:
			p.propsScroll = max(p.propsScroll-1, 0)
		case tcell.Button1:
			p.gesture.Arm(ev, objectActed)
		}
		return true
	}
	var zone objectDetailZone
	switch {
	case p.child == nil:
		// Definition-only, and outside the editor: the title bar.
		if press {
			p.gesture.Arm(ev, objectActed)
		}
		return db.rect.Contains(x, y)
	case p.split.SecondRect().Contains(x, y):
		zone = objectChild
	case p.split.FirstRect().Contains(x, y):
		zone = objectSelector
	case p.split.HandleMouse(ev):
		p.gesture.Arm(ev, objectSplitter)
		p.layout(db.bodyRect())
		return true
	default:
		if press && db.rect.Contains(x, y) {
			p.gesture.Arm(ev, objectActed)
			return true
		}
		return false
	}
	if press || ev.Buttons() == tcell.Button2 {
		p.setFocus(zone)
	}
	if press {
		p.gesture.Arm(ev, zone)
	}
	return p.routeMouse(ev, zone)
}
