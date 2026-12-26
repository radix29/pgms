package query

import (
	"slices"
	"strings"
	"testing"
)

func TestIndexDefinitions(t *testing.T) {
	got, err := IndexDefinitions("CREATE INDEX ON t (a);\n-- another\ncreate unique index on t (b) where c = ';' ;\n")
	if want := []string{"CREATE INDEX ON t (a)", "create unique index on t (b) where c = ';'"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q, %v", got, err)
	}
	if got, err := IndexDefinitions(" \n-- nothing\n"); got != nil || err != nil {
		t.Errorf("blank: %q, %v", got, err)
	}
	for _, bad := range []string{"DROP TABLE t", "CREATE INDEX ON t (a); SELECT 1", "CREATE TABLE i (a int)", `\d t`} {
		if got, err := IndexDefinitions(bad); err == nil || !strings.HasPrefix(err.Error(), "not a CREATE INDEX statement: ") {
			t.Errorf("%q: %q, %v", bad, got, err)
		}
	}
}

func TestIndexNames(t *testing.T) {
	got, err := IndexNames(` Orders_PKey, sales."Q1", "a,b" , `)
	if want := []string{"orders_pkey", `sales."Q1"`, `"a,b"`}; err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q, %v", got, err)
	}
	if got, err := IndexNames("  "); got != nil || err != nil {
		t.Errorf("blank: %q, %v", got, err)
	}
	for _, bad := range []string{`"a`, "a.b.c", "a..b", `"a"b`} {
		if got, err := IndexNames(bad); err == nil {
			t.Errorf("%q: %q", bad, got)
		}
	}
}
