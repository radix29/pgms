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

// A view's check option set to NONE resets it; an untouched page sends
// nothing.
func TestViewChanges(t *testing.T) {
	r := viewRows{
		checkOption: propsheet.Select("Check option", checkOptionLabels(), 1),
		barrier:     propsheet.Check("Security barrier", false),
		invoke:      propsheet.Check("Security invoker", true),
	}
	if c := viewChanges(r); c != (pgmo.ViewChanges{}) {
		t.Fatalf("untouched rows produced %+v", c)
	}
	r.checkOption.Edit(0)
	r.invoke.Edit(false)
	c := viewChanges(r)
	f := pgmotest.New(t)
	if err := f.Server().DatabaseRef("app").ViewRef("app", "v").Alter(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	want := []string{`ALTER VIEW app.v SET (security_invoker = 'false')`, `ALTER VIEW app.v RESET (check_option)`}
	if got := writesIn(f, "app"); !slices.Equal(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
	if !strings.EqualFold(checkOptionLabels()[2], "cascaded") {
		t.Errorf("labels %v", checkOptionLabels())
	}
}
