package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/topology"
	"github.com/radix29/tuikit/controls"
)

func TestTopologyMenuRequiresRegisteredConnections(t *testing.T) {
	a := newFrameApp(80, 24)
	find := func() controls.MenuItem {
		t.Helper()
		for _, menu := range a.buildMenus() {
			if menu.Label != "Tools" {
				continue
			}
			for _, item := range menu.Items {
				if item.Label == "Replication Topology..." {
					return item
				}
			}
		}
		t.Fatal("Tools menu is missing Replication Topology...")
		return controls.MenuItem{}
	}
	item := find()
	if item.Enabled == nil || item.Enabled() {
		t.Fatal("topology action should be disabled with no registered connections")
	}
	a.connections = []*db.ServerConn{{Opts: config.Connection{Host: "registered-db"}}}
	item = find()
	if item.Enabled == nil || !item.Enabled() {
		t.Fatal("topology action should be enabled when a registered connection exists")
	}
}

func TestTopologyRowsStayFlatAcrossCyclesAndDisconnectedNodes(t *testing.T) {
	at := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	snapshot := topology.Snapshot{
		Nodes: []topology.Node{
			{ID: "primary", Label: "Primary", Open: true, Role: topology.RolePrimary},
			{ID: "standby", Label: "Long Standby Name", Open: true, Role: topology.RoleStandby},
			{ID: "offline", Label: "Offline Node", Open: false, Role: topology.RoleUnknown},
		},
		Relationships: []topology.Relationship{
			{ID: "a", FromID: "primary", ToID: "standby", Kind: topology.Physical, Confidence: topology.Inferred, State: topology.LinkCurrent, FirstSeen: at},
			{ID: "b", FromID: "standby", ToID: "primary", Kind: topology.Physical, Confidence: topology.Confirmed, State: topology.LinkUnresolved},
			{ID: "c", FromID: "offline", ToID: "unknown:peer", Kind: topology.UnknownLink, Confidence: topology.Unknown, State: topology.LinkStale},
		},
	}
	rows := topologyDisplayRows(snapshot)
	if len(rows) != 6 {
		t.Fatalf("display rows=%d, want 3 registered nodes plus 3 flat links", len(rows))
	}
	if rows[2].kind != "Node" || rows[2].label != "Offline Node" || !strings.Contains(rows[2].status, "disconnected") {
		t.Fatalf("disconnected registration row=%+v", rows[2])
	}
	if rows[3].label != "Primary → Long Standby Name" || !strings.Contains(rows[3].status, "inferred_match") {
		t.Fatalf("inferred physical row=%+v", rows[3])
	}
	if rows[4].label != "Long Standby Name → Primary" || !strings.Contains(rows[4].status, "peer identity unknown") {
		t.Fatalf("observed unknown-peer row=%+v", rows[4])
	}
	if rows[5].label != "Offline Node → unknown peer" || !strings.Contains(rows[5].status, "stale") {
		t.Fatalf("stale disconnected component row=%+v", rows[5])
	}
}

func TestTopologyStaleRelationshipsKeepKnownRegisteredLabels(t *testing.T) {
	snapshot := topology.Snapshot{
		Nodes:         []topology.Node{{ID: "registered:primary", Label: "Primary", Open: true, Role: topology.RolePrimary}},
		Relationships: []topology.Relationship{{FromID: "registered:old-async", ToID: "registered:primary", Kind: topology.Physical, Confidence: topology.Stale, State: topology.LinkStale}},
	}
	rows := topologyDisplayRows(snapshot, map[string]string{"registered:old-async": "Async standby"})
	if len(rows) != 2 || rows[1].label != "Async standby → Primary" {
		t.Fatalf("stale relationship lost registered labels: %+v", rows)
	}
}

func TestTopologyDashboardFiltersByServerRoleTypeAndStatus(t *testing.T) {
	snapshot := topology.Snapshot{
		Nodes:         []topology.Node{{ID: "registered:async", Label: "Long Async Server", Open: true, Role: topology.RoleStandby}},
		Relationships: []topology.Relationship{{ID: "edge", FromID: "registered:async", ToID: "unknown:peer", Kind: topology.Physical, Confidence: topology.Inferred, State: topology.LinkCurrent}},
	}
	rows := topologyDisplayRows(snapshot)
	for filter, want := range map[string]int{"server:async role:standby": 2, "server:Long role:standby": 2, "type:physical status:current": 1, "type:physical server:unknown": 1, "role:standby type:physical": 1} {
		matched := 0
		for _, row := range rows {
			if topologyRowMatchesFilter(row, filter) {
				matched++
			}
		}
		if matched != want {
			t.Errorf("filter %q matched %d rows, want %d", filter, matched, want)
		}
	}
	if topologyRowMatchesFilter(rows[0], "role:primary") || topologyRowMatchesFilter(rows[1], "type:logical") {
		t.Fatal("filter matched a row outside its role or relationship type")
	}
}

func TestTopologyDashboardFilterKeyboardWorkflow(t *testing.T) {
	a := newFrameApp(80, 24)
	d := NewTopologyDashboard(a)
	defer d.Close()
	d.snapshot = topology.Snapshot{Nodes: []topology.Node{
		{ID: "primary", Label: "primary", Role: topology.RolePrimary, Open: true},
		{ID: "async", Label: "async-standby", Role: topology.RoleStandby, Open: true},
	}}
	d.hasSnapshot, d.modeSelect = true, false
	d.refreshTopologyRows()
	d.HandleKey(tcell.NewEventKey(tcell.KeyRune, "/", tcell.ModNone))
	d.HandleKey(tcell.NewEventKey(tcell.KeyRune, "role:standby server:async", tcell.ModNone))
	d.HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	if len(d.rows) != 1 || d.rows[0].label != "async-standby" || d.filterEditing {
		t.Fatalf("filter editor produced rows=%+v editing=%v", d.rows, d.filterEditing)
	}
	d.HandleKey(tcell.NewEventKey(tcell.KeyEscape, "", tcell.ModNone))
	if len(d.rows) != 2 || d.filterText != "" {
		t.Fatalf("Escape did not clear the applied filter: rows=%d filter=%q", len(d.rows), d.filterText)
	}
}

func TestTopologyRelationshipDetailShowsEvidenceAndAmbiguousCandidates(t *testing.T) {
	relationship := &topology.Relationship{
		FromID: "publisher", ToID: "unknown:publisher:sender:9", Kind: topology.Logical,
		Confidence: topology.Confirmed, State: topology.LinkUnresolved,
		Candidates: []string{"subscriber-a", "subscriber-b"},
		Evidence:   []string{"server reported sender session", "slot name matches two registered subscriptions"},
		FirstSeen:  time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC),
	}
	lines := topologyDetailLines(topologyDisplayRow{relationship: relationship, fromLabel: "Publisher", toLabel: "Unknown peer reported by publisher"})
	joined := strings.Join(lines, "\n")
	for _, want := range []string{"Relationship: Publisher → Unknown peer reported by publisher", "Confidence: confirmed_observation", "State: unresolved", "Ambiguous candidates: subscriber-a, subscriber-b", "Evidence: server reported sender session", "Evidence: slot name matches two registered subscriptions"} {
		if !strings.Contains(joined, want) {
			t.Errorf("relationship detail %q lacks %q", joined, want)
		}
	}
	if strings.Contains(joined, "Confirmed peer") {
		t.Fatalf("server observation was presented as confirmed peer identity: %s", joined)
	}
}

func TestTopologyConnectionErrorsAreNavigableRows(t *testing.T) {
	snapshot := topology.Snapshot{
		Nodes:  []topology.Node{{ID: "registered-id", Label: "restricted standby", Open: false}},
		Errors: []topology.ConnectionError{{ConnectionID: "registered-id", State: topology.ResultClosed, Message: "registered connection is closed"}},
	}
	rows := topologyDisplayRows(snapshot)
	if len(rows) != 2 || rows[1].kind != "Collection error" || rows[1].label != "restricted standby" {
		t.Fatalf("connection error rows=%+v", rows)
	}
	detail := strings.Join(topologyDetailLines(rows[1]), "\n")
	if !strings.Contains(detail, "Collection state: connection_closed") || !strings.Contains(detail, "Error: registered connection is closed") {
		t.Fatalf("collection error detail=%q", detail)
	}
}

func TestTopologyDashboardShowsRoleChangesAndRestrictedVisibility(t *testing.T) {
	n := &topology.Node{
		ID: "registered:async", Label: "async-standby", Open: true, Role: topology.RolePrimary,
		Results: map[topology.Family]topology.FamilyResult{
			topology.FamilySenders:  {State: topology.ResultHidden},
			topology.FamilyReceiver: {State: topology.ResultHidden},
		},
	}
	rows := topologyDisplayRows(topology.Snapshot{Nodes: []topology.Node{*n}})
	if len(rows) != 1 || rows[0].status != "primary · monitoring details restricted" {
		t.Fatalf("promoted restricted node row=%+v", rows)
	}
	detail := strings.Join(topologyDetailLines(rows[0]), "\n")
	if !strings.Contains(detail, "Role: primary") || !strings.Contains(detail, "senders: hidden") || !strings.Contains(detail, "receiver: hidden") {
		t.Fatalf("role/restriction detail=%q", detail)
	}
}

func TestTopologyDashboardRequiresExplicitRegisteredSubset(t *testing.T) {
	a := newFrameApp(80, 24)
	a.connections = []*db.ServerConn{
		{Opts: config.Connection{Host: "primary"}},
		{Opts: config.Connection{Host: "standby"}},
	}
	d := NewTopologyDashboard(a)
	defer d.Close()
	if !d.modeSelect || d.hasSnapshot || d.collecting {
		t.Fatalf("dashboard started collection without explicit input: modeSelect=%v snapshot=%v collecting=%v", d.modeSelect, d.hasSnapshot, d.collecting)
	}
	if got := d.selectedConnections(); len(got) != 0 {
		t.Fatalf("initial selected subset=%d, want 0", len(got))
	}
	d.grid.SetSelectedRow(1)
	d.toggleSelectedRow()
	got := d.selectedConnections()
	if len(got) != 1 || got[0].Label != "standby" || got[0].Open || got[0].Reader != nil {
		t.Fatalf("selected subset=%+v registration=%+v server=%v open=%v; want only the registered, disconnected standby and no dialable reader", got, d.registrations[1], d.registrations[1].conn.Server, d.registrations[1].conn.IsOpen())
	}
}

func TestTopologyDashboardRepeatedOpenCloseKeepsCallerConnection(t *testing.T) {
	a := newFrameApp(80, 24)
	sc := &db.ServerConn{Opts: config.Connection{Host: "registered"}}
	a.connections = []*db.ServerConn{sc}
	for range 10 {
		a.showTopologyDashboard()
		d, ok := a.panels.ActivePanel().(*TopologyDashboard)
		if !ok {
			t.Fatal("opening topology did not activate its panel")
		}
		a.handleKey(tcell.NewEventKey(tcell.KeyCtrlW, "", tcell.ModNone))
		if a.panels.ActivePanel() == d {
			t.Fatal("Ctrl+W left a repeated topology panel open")
		}
		if !sc.IsOpen() {
			t.Fatal("closing topology changed caller-owned connection state")
		}
	}
}

func TestTopologyDashboardRendersNarrowTerminalAndSupportsKeyboardNavigation(t *testing.T) {
	a := newFrameApp(20, 5)
	d := NewTopologyDashboard(a)
	d.snapshot = topology.Snapshot{Nodes: []topology.Node{
		{ID: "long", Label: "A very long registered database name", Role: topology.RolePrimary, Open: true},
		{ID: "offline", Label: "offline", Role: topology.RoleUnknown, Open: false},
	}}
	d.hasSnapshot = true
	d.modeSelect = false
	d.refreshTopologyRows()
	d.SetBounds(0, 0, 20, 5)
	d.Draw(screenOf(a))
	if d.grid.SelectedRow() != 0 {
		t.Fatalf("initial selected row=%d, want 0", d.grid.SelectedRow())
	}
	d.HandleKey(tcell.NewEventKey(tcell.KeyDown, "", tcell.ModNone))
	if d.grid.SelectedRow() != 1 {
		t.Fatalf("selected row after Down=%d, want 1", d.grid.SelectedRow())
	}
	d.Draw(screenOf(a))
}

func TestTopologyDashboardPreservesSelectedRelationshipAcrossRefreshReordering(t *testing.T) {
	a := newFrameApp(80, 24)
	d := NewTopologyDashboard(a)
	defer d.Close()
	d.snapshot = topology.Snapshot{
		Nodes:         []topology.Node{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}},
		Relationships: []topology.Relationship{{ID: "a/b", FromID: "a", ToID: "b", Kind: topology.Physical}},
	}
	d.hasSnapshot, d.modeSelect = true, false
	d.refreshTopologyRows()
	d.grid.SetSelectedRow(2)
	d.snapshot.Nodes = append([]topology.Node{{ID: "new", Label: "New node"}}, d.snapshot.Nodes...)
	d.refreshTopologyRows()
	if got := d.selectedDetail().relationship; got == nil || got.ID != "a/b" {
		t.Fatalf("refresh changed selected relationship: row=%d detail=%+v", d.grid.SelectedRow(), got)
	}
}

func TestTopologyDashboardMarksRetainedSnapshotStaleAfterFailedRefresh(t *testing.T) {
	previous := topology.Snapshot{
		Nodes:         []topology.Node{{ID: "primary", Label: "Primary", Role: topology.RolePrimary}},
		Relationships: []topology.Relationship{{ID: "primary/physical/1/2", FromID: "primary", ToID: "unknown:primary:sender:1:2", Kind: topology.Physical, Confidence: topology.Confirmed, State: topology.LinkUnresolved, Evidence: []string{"server observation"}}},
	}
	got := markTopologySnapshotStale(previous, fmt.Errorf("refresh canceled"))
	if got.Relationships[0].State != topology.LinkStale || got.Relationships[0].Confidence != topology.Stale {
		t.Fatalf("failed refresh retained current-looking relationship: %+v", got.Relationships[0])
	}
	if !strings.Contains(strings.Join(got.Relationships[0].Evidence, " "), "refresh failed") {
		t.Fatalf("stale evidence does not explain failed refresh: %+v", got.Relationships[0].Evidence)
	}
	if previous.Relationships[0].State != topology.LinkUnresolved || len(previous.Relationships[0].Evidence) != 1 {
		t.Fatalf("marking stale mutated the last successful snapshot: %+v", previous.Relationships[0])
	}
}

type topologyBlockingReader struct {
	started  chan struct{}
	canceled chan struct{}
}

func (r *topologyBlockingReader) Info(ctx context.Context) (*pgmo.ServerInfo, error) {
	close(r.started)
	<-ctx.Done()
	close(r.canceled)
	return nil, ctx.Err()
}
func (*topologyBlockingReader) RecoveryStatus(context.Context) (*pgmo.RecoveryStatus, error) {
	return nil, nil
}
func (*topologyBlockingReader) WALSenders(context.Context) ([]*pgmo.WALSender, error) {
	return nil, nil
}
func (*topologyBlockingReader) ReplicationSlots(context.Context) ([]*pgmo.ReplicationSlot, error) {
	return nil, nil
}
func (*topologyBlockingReader) WALReceiver(context.Context) (*pgmo.WALReceiver, error) {
	return nil, nil
}
func (*topologyBlockingReader) Subscriptions(context.Context, pgmo.ObjectFilter) ([]*pgmo.Subscription, error) {
	return nil, nil
}
func (*topologyBlockingReader) SubscriptionWorkers(context.Context) ([]*pgmo.SubscriptionWorker, error) {
	return nil, nil
}

func TestTopologyDashboardCloseCancelsPassWithoutClosingConnection(t *testing.T) {
	a := newFrameApp(80, 24)
	sc := &db.ServerConn{Opts: config.Connection{Host: "registered"}}
	a.connections = []*db.ServerConn{sc}
	d := NewTopologyDashboard(a)
	idx := a.panels.AddPanel(d)
	a.panels.SetActiveIndex(idx)
	a.focusPanels()
	reader := &topologyBlockingReader{started: make(chan struct{}), canceled: make(chan struct{})}
	d.registrations[0].selected = true
	d.registrations[0].reader = reader
	d.beginCollection()
	select {
	case <-reader.started:
	case <-time.After(time.Second):
		t.Fatal("collection did not reach the blocking registered reader")
	}
	d.beginCollection()
	a.handleKey(tcell.NewEventKey(tcell.KeyCtrlW, "", tcell.ModNone))
	select {
	case <-reader.canceled:
	case <-time.After(time.Second):
		t.Fatal("dashboard closure did not cancel the active collection")
	}
	if !sc.IsOpen() {
		t.Fatal("dashboard closure closed its caller-owned ServerConn")
	}
	if a.panels.ActivePanel() == d {
		t.Fatal("Ctrl+W did not close the topology dashboard panel")
	}
}

func TestTopologyDashboardRendersSyntheticInventories(t *testing.T) {
	for _, count := range []int{50, 250, 500} {
		t.Run(strconv.Itoa(count), func(t *testing.T) {
			a := newFrameApp(120, 40)
			d := NewTopologyDashboard(a)
			nodes := make([]topology.Node, count)
			links := make([]topology.Relationship, count-1)
			for i := range nodes {
				nodes[i] = topology.Node{ID: fmt.Sprintf("registered:%03d", i), Label: fmt.Sprintf("synthetic-server-%03d", i), Open: true, Role: topology.RoleStandby}
				if i > 0 {
					links[i-1] = topology.Relationship{ID: fmt.Sprintf("link:%03d", i), FromID: nodes[i-1].ID, ToID: nodes[i].ID, Kind: topology.Physical, Confidence: topology.Inferred, State: topology.LinkCurrent}
				}
			}
			d.snapshot = topology.Snapshot{Nodes: nodes, Relationships: links, CompletedAt: time.Now()}
			d.hasSnapshot, d.modeSelect = true, false
			d.refreshTopologyRows()
			d.SetBounds(0, 0, 120, 40)
			started := time.Now()
			d.Draw(screenOf(a))
			t.Logf("rendered %d registered nodes and %d links in %s", len(nodes), len(links), time.Since(started))
			if len(d.rows) != count*2-1 {
				t.Fatalf("visible row model has %d entries, want %d", len(d.rows), count*2-1)
			}
			d.Close()
		})
	}
}

func BenchmarkTopologyDashboardRender(b *testing.B) {
	for _, count := range []int{50, 250, 500} {
		b.Run(strconv.Itoa(count), func(b *testing.B) {
			a := newFrameApp(120, 40)
			d := NewTopologyDashboard(a)
			nodes := make([]topology.Node, count)
			links := make([]topology.Relationship, count-1)
			for i := range nodes {
				nodes[i] = topology.Node{ID: fmt.Sprintf("registered:%03d", i), Label: fmt.Sprintf("synthetic-server-%03d", i), Open: true, Role: topology.RoleStandby}
				if i > 0 {
					links[i-1] = topology.Relationship{ID: fmt.Sprintf("link:%03d", i), FromID: nodes[i-1].ID, ToID: nodes[i].ID, Kind: topology.Physical, Confidence: topology.Inferred, State: topology.LinkCurrent}
				}
			}
			d.snapshot = topology.Snapshot{Nodes: nodes, Relationships: links, CompletedAt: time.Now()}
			d.hasSnapshot, d.modeSelect = true, false
			d.SetBounds(0, 0, 120, 40)
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				d.refreshTopologyRows()
				d.Draw(screenOf(a))
			}
			d.Close()
		})
	}
}

// Enable explicitly with C5C_PLAYGROUND=1 from the supported six-node
// playground. It captures the dashboard rendering from the live collector.
func TestTopologyDashboardLivePlaygroundCapture(t *testing.T) {
	if os.Getenv("C5C_PLAYGROUND") != "1" {
		t.Skip("set C5C_PLAYGROUND=1 to run against the six-node playground")
	}
	registrations := []struct {
		label string
		port  int
	}{
		{"primary", 56632}, {"sync-standby", 57633}, {"async-standby", 56634},
		{"cascade-standby", 57635}, {"logical-sub1", 56636}, {"logical-sub2", 56637},
	}
	a := newFrameApp(120, 40)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	for _, registration := range registrations {
		opts := config.Connection{Name: registration.label, Host: "127.0.0.1", Port: registration.port, Database: "playground", User: "postgres"}
		sc, err := db.Connect(ctx, opts, db.RoleExplorer)
		if err != nil {
			for _, connected := range a.connections {
				connected.Close()
			}
			t.Fatalf("connect registered playground node %s:%d: %v", registration.label, registration.port, err)
		}
		a.connections = append(a.connections, sc)
	}
	t.Cleanup(func() {
		for _, sc := range a.connections {
			if sc != nil {
				sc.Close()
			}
		}
	})
	d := NewTopologyDashboard(a)
	idx := a.panels.AddPanel(d)
	a.panels.SetActiveIndex(idx)
	for i := range d.registrations {
		d.registrations[i].selected = true
	}
	started := time.Now()
	d.beginCollection()
	waitAndDrain(t, a)
	latency := time.Since(started)
	if d.err != nil {
		t.Fatalf("collect live registered topology through dashboard refresh: %v", d.err)
	}
	snapshot := d.snapshot
	d.SetBounds(0, 0, 120, 40)
	d.Draw(screenOf(a))
	for _, sc := range a.connections {
		if !sc.IsOpen() {
			t.Fatalf("dashboard collection closed caller-owned connection %s", sc.Label())
		}
	}
	if len(snapshot.Nodes) != len(registrations) {
		t.Fatalf("observed %d registered nodes, want %d", len(snapshot.Nodes), len(registrations))
	}
	roles := make(map[string]topology.Role, len(snapshot.Nodes))
	for _, node := range snapshot.Nodes {
		roles[node.Label] = node.Role
	}
	for label, want := range map[string]topology.Role{
		"primary": topology.RolePrimary, "sync-standby": topology.RoleStandby,
		"async-standby": topology.RoleStandby, "cascade-standby": topology.RoleStandby,
		"logical-sub1": topology.RolePrimary, "logical-sub2": topology.RolePrimary,
	} {
		if roles[label] != want {
			t.Errorf("node %s role=%s, want %s", label, roles[label], want)
		}
	}
	sendersByNode := map[string]int{}
	for _, sender := range snapshot.Senders {
		sendersByNode[sender.ObserverID]++
	}
	for _, node := range snapshot.Nodes {
		if node.Label != "primary" && node.Label != "async-standby" && sendersByNode[node.ID] != 0 {
			t.Errorf("non-sender node %s reported %d sender rows", node.Label, sendersByNode[node.ID])
		}
	}
	if sendersByNode[snapshot.Nodes[0].ID] != 4 || len(snapshot.Receivers) != 3 || len(snapshot.Subscriptions) != 2 || len(snapshot.Workers) != 2 {
		t.Errorf("live PostgreSQL counts: senders=%d receivers=%d subscriptions=%d workers=%d; want 4 primary senders, 3 receivers, 2 subscriptions and workers",
			sendersByNode[snapshot.Nodes[0].ID], len(snapshot.Receivers), len(snapshot.Subscriptions), len(snapshot.Workers))
	}
	kinds := map[topology.LinkKind]bool{}
	physical, logical := 0, 0
	for _, edge := range snapshot.Relationships {
		kinds[edge.Kind] = true
		if edge.Kind == topology.Physical {
			physical++
		}
		if edge.Kind == topology.Logical {
			logical++
		}
	}
	if !kinds[topology.Physical] || !kinds[topology.Logical] {
		t.Fatalf("live topology kinds=%v, want physical and logical", kinds)
	}
	if physical != 3 || logical != 4 {
		t.Errorf("live relationship counts: physical=%d logical=%d, want 3 physical links and 4 logical observations", physical, logical)
	}
	captureDir := filepath.Join("..", "..", "docs", "c5c", "captures")
	if err := os.MkdirAll(captureDir, 0o755); err != nil {
		t.Fatal(err)
	}
	jsonData, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(captureDir, "live-topology.json"), append(jsonData, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(captureDir, "live-dashboard.txt"), []byte(screenOf(a).Snapshot()), 0o644); err != nil {
		t.Fatal(err)
	}
	d.grid.SetSelectedRow(len(snapshot.Nodes))
	d.Draw(screenOf(a))
	if err := os.WriteFile(filepath.Join(captureDir, "live-dashboard-edge.txt"), []byte(screenOf(a).Snapshot()), 0o644); err != nil {
		t.Fatal(err)
	}
	primaryOnly, err := d.collector.Refresh(ctx, d.selectedConnections()[:1])
	if err != nil {
		t.Fatal(err)
	}
	d.snapshot = topology.MarkUnobservedAsStale(snapshot, primaryOnly)
	d.refreshTopologyRows()
	d.Draw(screenOf(a))
	if len(d.snapshot.Nodes) != 1 {
		t.Fatalf("partial selected pass has %d nodes, want 1", len(d.snapshot.Nodes))
	}
	if err := os.WriteFile(filepath.Join(captureDir, "partial-primary.txt"), []byte(screenOf(a).Snapshot()), 0o644); err != nil {
		t.Fatal(err)
	}

	loadScenario := func(name string, mergePrior bool) topology.Snapshot {
		t.Helper()
		path := filepath.Join("testdata", "topology", name)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read saved live scenario %s: %v", name, err)
		}
		var envelope struct {
			Snapshot topology.Snapshot `json:"snapshot"`
		}
		if err := json.Unmarshal(data, &envelope); err != nil {
			t.Fatal(err)
		}
		scenario := envelope.Snapshot
		if mergePrior {
			scenario = topology.MarkUnobservedAsStale(snapshot, scenario)
		}
		return scenario
	}
	for _, scenario := range []struct {
		name  string
		merge bool
	}{
		{"disconnected-async.json", true},
		{"promoted-async.json", false},
		{"reconnected-async.json", false},
		{"restricted-topology.json", false},
	} {
		d.snapshot = loadScenario(scenario.name, scenario.merge)
		d.refreshTopologyRows()
		d.Draw(screenOf(a))
		captureName := strings.TrimSuffix(strings.TrimSuffix(filepath.Base(scenario.name), ".json"), ".txt") + ".txt"
		if err := os.WriteFile(filepath.Join(captureDir, captureName), []byte(screenOf(a).Snapshot()), 0o644); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(scenario.name, "promoted") {
			found := false
			for _, node := range d.snapshot.Nodes {
				if node.Label == "async" && node.Role == topology.RolePrimary {
					found = true
				}
			}
			if !found {
				t.Fatal("promotion scenario did not show async as primary")
			}
		}
	}
	t.Logf("registered=%d, collector family calls=%d, elapsed=%s, relationships=%d, errors=%d",
		len(registrations), len(registrations)*7, latency, len(snapshot.Relationships), len(snapshot.Errors))
	if d.collecting {
		t.Fatal("synchronous test collection should have completed")
	}
	d.Close()
	for _, sc := range a.connections {
		if !sc.IsOpen() {
			t.Fatalf("dashboard Close closed caller-owned connection %s", sc.Label())
		}
	}
}

// C5D captures one live operational state through the dashboard's F5/refresh
// lifecycle. The caller controls disposable-playground state with run.sh and
// supplies a unique C5D_SCENARIO for each capture.
func TestTopologyDashboardC5DLiveScenarioCapture(t *testing.T) {
	if os.Getenv("C5D_PLAYGROUND") != "1" {
		t.Skip("set C5D_PLAYGROUND=1 to capture a live disposable-playground scenario")
	}
	scenario := os.Getenv("C5D_SCENARIO")
	if scenario == "" || strings.ContainsAny(scenario, "/\\") {
		t.Fatal("C5D_SCENARIO must be a non-empty filename-safe scenario name")
	}
	registrations := []struct {
		label string
		port  int
	}{
		{"primary", 56632}, {"sync-standby", 57633}, {"async-standby", 56634},
		{"cascade-standby", 57635}, {"logical-sub1", 56636}, {"logical-sub2", 56637},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	a := newFrameApp(120, 40)
	for _, registration := range registrations {
		opts := config.Connection{Name: registration.label, Host: "127.0.0.1", Port: registration.port, Database: "playground", User: "postgres"}
		if user := os.Getenv("C5D_USER"); user != "" {
			opts.User = user
			opts.Password = os.Getenv("C5D_PASSWORD")
		}
		sc, err := db.Connect(ctx, opts, db.RoleExplorer)
		if err != nil {
			t.Logf("registered %s as unavailable: %v", registration.label, err)
			sc = &db.ServerConn{Opts: opts}
		}
		a.connections = append(a.connections, sc)
	}
	t.Cleanup(func() {
		for _, sc := range a.connections {
			if sc != nil {
				sc.Close()
			}
		}
	})
	d := NewTopologyDashboard(a)
	idx := a.panels.AddPanel(d)
	a.panels.SetActiveIndex(idx)
	for i := range d.registrations {
		d.registrations[i].selected = true
	}
	d.modeSelect = false
	started := time.Now()
	d.beginCollection()
	if scenario == "connection-removed-during-collection" {
		removed := d.registrations[2].conn
		time.Sleep(time.Millisecond)
		removed.Close()
		for i, sc := range a.connections {
			if sc == removed {
				a.connections = append(a.connections[:i], a.connections[i+1:]...)
				break
			}
		}
	}
	waitAndDrain(t, a)
	if d.err != nil {
		t.Fatalf("dashboard refresh for %s: %v", scenario, d.err)
	}
	d.SetBounds(0, 0, 120, 40)
	d.Draw(screenOf(a))
	t.Logf("%s dashboard refresh: %s for %d nodes, %d relationships, %d family errors", scenario, time.Since(started), len(d.snapshot.Nodes), len(d.snapshot.Relationships), len(d.snapshot.Errors))
	captureDir := filepath.Join("..", "..", "docs", "c5d", "captures")
	if err := os.MkdirAll(captureDir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := json.MarshalIndent(d.snapshot, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(captureDir, scenario+".json"), append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(captureDir, scenario+".txt"), []byte(screenOf(a).Snapshot()), 0o644); err != nil {
		t.Fatal(err)
	}
	d.Close()
}
