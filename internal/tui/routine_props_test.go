package tui

import (
	"errors"
	"slices"
	"testing"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
	"github.com/radix29/pgms/internal/tui/gate"
	"github.com/radix29/tuikit/propsheet"
)

// optionRows builds a function's Options rows as the page does, over a
// VOLATILE, PARALLEL UNSAFE, cost 100 function; rows when it returns a set.
func optionRows(set bool) functionOptionRows {
	var r functionOptionRows
	r.volatility, r.volatilities = enumSelect("Volatility", volatilities, pgmo.VolatilityVolatile)
	r.parallel, r.parallels = enumSelect("Parallel", parallelSafeties, pgmo.ParallelUnsafe)
	r.strict = propsheet.Check("Strict", false)
	r.definer = propsheet.Check("Security definer", false)
	r.leak = propsheet.Check("Leakproof", false)
	r.cost = propsheet.Text("Cost", "100", 16)
	positiveNumber(r.cost)
	if set {
		r.rows = propsheet.Text("Rows", "1000", 16)
		positiveNumber(r.rows)
	}
	return r
}

// Rows left as loaded send nothing; edited ones send exactly their action,
// and the statement is ALTER FUNCTION on the overload's signature.
func TestFunctionChanges(t *testing.T) {
	r := optionRows(true)
	if c := functionChanges(r); c != (pgmo.FunctionChanges{}) {
		t.Fatalf("untouched rows produced %+v", c)
	}
	r.volatility.Edit(slices.Index(volatilities, pgmo.VolatilityStable))
	r.strict.Edit(true)
	r.rows.Edit(" 5 ")
	c := functionChanges(r)
	if c.Volatility != pgmo.VolatilityStable || c.Strict == nil || !*c.Strict || c.Rows == nil || *c.Rows != 5 ||
		c.Cost != nil || c.Parallel != "" || c.SecurityDefiner != nil {
		t.Errorf("changes %+v", c)
	}
	f := pgmotest.New(t)
	ref := f.Server().DatabaseRef("app").FunctionRef("app", "f", []string{"integer", "text"})
	if err := ref.Alter(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	want := []string{`ALTER FUNCTION app.f(integer, text) STABLE STRICT ROWS 5`}
	if got := writesIn(f, "app"); !slices.Equal(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
}

// Cost and Rows take a positive number only.
func TestPositiveNumber(t *testing.T) {
	r := optionRows(false)
	for v, ok := range map[string]bool{"0.5": true, "1e3": true, "0": false, "-1": false, "x": false, "Inf": false, "NaN": false} {
		r.cost.Edit(v)
		if err := r.cost.Validate(); (err == nil) != ok {
			t.Errorf("cost %q: %v", v, err)
		}
	}
	if r.rows != nil {
		t.Error("a function returning no set has a Rows row")
	}
}

// A value pgMS does not know is listed, selected, and never written unedited.
func TestEnumSelectKeepsAnUnknownValue(t *testing.T) {
	row, vals := enumSelect("Volatility", volatilities, pgmo.Volatility("z"))
	if len(vals) != len(volatilities)+1 || vals[row.Selected()] != "z" || row.Dirty() {
		t.Errorf("values %v, selected %d", vals, row.Selected())
	}
}

// A node's Args picks the overload whose argument types it names.
func TestRoutineKeyMatches(t *testing.T) {
	k := routineKey{schema: "app", name: "f", args: "integer, app.\"Odd T\"[]"}
	if !k.matches(&pgmo.RoutineIdentity{ArgumentTypeNames: []string{"integer", `app."Odd T"[]`}}) {
		t.Error("the named overload did not match")
	}
	if k.matches(&pgmo.RoutineIdentity{ArgumentTypeNames: []string{"integer"}}) {
		t.Error("another overload matched")
	}
	if (routineKey{}).matches(&pgmo.RoutineIdentity{ArgumentTypeNames: []string{"integer"}}) ||
		!(routineKey{}).matches(&pgmo.RoutineIdentity{}) {
		t.Error("no arguments")
	}
	if got := k.signature(); got != `app.f(integer, app."Odd T"[])` {
		t.Errorf("signature %q", got)
	}
	one := &pgmo.Function{RoutineIdentity: pgmo.RoutineIdentity{ArgumentTypeNames: []string{"integer"}}}
	two := &pgmo.Function{RoutineIdentity: pgmo.RoutineIdentity{ArgumentTypeNames: []string{"integer", `app."Odd T"[]`}}}
	id := func(f *pgmo.Function) *pgmo.RoutineIdentity { return &f.RoutineIdentity }
	if got, err := pickOverload(k, []*pgmo.Function{one, two}, id, nil); err != nil || got != two {
		t.Errorf("picked %v, %v; want the second overload", got, err)
	}
	if _, err := pickOverload(k, []*pgmo.Function{one}, id, nil); !errors.Is(err, pgmo.ErrNotFound) {
		t.Errorf("no matching overload: %v", err)
	}
}

// A routine's Parameters page splits a list value, as a role's does.
func TestRoutineParametersFormSplitsLists(t *testing.T) {
	f := pgmotest.New(t)
	ref := f.Server().DatabaseRef("app").FunctionRef("app", "f", nil)
	form, apply := routineParametersForm([]pgmo.ParameterSetting{{Name: "search_path", Value: "app"}}, ref.SetParameter, ref.ResetParameter)
	paramValueRow(t, form).Edit(`app, "Odd S"`)
	form.Commit()
	if err := apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := []string{`ALTER FUNCTION app.f() SET search_path = 'app', 'Odd S'`}
	if got := writesIn(f, "app"); !slices.Equal(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
}

// Leakproof is set by a superuser alone; its owner may clear it.
func TestLeakproofRow(t *testing.T) {
	f := gate.FactsOf(probedConn(t, pgmo.PostgreSQL16))
	if !leakproofRow(false, f).ReadOnly() {
		t.Error("a non-superuser may set LEAKPROOF")
	}
	if leakproofRow(true, f).ReadOnly() {
		t.Error("the owner may not clear LEAKPROOF")
	}
	if leakproofRow(false, gate.Facts{}).ReadOnly() {
		t.Error("unprobed: LEAKPROOF withheld")
	}
}
