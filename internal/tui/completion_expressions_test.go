package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/tui/sqlparse"
)

// The words after a finished operand, a parenthesised query or an INSERT's
// head: keywords alone, with nothing typed. Each was run on pg15 and pg19.
func TestCompletionWordsAfterAnOperand(t *testing.T) {
	query := []string{"SELECT", "VALUES", "TABLE", "WITH"}
	after := []string{"UNION", "UNION ALL", "EXCEPT", "INTERSECT", "ORDER BY", "LIMIT", "OFFSET", "FETCH FIRST"}
	source := []string{"VALUES", "SELECT", "WITH", "TABLE"}
	overriding := []string{"OVERRIDING SYSTEM VALUE", "OVERRIDING USER VALUE"}
	for _, tt := range []struct {
		sql  string
		want []string
	}{
		// Where only a query fits.
		{"SELECT 1 UNION (|", query},
		{"SELECT 1 UNION ALL (s|", []string{"SELECT"}},
		{"SELECT 1 UNION ((SELECT 2) EXCEPT (|", query},
		{"(|", query},
		{"SELECT * FROM orders WHERE EXISTS (|)", query},
		{"SELECT * FROM orders WHERE NOT EXISTS (sel|", []string{"SELECT"}},
		{"CREATE VIEW v AS (|", query},
		{"CREATE TABLE t AS (|", query},
		{"WITH a AS (|", append([]string{"SELECT", "INSERT INTO", "UPDATE", "DELETE FROM", "MERGE INTO", "VALUES", "TABLE"}, "WITH")},
		{"WITH a AS (SELECT 1), b (x) AS MATERIALIZED (de|", []string{"DELETE FROM"}},
		{"WITH a AS ((|", query},

		// After a parenthesised one.
		{"(SELECT id FROM orders) |", after},
		{"(SELECT id FROM orders) o|", []string{"ORDER BY", "OFFSET"}},
		{"SELECT 1 UNION (SELECT 2) |", after},
		{"(SELECT 1) EXCEPT ALL (VALUES (2)) |", after},
		{"SELECT 1 UNION ((SELECT 2) INTERSECT (SELECT 3)) |", after},
		{"SELECT 1 UNION ((SELECT 2) |)", after},
		{"SELECT * FROM (SELECT 1 a UNION (SELECT 2) |) x", after},
		{"CREATE VIEW v AS (SELECT 1 a) |", after},
		{"WITH a AS ((SELECT 1) |", after},
		{"SELECT 1 UNION (SELECT 2)\nse|", []string{"SELECT", "SET"}},
		{"INSERT INTO orders (SELECT 1) |", append(slices.Clone(after), "ON CONFLICT", "RETURNING")},

		// An INSERT's head.
		{"INSERT INTO orders |", append(append(slices.Clone(source), overriding...), "DEFAULT VALUES", "AS")},
		{"INSERT INTO orders AS o |", append(append(slices.Clone(source), overriding...), "DEFAULT VALUES")},
		{"INSERT INTO app.items (id, sku) |", append(slices.Clone(source), overriding...)},
		{"INSERT INTO app.items (id) v|", []string{"VALUES"}},
		{"INSERT INTO app.items (id) OVERRIDING SYSTEM VALUE |", source},
		{"WITH a AS (SELECT 1) INSERT INTO orders (id) |", append(slices.Clone(source), overriding...)},

		// A CASE's next word.
		{"SELECT CASE WHEN total > 1 | FROM orders", []string{"THEN", "AND", "OR"}},
		{"SELECT CASE WHEN total > 1 AND (id = 2) | FROM orders", []string{"THEN", "AND", "OR"}},
		{"SELECT CASE WHEN total > 1 THEN 1 | FROM orders", []string{"WHEN", "ELSE", "END"}},
		{"SELECT CASE WHEN total > 1 THEN 1 ELSE id | FROM orders", []string{"END"}},
		{"SELECT CASE WHEN total > 1 THEN 1 el| FROM orders", []string{"ELSE"}},
		{"SELECT CASE id | FROM orders", []string{"WHEN"}},
		{"SELECT CASE id WHEN 1 | FROM orders", []string{"THEN"}},
		{"SELECT CASE WHEN id BETWEEN 1 | FROM orders", []string{"AND"}},
		{"SELECT CASE WHEN id BETWEEN 1 AND 2 | FROM orders", []string{"THEN", "AND", "OR"}},
		{"SELECT CASE WHEN id = 1 THEN CASE WHEN true THEN 1 END | FROM orders", []string{"WHEN", "ELSE", "END"}},
		{"SELECT CASE WHEN id = 1 THEN CASE WHEN true THEN 1 | FROM orders", []string{"WHEN", "ELSE", "END"}},
		{"SELECT id FROM orders WHERE id = CASE WHEN id = 1 THEN 2 |", []string{"WHEN", "ELSE", "END"}},
		{"SELECT id FROM orders ORDER BY CASE WHEN id = 1 |", []string{"THEN", "AND", "OR"}},
		{"SELECT CASE WHEN total i| FROM orders", []string{"IS NULL", "IS NOT NULL", "IS DISTINCT FROM", "IN", "ILIKE"}},
		{"DO $$ BEGIN PERFORM CASE WHEN true |; END $$", []string{"THEN", "AND", "OR"}},

		// A star is a whole item.
		{"SELECT * |", []string{"FROM", "INTO"}},
		{"SELECT * f|", []string{"FROM"}},
		{"SELECT id, o.* |", []string{"FROM", "INTO"}},
		{"SELECT * | FROM orders", nil},
		{"SELECT * in| FROM orders", []string{"INTO"}},
		{"SELECT o.* | FROM orders o", nil},
		{"SELECT *  |, id FROM orders", nil},
		{"SELECT x.a FROM (SELECT * |) x", []string{"FROM"}},
		{"SELECT x.a FROM (SELECT * i|) x", nil},
		{"UPDATE orders SET id = 1 RETURNING * |", nil},

		// AT is TIME ZONE's.
		{"SELECT total AT | FROM orders", []string{"TIME ZONE", "LOCAL"}},
		{"SELECT total at ti| FROM orders", []string{"TIME ZONE"}},
		{"SELECT total AT TIME | FROM orders", []string{"ZONE"}},
		{"SELECT now() AT |", []string{"TIME ZONE", "LOCAL"}},
		{"SELECT lower(total AT |) FROM orders", []string{"TIME ZONE", "LOCAL"}},
		{"SELECT '2026-01-01'::timestamptz AT TIME ZONE 'UTC' AT |", []string{"TIME ZONE", "LOCAL"}},
		{"SELECT id FROM orders WHERE total AT |", []string{"TIME ZONE", "LOCAL"}},
		{"SELECT id FROM orders ORDER BY total AT |", []string{"TIME ZONE", "LOCAL"}},
		{"SELECT CASE WHEN true THEN total AT | END FROM orders", []string{"TIME ZONE", "LOCAL"}},
	} {
		if got := followLabels(t, tt.sql); !slices.Equal(got, tt.want) {
			t.Errorf("%q\n got %q\nwant %q", tt.sql, got, tt.want)
		}
	}
}

// Beside those places, where a name still fits or the word means another thing.
func TestCompletionOperandWordsStayInTheirPlace(t *testing.T) {
	for _, tt := range []struct {
		sql, label string
		want       bool
	}{
		{"SELECT CASE | FROM orders", "WHEN", true},
		{"SELECT CASE | FROM orders", "customer", true},
		{"SELECT CASE WHEN | FROM orders", "customer", true},
		{"SELECT CASE WHEN | FROM orders", "THEN", false},
		{"SELECT CASE WHEN id = | FROM orders", "customer", true},
		{"SELECT CASE WHEN id = 1 THEN | FROM orders", "customer", true},
		{"SELECT CASE WHEN id = 1 THEN 2 END, | FROM orders", "customer", true},
		{"SELECT CASE WHEN id = 1 THEN 2 FROM orders |", "WHERE", true}, // left open
		{"SELECT CASE WHEN id = 1 THEN 2 FROM orders |", "ELSE", false},
		{"UPDATE orders SET id = CASE WHEN id = 1 THEN 2 WHERE id = 1 |", "ELSE", false},
		{"SELECT 1 AS case, id | FROM orders", "WHEN", false},
		{"SELECT CASE WHEN id IS DISTINCT FROM 1 | FROM orders", "THEN", true},
		{"SELECT (|) FROM orders", "customer", true},
		{"SELECT id FROM orders WHERE id IN (|)", "customer", true},
		{"SELECT id FROM orders WHERE id = ((SELECT 1) |", "UNION", false},
		{"SELECT * FROM (SELECT 1) |", "UNION", true}, // the outer query's own
		{"SELECT * FROM (SELECT 1) |", "AS", true},
		{"SELECT id FROM orders WHERE EXISTS (SELECT 1) |", "ON CONFLICT", false},
		{"INSERT INTO orders (|)", "customer", true},
		{"INSERT INTO orders (|)", "SELECT", false},
		{"SELECT id * | FROM orders", "customer", true},
		{"SELECT count(*) FROM orders o WHERE o.id * |", "customer", true},
		{"SELECT 2 * | FROM orders", "customer", true},
		{"SELECT *, | FROM orders", "customer", true},
		{"SELECT AT | FROM orders", "TIME ZONE", false},
		{"SELECT id, at | FROM orders", "TIME ZONE", false},
		{"SELECT o.at | FROM orders o", "TIME ZONE", false},
		{`SELECT id "at" | FROM orders`, "TIME ZONE", false},
		{"SELECT id AS at | FROM orders", "TIME ZONE", false},
		{"SELECT * FROM orders at |", "TIME ZONE", false},
		{"SELECT * FROM orders at |", "WHERE", true},
		{"SELECT id at fr|", "FROM", true}, // at is its alias
		{"DO $$ DECLARE x int; BEGIN x := (SELECT 1) |; END $$", "UNION", false},
		{"DO $$ BEGIN IF (SELECT true) |; END $$", "UNION", false},
	} {
		items, _ := complete(t, tt.sql)
		if _, ok := hasLabel(items, tt.label); ok != tt.want {
			t.Errorf("%q offers %s: %v, want %v (%q)", tt.sql, tt.label, ok, tt.want, itemRows(items))
		}
	}
}

// A call or a group still open took the FROM after the cursor for its own, so
// the select list had no relation to read: gossms's open gap.
func TestCompletionColumnsInAnUnclosedGroup(t *testing.T) {
	for _, sql := range []string{
		"SELECT (cu| FROM orders",
		"SELECT ((cu| FROM orders",
		"SELECT count(cu| FROM orders",
		"SELECT id, lower(cu| FROM orders WHERE id IN (1, 2)",
		"SELECT coalesce(id, lower(cu| FROM orders o JOIN app.items i ON (i.id = o.id)",
		"SELECT DISTINCT ON (cu| FROM orders",
		"SELECT trim(cu| FROM orders",
		"SELECT extract(year FROM cu| FROM orders",
		"SELECT * FROM (SELECT (cu| FROM orders) q",
		"SELECT * FROM (SELECT max(cu| FROM orders) q",
		"UPDATE app.items SET sku = (cu| FROM orders",
	} {
		items, _ := complete(t, sql)
		if _, ok := hasLabel(items, "customer"); !ok {
			t.Errorf("%q: %q, want customer", sql, itemRows(items))
		}
		if _, ok := hasLabel(items, "cu"); ok {
			t.Errorf("%q reads the word being typed as a relation", sql)
		}
	}
	// A FROM that is the group's own.
	for _, sql := range []string{
		"SELECT trim(sk| FROM orders) FROM app.items",
		"SELECT (sk| IS DISTINCT FROM orders) FROM app.items",
	} {
		items, _ := complete(t, sql)
		if _, ok := hasLabel(items, "sku"); !ok {
			t.Errorf("%q: %q, want sku", sql, itemRows(items))
		}
	}
}

// What a server older than 17 does not take.
func TestCompletionExpressionWordsBefore17(t *testing.T) {
	inv := testInventory()
	inv.version = pgmo.PostgreSQL16
	items, _ := completeIn(t, inv, "SELECT total AT | FROM orders")
	if got := itemRows(items); !slices.Equal(got, []string{"TIME ZONE|keyword"}) {
		t.Errorf("on 16: %q", got)
	}
	items, _ = completeIn(t, inv, "WITH a AS (|")
	if _, ok := hasLabel(items, "MERGE INTO"); ok {
		t.Error("on 16: a WITH offers MERGE")
	}
}

// AT TIME ZONE takes a zone's name as a literal, or any expression.
func TestCompletionTimeZoneNames(t *testing.T) {
	inv := testInventory()
	zones := &completionNames{}
	zones.set([]completionName{{name: "Africa/Cairo"}, {name: "Europe/Bucharest"}, {name: "UTC"}})
	inv.serverNames = completionNameSet{sqlparse.DDLTimeZone: zones}
	for _, tt := range []struct{ sql, label, text string }{
		{"SELECT total AT TIME ZONE | FROM orders", "Europe/Bucharest", "'Europe/Bucharest'"},
		{"SELECT total AT TIME ZONE buch| FROM orders", "Europe/Bucharest", "'Europe/Bucharest'"},
		{"SELECT now() at time zone u|", "UTC", "'UTC'"},
		{"SELECT id FROM orders ORDER BY total AT TIME ZONE |", "UTC", "'UTC'"},
		{"SELECT total AT TIME ZONE | FROM orders", "customer", "customer"},
	} {
		items, _ := completeIn(t, inv, tt.sql)
		if it, ok := hasLabel(items, tt.label); !ok || it.Text != tt.text {
			t.Errorf("%q: %q, want %s", tt.sql, itemRows(items), tt.text)
		}
	}
	for prefix, partial := range map[string]bool{"buch": false, "eur": false, "rest": true} {
		items, _ := completeIn(t, inv, "SELECT total AT TIME ZONE "+prefix+"| FROM orders")
		if it, _ := hasLabel(items, "Europe/Bucharest"); it.Text == "" || it.Partial != partial {
			t.Errorf("%s: %+v, want Partial %v", prefix, it, partial)
		}
	}
	for _, sql := range []string{"SELECT zone | FROM orders", "SELECT time zone | FROM orders", `SELECT total AT TIME ZONE "| FROM orders`,
		"SELECT total AT TIME ZONE 'UTC' | FROM orders", "SELECT total AT TIME ZONE o.| FROM orders o"} {
		items, _ := completeIn(t, inv, sql)
		if _, ok := hasLabel(items, "UTC"); ok {
			t.Errorf("%q offers zones", sql)
		}
	}
	// The list is read on first use, and stands in for itself until then.
	inv.serverNames = completionNameSet{sqlparse.DDLTimeZone: {loading: true}}
	items, _ := completeIn(t, inv, "SELECT total AT TIME ZONE | FROM orders")
	if len(items) != 1 || !items[0].Placeholder {
		t.Errorf("while loading: %q", itemRows(items))
	}
}

// RETURNING reads the row before and after the change as old and new, from 18.
func TestCompletionReturningOldAndNew(t *testing.T) {
	columns := []string{"customer|text", "id|integer, not null", "total|numeric"}
	inv := testInventory()
	inv.version = pgmo.PostgreSQL18
	rows := func(sql string) []string {
		items, _ := completeIn(t, inv, sql)
		return itemRows(items)
	}
	for _, sql := range []string{
		"UPDATE orders SET id = 1 RETURNING old.|",
		"UPDATE orders SET id = 1 RETURNING old.id, new.|",
		"UPDATE orders o SET id = 1 FROM app.items i RETURNING new.|",
		"INSERT INTO orders (id) VALUES (1) RETURNING new.|",
		"INSERT INTO orders SELECT * FROM app.items RETURNING new.|",
		"DELETE FROM orders RETURNING old.|",
		"MERGE INTO orders o USING app.items i ON true WHEN MATCHED THEN DELETE RETURNING old.|",
		"UPDATE orders SET id = 1 RETURNING (SELECT old.|)",
		"UPDATE orders SET id = 1 RETURNING WITH (OLD AS o, NEW AS n) o.|",
		"UPDATE orders SET id = 1 RETURNING WITH (OLD AS o) o.id, new.|",
		"WITH u AS (UPDATE orders SET id = 1 RETURNING old.|",
	} {
		if got := rows(sql); !slices.Equal(got, columns) {
			t.Errorf("%q: %q, want %q", sql, got, columns)
		}
	}
	for _, sql := range []string{
		"UPDATE orders SET id = 1 WHERE old.|",
		"UPDATE orders SET id = 1 WHERE old.| RETURNING id",
		"UPDATE orders SET id = 1 RETURNING WITH (OLD AS o) old.|",
		"SELECT old.| FROM orders",
	} {
		if got := rows(sql); len(got) != 0 {
			t.Errorf("%q: %q, want nothing", sql, got)
		}
	}
	// A relation of the name is the one meant.
	if got := rows("UPDATE orders SET id = 1 FROM app.items old RETURNING old.|"); !slices.Contains(got, "sku|text") {
		t.Errorf("an alias old: %q", got)
	}
	for _, name := range []string{"old|reference", "new|reference"} {
		if got := rows("UPDATE orders SET id = 1 RETURNING |"); !slices.Contains(got, name) {
			t.Errorf("RETURNING: %q, want %s", got, name)
		}
	}
	if got := rows("UPDATE orders SET id = 1 RETURNING |"); slices.Contains(got, "id|old: integer, not null") {
		t.Errorf("RETURNING: a bare column offered per row version: %q", got)
	}
	items, _ := completeIn(t, inv, "UPDATE orders SET id = 1 RETURNING old.*|")
	if len(items) != 1 || items[0].Text != "id, old.customer, old.total" {
		t.Errorf("old.*: %+v", items)
	}
	items, _ = completeIn(t, inv, "UPDATE orders SET id = 1 FROM app.items old RETURNING old.*|")
	if len(items) != 1 || items[0].Text != "id, old.order_id, old.sku" {
		t.Errorf("old.*, old an alias: %+v", items)
	}
	inv.version = pgmo.PostgreSQL17
	if got := rows("UPDATE orders SET id = 1 RETURNING old.|"); len(got) != 0 {
		t.Errorf("on 17: %q", got)
	}
	if got := rows("UPDATE orders SET id = 1 RETURNING |"); slices.Contains(got, "old|reference") {
		t.Errorf("on 17: %q", got)
	}
}

// A trigger's timing and events, each once, and the relations that take them.
func TestCompletionTriggerEvents(t *testing.T) {
	for _, tt := range []struct{ sql, want string }{
		{"CREATE TRIGGER t |", "BEFORE AFTER INSTEAD_OF"},
		{"CREATE TRIGGER t | ON orders", "BEFORE AFTER"},
		{`CREATE TRIGGER t | ON "Order Lines"`, "BEFORE AFTER INSTEAD_OF"},
		{"CREATE CONSTRAINT TRIGGER t |", "AFTER"},
		{"CREATE TRIGGER t INSTEAD |", "OF"},
		{"CREATE OR REPLACE TRIGGER t BEFORE |", "INSERT UPDATE UPDATE_OF DELETE TRUNCATE"},
		{"CREATE TRIGGER t BEFORE i|", "INSERT"},
		{"CREATE TRIGGER t INSTEAD OF |", "INSERT UPDATE DELETE"},
		{"CREATE CONSTRAINT TRIGGER t AFTER |", "INSERT UPDATE UPDATE_OF DELETE"},
		{"CREATE TRIGGER t BEFORE INSERT |", "OR ON"},
		{"CREATE TRIGGER t BEFORE INSERT OR |", "UPDATE UPDATE_OF DELETE TRUNCATE"},
		{"CREATE TRIGGER t BEFORE INSERT OR UPDATE OF a, b OR |", "DELETE TRUNCATE"},
		{"CREATE TRIGGER t BEFORE UPDATE |", "OF OR ON"},
		{"CREATE TRIGGER t INSTEAD OF UPDATE |", "OR ON"},
		{"CREATE TRIGGER t BEFORE UPDATE OF |", ""}, // no table yet
		{"CREATE TRIGGER t BEFORE UPDATE OF a |", "OR ON"},
		{"CREATE TRIGGER t BEFORE UPDATE OF a, |", ""},
		{"CREATE TRIGGER t BEFORE INSERT OR DELETE OR UPDATE OR TRUNCATE |", "ON"},
		{"CREATE TRIGGER t INSTEAD OF INSERT OR DELETE OR UPDATE |", "ON"},
	} {
		got := strings.Join(followLabels(t, tt.sql), ",")
		if want := strings.ReplaceAll(strings.ReplaceAll(tt.want, " ", ","), "_", " "); got != want {
			t.Errorf("%q\n got %q\nwant %q", tt.sql, got, want)
		}
	}
}
