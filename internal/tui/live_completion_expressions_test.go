//go:build livedb

package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/tui/sqlparse"
)

// TestLiveCompletionExpressions completes each statement with every word
// offered at its '|', as the server's version has them, and runs it: none is a
// syntax error. Then every zone offered is one, and old and new are read.
//
//	PGSERVICEFILE=~/.pg_service.conf PGPASSFILE=~/.pgpass go test -tags livedb ./internal/tui -run TestLiveCompletionExpressions -livedb 'service=pg18'
func TestLiveCompletionExpressions(t *testing.T) {
	if *livedb == "" {
		t.Skip("no -livedb")
	}
	o, err := pgmo.ParseConnectionString(*livedb)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	sc, err := db.Connect(ctx, config.Connection{
		Host: o.Host, Port: o.Port, Database: o.Database, User: o.User,
		Service: o.Service, SSLMode: o.SSLMode, SSLRootCert: o.SSLRootCert,
	}, db.RoleExplorer)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sc.Close)
	conn, err := sc.Server.OpenSession(ctx, "", pgmo.SessionHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background()) // all of it is undone
	schema := fmt.Sprintf("pgms_test_%d", time.Now().UnixNano())
	for _, sql := range []string{
		"CREATE SCHEMA " + schema, "SET LOCAL search_path = " + schema,
		"CREATE TABLE orders (id integer, customer text, total numeric)", "CREATE TABLE ts (at timestamptz, b boolean)",
		"CREATE VIEW v AS SELECT * FROM orders",
		"CREATE FUNCTION f() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RETURN NEW; END'",
	} {
		if _, err := tx.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	// run runs sql and undoes it.
	run := func(sql string) error {
		sp, err := tx.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, err = sp.Exec(ctx, sql, pgx.QueryExecModeSimpleProtocol)
		if rerr := sp.Rollback(ctx); rerr != nil {
			t.Fatal(rerr)
		}
		return err
	}
	inv := testInventory()
	inv.version = sc.Server.Version()

	query := map[string]string{"SELECT": "1", "VALUES": "(1)", "TABLE": "one", "WITH": "x AS (SELECT 1) SELECT * FROM x"}
	body := map[string]string{"INSERT INTO": "orders DEFAULT VALUES", "UPDATE": "orders SET id = 1", "DELETE FROM": "orders",
		"MERGE INTO": "orders USING ts ON true WHEN MATCHED THEN DELETE RETURNING ts.b"}
	for w, s := range query {
		body[w] = s
	}
	set := map[string]string{"UNION": "SELECT 1", "UNION ALL": "SELECT 1", "EXCEPT": "SELECT 1", "INTERSECT": "SELECT 1",
		"ORDER BY": "1", "LIMIT": "1", "OFFSET": "1", "FETCH FIRST": "ROW ONLY", "ON CONFLICT": "DO NOTHING", "RETURNING": "id"}
	rows := map[string]string{"VALUES": "(1)", "SELECT": "1", "WITH": "x AS (SELECT 1) SELECT * FROM x", "TABLE": "one",
		"OVERRIDING SYSTEM VALUE": "VALUES (1)", "OVERRIDING USER VALUE": "VALUES (1)", "DEFAULT VALUES": "", "AS": "o DEFAULT VALUES"}
	event := func(view bool, tail string) map[string]string {
		m := map[string]string{"INSERT": "", "UPDATE": "", "UPDATE OF": "id", "DELETE": "", "TRUNCATE": ""}
		for w := range m {
			on := "orders"
			if view {
				on = "v"
			}
			m[w] += " ON " + on + tail
		}
		return m
	}
	const row, statement = " FOR EACH ROW EXECUTE FUNCTION f()", " EXECUTE FUNCTION f()"
	if _, err := tx.Exec(ctx, "CREATE VIEW one AS SELECT 1 AS a"); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		sql, tail string
		words     map[string]string // what each word needs after it
	}{
		{"SELECT 1 UNION (|", ")", query},
		{"(|", ")", query},
		{"SELECT 1 WHERE EXISTS (|", ")", query},
		{"CREATE VIEW n AS (|", ")", query},
		{"CREATE TABLE n AS (|", ")", query},
		{"WITH a AS (|", ") SELECT 1", body},
		{"(SELECT id FROM orders) |", "", set},
		{"SELECT 1 UNION (SELECT 2) |", "", set},
		{"SELECT * FROM (SELECT 1 a UNION (SELECT 2) |", ") x", set},
		{"CREATE VIEW n AS (SELECT 1 a) |", "", set},
		{"INSERT INTO orders (SELECT 1) |", "", set},
		{"INSERT INTO orders |", "", rows},
		{"INSERT INTO orders AS o |", "", rows},
		{"INSERT INTO orders (id) |", "", rows},
		{"INSERT INTO orders (id) OVERRIDING SYSTEM VALUE |", "", rows},
		{"SELECT CASE WHEN b | FROM ts", "", map[string]string{"THEN": "1 END", "AND": "b THEN 1 END", "OR": "b THEN 1 END"}},
		{"SELECT CASE WHEN b THEN 1 | FROM ts", "", map[string]string{"WHEN": "b THEN 2 END", "ELSE": "2 END", "END": ""}},
		{"SELECT CASE b | FROM ts", "", map[string]string{"WHEN": "true THEN 1 END"}},
		{"SELECT CASE b WHEN true | FROM ts", "", map[string]string{"THEN": "1 END"}},
		{"SELECT CASE | FROM ts", "", map[string]string{"WHEN": "b THEN 1 END"}},
		{"SELECT * |", "", map[string]string{"FROM": "orders", "INTO": "n FROM orders"}},
		{"SELECT now() AT |", "", map[string]string{"TIME ZONE": "'UTC'", "LOCAL": ""}},
		{"CREATE TRIGGER g BEFORE |", "", event(false, statement)},
		{"CREATE TRIGGER g INSTEAD OF |", "", event(true, row)},
		{"CREATE CONSTRAINT TRIGGER g AFTER |", "", event(false, row)},
		{"CREATE TRIGGER g |", "", map[string]string{"BEFORE": "INSERT ON v" + statement, "AFTER": "INSERT ON v" + statement, "INSTEAD OF": "INSERT ON v" + row}},
		{"CREATE TRIGGER g BEFORE UPDATE |", "", map[string]string{"OF": "id ON orders" + statement, "OR": "INSERT ON orders" + statement, "ON": "orders" + statement}},
	} {
		before, after, _ := strings.Cut(tt.sql, "|")
		items, _ := completeIn(t, inv, tt.sql)
		n := 0
		for _, it := range items {
			if it.Detail != detailKeyword {
				continue
			}
			n++
			rest, known := tt.words[it.Label]
			if !known {
				t.Errorf("%q offers %s, which this test does not know", tt.sql, it.Label)
				continue
			}
			sql := before + it.Text + " " + rest + after + tt.tail
			if err := run(sql); err != nil {
				t.Errorf("%s: %v", sql, err)
			}
		}
		if n == 0 {
			t.Errorf("%q offers no word", tt.sql)
		}
	}

	zones, err := readCompletionNames(ctx, sc, "", sqlparse.DDLTimeZone)
	if err != nil || len(zones) < 100 {
		t.Fatalf("%d zones, %v", len(zones), err)
	}
	var sum strings.Builder
	sum.WriteString("SELECT true")
	for _, z := range zones {
		sum.WriteString(" AND now() AT TIME ZONE " + pgsql.QuoteLiteral(z.name) + " IS NOT NULL")
	}
	if err := run(sum.String()); err != nil {
		t.Errorf("a zone offered: %v", err)
	}

	for _, sql := range []string{
		"UPDATE orders SET id = 1 RETURNING |", "INSERT INTO orders DEFAULT VALUES RETURNING |", "DELETE FROM orders RETURNING |",
		"UPDATE orders SET id = 1 RETURNING (SELECT |)",
	} {
		for _, name := range []string{"old", "new"} {
			items, _ := completeIn(t, inv, strings.Replace(sql, "|", name+".|", 1))
			_, offered := hasLabel(items, "customer")
			err := run(strings.Replace(sql, "|", name+".customer", 1))
			var pe *pgconn.PgError
			if err != nil && !errors.As(err, &pe) {
				t.Fatal(err)
			}
			if offered != (err == nil) {
				t.Errorf("%s with %s: offered %v, the server says %v", sql, name, offered, err)
			}
		}
	}
}
