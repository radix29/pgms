package tui

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/tui/sqlparse"
)

// After a whole operand only a word fits. In want "_" joins the words of one.
func TestCompletionWordsAfterAWholeOperand(t *testing.T) {
	const (
		sets    = "UNION UNION_ALL EXCEPT INTERSECT "
		end     = "ORDER_BY LIMIT OFFSET FETCH_FIRST FOR_UPDATE"
		grouped = "ORDER_BY LIMIT OFFSET FETCH_FIRST"
		tail    = "GROUP_BY HAVING WINDOW " + sets + end
		joins   = "JOIN INNER_JOIN LEFT_JOIN RIGHT_JOIN FULL_JOIN CROSS_JOIN NATURAL_JOIN "
		tests   = "NOT IS_NULL IS_NOT_NULL IS_DISTINCT_FROM IN LIKE ILIKE BETWEEN "
		both    = "AND OR "
		when    = "WHEN_MATCHED WHEN_NOT_MATCHED"
		merge   = "MERGE INTO orders o USING app.items i ON o.id = i.id "
		window  = "SELECT count(*) OVER ("
		excl    = "CURRENT_ROW GROUP TIES NO_OTHERS"
	)
	for _, tt := range []struct{ sql, want string }{
		// A select list.
		{"SELECT id |", "AS INTO FROM WHERE " + sets + end},
		{"SELECT id | FROM orders", "AS INTO"},
		{"SELECT id |, total FROM orders", "AS"},
		{"SELECT id | AS x FROM orders", ""},
		{"SELECT id, lower(customer) | FROM orders", "AS INTO"},
		{"SELECT DISTINCT id | FROM orders", "AS INTO"},
		{"SELECT DISTINCT ON (id) id | FROM orders", "AS INTO"},
		{"SELECT id x | FROM orders", "INTO"},
		{"SELECT id AS x | FROM orders", "INTO"},
		{"SELECT 1 |", "AS INTO FROM WHERE " + sets + end},
		{"SELECT 1 | UNION SELECT 2", "AS INTO FROM WHERE"},
		{"SELECT id fr|", "FROM"},
		{"SELECT count(*) o|", "ORDER_BY OFFSET OR OVER"},
		{"SELECT CASE WHEN true THEN 1 END | FROM orders", "AS INTO"},
		{"SELECT count(*) fi| FROM orders", "FILTER"},
		{"SELECT count(*) OVER | FROM orders", ""},
		{"SELECT x.a FROM (SELECT id |) x", "AS FROM WHERE " + sets + end},
		{"INSERT INTO orders SELECT id |", "AS FROM WHERE " + sets + end + " ON_CONFLICT RETURNING"},
		{"SELECT id\ndel|", "DELETE_FROM"},
		{"SELECT ARRAY[id | FROM orders", ""},
		{"UPDATE orders SET id = 1 RETURNING id |", "AS"},
		{"UPDATE orders SET id = 1 RETURNING id AS x |", ""},

		// Conditions.
		{"SELECT id FROM orders WHERE id = 1 |", both + tail},
		{"SELECT id FROM orders WHERE id |", tests + both + tail},
		{"SELECT id FROM orders o WHERE id = 1 AND o.customer |", tests + both + tail},
		{"SELECT id FROM orders WHERE id = 1 | ORDER BY id", both + "GROUP_BY HAVING WINDOW " + strings.TrimSpace(sets)},
		{"SELECT id FROM orders WHERE id = 1 | AND total = 2", strings.TrimSpace(both)},
		{"SELECT id FROM orders WHERE id BETWEEN 1 |", "AND"},
		{"SELECT id FROM orders WHERE id = 1 g|", "GROUP_BY"},
		{"SELECT id FROM orders WHERE id = 1\nins|", "INSERT_INTO"},
		{"SELECT id FROM orders WHERE (id = 1 |)", strings.TrimSpace(both)},
		{"SELECT id FROM orders WHERE ((id |))", tests + strings.TrimSpace(both)},
		{"SELECT id FROM orders WHERE id IN (1 |)", ""},
		{"SELECT id FROM orders WHERE lower(customer |) = ''", ""},
		{"SELECT count(id or| FROM orders", "ORDER_BY OR"},
		{"SELECT count(*) FILTER (WHERE id = 1 |) FROM orders", strings.TrimSpace(both)},
		{"SELECT id FROM orders GROUP BY id HAVING count(*) > 1 |", both + "WINDOW " + sets + grouped},
		{"DELETE FROM orders WHERE id = 1 |", both + "RETURNING"},
		{"UPDATE orders SET id = 1 WHERE id = 1 |", both + "RETURNING"},
		{"SELECT id FROM orders o JOIN app.items i ON i.id = o.id |", both + joins + "WHERE " + tail},
		{"SELECT id FROM orders o JOIN app.items i ON i.id = o.id | JOIN sales.leads l ON true", both + strings.TrimSpace(joins)},
		{"SELECT id FROM orders o JOIN app.items i USING (id) |", "AS " + joins + "WHERE " + tail},
		{"SELECT CAST(id | FROM orders", "AS"},
		{"SELECT extract(year | FROM orders", "FROM"},

		// Lists and assignments.
		{"SELECT id FROM orders GROUP BY id |", "HAVING WINDOW " + sets + grouped},
		{"SELECT id FROM orders GROUP BY id, lower(customer) |", "HAVING WINDOW " + sets + grouped},
		{"UPDATE orders SET id = 1 |", "FROM WHERE RETURNING"},
		{"UPDATE orders SET id = DEFAULT |", "FROM WHERE RETURNING"},
		{"UPDATE orders SET id |", ""},
		{"UPDATE orders SET (id, total) |", ""},
		{"INSERT INTO orders (id |)", ""},
		{"INSERT INTO orders (id) VALUES (1) ON CONFLICT (id) |", "DO_NOTHING DO_UPDATE_SET WHERE"},
		{"INSERT INTO orders (id) VALUES (1) ON CONFLICT (id) WHERE id = 1 |", both + "DO_NOTHING DO_UPDATE_SET"},
		{"INSERT INTO orders (id) VALUES (1) ON CONFLICT (id) DO UPDATE SET id = 2 |", "WHERE RETURNING"},
		{"INSERT INTO orders (id) VALUES (1) ON CONFLICT (id) DO UPDATE SET id = 2 WHERE true |", both + "RETURNING"},
		{"DO $$ BEGIN IF true |; END $$", strings.TrimSpace(both)},

		// Windows.
		{window + "|) FROM orders", "PARTITION_BY ORDER_BY ROWS RANGE"},
		{window + "PARTITION |) FROM orders", "BY"},
		{window + "PARTITION BY id |) FROM orders", "ORDER_BY ROWS RANGE"},
		{window + "w |) FROM orders", "ORDER_BY ROWS RANGE"},
		{window + "ORDER BY id |) FROM orders", "ASC DESC NULLS_FIRST NULLS_LAST ROWS RANGE GROUPS"},
		{window + "ORDER BY id ROWS |) FROM orders", "BETWEEN UNBOUNDED_PRECEDING CURRENT_ROW"},
		{window + "ORDER BY id DESC ROWS BETWEEN |) FROM orders", "UNBOUNDED_PRECEDING CURRENT_ROW"},
		{window + "ORDER BY id ROWS UNBOUNDED |) FROM orders", "PRECEDING"},
		{window + "ORDER BY id ROWS 3 |) FROM orders", "PRECEDING"},
		{window + "ORDER BY id ROWS BETWEEN 3 |) FROM orders", "PRECEDING FOLLOWING"},
		{window + "ORDER BY id ROWS BETWEEN 3 PRECEDING |) FROM orders", "AND"},
		{window + "ORDER BY id ROWS BETWEEN 3 PRECEDING AND |) FROM orders", "CURRENT_ROW UNBOUNDED_FOLLOWING"},
		{window + "ORDER BY id ROWS BETWEEN 3 FOLLOWING AND |) FROM orders", "UNBOUNDED_FOLLOWING"},
		{window + "ORDER BY id ROWS BETWEEN 3 PRECEDING AND 1 |) FROM orders", "PRECEDING FOLLOWING"},
		{window + "ORDER BY id ROWS BETWEEN CURRENT ROW AND 1 |) FROM orders", "FOLLOWING"},
		{window + "ORDER BY id ROWS BETWEEN CURRENT ROW AND UNBOUNDED |) FROM orders", "FOLLOWING"},
		{window + "ORDER BY id ROWS CURRENT |) FROM orders", "ROW"},
		{window + "ORDER BY id ROWS UNBOUNDED PRECEDING |) FROM orders", "EXCLUDE"},
		{window + "ORDER BY id ROWS UNBOUNDED PRECEDING EXCLUDE |) FROM orders", excl},
		{window + "ORDER BY id ROWS UNBOUNDED PRECEDING EXCLUDE NO |) FROM orders", "OTHERS"},
		{"SELECT id FROM orders WINDOW w AS (PARTITION BY id |)", "ORDER_BY ROWS RANGE"},

		// MERGE.
		{"MERGE INTO orders o USING app.items i ON o.id = i.id |", both + when},
		{merge + "WHEN |", "MATCHED NOT_MATCHED"},
		{merge + "WHEN NOT |", "MATCHED"},
		{merge + "WHEN MATCHED |", "THEN AND"},
		{merge + "WHEN NOT MATCHED |", "THEN AND BY_SOURCE BY_TARGET"},
		{merge + "WHEN NOT MATCHED BY |", "SOURCE TARGET"},
		{merge + "WHEN NOT MATCHED BY SOURCE |", "THEN AND"},
		{merge + "WHEN MATCHED AND i.id = 1 |", "THEN AND OR"},
		{merge + "WHEN MATCHED AND i.id BETWEEN 1 |", "AND"},
		{merge + "WHEN MATCHED THEN |", "UPDATE_SET DELETE DO_NOTHING"},
		{merge + "WHEN NOT MATCHED THEN |", "INSERT DO_NOTHING"},
		{merge + "WHEN NOT MATCHED BY SOURCE THEN |", "UPDATE_SET DELETE DO_NOTHING"},
		{merge + "WHEN MATCHED THEN UPDATE |", "SET"},
		{merge + "WHEN MATCHED THEN UPDATE SET id |", ""},
		{merge + "WHEN MATCHED THEN UPDATE SET id = 1 |", "WHEN_NOT_MATCHED RETURNING"},
		{merge + "WHEN MATCHED THEN UPDATE SET id = 1, total = DEFAULT |", "WHEN_NOT_MATCHED RETURNING"},
		{merge + "WHEN MATCHED THEN DELETE |", "WHEN_NOT_MATCHED RETURNING"},
		{merge + "WHEN MATCHED THEN DO |", "NOTHING"},
		{merge + "WHEN MATCHED THEN DELETE WHEN NOT MATCHED THEN INSERT |", "VALUES OVERRIDING_SYSTEM_VALUE OVERRIDING_USER_VALUE DEFAULT_VALUES"},
		{merge + "WHEN NOT MATCHED THEN INSERT (id) |", "VALUES OVERRIDING_SYSTEM_VALUE OVERRIDING_USER_VALUE"},
		{merge + "WHEN NOT MATCHED THEN INSERT (id) VALUES (i.id) |", "WHEN_MATCHED WHEN_NOT_MATCHED_BY_SOURCE RETURNING"},
		{merge + "WHEN MATCHED AND i.id = 1 THEN DELETE |", when + " RETURNING"},
		{merge + "WHEN MATCHED THEN DELETE WHEN NOT MATCHED BY SOURCE THEN DELETE WHEN NOT MATCHED THEN DO NOTHING |", "RETURNING"},
		{merge + "WHEN NOT MATCHED THEN INSERT DEFAULT |", "VALUES"},
	} {
		got := strings.Join(followLabels(t, tt.sql), ",")
		if want := strings.ReplaceAll(strings.ReplaceAll(tt.want, " ", ","), "_", " "); got != want {
			t.Errorf("%q\n got %q\nwant %q", tt.sql, got, want)
		}
	}
}

// Where a name does fit, one is still offered.
func TestCompletionColumnsWhereAnOperandStarts(t *testing.T) {
	const merge = "MERGE INTO app.items i USING orders o ON o.id = i.id "
	for _, sql := range []string{
		"SELECT | FROM orders", "SELECT DISTINCT | FROM orders", "SELECT DISTINCT ON (id) | FROM orders", "SELECT ALL | FROM orders",
		"SELECT id, | FROM orders", "SELECT id + | FROM orders", "SELECT id || | FROM orders", "SELECT ARRAY[id, | FROM orders",
		"SELECT id FROM orders WHERE |", "SELECT id FROM orders WHERE id = |", "SELECT id FROM orders WHERE id = 1 AND |",
		"SELECT id FROM orders WHERE NOT |", "SELECT id FROM orders WHERE id IN (|", "SELECT id FROM orders WHERE id IN (1, |",
		"SELECT id FROM orders WHERE id BETWEEN |", "SELECT id FROM orders WHERE id BETWEEN 1 AND |", "SELECT id FROM orders WHERE id LIKE |",
		"SELECT id FROM orders GROUP BY |", "SELECT id FROM orders GROUP BY id, |", "SELECT id FROM orders GROUP BY ROLLUP (id, |",
		"SELECT lower(|) FROM orders", "SELECT coalesce(id, |) FROM orders", "SELECT id FROM orders HAVING |",
		"UPDATE orders SET |", "UPDATE orders SET id = |", "UPDATE orders SET id = 1, |", "UPDATE orders SET id = 1 RETURNING |",
		"SELECT count(*) OVER (PARTITION BY |) FROM orders", "SELECT count(*) OVER (ORDER BY id, |) FROM orders",
		"SELECT count(*) FILTER (WHERE |) FROM orders",
		merge + "WHEN MATCHED AND |", merge + "WHEN MATCHED THEN UPDATE SET sku = |", merge + "WHEN NOT MATCHED THEN INSERT (sku) VALUES (|",
	} {
		// "||" is the operator; its second bar is no cursor.
		sql = strings.Replace(sql, "|| |", "<> |", 1)
		items, _ := complete(t, sql)
		if _, ok := hasLabel(items, "customer"); !ok {
			t.Errorf("%q: %q, want customer", sql, itemRows(items))
		}
	}
	// Columns named as the words of a frame.
	if items, _ := complete(t, "SELECT count(*) OVER (ORDER BY rows |) FROM orders"); func() bool { _, ok := hasLabel(items, "BETWEEN"); return ok }() {
		t.Errorf("a column rows: %q", itemRows(items))
	}
}

func TestCompletionMergeBefore17(t *testing.T) {
	inv := testInventory()
	inv.version = pgmo.PostgreSQL16
	for _, tt := range []struct{ sql, refused string }{
		{"WHEN NOT MATCHED |", "BY SOURCE"}, {"WHEN MATCHED THEN DELETE |", "RETURNING"},
	} {
		items, _ := completeIn(t, inv, "MERGE INTO orders o USING app.items i ON true "+tt.sql)
		if _, ok := hasLabel(items, tt.refused); ok || len(items) == 0 {
			t.Errorf("%s on 16: %q", tt.sql, itemRows(items))
		}
	}
}

// An UPDATE OF's columns are those of the table past the cursor.
func TestCompletionTriggerColumns(t *testing.T) {
	for _, tt := range []struct {
		sql  string
		want []string
	}{
		{"CREATE TRIGGER t BEFORE UPDATE OF | ON orders", []string{"customer|text", "id|integer, not null", "total|numeric"}},
		{"CREATE TRIGGER t BEFORE UPDATE OF id, | ON orders", []string{"customer|text", "total|numeric"}},
		{"CREATE TRIGGER t BEFORE UPDATE OF sk| OR DELETE ON app.items", []string{"sku|text"}},
		{"CREATE TRIGGER t BEFORE UPDATE OF |, id ON orders", []string{"customer|text", "id|integer, not null", "total|numeric"}},
		{"CREATE TRIGGER t BEFORE UPDATE OF |", nil},
	} {
		items, _ := complete(t, tt.sql)
		if got := itemRows(items); !slices.Equal(got, tt.want) {
			t.Errorf("%q: %q, want %q", tt.sql, got, tt.want)
		}
	}
}

// A zone is completed inside its quotes, which the insert replaces.
func TestCompletionTimeZoneInItsQuotes(t *testing.T) {
	inv := testInventory()
	zones := &completionNames{}
	zones.set([]completionName{{name: "America/New_York"}, {name: "Europe/Bucharest"}, {name: "UTC"}})
	inv.serverNames = completionNameSet{sqlparse.DDLTimeZone: zones}
	for _, tt := range []struct {
		sql, want   string
		from, after int
	}{
		{"SELECT now() AT TIME ZONE 'eu|", "Europe/Bucharest", 26, 0},
		{"SELECT now() AT TIME ZONE 'eu|'", "Europe/Bucharest", 26, 1},
		{"SELECT now() AT TIME ZONE 'America/new_|', 1", "America/New_York", 26, 1},
		{"SELECT now() AT TIME ZONE 'u|, id FROM orders", "UTC", 26, 0},
		{"SELECT now() AT TIME ZONE 'u| FROM orders WHERE customer = 'x'", "UTC", 26, 0},
		{"SELECT now() AT TIME ZONE 'u|\nFROM orders WHERE customer = 'x'", "UTC", 26, 0},
	} {
		items, from := completeIn(t, inv, tt.sql)
		if len(items) == 0 || items[0].Label != tt.want || items[0].Text != "'"+tt.want+"'" || from != tt.from || items[0].ReplaceAfter != tt.after {
			t.Errorf("%q: %+v from %d", tt.sql, items, from)
		}
	}
	for _, sql := range []string{"SELECT 'eu|", "SELECT now() AT TIME ZONE E'eu|", "SELECT now() AT TIME ZONE U&'eu|", "SELECT zone 'eu|'", "SELECT now() AT TIME ZONE 'UTC' 'eu|"} {
		if items, _ := completeIn(t, inv, sql); len(items) != 0 {
			t.Errorf("%q offers %q", sql, itemRows(items))
		}
	}
}

// Half-typed and scrambled statements complete to something or nothing, never
// a panic.
func TestCompletionSurvivesAnyWords(t *testing.T) {
	words := strings.Fields(`SELECT FROM WHERE GROUP ORDER BY WITH AS ( ( ( ) ) ) , , . * [ ] = 1 'x' id orders "at" at time zone
		CASE WHEN THEN ELSE END MERGE INTO USING ON MATCHED NOT AND OR BETWEEN UPDATE SET DELETE INSERT VALUES DEFAULT RETURNING old
		OVER WINDOW PARTITION rows range unbounded preceding following current row exclude no UNION ALL DISTINCT EXISTS CREATE TRIGGER
		VIEW before instead of conflict DO nothing overriding system value over filter within cast extract FOR IS NULL`)
	r := rand.New(rand.NewPCG(1, 2))
	inv := testInventory()
	inv.serverNames = completionNameSet{sqlparse.DDLTimeZone: {read: true}}
	leads := []string{"", "SELECT id", "SELECT CASE", "MERGE INTO orders USING items ON true WHEN", "MERGE WHEN THEN", "SELECT count(*) OVER (",
		"UPDATE orders SET", "INSERT INTO orders", "CREATE TRIGGER t", "SELECT id FROM orders WHERE", "UPDATE orders SET id = 1 RETURNING"}
	for i := range 60000 {
		sql := []string{leads[i%len(leads)]}
		for range 1 + r.IntN(9) {
			sql = append(sql, words[r.IntN(len(words))])
		}
		text := strings.Join(sql, " ") + " |"
		func() {
			defer func() {
				if e := recover(); e != nil {
					t.Errorf("%q: %v", text, e)
				}
			}()
			completeIn(t, inv, text)
		}()
	}
}
