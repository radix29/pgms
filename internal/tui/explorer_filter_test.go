package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/controls"
)

func nameProp() filterProp   { return filterProp{id: fpName, name: "Name"} }
func schemaProp() filterProp { return filterProp{id: fpSchema, name: "Schema"} }

func nameFilter(value string) *nodeFilter {
	return &nodeFilter{criteria: []filterCriterion{{prop: nameProp(), op: opContains, value: value}}}
}

// objectFilter narrows the loader's own filter further: its System half is
// kept, every criterion is appended to its property's list with pgmo's
// operator, and base's slices are never written into (a familyLoader's base
// is shared by every load of that folder type).
func TestObjectFilterNarrowsTheLoadersFilter(t *testing.T) {
	sys := false
	base := pgmo.ObjectFilter{System: &sys, Name: make([]pgmo.TextCriterion, 1, 4)}
	base.Name[0] = pgmo.TextCriterion{Op: pgmo.TextEquals, Value: "kept"}
	f := &nodeFilter{criteria: []filterCriterion{
		{prop: nameProp(), op: opNotContains, value: "tmp"},
		{prop: schemaProp(), op: opEquals, value: `"App"`},
		{prop: schemaProp(), op: opNotEquals, value: "audit"},
	}}
	got := f.objectFilter(base)
	if got.System != &sys {
		t.Error("the loader's System half was dropped")
	}
	wantName := []pgmo.TextCriterion{{Op: pgmo.TextEquals, Value: "kept"}, {Op: pgmo.TextNotContains, Value: "tmp"}}
	if !slices.Equal(got.Name, wantName) {
		t.Errorf("Name = %v, want %v", got.Name, wantName)
	}
	wantSchema := []pgmo.TextCriterion{{Op: pgmo.TextEquals, Value: `"App"`}, {Op: pgmo.TextNotEquals, Value: "audit"}}
	if !slices.Equal(got.Schema, wantSchema) {
		t.Errorf("Schema = %v, want %v", got.Schema, wantSchema)
	}
	if spare := base.Name[:2]; spare[1] != (pgmo.TextCriterion{}) {
		t.Errorf("base's backing array was written: %v", spare)
	}

	var none *nodeFilter
	if got := none.objectFilter(base); got.System != &sys || len(got.Name) != 1 {
		t.Errorf("no filter changed the loader's: %+v", got)
	}
}

// Every operator maps to its own pgmo operator: one mapped to another lists
// the wrong rows with no sign of it.
func TestFilterOpsMapToPgmo(t *testing.T) {
	want := map[filterOp]pgmo.TextOp{
		opContains: pgmo.TextContains, opNotContains: pgmo.TextNotContains,
		opEquals: pgmo.TextEquals, opNotEquals: pgmo.TextNotEquals,
	}
	if len(filterOps) != len(want) {
		t.Fatalf("filterOps has %d operators, want %d", len(filterOps), len(want))
	}
	for _, op := range filterOps {
		if got := op.textOp(); got != want[op] {
			t.Errorf("%v → %v, want %v", op, got, want[op])
		}
		if op.String() == "" {
			t.Errorf("operator %d has no name", op)
		}
	}
}

// A filterable folder is one with a loader that reads a listing taking the
// filter: a relation's folders (no filter in pgmo), a group (no loader) and
// a leaf are offered none. Schema only where a family has a schema.
func TestFilterPropsOnlyOnFilteredListings(t *testing.T) {
	for nt := NodeType(0); nt < nodeTypeCount; nt++ {
		props := filterProps(nt)
		if len(props) == 0 {
			continue
		}
		if _, ok := childLoaders[nt]; !ok {
			t.Errorf("%s offers a filter but has no loader", nodeTypeName(nt))
		}
		if props[0].id != fpName {
			t.Errorf("%s: first property is %s, want Name", nodeTypeName(nt), props[0].name)
		}
	}
	for _, nt := range []NodeType{NodeColumns, NodeConstraints, NodeIndexes, NodeTriggers, NodePolicies,
		NodePartitions, NodeRules, NodeStatistics, NodeSchemaGroup, NodeServer, NodeDatabase, NodeRoles, NodeTable} {
		if filterProps(nt) != nil {
			t.Errorf("%s offers a filter", nodeTypeName(nt))
		}
	}
	for nt, want := range map[NodeType]int{NodeTables: 2, NodeExtensions: 2, NodeSchemas: 1, NodeDatabases: 1, NodeSettings: 1} {
		if got := len(filterProps(nt)); got != want {
			t.Errorf("%s offers %d properties, want %d", nodeTypeName(nt), got, want)
		}
	}
}

// queryFor is the one query the fake answered whose text holds match.
func queryFor(t *testing.T, f *pgmotest.Fake, match string) pgmotest.Query {
	t.Helper()
	for _, q := range f.Queries() {
		if strings.Contains(q.Text, match) {
			return q
		}
	}
	t.Fatalf("no query matching %q", match)
	return pgmotest.Query{}
}

// A folder's filter reaches the server, folded (CUST → cust) and alongside
// the loader's own System half; pgMS filters nothing itself
// (docs/db-rules.md). Checked for a database family and each server-scope
// listing.
func TestLoadersPushTheFolderFilterDown(t *testing.T) {
	cases := []struct {
		folder NodeType
		load   childLoader
		match  string
	}{
		{NodeTables, tablesLoader(false), "FROM pg_catalog.pg_class c\nJOIN"},
		{NodeDatabases, databasesLoader(false), "FROM pg_catalog.pg_database d"},
		{NodeLoginRoles, rolesLoader(NodeLoginRoles), "FROM pg_catalog.pg_roles r"},
		{NodeTablespaces, loadTablespacesChildren, "pg_catalog.pg_tablespace"},
		{NodeSettings, loadSettingsChildren, "pg_catalog.pg_settings"},
	}
	for _, c := range cases {
		f, l := fakeLoader(t)
		f.On(c.match, rowsOf(nil))
		folder := l.folder(c.folder, pgmotest.DefaultDatabase)
		folder.data.Filter = nameFilter("CUST")
		if _, err := c.load(l, folder); err != nil {
			t.Fatalf("%s: %v", nodeTypeName(c.folder), err)
		}
		q := queryFor(t, f, c.match)
		if !strings.Contains(q.Text, "strpos") || !slices.Contains(q.Args, any("cust")) {
			t.Errorf("%s: query does not narrow by the folded name:\n%s\nargs %v", nodeTypeName(c.folder), q.Text, q.Args)
		}

		// Unfiltered, the same listing carries no criterion.
		f, l = fakeLoader(t)
		f.On(c.match, rowsOf(nil))
		if _, err := c.load(l, l.folder(c.folder, pgmotest.DefaultDatabase)); err != nil {
			t.Fatal(err)
		}
		if q := queryFor(t, f, c.match); strings.Contains(q.Text, "strpos") {
			t.Errorf("%s: an unfiltered folder's query narrows by name:\n%s", nodeTypeName(c.folder), q.Text)
		}
	}
}

// A Schema criterion narrows the schema column, not the name.
func TestSchemaCriterionNarrowsTheSchema(t *testing.T) {
	f, l := fakeLoader(t)
	f.On("FROM pg_catalog.pg_class c\nJOIN", rowsOf(nil))
	folder := l.folder(NodeTables, pgmotest.DefaultDatabase)
	folder.data.Filter = &nodeFilter{criteria: []filterCriterion{{prop: schemaProp(), op: opEquals, value: "app"}}}
	if _, err := tablesLoader(false)(l, folder); err != nil {
		t.Fatal(err)
	}
	q := queryFor(t, f, "FROM pg_catalog.pg_class c\nJOIN")
	if !strings.Contains(q.Text, "n.nspname = $") || strings.Contains(q.Text, "c.relname = $") {
		t.Errorf("Schema equals did not narrow n.nspname:\n%s", q.Text)
	}
}

func filterConn(host, user string) *db.ServerConn {
	return &db.ServerConn{Opts: config.Connection{Host: host, User: user}}
}

// A remembered filter comes back on a fresh node of the same folder — same
// cluster and sign-in, same database, same type — and on no other; clearing
// it forgets it.
func TestRememberedFilterIsRestoredByIdentity(t *testing.T) {
	a := newTestApp()
	sc := filterConn("srv", "alice")
	f := nameFilter("cust")
	a.rememberFilter(sc, nodeData{Type: NodeTables, DBName: "app"}, f)

	fresh := func() []*explorerNode {
		return []*explorerNode{
			{data: nodeData{Type: NodeTables, DBName: "app"}},
			{data: nodeData{Type: NodeTables, DBName: "other"}},
			{data: nodeData{Type: NodeViews, DBName: "app"}},
			{data: nodeData{Type: NodeSystemTables, DBName: "app"}},
		}
	}
	kids := fresh()
	a.restoreFilters(filterConn("srv", "alice"), kids) // a reconnect: another *ServerConn
	if kids[0].data.Filter != f {
		t.Error("the filter was not restored on the same folder after a reconnect")
	}
	for _, k := range kids[1:] {
		if k.data.Filter != nil {
			t.Errorf("%s in %s got the filter", nodeTypeName(k.data.Type), k.data.DBName)
		}
	}

	kids = fresh()
	a.restoreFilters(filterConn("srv", "bob"), kids)
	if kids[0].data.Filter != nil {
		t.Error("another sign-in got alice's filter")
	}

	a.rememberFilter(sc, nodeData{Type: NodeTables, DBName: "app"}, nil)
	kids = fresh()
	a.restoreFilters(sc, kids)
	if kids[0].data.Filter != nil {
		t.Error("a removed filter came back")
	}
}

// fetchChildren restores before returning, so a Refresh of the database
// rebuilds its Tables folder already filtered — before that folder's own
// load, which reads the filter.
func TestFetchChildrenRestoresFilters(t *testing.T) {
	a := newTestApp()
	fake := pgmotest.New(t)
	sc := &db.ServerConn{Opts: config.Connection{Host: "srv"}, Server: fake.Server()}
	f := nameFilter("cust")
	a.rememberFilter(sc, nodeData{Type: NodeTables, DBName: "app"}, f)
	dbNode := &explorerNode{label: "app", data: nodeData{Type: NodeDatabase, Name: "app", DBName: "app", conn: sc}}
	kids := a.fetchChildren(t.Context(), dbNode)
	for _, k := range kids {
		if want := k.data.Type == NodeTables; (k.data.Filter == f) != want {
			t.Errorf("%s: Filter = %v", k.label, k.data.Filter)
		}
	}
}

// Applying a filter labels the folder "(filtered)", says what it does, and
// reloads the folder; removing it takes both back.
func TestApplyNodeFilterLabelsAndReloads(t *testing.T) {
	a := newTestApp()
	folder := groupTree(t, a, NodeTables, obj(NodeTable, "app", "orders"))
	loads := 0
	a.explorer.tree.Load = func(*explorerNode) { loads++ }

	a.applyNodeFilter(folder, nameFilter("ord"))
	if loads != 1 {
		t.Errorf("applying a filter loaded %d times, want 1", loads)
	}
	if got := a.explorer.row(folder, 1).Label; got != "Tables (filtered)" {
		t.Errorf("row label = %q, want Tables (filtered)", got)
	}
	if want := `Filter applied to Tables: Name contains ord`; a.statusText != want {
		t.Errorf("status = %q, want %q", a.statusText, want)
	}
	kids := []*explorerNode{{data: nodeData{Type: NodeTables, DBName: "db1"}}}
	a.restoreFilters(folder.data.conn, kids)
	if kids[0].data.Filter == nil {
		t.Error("an applied filter was not remembered")
	}

	a.applyNodeFilter(folder, &nodeFilter{criteria: []filterCriterion{
		{prop: nameProp(), op: opEquals, value: `"Ord"`}, {prop: schemaProp(), op: opNotContains, value: "tmp"}}})
	if want := `Filter applied to Tables: Name equals "Ord", Schema does not contain tmp`; a.statusText != want {
		t.Errorf("status = %q, want %q (each value as typed)", a.statusText, want)
	}

	a.applyNodeFilter(folder, nil)
	if got := a.explorer.row(folder, 1).Label; got != "Tables" {
		t.Errorf("row label after removal = %q", got)
	}
	if a.statusText != "Filter removed from Tables" {
		t.Errorf("status = %q", a.statusText)
	}
}

// A filtered folder in Group by Schema shows only the matching schemas'
// groups (they are built from what the server returned), and the
// "(filtered)" suffix is the folder's, not its groups' (gossms
// TestGroupingFilteredFolder).
func TestGroupingFilteredFolder(t *testing.T) {
	a := newTestApp()
	a.groupBySchema = true
	folder := groupTree(t, a, NodeTables)
	folder.data.Filter = nameFilter("ord")
	a.explorer.SetChildren(folder, []*explorerNode{obj(NodeTable, "app", "orders")})
	if got, want := shape(folder), []string{"app[app.orders]"}; !slices.Equal(got, want) {
		t.Errorf("grouped = %v, want %v", got, want)
	}
	if got := a.explorer.row(folder, 1).Label; got != "Tables (filtered)" {
		t.Errorf("folder label = %q", got)
	}
	if got := a.explorer.row(folder.Children[0], 2).Label; got != "app" {
		t.Errorf("group label = %q, want app", got)
	}
}

func menuLabels(items []controls.MenuItem) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Label
		if it.Divider {
			out[i] = "-"
		}
	}
	return out
}

// A filterable folder's menu has the Filter pair above Refresh, Remove
// Filter enabled only while a filter is in force; any other node has none.
func TestFilterMenuItems(t *testing.T) {
	a := newTestApp()
	sc := addTestConn(a, "srv")
	folder := &explorerNode{label: "Tables", data: nodeData{Type: NodeTables, DBName: "app", conn: sc}}
	// New Query and New Table... (P8.7c) lead, above the Filter pair.
	items := a.contextMenuItemsForNode(folder)[4:]
	if got, want := menuLabels(items), []string{"Filter Settings...", "Remove Filter", "-", "Refresh"}; !slices.Equal(got, want) {
		t.Fatalf("menu = %v, want %v", got, want)
	}
	if items[1].Enabled() {
		t.Error("Remove Filter is enabled on an unfiltered folder")
	}
	folder.data.Filter = nameFilter("x")
	if !items[1].Enabled() {
		t.Error("Remove Filter is disabled on a filtered folder")
	}

	for _, nt := range []NodeType{NodeColumns, NodeSchemaGroup} {
		n := &explorerNode{label: "x", data: nodeData{Type: nt, conn: sc}}
		if got := menuLabels(a.contextMenuItemsForNode(n)); !slices.Equal(got, []string{"New Query", "-", "Refresh"}) {
			t.Errorf("%s menu = %v, want New Query and Refresh alone", nodeTypeName(nt), got)
		}
	}
	// A Loading or Error note offers no New Query: it names no database.
	n := &explorerNode{label: "x", data: nodeData{Type: NodeError, conn: sc}}
	if got := menuLabels(a.contextMenuItemsForNode(n)); !slices.Equal(got, []string{"Refresh"}) {
		t.Errorf("Error menu = %v, want Refresh alone", got)
	}
	root := a.explorer.tree.Roots()[0]
	if got, want := menuLabels(a.contextMenuItemsForNode(root)), []string{"New Query", "-", "Disconnect", "-", "New Database...", "-", "Activity Monitor", "Top Queries", "Server Log", "-", "Refresh"}; !slices.Equal(got, want) {
		t.Errorf("server menu = %v, want %v", got, want)
	}
}

func TestInsertBeforeRefresh(t *testing.T) {
	refresh := controls.MenuItem{Label: refreshMenuLabel}
	extra := []controls.MenuItem{{Label: "X"}}
	cases := []struct {
		items []controls.MenuItem
		want  []string
	}{
		{[]controls.MenuItem{refresh}, []string{"X", "-", "Refresh"}},
		{[]controls.MenuItem{{Label: "A"}, refresh}, []string{"A", "-", "X", "-", "Refresh"}},
		{[]controls.MenuItem{{Label: "A"}, {Divider: true}, refresh}, []string{"A", "-", "X", "-", "Refresh"}},
		{[]controls.MenuItem{{Label: "A"}}, []string{"A", "-", "X"}},
	}
	for _, c := range cases {
		if got := menuLabels(insertBeforeRefresh(c.items, extra)); !slices.Equal(got, c.want) {
			t.Errorf("insertBeforeRefresh(%v) = %v, want %v", menuLabels(c.items), got, c.want)
		}
	}
	if got := insertBeforeRefresh([]controls.MenuItem{refresh}, nil); len(got) != 1 {
		t.Errorf("no extra changed the menu: %v", menuLabels(got))
	}
}
