package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	dbconn "github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/maintenance"
	"github.com/radix29/tuikit/controls"
)

// The Maintenance cascade (P10.4): which nodes offer it and with what, how
// the gate reads a node's owner, ACL and database owner, and Script showing
// the statement without running it. The run itself needs a session of its
// own, which the fake does not open: internal/maintenance's live test and
// the tmux drive cover it.

// maintenanceSub is the Maintenance cascade's items for node, nil when it
// has none.
func maintenanceSub(a *App, node *explorerNode) []controls.MenuItem {
	for _, it := range a.maintenanceMenuItems(node) {
		if it.Label == "Maintenance" {
			return it.Sub
		}
	}
	return nil
}

func TestMaintenanceMenuPerNodeType(t *testing.T) {
	a := newTestApp()
	// A connection whose server is not there offers no REPACK, nor does 18.
	unread, sc18, sc19 := addTestConn(a, "srv"), probedConn(t, pgmo.PostgreSQL18), probedConn(t, pgmo.PostgreSQL19)
	repack := []string{"Repack...", "Repack Analyze...", "Repack Concurrently..."}
	repackIndex := []string{"Repack on This Index...", "Repack on This Index Concurrently..."}
	vacuum := []string{"Vacuum...", "Vacuum Analyze...", "Vacuum Freeze...", "Vacuum Full...", "Analyze..."}
	reindex := []string{"Reindex...", "Reindex Concurrently..."}
	join := func(groups ...[]string) []string {
		var out []string
		for i, g := range groups {
			if i > 0 {
				out = append(out, "-")
			}
			out = append(out, g...)
		}
		return out
	}
	for _, c := range []struct {
		name   string
		d      nodeData
		want   []string
		want19 []string // the group 19 adds
	}{
		{"table", nodeData{Type: NodeTable, Schema: "app", Name: "t"}, join(vacuum, reindex), repack},
		{"partitioned table", nodeData{Type: NodeTable, Schema: "app", Name: "p", Partitioned: true}, join(vacuum, reindex), repack},
		{"materialized view", nodeData{Type: NodeMaterializedView, Schema: "app", Name: "m"},
			join([]string{"Refresh Data...", "Refresh Data Concurrently..."}, vacuum, reindex), repack},
		{"table's index", nodeData{Type: NodeIndex, Schema: "app", Name: "i", Table: "t", Relation: NodeTable},
			join(reindex, []string{"Cluster on This Index..."}), repackIndex},
		{"materialized view's index", nodeData{Type: NodeIndex, Schema: "app", Name: "i", Table: "m", Relation: NodeMaterializedView},
			join(reindex, []string{"Cluster on This Index..."}), repackIndex},
		{"database", nodeData{Type: NodeDatabase, Name: "d", DBName: "d"},
			[]string{"Vacuum...", "Vacuum Analyze...", "Analyze...", "Reindex..."}, []string{"Repack...", "Repack Clustered Tables..."}},
		{"foreign table", nodeData{Type: NodeForeignTable, Schema: "app", Name: "f"}, nil, nil},
		{"view", nodeData{Type: NodeView, Schema: "app", Name: "v"}, nil, nil},
		{"foreign table's index", nodeData{Type: NodeIndex, Schema: "app", Name: "i", Table: "f", Relation: NodeForeignTable}, nil, nil},
		{"system table", nodeData{Type: NodeTable, Schema: "pg_catalog", Name: "pg_class", System: true}, nil, nil},
		{"schema", nodeData{Type: NodeSchema, Name: "app"}, nil, nil},
	} {
		for _, sc := range []*dbconn.ServerConn{unread, sc18, sc19} {
			c.d.conn = sc
			want := c.want
			if sc == sc19 && want != nil {
				want = join(c.want, c.want19)
			}
			if got := menuLabels(maintenanceSub(a, &explorerNode{data: c.d})); !slices.Equal(got, want) {
				t.Errorf("%s: %v, want %v", c.name, got, want)
			}
		}
	}
}

// Maintenance sits above Script <Noun> as, as SSMS's Tasks does.
func TestMaintenanceMenuPosition(t *testing.T) {
	a := newTestApp()
	sc := addTestConn(a, "srv")
	n := &explorerNode{label: "m", data: nodeData{Type: NodeMaterializedView, Schema: "app", Name: "m", conn: sc}}
	want := []string{"New Query", "-", "Select Top 1000 Rows", "-", "Maintenance", "-", "Script Materialized View as", "-",
		"Rename...", "Move to Schema...", "Delete...", "-", "Refresh", "Properties..."}
	if got := menuLabels(a.contextMenuItemsForNode(n)); !slices.Equal(got, want) {
		t.Errorf("materialized view menu = %v, want %v", got, want)
	}
}

// The gate: VACUUM and ANALYZE are the relation's or the database's
// owner's, REINDEX the relation's owner's alone; from 17 a MAINTAIN grant
// permits both; a database no one may connect to withholds everything.
func TestMaintenanceGated(t *testing.T) {
	a := newTestApp()
	underDB := func(dbOwner string, d nodeData) *explorerNode {
		dbNode := &explorerNode{data: nodeData{Type: NodeDatabase, Name: "d", DBName: "d", Owner: dbOwner}}
		folder := &explorerNode{data: nodeData{Type: NodeTables, DBName: "d"}}
		folder.Parent = dbNode
		n := &explorerNode{data: d}
		n.Parent = folder
		return n
	}
	check := func(name string, node *explorerNode, label string, want bool, wantNote string) {
		t.Helper()
		on, note := itemState(t, maintenanceSub(a, node), label)
		if on != want || !want && note != wantNote {
			t.Errorf("%s %s: enabled %v note %q, want %v %q", name, label, on, note, want, wantNote)
		}
	}

	sc15 := probedConn(t, pgmo.PostgreSQL15)
	other := nodeData{Type: NodeTable, Schema: "app", Name: "t", DBName: "d", Owner: "other", conn: sc15}
	check("table of other in app's database", underDB("app", other), "Vacuum...", true, "")
	check("table of other in app's database", underDB("app", other), "Reindex...", false, "needs ownership")
	check("table of other in other's database", underDB("other", other), "Analyze...", false, "needs ownership")
	owned := other
	owned.Owner = "grp"
	check("table of grp", underDB("other", owned), "Reindex Concurrently...", true, "")

	sc18 := probedConn(t, pgmo.PostgreSQL18)
	granted := other
	granted.conn = sc18
	granted.Grants = []pgmo.PrivilegeGrant{{Grantee: "app", Privilege: pgmo.PrivilegeMaintain}}
	check("table granting MAINTAIN on 18", underDB("other", granted), "Vacuum Full...", true, "")
	check("table granting MAINTAIN on 18", underDB("other", granted), "Reindex...", true, "")
	idx := nodeData{Type: NodeIndex, Schema: "app", Name: "i", Table: "t", Relation: NodeTable, DBName: "d", Owner: "other", conn: sc18}
	check("index of other's table on 18", underDB("app", idx), "Cluster on This Index...", false, "needs ownership")

	// Every command names its object, so needs USAGE on the schema as well, the
	// owner too; nil is a schema not read.
	for _, c := range []struct {
		name   string
		grants []pgmo.PrivilegeGrant
		want   bool
	}{
		{"schema not read", nil, true},
		{"no USAGE", []pgmo.PrivilegeGrant{}, false},
		{"CREATE alone", []pgmo.PrivilegeGrant{{Grantee: "app", Privilege: pgmo.PrivilegeCreate}}, false},
		{"other's USAGE", []pgmo.PrivilegeGrant{{Grantee: "other", Privilege: pgmo.PrivilegeUsage}}, false},
		{"PUBLIC's USAGE", []pgmo.PrivilegeGrant{{Privilege: pgmo.PrivilegeUsage}}, true},
		{"a held role's USAGE", []pgmo.PrivilegeGrant{{Grantee: "grp", Privilege: pgmo.PrivilegeUsage}}, true},
	} {
		inDB, own, ownIdx := other, owned, idx
		ownIdx.Owner = "app"
		inDB.SchemaGrants, own.SchemaGrants, ownIdx.SchemaGrants = c.grants, c.grants, c.grants
		check(c.name+", database's owner", underDB("app", inDB), "Vacuum...", c.want, "needs USAGE on the schema")
		check(c.name+", database's owner", underDB("app", inDB), "Analyze...", c.want, "needs USAGE on the schema")
		check(c.name+", table's owner", underDB("other", own), "Reindex...", c.want, "needs USAGE on the schema")
		check(c.name+", index", underDB("other", ownIdx), "Cluster on This Index...", c.want, "needs USAGE on the schema")
		target, _ := maintenanceTarget(inDB)
		if got := maintenanceAllowed(underDB("app", inDB), maintenance.Op{Command: maintenance.Vacuum, Target: target}); got != c.want {
			t.Errorf("%s: maintenanceAllowed %v, want %v", c.name, got, c.want)
		}
	}

	idx.Owner = "app"
	for _, c := range []struct {
		ix   pgmo.Index
		want string
	}{
		{pgmo.Index{Method: "btree", Valid: true}, ""},
		{pgmo.Index{Method: "gist", Valid: true}, ""},
		{pgmo.Index{Method: "bloom", Valid: true}, ""},
		{pgmo.Index{Method: "brin", Valid: true}, "a brin index has no order"},
		{pgmo.Index{Method: "btree", Valid: true, Predicate: "a > 0"}, "a partial index"},
		{pgmo.Index{Method: "btree"}, "an invalid index"},
	} {
		idx.NoCluster = clusterRefusal(&c.ix)
		check("index CLUSTER may refuse", underDB("app", idx), "Cluster on This Index...", c.want == "", c.want)
		check("index CLUSTER may refuse", underDB("app", idx), "Reindex...", true, "")
	}

	// CONCURRENTLY refuses an exclusion constraint's index, though REINDEX TABLE
	// CONCURRENTLY only skips it, and a view it has no key for.
	idx.NoConcurrent = "an exclusion constraint's index"
	check("exclusion index", underDB("app", idx), "Reindex Concurrently...", false, idx.NoConcurrent)
	check("exclusion index", underDB("app", idx), "Reindex...", true, "")
	for _, c := range []struct {
		v    pgmo.MaterializedView
		want string
	}{
		{pgmo.MaterializedView{Populated: true, ConcurrentKey: true}, ""},
		{pgmo.MaterializedView{Populated: true}, "needs a unique index on columns"},
		{pgmo.MaterializedView{ConcurrentKey: true}, "not populated yet"},
	} {
		mv := nodeData{Type: NodeMaterializedView, Schema: "app", Name: "m", DBName: "d", Owner: "app", conn: sc18,
			NoConcurrent: concurrentRefreshRefusal(&c.v)}
		check("view", underDB("app", mv), "Refresh Data Concurrently...", c.want == "", c.want)
		check("view", underDB("app", mv), "Refresh Data...", true, "")
		check("view", underDB("app", mv), "Reindex Concurrently...", true, "")
	}

	// REPACK: CONCURRENTLY by what the table is, a partitioned table's ANALYZE,
	// and on an index CLUSTER's refusals besides its table's.
	sc19 := probedConn(t, pgmo.PostgreSQL19)
	perm, heap, def := pgmo.PersistencePermanent, "heap", pgmo.ReplicaIdentityDefault
	for _, c := range []struct {
		tb   pgmo.Table
		want string
	}{
		{pgmo.Table{Kind: pgmo.RelationTable, Persistence: perm, AccessMethod: heap, ReplicaIdentity: def, IdentityIndex: true}, ""},
		{pgmo.Table{Kind: pgmo.RelationTable, Persistence: perm, AccessMethod: heap, ReplicaIdentity: def}, "needs a primary key or replica identity index"},
		{pgmo.Table{Kind: pgmo.RelationTable, Persistence: perm, AccessMethod: heap, ReplicaIdentity: pgmo.ReplicaIdentityFull}, "REPLICA IDENTITY FULL"},
		{pgmo.Table{Kind: pgmo.RelationTable, Persistence: perm, AccessMethod: heap, ReplicaIdentity: pgmo.ReplicaIdentityNothing}, "REPLICA IDENTITY NOTHING"},
		{pgmo.Table{Kind: pgmo.RelationTable, Persistence: pgmo.PersistenceUnlogged, AccessMethod: heap, ReplicaIdentity: def, IdentityIndex: true}, "an unlogged table"},
		{pgmo.Table{Kind: pgmo.RelationTable, Persistence: perm, AccessMethod: "columnar", ReplicaIdentity: def, IdentityIndex: true}, "not a heap table"},
		{pgmo.Table{Kind: pgmo.RelationPartitionedTable, Persistence: perm, ReplicaIdentity: def, IdentityIndex: true}, "one partition at a time"},
	} {
		tb := nodeData{Type: NodeTable, Schema: "app", Name: "t", DBName: "d", Owner: "app", conn: sc19,
			Partitioned: c.tb.IsPartitioned(), NoRepackConcurrent: tableRepackRefusal(&c.tb)}
		check("table", underDB("app", tb), "Repack Concurrently...", c.want == "", c.want)
		check("table", underDB("app", tb), "Repack...", true, "")
		check("table", underDB("app", tb), "Repack Analyze...", !tb.Partitioned, "one partition at a time")
		ix := nodeData{Type: NodeIndex, Schema: "app", Name: "i", Table: "t", Relation: NodeTable, DBName: "d", Owner: "app", conn: sc19,
			NoRepackConcurrent: tb.NoRepackConcurrent}
		check("index", underDB("app", ix), "Repack on This Index...", true, "")
		check("index", underDB("app", ix), "Repack on This Index Concurrently...", c.want == "", c.want)
		ix.NoCluster = "a partial index"
		check("index", underDB("app", ix), "Repack on This Index...", false, ix.NoCluster)
		check("index", underDB("app", ix), "Repack on This Index Concurrently...", false, ix.NoCluster)
	}
	others := other
	others.conn = sc19
	check("other's table in app's database", underDB("app", others), "Repack...", false, "needs ownership")

	db := nodeData{Type: NodeDatabase, Name: "d", DBName: "d", Owner: "other", conn: sc15}
	check("other's database", &explorerNode{data: db}, "Reindex...", false, "needs ownership")
	db.Owner = "app"
	check("app's database", &explorerNode{data: db}, "Vacuum...", true, "")
	db.Disabled = true
	check("database allowing no connections", &explorerNode{data: db}, "Vacuum...", false, "it allows no connections")
	if maintenanceAllowed(&explorerNode{data: db}, maintenance.Op{Command: maintenance.Vacuum,
		Target: maintenance.Target{Scope: maintenance.ScopeDatabase, DBName: "d"}}) {
		t.Error("maintenanceAllowed lets a withheld database through")
	}
}

// Every verb on every target has a confirmation that names the object and
// a status sentence that names the statement.
func TestMaintenancePrompts(t *testing.T) {
	for _, d := range []nodeData{
		{Type: NodeDatabase, Name: "d", DBName: "d"},
		{Type: NodeTable, Schema: "app", Name: "t", DBName: "d"},
		{Type: NodeMaterializedView, Schema: "app", Name: "m", DBName: "d"},
		{Type: NodeIndex, Schema: "app", Name: "i", Table: "t", Relation: NodeTable, DBName: "d"},
	} {
		target, _ := maintenanceTarget(d)
		for _, g := range maintenanceVerbsFor(d, pgmo.PostgreSQL19) {
			for _, v := range g {
				op := v.op
				op.Target = target
				title, prompt := maintenancePrompt(op)
				if title == "" || !strings.Contains(prompt, target.Object()) || !strings.HasSuffix(prompt, ".") {
					t.Errorf("%s %s: title %q prompt %q", nodeTypeName(d.Type), v.label, title, prompt)
				}
			}
		}
	}
	for _, c := range []struct {
		op   maintenance.Op
		want string
	}{
		{maintenance.Op{Command: maintenance.Vacuum, Full: true, Target: maintenance.Target{Scope: maintenance.ScopeRelation, Schema: "app", Relation: "t"}},
			"VACUUM (FULL) of app.t"},
		{maintenance.Op{Command: maintenance.Cluster, Target: maintenance.Target{Scope: maintenance.ScopeIndex, Schema: "app", Relation: "t", Index: "i"}},
			"CLUSTER of app.t using i"},
		{maintenance.Op{Command: maintenance.Repack, Concurrently: true, Target: maintenance.Target{Scope: maintenance.ScopeIndex, Schema: "app", Relation: "t", Index: "i"}},
			"REPACK (CONCURRENTLY) of app.t using i"},
		{maintenance.Op{Command: maintenance.Reindex, Target: maintenance.Target{Scope: maintenance.ScopeIndex, Schema: "app", Relation: "t", Index: "i"}},
			"REINDEX of index app.i"},
		{maintenance.Op{Command: maintenance.Analyze, Target: maintenance.Target{Scope: maintenance.ScopeDatabase, DBName: "d"}},
			"ANALYZE of database d"},
	} {
		if got := maintenanceDone(c.op); got != c.want {
			t.Errorf("maintenanceDone = %q, want %q", got, c.want)
		}
	}
}

// Script answers the confirmation with pgmo's own statement and sends
// nothing.
func TestMaintenanceScriptRunsNothing(t *testing.T) {
	a := newTestApp()
	sc, f := opFake(t)
	node := opNode(sc, NodeTable, "app", "t")
	var vacuumFull controls.MenuItem
	for _, it := range maintenanceSub(a, node) {
		if it.Label == "Vacuum Full..." {
			vacuumFull = it
		}
	}
	vacuumFull.Action()
	d := a.confirmDialog()
	if !d.Visible() || !strings.Contains(d.Message(), "ACCESS EXCLUSIVE") {
		t.Fatalf("confirmation: visible %v, %q", d.Visible(), d.Message())
	}
	// Yes, No, Script: the third button.
	d.HandleKey(tcell.NewEventKey(tcell.KeyTab, "", tcell.ModNone))
	d.HandleKey(tcell.NewEventKey(tcell.KeyTab, "", tcell.ModNone))
	d.HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", tcell.ModNone))
	drainUntil(t, a, func() bool { return a.activeQueryPanel() != nil }, "the query window")
	if got := writes(f); len(got) != 0 {
		t.Errorf("Script sent %q", got)
	}
	if text := a.activeQueryPanel().editor.Text(); !strings.Contains(text, "VACUUM (FULL) app.t") {
		t.Errorf("script = %q", text)
	}
}
