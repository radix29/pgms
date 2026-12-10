package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/radix29/pgmo"
	"github.com/radix29/tuikit/controls/editor"
)

// testCatalog is a small database: public and app on the path in that
// order, a shadowed name, a schema off the path, a mixed-case name, a
// set-returning function with OUT columns, a scalar function, a domain.
func testInventory() *completionInventory {
	inv := &completionInventory{}
	cols := func(spec ...string) []pgmo.CatalogColumn {
		var out []pgmo.CatalogColumn
		for _, s := range spec {
			name, typ, _ := strings.Cut(s, " ")
			out = append(out, pgmo.CatalogColumn{Name: name, Type: typ, NotNull: name == "id"})
		}
		return out
	}
	inv.apply(&pgmo.Catalog{
		SearchPath: []string{"pg_catalog", "public", "app"},
		Schemas:    []string{"app", "information_schema", "pg_catalog", "public", "sales"},
		Relations: []pgmo.CatalogRelation{
			{Schema: "app", Name: "orders", Kind: "table", Columns: cols("id integer", "app_only text")},
			{Schema: "app", Name: "items", Kind: "table", Columns: cols("id integer", "order_id integer", "sku text")},
			{Schema: "public", Name: "orders", Kind: "table", Columns: cols("id integer", "customer text", "total numeric")},
			{Schema: "public", Name: "Order Lines", Kind: "view", Columns: cols("line integer")},
			{Schema: "sales", Name: "leads", Kind: "table", Columns: cols("id integer", "Source text")},
			{Schema: "pg_catalog", Name: "pg_class", Kind: "table", Columns: cols("oid oid", "relname name")},
			{Schema: "information_schema", Name: "tables", Kind: "view", Columns: cols("table_name name")},
		},
		Routines: []pgmo.CatalogRoutine{
			{Schema: "pg_catalog", Name: "count", Kind: "aggregate", Returns: "bigint"},
			{Schema: "pg_catalog", Name: "now", Kind: "function", Returns: "timestamp with time zone"},
			{Schema: "pg_catalog", Name: "current_user", Kind: "function", Returns: "name"},
			{Schema: "pg_catalog", Name: "left", Kind: "function", Returns: "text"},
			{Schema: "pg_catalog", Name: "array_agg_transfn", Kind: "function", Returns: "internal"},
			{Schema: "public", Name: "order_totals", Kind: "function", Returns: "record", ReturnsSet: true,
				Columns: []pgmo.CatalogColumn{{Name: "order_id", Type: "integer"}, {Name: "amount", Type: "numeric"}}},
			{Schema: "public", Name: "do_it", Kind: "procedure"},
		},
		Types: []pgmo.CatalogType{{Schema: "pg_catalog", Name: "int4"}, {Schema: "public", Name: "money_amount", Domain: true}},
	})
	return inv
}

// complete runs the provider's lexical and candidate phases on text with
// the cursor at '|' (lines split at '\n'), returning each row as
// "label|detail" and the replaced span's start column.
func complete(t *testing.T, text string) ([]editor.CompletionItem, int) {
	t.Helper()
	i := strings.IndexByte(text, '|')
	before := text[:i]
	row := strings.Count(before, "\n")
	col := len([]rune(before[strings.LastIndexByte(before, '\n')+1:]))
	var lines [][]rune
	for l := range strings.SplitSeq(before+text[i+1:], "\n") {
		lines = append(lines, []rune(l))
	}
	c := &sqlCompletion{app: newTestApp()}
	req := editor.CompletionRequest{Lines: lines, Row: row, Col: col}
	pos, ok := c.positionAt(req)
	if !ok {
		return nil, -1
	}
	items := c.candidates(pos, testInventory())
	for i := range items {
		items[i].ReplaceAfter += pos.replaceAfter
	}
	softenExactMatches(items, pos)
	return items, pos.cur.ReplaceFrom - len([]rune(before[:strings.LastIndexByte(before, '\n')+1]))
}

func itemRows(items []editor.CompletionItem) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Label + "|" + it.Detail
	}
	return out
}

func hasLabel(items []editor.CompletionItem, label string) (editor.CompletionItem, bool) {
	i := slices.IndexFunc(items, func(it editor.CompletionItem) bool { return it.Label == label })
	if i < 0 {
		return editor.CompletionItem{}, false
	}
	return items[i], true
}

// A bare name resolves through the search_path: public.orders hides
// app.orders, which is offered schema-qualified; a schema off the path is
// reached only qualified; information_schema only after its name.
func TestCompletionRelationsFollowSearchPath(t *testing.T) {
	items, from := complete(t, "SELECT * FROM or|")
	if from != 14 {
		t.Errorf("replace from %d, want 14", from)
	}
	got := itemRows(items)
	for _, want := range []string{"orders|table", "app.orders|table", "Order Lines|view"} {
		if !slices.Contains(got, want) {
			t.Errorf("no %q in %q", want, got)
		}
	}
	if it, _ := hasLabel(items, "app.orders"); it.Text != "app.orders" {
		t.Errorf("app.orders inserts %q", it.Text)
	}
	if it, _ := hasLabel(items, "Order Lines"); it.Text != `"Order Lines"` {
		t.Errorf("Order Lines inserts %q", it.Text)
	}
	if slices.Index(got, "orders|table") > slices.Index(got, "app.orders|table") {
		t.Errorf("%q: the qualified app.orders sorts ahead of the visible orders", got)
	}
	items, _ = complete(t, "SELECT * FROM |")
	if _, ok := hasLabel(items, "sales.leads"); !ok {
		t.Errorf("sales.leads not offered qualified: %q", itemRows(items))
	}
	if _, ok := hasLabel(items, "tables"); ok {
		t.Errorf("information_schema.tables offered bare")
	}
	items, _ = complete(t, "SELECT * FROM information_schema.|")
	if got := itemRows(items); !slices.Equal(got, []string{"tables|view"}) {
		t.Errorf("information_schema. = %q", got)
	}
}

func TestCompletionColumns(t *testing.T) {
	// Every reference's columns, each detail naming its reference.
	items, _ := complete(t, "SELECT | FROM orders o JOIN app.items i ON i.order_id = o.id")
	got := itemRows(items)
	for _, want := range []string{"customer|o: text", "sku|i: text", "id|o: integer, not null", "o|reference", "i|reference"} {
		if !slices.Contains(got, want) {
			t.Errorf("no %q in %q", want, got)
		}
	}
	if slices.Contains(got, "app_only|o: text") {
		t.Errorf("orders resolved to app.orders, not public.orders")
	}
	// After an alias's dot, only its columns.
	items, _ = complete(t, "SELECT i.| FROM orders o JOIN app.items i ON true")
	if got := itemRows(items); !slices.Equal(got, []string{"id|integer, not null", "order_id|integer", "sku|text"}) {
		t.Errorf("i. = %q", got)
	}
	// schema.table. names a FROM item by its relation.
	items, _ = complete(t, "SELECT app.items.s| FROM app.items")
	if got := itemRows(items); !slices.Equal(got, []string{"sku|text"}) {
		t.Errorf("app.items.s = %q", got)
	}
	// A CTE hides a table; its column list renames the body's.
	items, _ = complete(t, "WITH orders(a, b) AS (SELECT id, customer FROM public.orders) SELECT | FROM orders")
	if got := itemRows(items); !slices.Contains(got, "a|integer") || !slices.Contains(got, "b|text") || slices.Contains(got, "total|numeric") {
		t.Errorf("CTE columns = %q", got)
	}
	// A derived table's select list, star expanded.
	items, _ = complete(t, "SELECT d.| FROM (SELECT o.*, 1 AS one FROM orders o) d")
	if got := itemRows(items); !slices.Equal(got, []string{"customer|text", "id|integer, not null", "one|column", "total|numeric"}) {
		t.Errorf("derived d. = %q", got)
	}
	// A set-returning function's OUT columns, renamed by an alias list.
	items, _ = complete(t, "SELECT t.| FROM order_totals() AS t(oid)")
	if got := itemRows(items); !slices.Equal(got, []string{"amount|numeric", "oid|integer"}) {
		t.Errorf("function t. = %q", got)
	}
	// A correlated subquery reaches its parent's alias.
	items, _ = complete(t, "SELECT * FROM orders o WHERE EXISTS (SELECT 1 FROM app.items i WHERE i.order_id = o.|)")
	if got := itemRows(items); !slices.Contains(got, "customer|text") {
		t.Errorf("correlated o. = %q", got)
	}
	// An INSERT's column list: the target's columns only.
	items, _ = complete(t, "INSERT INTO app.items (|) SELECT * FROM orders")
	if got := itemRows(items); !slices.Equal(got, []string{"id|integer, not null", "order_id|integer", "sku|text"}) {
		t.Errorf("insert columns = %q", got)
	}
	// A mixed-case column inserts quoted.
	items, _ = complete(t, "SELECT so| FROM sales.leads")
	if it, ok := hasLabel(items, "Source"); !ok || it.Text != `"Source"` {
		t.Errorf("Source = %+v", it)
	}
}

func TestCompletionRoutinesAndTypes(t *testing.T) {
	items, _ := complete(t, "SELECT co| FROM orders")
	it, ok := hasLabel(items, "count")
	if !ok || it.Text != "count()" || it.CursorOffset != -1 {
		t.Errorf("count = %+v in %q", it, itemRows(items))
	}
	items, _ = complete(t, "SELECT no|() FROM orders")
	if it, _ := hasLabel(items, "now"); it.Text != "now" {
		t.Errorf("before '(': now inserts %q", it.Text)
	}
	// Keyword-named built-ins are written bare; the value functions take no
	// parentheses; machinery returning internal is not offered.
	items, _ = complete(t, "SELECT cur| FROM orders")
	if it, ok := hasLabel(items, "current_user"); !ok || it.Text != "current_user" || it.CursorOffset != 0 {
		t.Errorf("current_user = %+v", it)
	}
	items, _ = complete(t, "SELECT lef| FROM orders")
	if it, ok := hasLabel(items, "left"); !ok || it.Text != "left()" {
		t.Errorf("left = %+v", it)
	}
	items, _ = complete(t, "SELECT array_agg_t| FROM orders")
	if _, ok := hasLabel(items, "array_agg_transfn"); ok {
		t.Errorf("a function returning internal offered")
	}
	items, _ = complete(t, "SELECT d| FROM orders")
	if _, ok := hasLabel(items, "do_it"); ok {
		t.Errorf("a procedure offered in an expression")
	}
	items, _ = complete(t, "SELECT * FROM ord|")
	if it, ok := hasLabel(items, "order_totals"); !ok || it.Text != "order_totals()" {
		t.Errorf("FROM ord: a set-returning function = %+v in %q", it, itemRows(items))
	}
	items, _ = complete(t, "SELECT * FROM no|")
	if _, ok := hasLabel(items, "now"); ok {
		t.Errorf("FROM no: a scalar function offered as a source")
	}
	items, _ = complete(t, "SELECT x::mon|")
	if got := itemRows(items); !slices.Equal(got, []string{"money_amount|domain"}) {
		t.Errorf("::mon = %q", got)
	}
	items, _ = complete(t, "SELECT x::int|")
	if got := itemRows(items); !slices.Contains(got, "int4|type") || !slices.Contains(got, "integer|type") || !slices.Contains(got, "interval|type") {
		t.Errorf("::int = %q", got)
	}
}

func TestCompletionKeywords(t *testing.T) {
	items, _ := complete(t, "sel|")
	if got := itemRows(items); !slices.Equal(got, []string{"SELECT|keyword"}) || !items[0].AppendSpace {
		t.Errorf("statement start = %q", got)
	}
	items, _ = complete(t, "SELECT * FROM orders o |")
	if got := itemRows(items); !slices.Contains(got, "WHERE|keyword") || !slices.Contains(got, "LEFT JOIN|keyword") {
		t.Errorf("after a reference = %q", got)
	}
	items, _ = complete(t, "SELECT * FROM orders o wh|")
	if got := itemRows(items); !slices.Equal(got, []string{"WHERE|keyword"}) || !items[0].Soft {
		t.Errorf("after a reference, typed: %q (soft %v)", got, items[0].Soft)
	}
	items, _ = complete(t, "DROP TABLE orders |")
	if len(items) != 0 {
		t.Errorf("after a DDL target: %q", itemRows(items))
	}
	items, _ = complete(t, "SELECT * FROM orders WHERE customer is|")
	if got := itemRows(items); !slices.Contains(got, "IS NULL|keyword") {
		t.Errorf("expression keywords = %q", got)
	}
}

func TestCompletionNothingHere(t *testing.T) {
	for _, text := range []string{
		"SELECT 'or|' FROM orders",
		"SELECT * FROM orders -- or|",
		"SELECT * FROM ord|ers",
		"SELECT $$ or| $$",
	} {
		if items, _ := complete(t, text); len(items) != 0 {
			t.Errorf("%s: %q", text, itemRows(items))
		}
	}
}

// Inside an unterminated quote the span starts at the '"' and, when the
// quote closes further on, covers through it.
func TestCompletionQuotedName(t *testing.T) {
	items, from := complete(t, `SELECT * FROM "Ord|`)
	if from != 14 {
		t.Errorf("replace from %d, want 14", from)
	}
	if it, ok := hasLabel(items, "Order Lines"); !ok || it.Text != `"Order Lines"` {
		t.Errorf("Order Lines = %+v in %q", it, itemRows(items))
	}
	items, _ = complete(t, `SELECT * FROM "Ord|er Lines" x`)
	if it, ok := hasLabel(items, "Order Lines"); !ok || it.ReplaceAfter != 9 || !it.Soft {
		t.Errorf("closed quote: %+v", it)
	}
}

// A name typed in full is Soft: Enter breaks the line rather than commit a
// no-op.
func TestCompletionExactMatchIsSoft(t *testing.T) {
	items, _ := complete(t, "SELECT * FROM orders o WHERE o.customer|")
	if it, ok := hasLabel(items, "customer"); !ok || !it.Soft {
		t.Errorf("customer = %+v", it)
	}
}

// The search_path from the catalog is current_schemas: pg_catalog first
// here, so pg_class is offered bare, as the server resolves it.
func TestCompletionSystemRelationsOnThePath(t *testing.T) {
	items, _ := complete(t, "SELECT * FROM pg_cl|")
	if got := itemRows(items); !slices.Equal(got, []string{"pg_class|table"}) {
		t.Errorf("pg_cl = %q", got)
	}
}
