//go:build livedb

package query

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// suggestDatabase is whatIfDatabase with tables large enough for an index to
// matter.
func suggestDatabase(t *testing.T) *Session {
	t.Helper()
	s := whatIfDatabase(t, true)
	mustRun(t, s, `CREATE SCHEMA shop;
		CREATE TABLE shop.customers (id int PRIMARY KEY, email varchar(80), country text);
		INSERT INTO shop.customers SELECT g, 'u' || g || '@x.org', (ARRAY['de','fr','us','ro'])[1 + g % 4] FROM generate_series(1, 20000) g;
		CREATE TABLE shop.orders (id int PRIMARY KEY, customer_id int, status text, placed_at timestamptz, total numeric, doc json);
		INSERT INTO shop.orders SELECT g, 1 + (g::bigint * 7919) % 20000, CASE WHEN g % 50 = 0 THEN 'open' ELSE 'done' END,
			timestamptz '2026-01-01' - (g::bigint * 37 % 300000) * interval '1 min', g % 5000, '{}' FROM generate_series(1, 200000) g;
		CREATE TABLE shop.events (tenant_id int, kind text, at timestamptz, ref int) PARTITION BY RANGE (at);
		CREATE TABLE shop.events_a PARTITION OF shop.events FOR VALUES FROM ('2020-01-01') TO ('2021-01-01');
		CREATE TABLE shop.events_b PARTITION OF shop.events FOR VALUES FROM ('2021-01-01') TO ('2022-01-01');
		INSERT INTO shop.events SELECT g % 200, 'k' || (g / 200) % 30, timestamptz '2020-01-01' + (g % 700) * interval '1 day', g
			FROM generate_series(1, 200000) g;
		CREATE INDEX events_tenant ON shop.events (tenant_id);
		CREATE TABLE shop.tiny AS SELECT g AS a FROM generate_series(1, 500) g;
		ANALYZE`)
	return s
}

func suggested(res *WhatIfResult) string {
	var out []string
	for _, x := range res.Indexes {
		text := strings.TrimPrefix(x.Text, "CREATE INDEX ON ")
		if len(x.Extends) > 0 {
			text += " extends " + strings.Join(x.Extends, ",")
		}
		out = append(out, text)
	}
	return strings.Join(out, "; ")
}

func TestLiveSuggestIndexes(t *testing.T) {
	s := suggestDatabase(t)
	ctx := context.Background()
	mustRun(t, s, "CREATE TEMP TABLE mine AS SELECT g AS a FROM generate_series(1, 50000) g; ANALYZE mine; "+
		"PREPARE q (int) AS SELECT * FROM shop.orders WHERE customer_id = $1")
	for _, c := range []struct{ sql, want string }{
		{"SELECT * FROM shop.orders WHERE customer_id = 5", "shop.orders (customer_id)"},
		// The date narrows nothing, then most of the customer's orders.
		{"SELECT * FROM shop.orders WHERE customer_id = 5 AND placed_at > '2020-01-01'", "shop.orders (customer_id)"},
		{"SELECT * FROM shop.orders WHERE customer_id = 5 AND placed_at > '2025-12-01'", "shop.orders (customer_id, placed_at)"},
		{"SELECT * FROM shop.orders WHERE status = 'done' ORDER BY placed_at DESC LIMIT 10", "shop.orders (status, placed_at)"},
		{"SELECT * FROM shop.orders ORDER BY total DESC, placed_at LIMIT 10", "shop.orders (total DESC, placed_at)"},
		{"SELECT * FROM shop.customers WHERE email = 'u7@x.org'", "shop.customers (email)"},
		{"SELECT o.* FROM shop.customers c JOIN shop.orders o ON o.customer_id = c.id WHERE c.email = 'u7@x.org'",
			"shop.orders (customer_id); shop.customers (email)"},
		{"SELECT * FROM shop.orders WHERE customer_id = 5 OR total = 3", "shop.orders (customer_id); shop.orders (total)"},
		{"SELECT * FROM shop.orders WHERE id = 5 OR total = 3", "shop.orders (total)"},
		{"SELECT * FROM shop.events WHERE kind = 'k5' AND tenant_id = 7", "shop.events (tenant_id, kind) extends events_tenant"},
		{"UPDATE shop.orders SET total = 0 WHERE customer_id = 5", "shop.orders (customer_id)"},
		{"SELECT * FROM mine WHERE a = 5", "pg_temp.mine (a)"},
		{"EXECUTE q (5)", "shop.orders (customer_id)"},

		// Nothing to gain, or nothing a B-tree on columns gives.
		{"SELECT * FROM shop.orders WHERE id = 5 AND placed_at > '2025-01-01'", ""},
		{"SELECT * FROM shop.orders WHERE status = 'done'", ""},
		{"SELECT * FROM shop.customers WHERE lower(email) = 'u7@x.org'", ""},
		{"SELECT * FROM shop.customers WHERE email ILIKE '%u7%'", ""},
		{"SELECT * FROM shop.events WHERE tenant_id = 7", ""},
		{"SELECT * FROM shop.tiny WHERE a = 7", ""},
		{"SELECT * FROM pg_catalog.pg_attribute WHERE attname = 'x'", ""},
		{"SELECT 1", ""},
	} {
		res := s.SuggestIndexes(ctx, c.sql)
		if res.HasErrors() || res.Tx != TxIdle {
			t.Errorf("%s: %q", c.sql, texts(res.Result))
			continue
		}
		if got := suggested(res); got != c.want {
			t.Errorf("%s\n got %s\nwant %s\n%q", c.sql, got, c.want, texts(res.Result))
		}
		a, b := statement(t, res.Before, 0).TotalCost(), statement(t, res.PlanJSON, 0).TotalCost()
		if c.want == "" && a != b || c.want != "" && b > a*0.8 {
			t.Errorf("%s: cost %v, then %v", c.sql, a, b)
		}
		for _, x := range res.Indexes {
			if !x.UsedIn(statement(t, res.PlanJSON, 0)) {
				t.Errorf("%s: %s is not used", c.sql, x.Text)
			}
		}
		wantClean(t, s, c.sql, "0,0")
	}
}

// $n is planned for its value, inside a block the block stays open, and more
// than one statement is refused.
func TestLiveSuggestIndexesSession(t *testing.T) {
	s := suggestDatabase(t)
	ctx := context.Background()
	res := s.SuggestIndexes(ctx, "SELECT * FROM shop.orders WHERE customer_id = $1", WithParams([]Param{{Value: "5", OID: 23}}))
	if suggested(res) != "shop.orders (customer_id)" {
		t.Errorf("$1: %q", texts(res.Result))
	}
	mustRun(t, s, "BEGIN; CREATE TABLE fresh AS SELECT g AS a, '{}'::json AS doc FROM generate_series(1, 50000) g")
	res = s.SuggestIndexes(ctx, "SELECT * FROM fresh WHERE a = 5")
	if suggested(res) != "public.fresh (a)" || res.Tx != TxActive || !strings.Contains(strings.Join(texts(res.Result), "\n"), "Never analyzed") {
		t.Errorf("in a block: %v %q", res.Tx, texts(res.Result))
	}
	wantClean(t, s, "in a block", "0,0")
	mustRun(t, s, "ROLLBACK")
	for _, sql := range []string{"SELECT 1; SELECT 2", "SET work_mem = '1MB'; SELECT 1", "-- nothing", "VACUUM"} {
		if res := s.SuggestIndexes(ctx, sql); !res.HasErrors() || !strings.Contains(texts(res.Result)[0], "one statement at a time") {
			t.Errorf("%s: %q", sql, texts(res.Result))
		}
	}
}

func TestLiveSuggestIndexesCancel(t *testing.T) {
	s := suggestDatabase(t)
	cancelled := 0
	for d := time.Millisecond; d < 60*time.Millisecond; d += 2 * time.Millisecond {
		ctx, cancel := context.WithTimeout(context.Background(), d)
		res := s.SuggestIndexes(ctx, "SELECT * FROM shop.orders o JOIN shop.customers c ON o.customer_id = c.id "+
			"WHERE o.total = 3 AND c.country = 'de' ORDER BY o.placed_at LIMIT 5")
		cancel()
		if res.SessionLost || res.Tx != TxIdle {
			t.Fatalf("after %v: %q", d, texts(res.Result))
		}
		if res.HasErrors() {
			cancelled++
		}
		wantClean(t, s, fmt.Sprint("cancelled after ", d), "0,0")
	}
	if cancelled < 5 {
		t.Errorf("only %d runs were cancelled", cancelled)
	}
}
