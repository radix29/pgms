package cli

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo/pgmotest"
)

// searchRow is one row of pgmo's object search, in its SELECT order:
// catalog, oid, type, schema, name, table, identity, is_system, extension.
func searchRow(oid uint32, typ, schema, name, table, identity string) []any {
	catalog := map[string]string{"function": "pg_proc", "trigger": "pg_trigger"}[typ]
	if catalog == "" {
		catalog = "pg_class"
	}
	return []any{catalog, oid, typ, schema, name, table, identity, false, ""}
}

var searchRowTypes = []uint32{pgtype.TextOID, pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID,
	pgtype.TextOID, pgtype.TextOID, pgtype.BoolOID, pgtype.TextOID}

// newObjectFake is contextFake whose connection's database holds a table
// app.orders with a trigger audit, another audit on app.lines, two
// overloads of app.total and a sequence. The search answers by an exact
// name ($1 of "o.name = $1") or with every row.
func newObjectFake() *contextFake {
	rows := [][]any{
		searchRow(10, "function", "app", "total", "", "app.total(integer)"),
		searchRow(11, "function", "app", "total", "", "app.total(pg_catalog.text)"),
		searchRow(12, "sequence", "app", "seq", "", "app.seq"),
		searchRow(13, "table", "app", "Orders", "", `app."Orders"`),
		searchRow(14, "trigger", "app", "audit", "Orders", `audit on app."Orders"`),
		searchRow(15, "trigger", "app", "audit", "lines", "audit on app.lines"),
	}
	c := newDBFake()
	c.extra = func(f *pgmotest.Fake) {
		f.Database(pgmotest.DefaultDatabase).On(") AS o(cls, catalog, oid, type, schema, name, tbl, member)", func(q pgmotest.Query) pgmotest.Result {
			out := rows
			if strings.Contains(q.Text, "o.name = $1") {
				out = nil
				for _, r := range rows {
					if r[4] == q.Arg(0) {
						out = append(out, r)
					}
				}
			}
			return pgmotest.Result{Types: searchRowTypes, Rows: out}
		})
	}
	return c
}

func TestObjectList(t *testing.T) {
	exit, env := runServer(t, newObjectFake(), "object", "list", "-p", "dev", "--type", "trigger,table")
	if exit != 0 {
		t.Fatalf("exit %d: %v", exit, env)
	}
	// By --type's order, not the search's: tables before triggers.
	want := []string{
		`[app Orders table app."Orders" <nil> false <nil>]`,
		`[app audit trigger audit on app."Orders" Orders false <nil>]`,
		`[app audit trigger audit on app.lines lines false <nil>]`,
	}
	if got := setRows(t, env); !slices.Equal(got, want) {
		t.Errorf("rows\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestObjectLookupErrors(t *testing.T) {
	for _, tc := range []struct {
		args      []string
		exit      int
		msg, hint string
	}{
		// Overloads: their identities, and how to pick one.
		{[]string{"object", "describe", "total"}, 2, "app.total(pg_catalog.text)", "argument types"},
		{[]string{"object", "describe", "audit"}, 2, "audit on app.lines", "ON schema.table"},
		// The quoted name only reaches Orders: suggested, exact match first.
		{[]string{"object", "describe", "orders"}, 8, "no object orders", `Did you mean app."Orders"`},
		{[]string{"object", "describe", "seq", "--type", "table"}, 8, "no table seq", ""},
		{[]string{"object", "definition", "app.seq"}, 2, "(sequence) has no definition", ""},
		{[]string{"object", "describe", "a.b.c.d"}, 2, "4 parts", ""},
		{[]string{"object", "search", " "}, 2, "empty", ""},
		{[]string{"object", "search", `""`}, 2, "empty", ""},
		{[]string{"object", "search", "a.b.c"}, 2, "too many parts", "schema.name at most"},
		{[]string{"object", "search", "a.b.c.d", "--in", "column"}, 2, "too many parts", "schema.table.column at most"},
	} {
		exit, env := runServer(t, newObjectFake(), append(tc.args, "-p", "dev")...)
		errs, _ := env["errors"].([]any)
		var e map[string]any
		if len(errs) == 1 {
			e, _ = errs[0].(map[string]any)
		}
		if exit != tc.exit || e == nil || !strings.Contains(e["message"].(string), tc.msg) ||
			!strings.Contains(e["hint"].(string), tc.hint) {
			t.Errorf("%v: exit %d, %v; want %d, %q, %q", tc.args, exit, e, tc.exit, tc.msg, tc.hint)
		}
	}
}
