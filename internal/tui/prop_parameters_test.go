package tui

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
	"github.com/radix29/tuikit/propsheet"
)

// Removed loaded rows reset, changed loaded rows and added ones set — in that
// order — and an untouched row writes nothing.
func TestParamWrites(t *testing.T) {
	keep := &paramEdit{name: "a", orig: "1", cur: "1"}
	changed := &paramEdit{name: "b", orig: "1", cur: "2"}
	gone := &paramEdit{name: "c", orig: "1", cur: "1"}
	gone.Removing = true
	added := &paramEdit{name: "d", cur: "x"}
	added.IsNew = true
	resets, sets := paramWrites([]*paramEdit{keep, added, changed, gone})
	if !slices.Equal(resets, []*paramEdit{gone}) || !slices.Equal(sets, []*paramEdit{changed, added}) {
		t.Errorf("resets %v, sets %v; want c reset, then b and d set", resets, sets)
	}
}

// paramValueRow is the page's Value row: the selected setting's value.
func paramValueRow(t *testing.T, f *propsheet.Form) *propsheet.TextRow {
	t.Helper()
	for _, r := range f.Rows() {
		if tr, ok := r.(*propsheet.TextRow); ok && tr.Label() == "Value" {
			return tr
		}
	}
	t.Fatal("no Value row")
	return nil
}

// The page opens on the first setting; editing its value and committing
// writes it back through set, a list value split as Values splits it, and
// nothing else.
func TestParametersFormEditsTheSelectedValue(t *testing.T) {
	type call struct {
		scope, name string
		values      []string
	}
	var sets []call
	var resets []string
	spec := paramsSpec{
		settings: map[string][]pgmo.ParameterSetting{"": {
			{Name: "search_path", Value: `"$user", public`},
			{Name: "work_mem", Value: "64MB"},
		}},
		set: func(_ context.Context, scope, name string, values ...string) error {
			sets = append(sets, call{scope, name, values})
			return nil
		},
		reset: func(_ context.Context, _, name string) error { resets = append(resets, name); return nil },
	}
	f, apply := parametersForm(spec)
	if f.Dirty() {
		t.Fatal("dirty as loaded")
	}
	v := paramValueRow(t, f)
	if v.Value() != `"$user", public` {
		t.Fatalf("Value shows %q, want the first setting's", v.Value())
	}
	v.Edit(`app, "Odd Name"`)
	f.Commit()
	if !f.Dirty() {
		t.Fatal("an edited value left the page clean")
	}
	if err := apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(sets) != 1 || sets[0].name != "search_path" || !slices.Equal(sets[0].values, []string{"app", "Odd Name"}) || resets != nil {
		t.Errorf("sets %+v, resets %v; want search_path set to its two elements alone", sets, resets)
	}
	f.Revert()
	if f.Dirty() || v.Value() != `"$user", public` {
		t.Errorf("after Revert: dirty %v, Value %q", f.Dirty(), v.Value())
	}
}

// A role's page lists its per-database defaults with a Database column, its
// own first; set and reset get each row's database.
func TestParametersFormRoleScopes(t *testing.T) {
	f := pgmotest.New(t)
	ref := f.Server().RoleRef("alice")
	spec := paramsSpec{
		settings: map[string][]pgmo.ParameterSetting{
			"app": {{Name: "work_mem", Value: "1MB"}},
			"":    {{Name: "work_mem", Value: "4MB"}},
		},
		scopes: []string{"app", "other"},
		set: func(ctx context.Context, scope, name string, values ...string) error {
			if scope == "" {
				return ref.SetParameter(ctx, name, values...)
			}
			return ref.SetDatabaseParameter(ctx, scope, name, values...)
		},
		reset: func(ctx context.Context, scope, name string) error { return nil },
	}
	edits := paramEdits(spec)
	if len(edits) != 2 || edits[0].scope != "" || edits[1].scope != "app" {
		t.Fatalf("rows %+v, want the role's own then app's", edits)
	}
	form, apply := parametersForm(spec)
	v := paramValueRow(t, form)
	v.Edit("8MB")
	form.Commit()
	if err := apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	var writes []string
	for _, q := range f.Queries() {
		if strings.HasPrefix(q.Text, "ALTER") {
			writes = append(writes, q.Text)
		}
	}
	if want := []string{`ALTER ROLE alice SET work_mem = '8MB'`}; !slices.Equal(writes, want) {
		t.Errorf("sent %q, want %q", writes, want)
	}
	if paramScopeLabel("") != paramAllDatabases || paramScopeLabel("app") != "app" {
		t.Error("scope labels")
	}
}
