package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
	dbconn "github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/propsheet"
)

// versionConn is a connection to a fake of version v, unprobed.
func versionConn(t *testing.T, v pgmo.ServerVersion) *dbconn.ServerConn {
	t.Helper()
	f := pgmotest.New(t)
	f.Version = v
	return &dbconn.ServerConn{Server: f.Server()}
}

func newPublication(t *testing.T, v pgmo.ServerVersion) *NewPublicationDialog {
	t.Helper()
	d := newTestApp().newPublicationDialog()
	d.dbName = "db"
	buildNew(&d.newObjectDialog, versionConn(t, v), &npubPrefetch{existing: nameSet{"taken": true}, roles: []*pgmo.Role{{Name: "owner_role"}}})
	text(t, d.forms[0], "Name", "Pub")
	return d
}

// New Publication: one CREATE with the options changed alone, the members,
// then the comment and the owner last.
func TestNewPublication(t *testing.T) {
	d := newPublication(t, pgmo.PostgreSQL18)
	if got := strings.TrimSpace(mustScript(t, &d.newObjectDialog)); got != "CREATE PUBLICATION pub;" {
		t.Errorf("defaults: %q", got)
	}
	formRow[*propsheet.CheckRow](t, d.forms[0], "Truncate").Edit(false)
	pick(t, d.forms[0], "Generated columns", 1)
	pick(t, d.forms[0], "Owner", 1)
	addItem(t, d.forms[1], "New table", `app."Order"`)
	text(t, d.forms[1], "Columns", `id, "Qty"`)
	text(t, d.forms[1], "Row filter", "id > 0")
	addItem(t, d.forms[1], "New table", "app.t")
	text(t, d.forms[1], "Schemas", "Sales, hr")
	formRow[*propsheet.EditorRow](t, d.forms[2], "Comment").Edit("c")
	got, at := mustScript(t, &d.newObjectDialog), 0
	for _, want := range []string{
		`CREATE PUBLICATION pub FOR TABLE ONLY app."Order" (id, "Qty") WHERE (id > 0), TABLE ONLY app.t, TABLES IN SCHEMA sales, TABLES IN SCHEMA hr ` +
			`WITH (publish = 'insert, update, delete', publish_generated_columns = 'stored');`,
		"COMMENT ON PUBLICATION pub IS 'c';", "ALTER PUBLICATION pub OWNER TO owner_role;"} {
		i := strings.Index(got[at:], want)
		if i < 0 {
			t.Fatalf("script\n%s\nlacks, in order\n%s", got, want)
		}
		at += i
	}
	pick(t, d.forms[0], "Publish", 1)
	wantRefusedOn(t, &d.newObjectDialog, 1, "list none here")
	text(t, d.forms[0], "Name", "taken")
	wantRefused(t, &d.newObjectDialog, "a publication named taken already exists")
}

func TestNewPublicationScope(t *testing.T) {
	d := newPublication(t, pgmo.PostgreSQL19)
	for i, want := range []string{"CREATE PUBLICATION pub;", "CREATE PUBLICATION pub FOR ALL TABLES;", "CREATE PUBLICATION pub FOR ALL SEQUENCES;",
		"CREATE PUBLICATION pub FOR ALL TABLES, ALL SEQUENCES;"} {
		pick(t, d.forms[0], "Publish", i)
		if got := strings.TrimSpace(mustScript(t, &d.newObjectDialog)); got != want {
			t.Errorf("scope %d: %q, want %q", i, got, want)
		}
	}
	if n := len(publicationScopeItems(pgmo.PostgreSQL18)); n != 2 {
		t.Errorf("%d scopes on 18, want 2", n)
	}
}

// A table is typed with its schema, once.
func TestPublicationTableNames(t *testing.T) {
	page, f := newPubMembersPage(nil, nil)
	for _, name := range []string{"t", "a.b.c", "App.T", "app.t"} {
		addItem(t, f, "New table", name)
	}
	if len(page.list.items) != 1 || page.list.items[0].table != (pgmo.ObjectName{Schema: "app", Name: "t"}) {
		t.Errorf("listed %d tables", len(page.list.items))
	}
}

// Properties' Tables page starts clean, SETs the whole list on an edit, DROPs
// the loaded members when it is emptied, and Revert puts them back.
func TestPublicationMembersPage(t *testing.T) {
	loaded := pgmo.PublicationMembers{Tables: []*pgmo.PublicationTable{{Schema: "app", Name: "t", Columns: []string{"a", "B"}, RowFilter: "(a > 0)"},
		{Schema: "app", Name: "u"}}, Schemas: []string{"hr"}}
	page, f := newPubMembersPage(loaded.Tables, loaded.Schemas)
	ref := versionConn(t, pgmo.PostgreSQL17).Server.DatabaseRef("db").PublicationRef("p")
	script := func() string {
		t.Helper()
		f.Commit()
		ctx, s := pgmo.WithScript(t.Context())
		if err := setPublicationMembers(ctx, ref, page, loaded); err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(s.String())
	}
	if f.Commit(); f.Dirty() {
		t.Error("dirty as loaded")
	}
	text(t, f, "Row filter", "a > 1")
	if want := `ALTER PUBLICATION p SET TABLE ONLY app.t (a, "B") WHERE (a > 1), TABLE ONLY app.u, TABLES IN SCHEMA hr;`; script() != want || !f.Dirty() {
		t.Errorf("edited (dirty %v): %s\nwant %s", f.Dirty(), script(), want)
	}
	f.Revert()
	if f.Dirty() || page.list.items[0].filter != "(a > 0)" {
		t.Errorf("after Revert: dirty %v, filter %q", f.Dirty(), page.list.items[0].filter)
	}
	// What it put back is a copy: a second edit and Revert find it untouched.
	text(t, f, "Row filter", "a > 2")
	f.Commit()
	f.Revert()
	if got := page.list.items[0].filter; got != "(a > 0)" {
		t.Errorf("after a second Revert: filter %q", got)
	}
	pressButton(t, f, "Remove")
	pressButton(t, f, "Remove")
	text(t, f, "Schemas", "")
	if want := `ALTER PUBLICATION p DROP TABLE ONLY app.t, TABLE ONLY app.u, TABLES IN SCHEMA hr;`; script() != want || !f.Dirty() {
		t.Errorf("emptied (dirty %v): %s\nwant %s", f.Dirty(), script(), want)
	}
}

func newSubscription(t *testing.T, v pgmo.ServerVersion) *NewSubscriptionDialog {
	t.Helper()
	d := newTestApp().newSubscriptionDialog()
	d.dbName = "db"
	buildNew(&d.newObjectDialog, versionConn(t, v), &nsubPrefetch{existing: nameSet{"taken": true}, roles: []*pgmo.Role{{Name: "owner_role"}}})
	text(t, d.forms[0], "Name", "Sub")
	return d
}

// New Subscription: one CREATE with what was changed alone, the password a
// placeholder in the script.
func TestNewSubscription(t *testing.T) {
	d := newSubscription(t, pgmo.PostgreSQL18)
	wantRefused(t, &d.newObjectDialog, "connection string")
	text(t, d.forms[0], "Connection", "host=h dbname=d")
	wantRefused(t, &d.newObjectDialog, "at least one publication")
	text(t, d.forms[0], "Publications", `p, "Q"`)
	if got, want := strings.TrimSpace(mustScript(t, &d.newObjectDialog)), `CREATE SUBSCRIPTION sub CONNECTION 'host=h dbname=d' PUBLICATION p, "Q";`; got != want {
		t.Errorf("defaults %q\nwant %q", got, want)
	}
	text(t, d.forms[0], "Password", "s3cr3t")
	formRow[*propsheet.CheckRow](t, d.forms[1], "Create the slot").Edit(false)
	text(t, d.forms[1], "Slot name", "sl")
	pick(t, d.forms[1], "Streaming", 0)
	check(t, d.forms[1], "Two-phase")
	check(t, d.forms[1], "Failover")
	pick(t, d.forms[1], "Origin", 1)
	want := `CREATE SUBSCRIPTION sub CONNECTION 'host=h dbname=d password=''` + pgmo.PasswordPlaceholder + `''' PUBLICATION p, "Q" WITH (create_slot = false, ` +
		`slot_name = 'sl', streaming = 'off', two_phase = true, origin = 'none', failover = true);`
	if got := strings.TrimSpace(mustScript(t, &d.newObjectDialog)); got != want {
		t.Errorf("script %s\nwant %s", got, want)
	}
	// Not connected, the CREATE names none of what needs the publisher.
	formRow[*propsheet.CheckRow](t, d.forms[1], "Connect now").Edit(false)
	if got := mustScript(t, &d.newObjectDialog); !strings.Contains(got, "WITH (connect = false, slot_name") {
		t.Errorf("unconnected: %s", got)
	}
}

// A release's options alone are offered.
func TestSubscriptionOptionRowsPerRelease(t *testing.T) {
	s := newSubscriptionDefaults(pgmo.PostgreSQL15)
	for v, want := range map[pgmo.ServerVersion]int{pgmo.PostgreSQL15: 4, pgmo.PostgreSQL16: 7, pgmo.PostgreSQL17: 8, pgmo.PostgreSQL18: 9} {
		if got := len(newSubOptionRows(s, v, false).rows()); got != want {
			t.Errorf("%s: %d rows, want %d", v, got, want)
		}
	}
	if newSubOptionRows(s, pgmo.PostgreSQL15, true).twoPhase == nil {
		t.Error("New offers no two_phase on 15")
	}
	// A stored value the list lacks is shown, and is no change.
	r := newSubOptionRows(&pgmo.Subscription{SynchronousCommit: "true"}, pgmo.PostgreSQL16, false)
	if r.commit.Value() != "true" || r.changes().SynchronousCommit != nil {
		t.Errorf("synchronous_commit %q, changes %+v", r.commit.Value(), r.changes())
	}
}

// A masked password is never written back as its mask.
func TestSubscriptionConnectionChanged(t *testing.T) {
	const stored = "host=h password=" + pgmo.MaskedPassword
	for _, c := range []struct {
		name, stored, conn, password string
		ok                           bool
		refusal                      string
	}{
		{"untouched", stored, stored, "", false, ""},
		{"no password anywhere", "host=h", "host=i", "", true, ""},
		{"masked, none typed", stored, "host=i password=" + pgmo.MaskedPassword, "", false, "type the password again"},
		{"masked, typed", stored, stored, "n3w", true, ""},
		{"another secret masked", "", stored + " sslpassword=" + pgmo.MaskedPassword, "n3w", false, "masked values"},
		{"sslpassword alone masked", "", "host=h sslpassword=" + pgmo.MaskedPassword, "n3w", false, "masked values"},
		{"emptied", stored, "", "", false, "whole connection string"},
	} {
		r := subscriptionConnRows{conn: propsheet.Text("Connection", c.stored, 40), password: propsheet.Password("Password", 30)}
		r.conn.Edit(c.conn)
		r.password.Edit(c.password)
		_, _, ok, err := r.changed()
		if ok != c.ok || !strings.Contains(errString(err), c.refusal) || (err != nil) != (c.refusal != "") {
			t.Errorf("%s: ok %v, %v", c.name, ok, err)
		}
	}
}

// Delete's checkbox leaves the slot; a slot in use, or a role without
// REPLICATION, is not offered its drop.
func TestReplicationDeletes(t *testing.T) {
	a := newTestApp()
	sc, f := opFake(t)
	a.deleteObject(opNode(sc, NodeSubscription, "", "S"))
	answerDelete(t, a, true)
	waitWrites(t, a, f, 3)
	if got, want := writes(f), []string{`ALTER SUBSCRIPTION "S" DISABLE`, `ALTER SUBSCRIPTION "S" SET (slot_name = NONE)`, `DROP SUBSCRIPTION "S"`}; !slices.Equal(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
	slot := nodeData{Type: NodeReplicationSlot, Name: "sl"}
	if !objectAllowed(sc, slot, actionDelete) {
		t.Error("a slot's drop is withheld unprobed")
	}
	if objectAllowed(probedConn(t, 180000), slot, actionDelete) {
		t.Error("a slot's drop is offered to a role without REPLICATION")
	}
	slot.NoDelete = "in use by process 7"
	if objectAllowed(sc, slot, actionDelete) {
		t.Error("the drop of a slot in use is offered")
	}
}

// Enable or Disable by its state; the refreshes only while it runs, the
// sequences' from 19; and none of it for another's subscription.
func TestSubscriptionMenu(t *testing.T) {
	a := newTestApp()
	sc := probedConn(t, pgmo.PostgreSQL19)
	n := &explorerNode{data: nodeData{Type: NodeSubscription, Name: "s", Owner: "app", conn: sc}}
	want := []string{"Disable Subscription", "Refresh Publications", "Refresh Without Copying Rows", "Refresh Sequences", "-"}
	items := a.subscriptionMenuItems(sc, n)
	if got := menuLabels(items); !slices.Equal(got, want) {
		t.Errorf("enabled: %v, want %v", got, want)
	}
	if on, _ := itemState(t, items, "Refresh Sequences"); !on {
		t.Error("a running subscription's refresh is withheld")
	}
	n.data.Disabled = true
	items = a.subscriptionMenuItems(sc, n)
	if on, _ := itemState(t, items, "Enable Subscription"); !on {
		t.Error("Enable is withheld from the owner")
	}
	if on, note := itemState(t, items, "Refresh Publications"); on || note != "disabled" {
		t.Errorf("a disabled one's refresh: enabled %v, note %q", on, note)
	}
	n.data.Owner = "other"
	if on, _ := itemState(t, a.subscriptionMenuItems(sc, n), "Enable Subscription"); on {
		t.Error("Enable is offered for another's subscription")
	}
}

func TestSubscriptionActionRuns(t *testing.T) {
	a := newTestApp()
	sc, f := opFake(t)
	for i, act := range []subscriptionAction{disableSubscription, enableSubscription, refreshSubscription, refreshSubscriptionNoCopy} {
		a.runSubscriptionAction(sc, opNode(sc, NodeSubscription, "", "s").data, act)
		waitWrites(t, a, f, i+1)
	}
	want := []string{"ALTER SUBSCRIPTION s DISABLE", "ALTER SUBSCRIPTION s ENABLE", "ALTER SUBSCRIPTION s REFRESH PUBLICATION",
		"ALTER SUBSCRIPTION s REFRESH PUBLICATION WITH (copy_data = false)"}
	if got := writes(f); !slices.Equal(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
}
