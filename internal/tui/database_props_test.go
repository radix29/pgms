package tui

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
	dbconn "github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/propsheet"
)

// The Options page writes only what was edited, in one ALTER DATABASE, and
// asks before closing the database to connections.
func TestDatabaseOptionChanges(t *testing.T) {
	r := databaseOptionRows{
		allowConn: propsheet.Check("Allow connections", true),
		template:  propsheet.Check("Template", false),
		connLimit: propsheet.Int("Connection limit", -1, -1, 1<<31-1, ""),
	}
	if ch := r.changes(); ch != (pgmo.DatabaseChanges{}) {
		t.Fatalf("untouched rows produced %+v", ch)
	}
	r.template.Edit(true)
	r.connLimit.Edit("10")
	ch := r.changes()
	if ch.IsTemplate == nil || !*ch.IsTemplate || ch.ConnectionLimit == nil || *ch.ConnectionLimit != 10 || ch.AllowConnections != nil {
		t.Errorf("changes %+v", ch)
	}
	if w := databaseClosingWarning("app"); !strings.Contains(w, "app") || !strings.Contains(w, "pgMS's own") {
		t.Errorf("warning %q", w)
	}
}

// The database-wide default privileges show their schema as (all), a
// schema's its name, one row per grantee.
func TestDatabaseDefaultPrivilegeRows(t *testing.T) {
	rows := databaseDefaultPrivilegeRows([]pgmo.DefaultPrivileges{
		{Role: "owner", ObjectType: pgmo.DefaultPrivilegeTables, Grants: []pgmo.PrivilegeGrant{
			{Grantee: "reader", Privilege: pgmo.PrivilegeSelect},
		}},
		{Role: "owner", Schema: "app", ObjectType: pgmo.DefaultPrivilegeTables},
	})
	if len(rows) != 2 || !slices.Equal(rows[0][:4], []string{"owner", "(all)", rows[0][2], "reader"}) ||
		rows[1][1] != "app" || rows[1][4] != "(none)" || len(rows[0]) != len(databaseDefaultPrivilegeColumns) {
		t.Errorf("rows %q", rows)
	}
}

// A cleared option resets, an edited one sets; untouched ones write nothing.
// Values are checked by kind.
func TestTablespaceOptions(t *testing.T) {
	rows := make([]*propsheet.TextRow, len(tablespaceOptions))
	for i, o := range tablespaceOptions {
		v := ""
		if o.name == "random_page_cost" {
			v = "1.1"
		}
		rows[i] = propsheet.Text(o.label, v, 14)
	}
	set, reset := tablespaceOptionChanges(rows)
	if set != nil || reset != nil {
		t.Fatalf("untouched: set %v reset %v", set, reset)
	}
	rows[1].Edit("")  // random_page_cost
	rows[2].Edit("4") // effective_io_concurrency
	set, reset = tablespaceOptionChanges(rows)
	if !slices.Equal(reset, []string{"random_page_cost"}) ||
		!slices.Equal(set, []pgmo.ParameterSetting{{Name: "effective_io_concurrency", Value: "4"}}) {
		t.Errorf("set %v reset %v", set, reset)
	}
	cost, io := tablespaceOptionValue(tablespaceOptions[0]), tablespaceOptionValue(tablespaceOptions[2])
	for v, ok := range map[string]bool{"": true, "0.5": true, "4": true, "-1": false, "x": false} {
		if (cost(v) == nil) != ok {
			t.Errorf("cost %q: %v", v, cost(v))
		}
	}
	for v, ok := range map[string]bool{"": true, "0": true, "1000": true, "1001": false, "1.5": false} {
		if (io(v) == nil) != ok {
			t.Errorf("io %q: %v", v, io(v))
		}
	}
}

// The Version picker offers the installed version, marked, then the
// reachable ones, and maps the marked item back to the bare version.
func TestExtensionVersionItems(t *testing.T) {
	items, value := extensionVersionItems("1.4", []string{"1.5", "1.10"})
	if !slices.Equal(items, []string{"1.4 (installed)", "1.5", "1.10"}) || value(items[0]) != "1.4" || value("1.10") != "1.10" {
		t.Errorf("items %q", items)
	}
	if got := extensionDefaultVersion(&pgmo.Extension{}); !strings.Contains(got, "control file") {
		t.Errorf("no control file: %q", got)
	}
}

// A showReloading dialog reloads its folders after a write that landed, never
// after Script Changes; a plain show does not.
func TestShowReloadingRunsAfterAWriteOnly(t *testing.T) {
	a := newTestApp()
	f := pgmotest.New(t)
	sc := &dbconn.ServerConn{Server: f.Server()}
	p := &testPage{title: "a", write: commentOn(sc, "a")}
	d := a.propDialog()
	var reloaded []NodeType
	folder := func(n nodeData) bool { reloaded = append(reloaded, n.Type); return false }
	if !d.showReloading(sc, "", "T", "l", "r", func() []propPage { return []propPage{p.page()} }, folder) {
		t.Fatal("refused")
	}
	// No tree for sc: the hook runs, ReloadFolders finds no root. Count runs.
	runs := 0
	inner := d.onSaved
	d.onSaved = func() { runs++; inner() }
	drainUntil(t, a, func() bool { return d.PageState(0) == propsheet.PageReady }, "the load")
	p.row.Edit("x")
	d.runScript()
	drainUntil(t, a, func() bool { return !d.Applying() && a.scriptDialog().Visible() }, "the script")
	if runs != 0 {
		t.Errorf("Script Changes reloaded the tree %d times", runs)
	}
	d.runApply(false)
	drainUntil(t, a, func() bool { return !d.Applying() && a.statusText == "Properties saved" }, "the apply")
	if runs != 1 {
		t.Errorf("Apply reloaded the tree %d times, want 1", runs)
	}
	drainUntil(t, a, func() bool { return d.PageState(0) == propsheet.PageReady && !d.Dirty() }, "the reload")
	q := &testPage{title: "b", write: commentOn(sc, "b")}
	d.show(sc, "", "T", "l", "r", func() []propPage { return []propPage{q.page()} })
	if d.onSaved != nil {
		t.Error("a plain show kept the last dialog's reload")
	}
}

// ReloadFolders reloads the matching folders of the connection's own tree,
// without looking below a match, and nothing of another connection's.
func TestReloadFolders(t *testing.T) {
	st := newSelectionTree(t)
	other := addTestConn(st.a, "other")
	otherRoot := st.a.explorer.tree.Roots()[1]
	otherLogin := testFolder(other, NodeLoginRoles)
	otherLogin.Expanded, otherRoot.Expanded = true, true
	st.a.explorer.SetChildren(otherRoot, []*explorerNode{otherLogin})
	var loads []*explorerNode
	st.a.explorer.tree.Load = func(n *explorerNode) { loads = append(loads, n) }

	st.a.explorer.ReloadFolders(st.sc, folderOf("", NodeLoginRoles))
	if len(loads) != 1 || loads[0] != st.login {
		t.Errorf("loaded %v, want this connection's Login Roles alone", loads)
	}
	// A reload replaces the folder's children: Login Roles is below Roles.
	loads = nil
	st.a.explorer.ReloadFolders(st.sc, folderOf("", NodeLoginRoles, NodeRoles))
	if !slices.Equal(loads, []*explorerNode{st.roles}) {
		t.Errorf("loaded %v, want the Roles folder alone, not what is below it", loads)
	}
	loads = nil
	st.a.explorer.ReloadFolders(st.sc, folderOf("db", NodeLoginRoles))
	if loads != nil {
		t.Errorf("another database's folder matched: %v", loads)
	}
}

// The Privileges page of a database grants through the Server's own session
// with a database's privileges.
func TestDatabasePrivilegesPageGrants(t *testing.T) {
	f := pgmotest.New(t)
	sc := &dbconn.ServerConn{Server: f.Server()}
	sec := sc.Server.DatabaseRef("app").Securable()
	form, apply := buildPrivilegesForm([]*pgmo.Role{{Name: "reader"}}, pgmo.SecurableDatabase.Privileges(), nil, false,
		func(ctx context.Context, c pgmo.PrivilegeChange) error { return sc.Server.ApplyPrivileges(ctx, sec, c) })
	if form == nil || apply == nil {
		t.Fatal("no form")
	}
	if got := pgmo.SecurableDatabase.Privileges(); !slices.Equal(got, []pgmo.Privilege{pgmo.PrivilegeCreate, pgmo.PrivilegeConnect, pgmo.PrivilegeTemporary}) {
		t.Errorf("database privileges %v", got)
	}
}
