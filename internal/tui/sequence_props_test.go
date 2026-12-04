package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/radix29/tuikit/propsheet"
)

// seqRows builds the General page's editable rows as the loader does, over a
// bigint sequence 1..max, cache 1, no cycle.
func seqRows() sequenceRows {
	var r sequenceRows
	r.dataType = propsheet.Select("Data type", sequenceTypes, 2)
	num := func(label, v string, blank, nonZero bool) *propsheet.TextRow {
		row := propsheet.Text(label, v, 22)
		sequenceValue(row, blank, nonZero, r.dataType.Value)
		return row
	}
	r.start = num("Start value", "1", false, false)
	r.increment = num("Increment by", "1", false, true)
	r.minValue = num("Minimum value", "1", false, false)
	r.maxValue = num("Maximum value", "9223372036854775807", false, false)
	r.cache = propsheet.Int("Cache", 1, 1, 1<<62, "values")
	r.cycle = propsheet.Check("Cycle", false)
	r.restart = num("Restart with", "", true, false)
	followTypeBounds(&r)
	return r
}

// Rows left as loaded send nothing; edited ones send exactly their clause.
func TestSequenceChangesFromOnlyEdited(t *testing.T) {
	r := seqRows()
	ch, err := sequenceChangesFrom(r)
	if err != nil || ch.DataType != "" || ch.Increment != nil || ch.Start != nil || ch.MinValue != nil ||
		ch.MaxValue != nil || ch.Cache != nil || ch.Cycle != nil || ch.Restart != nil {
		t.Fatalf("untouched rows produced %+v, %v", ch, err)
	}
	r.increment.Edit("-2")
	r.restart.Edit(" 100 ")
	r.cycle.Edit(true)
	ch, err = sequenceChangesFrom(r)
	if err != nil || ch.Increment == nil || *ch.Increment != -2 || ch.Restart == nil || *ch.Restart != 100 ||
		ch.Cycle == nil || !*ch.Cycle || ch.Start != nil {
		t.Errorf("changes %+v, %v", ch, err)
	}
}

// A data type change moves a bound sitting on the old type's limit to the
// new type's, as the server does; a bound set to anything else stays.
func TestSequenceBoundsFollowTheType(t *testing.T) {
	r := seqRows()
	selectType(r, "integer")
	if r.maxValue.Value() != "2147483647" || r.minValue.Value() != "1" {
		t.Errorf("bounds %s..%s, want 1..2147483647", r.minValue.Value(), r.maxValue.Value())
	}
	ch, err := sequenceChangesFrom(r)
	if err != nil || ch.DataType != "integer" || ch.MaxValue == nil || *ch.MaxValue != 2147483647 || ch.MinValue != nil {
		t.Errorf("changes %+v, %v", ch, err)
	}
	r.maxValue.Edit("500")
	selectType(r, "smallint")
	if r.maxValue.Value() != "500" {
		t.Errorf("a set maximum moved to %s", r.maxValue.Value())
	}
}

// selectType picks dt in the Data type row the way a user does, so its
// OnChange fires.
func selectType(r sequenceRows, dt string) {
	for i, v := range sequenceTypes {
		if v == dt {
			r.dataType.Edit(i)
		}
	}
}

// Values are whole numbers within the selected type; Increment is not zero;
// Restart may be blank.
func TestSequenceValueValidation(t *testing.T) {
	r := seqRows()
	for _, tc := range []struct {
		row  *propsheet.TextRow
		v    string
		want string // "" valid, else a fragment of the error
	}{
		{r.maxValue, "9223372036854775808", "from -9223372036854775808 to 9223372036854775807"},
		{r.start, "1.5", "whole number"},
		{r.increment, "0", "cannot be zero"},
		{r.restart, "", ""},
		{r.restart, "x", "whole number"},
		{r.minValue, "-5", ""},
	} {
		tc.row.Edit(tc.v)
		err := tc.row.Validate()
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s %q: %v", tc.row.Label(), tc.v, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s %q: %v, want %q", tc.row.Label(), tc.v, err, tc.want)
		}
	}
	selectType(r, "smallint")
	r.start.Edit("40000")
	if err := r.start.Validate(); err == nil || !strings.Contains(err.Error(), "smallint") {
		t.Errorf("40000 as smallint: %v", err)
	}
}

// The Comment page writes only when edited, "" as is (removal).
func TestCommentFormAppliesOnlyAnEdit(t *testing.T) {
	var got []string
	f, apply := commentForm("old", func(_ context.Context, text string) error {
		got = append(got, text)
		return nil
	})
	if err := apply(t.Context()); err != nil || len(got) != 0 || f.Dirty() {
		t.Fatalf("untouched comment wrote %q", got)
	}
	f.Rows()[0].(*propsheet.EditorRow).Edit("")
	if err := apply(t.Context()); err != nil || len(got) != 1 || got[0] != "" {
		t.Errorf("cleared comment wrote %q", got)
	}
}
