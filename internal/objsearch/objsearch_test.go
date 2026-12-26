package objsearch

import (
	"testing"

	"github.com/radix29/pgmo"
)

func TestParse(t *testing.T) {
	for _, c := range []struct {
		column                  bool
		text                    string
		contains, schema, table string
		refused                 bool
	}{
		{false, "orders", "orders", "", "", false},
		{false, " app . Ord ", "Ord", "app", "", false},
		{false, "app.", "", "app", "", false},
		{false, `"a.b"."Or`, `"Or`, `"a.b"`, "", false},
		{false, `"a.b"`, `"a.b"`, "", "", false},
		{false, ".orders", "orders", "", "", false},
		{false, "db.app.orders", "", "", "", true},
		{true, "id", "id", "", "", false},
		{true, "orders.id", "id", "", "orders", false},
		{true, "app.orders.id", "id", "app", "orders", false},
		{true, "db.app.orders.id", "", "", "", true},
	} {
		contains, f, err := Parse(c.text, c.column)
		exact := func(cs []pgmo.TextCriterion) string {
			if len(cs) == 0 {
				return ""
			}
			if len(cs) != 1 || cs[0].Op != pgmo.TextEquals {
				t.Errorf("%q: criteria %+v, want one Equals", c.text, cs)
			}
			return cs[0].Value
		}
		if (err != nil) != c.refused || contains != c.contains || exact(f.Schema) != c.schema || exact(f.Name) != c.table {
			t.Errorf("column %v: %q = %q in %q.%q, %v", c.column, c.text, contains, exact(f.Schema), exact(f.Name), err)
		}
	}
}

func TestBlank(t *testing.T) {
	for text, want := range map[string]bool{"": true, " ": true, ".": true, `""`: true, `"".`: true, "app.": false, ".x": false} {
		if got := Blank(text); got != want {
			t.Errorf("Blank(%q) = %v", text, got)
		}
	}
}
