package sqltext

import "testing"

func TestIsCreateIndex(t *testing.T) {
	for text, want := range map[string]bool{
		"CREATE INDEX ON t (a)":                      true,
		"/* c */ create unique index i on t (a)":     true,
		"CREATE INDEX CONCURRENTLY i ON t (a)":       true,
		"CREATE TABLE index (a int)":                 false,
		"DROP INDEX i":                               false,
		"ALTER INDEX i RENAME TO j":                  false,
		`CREATE "INDEX" ON t (a)`:                    false,
		"SELECT 1":                                   false,
		"":                                           false,
		"CREATE":                                     false,
		"EXPLAIN SELECT 'CREATE INDEX ON t (a)'":     false,
		"CREATE -- INDEX\nVIEW v AS SELECT 1 AS idx": false,
	} {
		if got := IsCreateIndex(text); got != want {
			t.Errorf("IsCreateIndex(%q) = %v", text, got)
		}
	}
}

func TestSetConcurrently(t *testing.T) {
	for _, c := range []struct{ text, on, off string }{
		{"CREATE INDEX ON t (a)", "CREATE INDEX CONCURRENTLY ON t (a)", "CREATE INDEX ON t (a)"},
		{"create unique index concurrently i on t (a)", "create unique index concurrently i on t (a)", "create unique index i on t (a)"},
		{"CREATE INDEX /* x */ \"concurrently\" ON t (é)", "CREATE INDEX CONCURRENTLY /* x */ \"concurrently\" ON t (é)", "CREATE INDEX /* x */ \"concurrently\" ON t (é)"},
		{"CREATE INDEX", "CREATE INDEX CONCURRENTLY", "CREATE INDEX"},
		{"SELECT 1", "SELECT 1", "SELECT 1"},
	} {
		if got := SetConcurrently(c.text, true); got != c.on {
			t.Errorf("on: %q, want %q", got, c.on)
		}
		if got := SetConcurrently(c.text, false); got != c.off {
			t.Errorf("off: %q, want %q", got, c.off)
		}
	}
}

func TestIndexTarget(t *testing.T) {
	for text, want := range map[string]string{
		`create index "ON" on /* x */ s.t using hash (a) where b`: "/* x */ s.t using hash (a) where b",
		"CREATE INDEX i": "CREATE INDEX i",
	} {
		if got := IndexTarget(text); got != want {
			t.Errorf("%q: %q", text, got)
		}
	}
}
