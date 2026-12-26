package cli

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo/pgmotest"

	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
)

// grantEntry is one privilege of app.orders's ACL ("" column) or of a
// column's; grantee "" is PUBLIC.
type grantEntry struct {
	column, grantee, privilege, grantor string
	grantable                           bool
}

// grantFake is a cluster of app, bob, radu and boss (a superuser) whose connection
// database holds the table app.orders (id, "Note"), owned by radu, beside a
// function app.orders(). The ACL is before until a GRANT or REVOKE is sent,
// then after.
type grantFake struct {
	before, after []grantEntry
	err           error
	sent          []string
}

var grantACLTypes = []uint32{pgtype.TextArrayOID, pgtype.TextArrayOID, pgtype.TextArrayOID, pgtype.BoolArrayOID}

// acl is column's ACL as pgmo's aclColumns read it.
func (g *grantFake) acl(column string) []any {
	entries := g.before
	if len(g.sent) > 0 {
		entries = g.after
	}
	var grantees, grantors, privileges []string
	var grantables []bool
	for _, e := range entries {
		if e.column == column {
			grantees, grantors = append(grantees, e.grantee), append(grantors, e.grantor)
			privileges, grantables = append(privileges, e.privilege), append(grantables, e.grantable)
		}
	}
	if grantees == nil {
		return []any{nil, nil, nil, nil}
	}
	return []any{grantees, grantors, privileges, grantables}
}

func (g *grantFake) server(t *testing.T) *pgmotest.Fake {
	f := pgmotest.New(t)
	f.On("AND r.rolname = $1", func(q pgmotest.Query) pgmotest.Result {
		r := pgmotest.Result{Types: secRoleTypes}
		switch name := q.Arg(0).(string); name {
		case "app", "bob", "boss", "radu":
			r.Rows = [][]any{secRole(16400, name, true, name == "boss", -1, nil, nil)}
		}
		return r
	})
	d := f.Database(pgmotest.DefaultDatabase)
	d.On(") AS o(cls, catalog, oid, type, schema, name, tbl, member)", func(q pgmotest.Query) pgmotest.Result {
		r := pgmotest.Result{Types: searchRowTypes}
		if strings.Contains(q.Text, "o.name = $1") && q.Arg(0) == "orders" {
			r.Rows = [][]any{searchRow(10, "function", "app", "orders", "", "app.orders()"),
				searchRow(13, "table", "app", "orders", "", "app.orders")}
		}
		return r
	})
	d.On("c.relforcerowsecurity", func(pgmotest.Query) pgmotest.Result {
		text, boolean := uint32(pgtype.TextOID), uint32(pgtype.BoolOID)
		row := []any{uint32(13), "app", "orders", "radu", false, "", "r", "p", false, "", "", []string{}, []string{}, "",
			[]string{}, false, false, int64(-1), false}
		types := []uint32{pgtype.OIDOID, text, text, text, boolean, text, text, text, boolean, text, text,
			pgtype.TextArrayOID, pgtype.TextArrayOID, text, pgtype.TextArrayOID, boolean, boolean, pgtype.Int8OID, boolean}
		return pgmotest.Result{Types: append(append(types, grantACLTypes...), text, text, boolean, text, text, text, text),
			Rows: [][]any{append(append(row, g.acl("")...), "", "d", false, "", "", "heap", "")}}
	})
	d.On("a.attislocal", func(pgmotest.Query) pgmotest.Result {
		text, boolean, i4, i8 := uint32(pgtype.TextOID), uint32(pgtype.BoolOID), uint32(pgtype.Int4OID), uint32(pgtype.Int8OID)
		types := []uint32{i4, text, pgtype.OIDOID, text, boolean, text, text, text, text, text, text, text, i4, boolean, i4}
		types = append(append(types, grantACLTypes...), pgtype.TextArrayOID, text,
			text, text, pgtype.TextArrayOID, boolean, text, text, text, i8, i8, i8, i8, i8, boolean, text, boolean, text, boolean, text, text, text, i4, text, boolean)
		// The identity sequence's own ACL, whether it is the default, its comment.
		r := pgmotest.Result{Types: append(append(types, grantACLTypes...), boolean, text)}
		for i, c := range []string{"id", "Note"} {
			row := []any{int32(i + 1), c, uint32(23), "integer", false, "", "", "", "", "", "", "p", int32(-1), true, int32(0)}
			r.Rows = append(r.Rows, append(append(row, g.acl(c)...), []string{}, "",
				"p", "", []string{}, false, "", "", "", int64(0), int64(0), int64(0), int64(0), int64(0), false, "", false, "", false, "", "", "", int32(0), "", false,
				nil, nil, nil, nil, false, ""))
		}
		return r
	})
	exec := func(q pgmotest.Query) pgmotest.Result {
		g.sent = append(g.sent, q.Text)
		return pgmotest.Result{Tag: "GRANT", Err: g.err}
	}
	d.OnExec("GRANT", exec)
	d.OnExec("REVOKE", exec)
	return f
}

func runGrant(t *testing.T, g *grantFake, argv ...string) (exit int, env map[string]any) {
	t.Helper()
	d := newQueryHarness(t).deps(t)
	d.Connect = func(context.Context, config.Connection, db.Role) (*db.ServerConn, error) {
		return &db.ServerConn{Server: g.server(t).Server()}, nil
	}
	r := runTree(t, context.Background(), newCommandTree(d),
		append(append([]string{"security"}, argv...), "--server", "db1", "-o", "json")...)
	return r.exit, envelope(t, r.stdout)
}

// What each command sends, the entries it reads back and what it warns of.
func TestSecurityGrantRevoke(t *testing.T) {
	entry := func(column, grantee, privilege, grantor string, grantable bool) []grantEntry {
		return []grantEntry{{column, grantee, privilege, grantor, grantable}}
	}
	sel := entry("", "app", "SELECT", "radu", false)
	selOpt := entry("", "app", "SELECT", "radu", true)
	for _, c := range []struct {
		name          string
		argv          []string
		before, after []grantEntry
		sent          string
		rows          int
		warnings      []string // what each contains, in order
	}{
		{"grant", []string{"grant", "select", "--on", "TABLE::app.orders", "--to", "app"}, nil, sel,
			"GRANT SELECT ON TABLE app.orders TO app", 1, nil},
		{"already held", []string{"grant", "select", "--on", "table::orders", "--to", "app"}, sel, sel,
			"GRANT SELECT ON TABLE app.orders TO app", 1, []string{"already holds"}},
		{"held without its option", []string{"grant", "SELECT", "--on", "TABLE::app.orders", "--to", "app", "--with-grant-option"},
			sel, selOpt, "GRANT SELECT ON TABLE app.orders TO app WITH GRANT OPTION", 1, nil},
		{"part granted", []string{"grant", "select,", "delete", "--on", "TABLE::app.orders", "--to", "app"}, nil, sel,
			"GRANT SELECT, DELETE ON TABLE app.orders TO app", 1, []string{"does not hold DELETE:"}},
		{"the owner's option is implicit", []string{"grant", "select", "--on", "TABLE::app.orders", "--to", "radu", "--with-grant-option"},
			nil, entry("", "radu", "SELECT", "radu", false), "GRANT SELECT ON TABLE app.orders TO radu WITH GRANT OPTION", 1, nil},
		{"the option not granted", []string{"grant", "select", "--on", "TABLE::app.orders", "--to", "bob", "--with-grant-option"},
			nil, entry("", "bob", "SELECT", "radu", false), "GRANT SELECT ON TABLE app.orders TO bob WITH GRANT OPTION", 1,
			[]string{"does not hold SELECT with grant option"}},
		{"superuser", []string{"grant", "select", "--on", "TABLE::app.orders", "--to", "boss"}, nil,
			entry("", "boss", "SELECT", "radu", false), "GRANT SELECT ON TABLE app.orders TO boss", 1, []string{"is a superuser"}},
		{"columns", []string{"grant", "select", "--on", "TABLE::app.orders", "--columns", `id,"Note"`, "--to", "app"}, nil,
			entry("id", "app", "SELECT", "radu", false), `GRANT SELECT (id, "Note") ON TABLE app.orders TO app`, 1,
			[]string{`does not hold SELECT ("Note"):`}},
		{"public", []string{"grant", "select", "--on", "TABLE::app.orders", "--to", "PUBLIC"}, sel,
			append(entry("", "", "SELECT", "radu", false), sel...), "GRANT SELECT ON TABLE app.orders TO PUBLIC", 1, nil},
		{"revoke", []string{"revoke", "select", "--on", "TABLE::app.orders", "--from", "app", "--cascade"}, selOpt, nil,
			"REVOKE SELECT ON TABLE app.orders FROM app CASCADE", 0, nil},
		{"revoke all", []string{"revoke", "all", "privileges", "--on", "TABLE::app.orders", "--from", "app"}, sel, nil,
			"REVOKE ALL PRIVILEGES ON TABLE app.orders FROM app", 0, nil},
		{"none held", []string{"revoke", "select", "--on", "TABLE::app.orders", "--from", "app"}, nil, nil,
			"REVOKE SELECT ON TABLE app.orders FROM app", 0, []string{"is granted none of it"}},
		// A REVOKE on the table takes its columns' entries: something changes.
		{"column entry", []string{"revoke", "select", "--on", "TABLE::app.orders", "--from", "app"},
			entry("id", "app", "SELECT", "radu", false), nil, "REVOKE SELECT ON TABLE app.orders FROM app", 0, nil},
		{"another grantor", []string{"revoke", "select", "--on", "TABLE::app.orders", "--from", "app"},
			entry("", "app", "SELECT", "bob", false), entry("", "app", "SELECT", "bob", false),
			"REVOKE SELECT ON TABLE app.orders FROM app", 1, []string{"still holds SELECT, granted by bob"}},
		{"option only", []string{"revoke", "select", "--on", "TABLE::app.orders", "--from", "app", "--grant-option-only"}, selOpt, sel,
			"REVOKE GRANT OPTION FOR SELECT ON TABLE app.orders FROM app", 1, nil},
		{"through PUBLIC", []string{"revoke", "select", "--on", "TABLE::app.orders", "--from", "app"},
			append(entry("", "", "SELECT", "radu", false), sel...), entry("", "", "SELECT", "radu", false),
			"REVOKE SELECT ON TABLE app.orders FROM app", 0, []string{"PUBLIC holds SELECT"}},
		{"on the whole table", []string{"revoke", "select", "--on", "TABLE::app.orders", "--columns", "id", "--from", "app"}, sel, sel,
			"REVOKE SELECT (id) ON TABLE app.orders FROM app", 1, []string{"is granted none of it", "on the whole of app.orders"}},
	} {
		g := &grantFake{before: c.before, after: c.after}
		exit, env := runGrant(t, g, append(c.argv, "--allow", "admin")...)
		if exit != 0 {
			t.Errorf("%s: exit %d: %v", c.name, exit, env)
			continue
		}
		if !slices.Equal(g.sent, []string{c.sent}) {
			t.Errorf("%s: sent %q, want %q", c.name, g.sent, c.sent)
		}
		if got := len(contextSet(t, env, "permissions")); got != c.rows {
			t.Errorf("%s: %d entries, want %d", c.name, got, c.rows)
		}
		w := warnings(env)
		if len(w) != len(c.warnings) || slices.ContainsFunc(c.warnings, func(s string) bool { return !strings.Contains(strings.Join(w, "\n"), s) }) {
			t.Errorf("%s: warnings %q, want %q", c.name, w, c.warnings)
		}
	}
}

// A dry run sends nothing and shows the entries as they stand.
func TestSecurityGrantDryRun(t *testing.T) {
	g := &grantFake{before: []grantEntry{{"", "app", "SELECT", "radu", false}}}
	exit, env := runGrant(t, g, "revoke", "select", "--on", "TABLE::app.orders", "--from", "app", "--allow", "admin", "--dry-run")
	data := env["data"].(map[string]any)
	if exit != 0 || len(g.sent) != 0 || strings.TrimSpace(data["sql"].(string)) != "REVOKE SELECT ON TABLE app.orders FROM app;" ||
		len(contextSet(t, env, "permissions")) != 1 || data["class"] != "table" || data["owner"] != "radu" {
		t.Errorf("exit %d, sent %q, record %v", exit, g.sent, data)
	}
}

func TestSecurityGrantRefusals(t *testing.T) {
	pgErr := func(code string) error { return &pgconn.PgError{Code: code, Severity: "ERROR", Message: "refused"} }
	const admin = " --allow admin"
	for _, c := range []struct {
		argv string
		err  error
		exit int
		hint string
		sent int
	}{
		{"grant select --on TABLE::orders --to app", nil, 7, "--allow admin", 0},
		{"grant select --to app" + admin, nil, 2, "SCHEMA", 0},
		{"grant select --on orders" + admin, nil, 2, "PUBLIC", 0},
		{"grant select, --on orders --to app" + admin, nil, 2, "SELECT,INSERT", 0},
		{"grant all,select --on orders --to app" + admin, nil, 2, "ALL alone", 0},
		{"grant select --on trigger::work_mem --to app" + admin, nil, 2, "PARAMETER", 0},
		{"grant select --on schema:: --to app" + admin, nil, 2, "", 0},
		{"grant usage --on schema::a.b --to app" + admin, nil, 2, "Double-quote", 0},
		{"grant select --on orders --to PUBLIC --with-grant-option" + admin, nil, 2, "Name a role", 0},
		{"grant select --on orders --to app" + admin, nil, 2, "TABLE::", 0}, // a function's name too
		{"grant execute --on TABLE::orders --to app" + admin, nil, 2, "TRUNCATE", 0},
		{"grant delete --on TABLE::orders --columns id --to app" + admin, nil, 2, "REFERENCES, or ALL", 0},
		{"grant select --on TABLE::orders --columns note --to app" + admin, nil, 8, `"Note"`, 0},
		{"grant select --on TABLE::nosuch --to app" + admin, nil, 8, "", 0},
		{"grant select --on TABLE::orders --to App" + admin, nil, 8, "matched exactly", 0},
		{"grant select --on TABLE::orders --to app" + admin, pgErr("42501"), 9, "GRANT OPTION", 1},
		{"revoke select --on TABLE::orders --from app" + admin, pgErr("2BP01"), 5, "--cascade", 1},
	} {
		g := &grantFake{before: []grantEntry{{"", "app", "SELECT", "radu", true}}, err: c.err}
		exit, env := runGrant(t, g, strings.Fields(c.argv)...)
		hint, _ := firstError(t, env)["hint"].(string)
		if exit != c.exit || !strings.Contains(hint, c.hint) || len(g.sent) != c.sent {
			t.Errorf("%s: exit %d, want %d; hint %q; sent %q", c.argv, exit, c.exit, hint, g.sent)
		}
	}
}
