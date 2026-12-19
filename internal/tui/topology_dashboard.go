package tui

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/topology"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/layout"
	"github.com/radix29/tuikit/theme"
)

type topologyRegistration struct {
	id, label, route string
	conn             *db.ServerConn
	reader           topology.Reader
	selected         bool
}

type topologyDisplayRow struct {
	kind, label, status string
	fromLabel, toLabel  string
	fromRole, toRole    string
	node                *topology.Node
	relationship        *topology.Relationship
	connectionError     *topology.ConnectionError
}

// TopologyDashboard samples only the explicitly selected registered sessions.
// It owns its refresh context but borrows every ServerConn from App.
type TopologyDashboard struct {
	app           *App
	collector     *topology.Collector
	registrations []topologyRegistration
	knownLabels   map[string]string
	grid          *controls.DataGrid
	bounds        core.Rect
	modeSelect    bool
	filterEditing bool
	filterText    string
	filterBefore  string
	closed        atomic.Bool
	ctx           context.Context
	cancel        context.CancelFunc
	cancelPass    context.CancelFunc
	collecting    bool
	snapshot      topology.Snapshot
	hasSnapshot   bool
	err           error
	rows          []topologyDisplayRow
	stale         bool
}

func NewTopologyDashboard(app *App) *TopologyDashboard {
	ctx, cancel := context.WithCancel(context.Background())
	d := &TopologyDashboard{app: app, collector: topology.NewCollector(topology.Config{}), ctx: ctx, cancel: cancel, modeSelect: true, knownLabels: make(map[string]string)}
	d.grid = controls.NewDataGrid()
	d.grid.SetFrameEdges(true, true)
	d.grid.SetAutoAlign(listAutoAlign)
	d.grid.SetCellTooltips(true)
	d.grid.SetStatusStyle(theme.StyleGridStatus)
	d.refreshRegistrations(nil)
	d.showSelectionRows()
	return d
}

func topologyRoute(sc *db.ServerConn) string {
	if sc == nil {
		return ""
	}
	host := strings.TrimSpace(sc.Opts.Host)
	if host == "" {
		host = strings.TrimSpace(sc.Opts.Service)
	}
	if host == "" || sc.Opts.Port <= 0 {
		return host
	}
	return net.JoinHostPort(host, strconv.Itoa(sc.Opts.Port))
}

func topologyRegistrationID(sc *db.ServerConn) string { return fmt.Sprintf("registered:%p", sc) }

func topologyRegistrationLabel(sc *db.ServerConn) string {
	if sc == nil {
		return "unknown registration"
	}
	if name := strings.TrimSpace(sc.Opts.Name); name != "" {
		return name
	}
	return sc.Label()
}

func (d *TopologyDashboard) refreshRegistrations(keep map[*db.ServerConn]bool) {
	previous := map[*db.ServerConn]bool{}
	if keep == nil {
		for _, registration := range d.registrations {
			previous[registration.conn] = registration.selected
		}
		keep = previous
	}
	d.registrations = d.registrations[:0]
	for _, sc := range d.app.connections {
		if sc == nil {
			continue
		}
		var reader topology.Reader
		if sc.Server != nil {
			reader = sc.Server
		}
		registration := topologyRegistration{
			id: topologyRegistrationID(sc), label: topologyRegistrationLabel(sc), route: topologyRoute(sc), conn: sc, reader: reader, selected: keep[sc],
		}
		d.registrations = append(d.registrations, registration)
		d.knownLabels[registration.id] = registration.label
	}
}

func (d *TopologyDashboard) showSelectionRows() {
	rows := make([][]string, len(d.registrations))
	for i, registration := range d.registrations {
		state := "connected"
		if registration.conn == nil || !registration.conn.IsOpen() || registration.conn.Server == nil {
			state = "disconnected"
		}
		rows[i] = []string{controls.CheckMark(registration.selected), registration.label, state}
	}
	d.grid.SetData([]string{"Use", "Registered server", "Session"}, rows)
	d.grid.SetStatus(fmt.Sprintf("%d selected · no collection runs until Enter", d.selectedCount()))
}

func (d *TopologyDashboard) selectedCount() int {
	n := 0
	for _, registration := range d.registrations {
		if registration.selected {
			n++
		}
	}
	return n
}

func (d *TopologyDashboard) toggleSelectedRow() {
	row := d.grid.SelectedRow()
	if row < 0 || row >= len(d.registrations) {
		return
	}
	d.registrations[row].selected = !d.registrations[row].selected
	d.showSelectionRows()
	d.grid.SetSelectedRow(row)
}

func (d *TopologyDashboard) selectedConnections() []topology.Connection {
	connections := make([]topology.Connection, 0, d.selectedCount())
	for _, registration := range d.registrations {
		if !registration.selected {
			continue
		}
		sc := registration.conn
		reader := registration.reader
		open := sc != nil && sc.IsOpen() && reader != nil
		if !open {
			reader = nil
		}
		connections = append(connections, topology.Connection{
			ID: registration.id, Label: registration.label, Route: registration.route, Open: open, Reader: reader,
		})
	}
	return connections
}

func (d *TopologyDashboard) beginCollection() {
	if d.closed.Load() || d.collecting {
		return
	}
	connections := d.selectedConnections()
	if len(connections) == 0 {
		d.err = fmt.Errorf("select at least one registered connection before collecting")
		d.grid.SetStatus(d.err.Error())
		return
	}
	d.modeSelect = false
	d.collecting = true
	d.err = nil
	d.grid.SetStatus(fmt.Sprintf("Collecting from %d selected registrations…", len(connections)))
	ctx, cancel := context.WithCancel(d.ctx)
	d.cancelPass = cancel
	go func() {
		snapshot, err := d.collector.Refresh(ctx, connections)
		cancel()
		d.app.postAndWake(func() {
			if d.closed.Load() || !d.app.panelHosted(d) {
				return
			}
			d.collecting = false
			d.cancelPass = nil
			d.err = err
			if err != nil {
				if d.hasSnapshot {
					d.snapshot = markTopologySnapshotStale(d.snapshot, err)
					d.stale = true
					d.refreshTopologyRows()
					d.grid.SetStatus("Refresh failed; last sample is stale: " + firstErrorLine(err.Error()))
				} else {
					d.grid.SetStatus("Collection failed: " + firstErrorLine(err.Error()))
				}
				return
			}
			if d.hasSnapshot {
				snapshot = topology.MarkUnobservedAsStale(d.snapshot, snapshot)
			}
			d.snapshot, d.hasSnapshot = snapshot, true
			d.stale = false
			d.refreshTopologyRows()
		})
	}()
}

func (d *TopologyDashboard) refreshTopologyRows() {
	selectedKey := ""
	selected := d.grid.SelectedRow()
	if selected >= 0 && selected < len(d.rows) {
		selectedKey = topologyDisplayRowKey(d.rows[selected])
	}
	allRows := topologyDisplayRows(d.snapshot, d.knownLabels)
	if d.stale {
		for i := range allRows {
			allRows[i].status = "stale · " + allRows[i].status
		}
	}
	d.rows = make([]topologyDisplayRow, 0, len(allRows))
	for _, row := range allRows {
		if topologyRowMatchesFilter(row, d.filterText) {
			d.rows = append(d.rows, row)
		}
	}
	data := make([][]string, len(d.rows))
	for i, row := range d.rows {
		data[i] = []string{row.kind, row.label, row.status}
	}
	d.grid.SetData([]string{"Item", "Node or relationship", "Observation"}, data)
	if len(data) > 0 {
		selectedRow := -1
		if selectedKey != "" {
			for i, row := range d.rows {
				if topologyDisplayRowKey(row) == selectedKey {
					selectedRow = i
					break
				}
			}
		}
		if selectedRow < 0 {
			selectedRow = min(max(selected, 0), len(data)-1)
		}
		d.grid.SetSelectedRow(selectedRow)
	}
	status := fmt.Sprintf("%d registered · %d relationships · last sample %s · F5 refresh · S change subset",
		len(d.snapshot.Nodes), len(d.snapshot.Relationships), d.snapshot.CompletedAt.Local().Format("15:04:05"))
	if d.filterText != "" {
		status = fmt.Sprintf("%d of %d rows · filter %q", len(d.rows), len(allRows), d.filterText)
	}
	if d.collecting {
		status = "Collection in progress…"
	}
	if d.err != nil {
		status = "Partial collection: " + firstErrorLine(d.err.Error())
	}
	d.grid.SetStatus(status)
}

func topologyRowMatchesFilter(row topologyDisplayRow, filter string) bool {
	for _, term := range strings.Fields(strings.ToLower(strings.TrimSpace(filter))) {
		field, value, tagged := strings.Cut(term, ":")
		if !tagged {
			field, value = "server", term
		}
		match := false
		switch field {
		case "server":
			match = strings.Contains(strings.ToLower(row.label+" "+row.fromLabel+" "+row.toLabel), value)
			if row.node != nil {
				match = match || strings.Contains(strings.ToLower(row.node.Route+" "+row.node.ID), value)
			}
		case "role":
			match = strings.Contains(strings.ToLower(row.fromRole+" "+row.toRole), value)
		case "type":
			match = strings.Contains(strings.ToLower(row.kind), value)
			if row.relationship != nil {
				match = match || strings.Contains(strings.ToLower(string(row.relationship.Kind)), value)
			}
		case "status":
			match = strings.Contains(strings.ToLower(row.status), value)
		default:
			match = strings.Contains(strings.ToLower(row.label+" "+row.status), value)
		}
		if !match {
			return false
		}
	}
	return true
}

func topologyDisplayRowKey(row topologyDisplayRow) string {
	if row.node != nil {
		return "node:" + row.node.ID
	}
	if row.relationship != nil {
		r := row.relationship
		return fmt.Sprintf("relationship:%s:%s:%s", r.Kind, r.FromID, r.ToID)
	}
	if row.connectionError != nil {
		return "error:" + row.connectionError.ConnectionID
	}
	return ""
}

func markTopologySnapshotStale(snapshot topology.Snapshot, cause error) topology.Snapshot {
	stale := snapshot
	stale.Nodes = append([]topology.Node(nil), snapshot.Nodes...)
	for i := range stale.Nodes {
		if snapshot.Nodes[i].Results != nil {
			stale.Nodes[i].Results = make(map[topology.Family]topology.FamilyResult, len(snapshot.Nodes[i].Results))
			for family, result := range snapshot.Nodes[i].Results {
				stale.Nodes[i].Results[family] = result
			}
		}
	}
	stale.Relationships = append([]topology.Relationship(nil), snapshot.Relationships...)
	for i := range stale.Relationships {
		stale.Relationships[i].State = topology.LinkStale
		stale.Relationships[i].Confidence = topology.Stale
		stale.Relationships[i].Evidence = append([]string(nil), stale.Relationships[i].Evidence...)
		stale.Relationships[i].Evidence = append(stale.Relationships[i].Evidence, "latest dashboard refresh failed: "+cause.Error())
	}
	return stale
}

func topologyDisplayRows(snapshot topology.Snapshot, knownLabels ...map[string]string) []topologyDisplayRow {
	labels := make(map[string]string, len(snapshot.Nodes))
	roles := make(map[string]string, len(snapshot.Nodes))
	for _, known := range knownLabels {
		for id, label := range known {
			labels[id] = label
		}
	}
	for i := range snapshot.Nodes {
		n := &snapshot.Nodes[i]
		labels[n.ID] = n.Label
		roles[n.ID] = string(n.Role)
		if labels[n.ID] == "" {
			labels[n.ID] = n.ID
		}
	}
	rows := make([]topologyDisplayRow, 0, len(snapshot.Nodes)+len(snapshot.Relationships)+len(snapshot.Errors))
	for i := range snapshot.Nodes {
		n := &snapshot.Nodes[i]
		state := string(n.Role)
		if !n.Open {
			state += " · disconnected"
		}
		if hasHiddenTopologyFamily(n) {
			state += " · monitoring details restricted"
		}
		rows = append(rows, topologyDisplayRow{kind: "Node", label: labels[n.ID], status: state, fromRole: string(n.Role), node: n})
	}
	for i := range snapshot.Relationships {
		r := &snapshot.Relationships[i]
		from, to := labels[r.FromID], labels[r.ToID]
		if from == "" {
			from = topologyPeerLabel(r.FromID)
		}
		if to == "" {
			to = topologyPeerLabel(r.ToID)
		}
		confidence := string(r.Confidence)
		if r.Confidence == topology.Confirmed {
			confidence = "observed · peer identity unknown"
		}
		rows = append(rows, topologyDisplayRow{
			kind: string(r.Kind), label: from + " → " + to,
			status: confidence + " · " + string(r.State), relationship: r, fromLabel: from, toLabel: to, fromRole: roles[r.FromID], toRole: roles[r.ToID],
		})
	}
	for _, failure := range snapshot.Errors {
		label := labels[failure.ConnectionID]
		if label == "" {
			label = failure.ConnectionID
		}
		rows = append(rows, topologyDisplayRow{kind: "Collection error", label: label, status: string(failure.State) + " · " + firstErrorLine(failure.Message), connectionError: &failure})
	}
	return rows
}

func topologyPeerLabel(id string) string {
	if strings.HasPrefix(id, "unknown:") {
		return "unknown peer"
	}
	return id
}

func hasHiddenTopologyFamily(n *topology.Node) bool {
	for _, family := range []topology.Family{topology.FamilySenders, topology.FamilyReceiver, topology.FamilySubscriptions, topology.FamilyWorkers} {
		if n.Results[family].State == topology.ResultHidden {
			return true
		}
	}
	return false
}

func topologyDetailLines(row topologyDisplayRow) []string {
	if row.node != nil {
		n := row.node
		lines := []string{"Registered node: " + n.Label, "Role: " + string(n.Role)}
		if n.Route != "" {
			lines = append(lines, "Configured route: "+n.Route)
		}
		if n.Version != "" {
			lines = append(lines, "PostgreSQL: "+n.Version)
		}
		if !n.Open {
			lines = append(lines, "Session: disconnected; no endpoint was dialed")
		}
		if !n.RoleSampledAt.IsZero() {
			lines = append(lines, "Role sampled: "+n.RoleSampledAt.Local().Format(time.RFC3339))
		}
		for _, family := range []topology.Family{topology.FamilyInfo, topology.FamilyRole, topology.FamilySenders, topology.FamilySlots, topology.FamilyReceiver, topology.FamilySubscriptions, topology.FamilyWorkers} {
			result, ok := n.Results[family]
			if !ok {
				continue
			}
			text := fmt.Sprintf("%s: %s", family, result.State)
			if result.Err != "" {
				text += " — " + result.Err
			}
			if !result.SampledAt.IsZero() {
				text += " · sampled " + result.SampledAt.Local().Format(time.RFC3339)
			}
			lines = append(lines, text)
		}
		return lines
	}
	if row.connectionError != nil {
		failure := row.connectionError
		return []string{"Registered connection: " + failure.ConnectionID, "Collection state: " + string(failure.State), "Error: " + failure.Message}
	}
	if row.relationship == nil {
		return []string{"No observation selected"}
	}
	r := row.relationship
	lines := []string{
		"Relationship: " + row.fromLabel + " → " + row.toLabel,
		"Kind: " + string(r.Kind),
		"Confidence: " + string(r.Confidence),
		"State: " + string(r.State),
	}
	if len(r.Candidates) > 0 {
		lines = append(lines, "Ambiguous candidates: "+strings.Join(r.Candidates, ", "))
	}
	for _, evidence := range r.Evidence {
		lines = append(lines, "Evidence: "+evidence)
	}
	if !r.FirstSeen.IsZero() {
		lines = append(lines, "First observed: "+r.FirstSeen.Local().Format(time.RFC3339))
	}
	if !r.LastSeen.IsZero() {
		lines = append(lines, "Last observed: "+r.LastSeen.Local().Format(time.RFC3339))
	}
	return lines
}

func (d *TopologyDashboard) selectedDetail() topologyDisplayRow {
	row := d.grid.SelectedRow()
	if row >= 0 && row < len(d.rows) {
		return d.rows[row]
	}
	return topologyDisplayRow{}
}

func (d *TopologyDashboard) Title() string  { return "Replication Topology" }
func (d *TopologyDashboard) SetActive(bool) {}
func (d *TopologyDashboard) SetBounds(x, y, w, h int) {
	d.bounds = core.Rect{X: x, Y: y, W: w, H: h}
	header := 2
	detailH := max(3, h/3)
	gridH := max(1, h-header-detailH)
	d.grid.SetBounds(x, y+header, w, gridH)
}
func (d *TopologyDashboard) Draw(s tcell.Screen) { d.DrawContent(s); d.DrawOverlay(s) }
func (d *TopologyDashboard) DrawContent(s tcell.Screen) {
	if d.bounds.W <= 0 || d.bounds.H <= 0 {
		return
	}
	core.FillRect(s, d.bounds, ' ', theme.StylePanel())
	var title, help string
	if d.modeSelect {
		title, help = "Choose registered connections", "Space toggle · Enter collect selected · Ctrl+W close dashboard"
	} else {
		title = "Topology from the selected registered subset"
		help = "/ filter · Esc clear · ? filter help · F5 refresh · S change subset"
		if d.filterEditing {
			help = "Filter: " + d.filterText + "_  Enter apply · Esc cancel"
		}
	}
	core.DrawTextClipped(s, d.bounds.X+1, d.bounds.Y, max(0, d.bounds.W-2), theme.StyleTitleActive(), title)
	core.DrawTextClipped(s, d.bounds.X+1, d.bounds.Y+1, max(0, d.bounds.W-2), theme.StyleStatusBar(), help)
	d.grid.Draw(s)
	gridH := d.grid.Bounds().H
	detailY := d.grid.Bounds().Bottom()
	if gridH > 0 && detailY < d.bounds.Bottom() {
		core.DrawTextClipped(s, d.bounds.X+1, detailY, max(0, d.bounds.W-2), theme.StyleTitleActive(), "Selected details")
		lines := []string{}
		if d.modeSelect {
			lines = []string{fmt.Sprintf("%d selected. No collection starts until you press Enter.", d.selectedCount())}
		} else if d.hasSnapshot {
			lines = topologyDetailLines(d.selectedDetail())
			if d.stale {
				lines = append([]string{"Last successful sample is stale; refresh failed: " + firstErrorLine(d.err.Error())}, lines...)
			}
		}
		maxLines := max(0, d.bounds.Bottom()-detailY-1)
		for i, line := range core.WrapTextLimit(strings.Join(lines, " · "), max(0, d.bounds.W-2), maxLines) {
			core.DrawTextClipped(s, d.bounds.X+1, detailY+1+i, max(0, d.bounds.W-2), theme.StylePanel(), line)
		}
	}
}
func (d *TopologyDashboard) DrawOverlay(tcell.Screen) {}
func (d *TopologyDashboard) OverlayActive() bool      { return false }

func (d *TopologyDashboard) HandleKey(ev *tcell.EventKey) bool {
	if d.filterEditing {
		switch ev.Key() {
		case tcell.KeyEscape:
			d.filterText = d.filterBefore
			d.filterEditing = false
			d.refreshTopologyRows()
			return true
		case tcell.KeyEnter:
			d.filterEditing = false
			d.refreshTopologyRows()
			return true
		case tcell.KeyBackspace, tcell.KeyBackspace2:
			value := []rune(d.filterText)
			if len(value) > 0 {
				d.filterText = string(value[:len(value)-1])
			}
			d.refreshTopologyRows()
			return true
		case tcell.KeyRune:
			if ev.Str() != "" {
				d.filterText += ev.Str()
				d.refreshTopologyRows()
			}
			return true
		}
		return true
	}
	if d.modeSelect {
		if ev.Key() == tcell.KeyRune && ev.Str() == " " {
			d.toggleSelectedRow()
			return true
		}
		if ev.Key() == tcell.KeyEnter {
			d.beginCollection()
			return true
		}
		return d.grid.HandleKey(ev)
	}
	if ev.Key() == tcell.KeyF5 {
		d.beginCollection()
		return true
	}
	if ev.Key() == tcell.KeyRune && ev.Str() == "/" {
		d.filterBefore = d.filterText
		d.filterEditing = true
		return true
	}
	if ev.Key() == tcell.KeyRune && ev.Str() == "?" {
		d.grid.SetStatus("Filters: server:<name> role:<primary|standby> type:<physical|logical> status:<text>; combine with spaces")
		return true
	}
	if ev.Key() == tcell.KeyEscape && d.filterText != "" {
		d.filterText = ""
		d.refreshTopologyRows()
		return true
	}
	if ev.Key() == tcell.KeyRune && (ev.Str() == "s" || ev.Str() == "S") {
		d.refreshRegistrations(nil)
		d.modeSelect = true
		d.showSelectionRows()
		return true
	}
	return d.grid.HandleKey(ev)
}
func (d *TopologyDashboard) HandleMouse(ev *tcell.EventMouse) bool { return d.grid.HandleMouse(ev) }
func (d *TopologyDashboard) Close() {
	if !d.closed.CompareAndSwap(false, true) {
		return
	}
	if d.cancelPass != nil {
		d.cancelPass()
	}
	d.cancel()
}
func (a *App) showTopologyDashboard() {
	open := false
	for _, sc := range a.connections {
		if sc != nil && sc.IsOpen() {
			open = true
			break
		}
	}
	if !open {
		a.setStatus("Connect to at least one server before opening Replication Topology")
		return
	}
	idx := a.panels.FindIndex(func(p layout.Panel) bool { _, ok := p.(*TopologyDashboard); return ok })
	if idx < 0 {
		idx = a.panels.AddPanel(NewTopologyDashboard(a))
	}
	a.panels.SetActiveIndex(idx)
	a.focusPanels()
}

var _ layout.Panel = (*TopologyDashboard)(nil)
var _ layout.Disposable = (*TopologyDashboard)(nil)
