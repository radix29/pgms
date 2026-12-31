package tui

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
	dbconn "github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/propsheet"
)

// The selected-record readouts and filtered lists of the Properties pages,
// bound by tuikit (StaticBlock.BindGrid, FilterGrid; gossms 8ed17f1).

// staticValue is the text of f's Static row label.
func staticValue(t *testing.T, f *propsheet.Form, label string) string {
	t.Helper()
	for _, r := range f.Rows() {
		if s, ok := r.(*propsheet.StaticRow); ok && s.Label() == label {
			return s.Value()
		}
	}
	t.Fatalf("no %s row", label)
	return ""
}

// checkReadout moves f's first grid to its second row and then to no
// selection, checking label's value at each.
func checkReadout(t *testing.T, f *propsheet.Form, label, first, second string) {
	t.Helper()
	if got := staticValue(t, f, label); got != first {
		t.Errorf("%s shows %q first, want %q", label, got, first)
	}
	g := f.Grids()[0]
	g.SetSelectedRow(1)
	g.OnSelectRow(1)
	if got := staticValue(t, f, label); got != second {
		t.Errorf("%s shows %q on the second row, want %q", label, got, second)
	}
	g.OnSelectRow(-1)
	if got := staticValue(t, f, label); got != "" {
		t.Errorf("%s keeps %q with nothing selected", label, got)
	}
}

func TestRelationReadoutsFollowTheSelectionAndClear(t *testing.T) {
	checkReadout(t, relationColumnsForm([]*pgmo.Column{{Name: "id", Type: "integer"}, {Name: "b", Type: "text"}}, true),
		"Data type", "integer", "text")
	checkReadout(t, constraintsForm([]*pgmo.Constraint{
		{Name: "pk", Kind: pgmo.ConstraintPrimaryKey, Columns: []string{"id"}},
		{Name: "u", Kind: pgmo.ConstraintUnique, Columns: []string{"A b", "c"}},
	}), "Columns", "id", `"A b", c`)
	// A table with none of either starts blank.
	if got := staticValue(t, constraintsForm(nil), "Name"); got != "" {
		t.Errorf("no constraints: Name shows %q", got)
	}
}

func TestCronHistoryReadoutFollowsTheSelection(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 9, 0, 0, 0, time.Local)
	types := []uint32{pgtype.Int8OID, pgtype.Int8OID, pgtype.TextOID, pgtype.Int4OID, pgtype.TextOID, pgtype.TextOID,
		pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TimestamptzOID, pgtype.TimestamptzOID}
	f := pgmotest.New(t)
	f.Database("crondb").On("FROM cron.job_run_details d", func(pgmotest.Query) pgmotest.Result {
		return pgmotest.Result{Types: types, Rows: [][]any{
			{int64(42), int64(3), "nightly", int32(777), "app", "alice", "VACUUM", "failed", "ERROR: boom", t0, t0.Add(1500 * time.Millisecond)},
			{int64(41), int64(3), "nightly", int32(776), "app2", "bob", "SELECT\n1", "succeeded", "1 row", t0, t0.Add(time.Second)},
		}}
	})
	d := newTestApp().propDialog()
	form, _, err := pageCronJobHistory(d, &dbconn.ServerConn{Server: f.Server()}, "crondb", 3).load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for label, want := range map[string]string{"Run ID": "42", "Status": "failed", "Start": formatTime(t0),
		"End": formatTime(t0.Add(1500 * time.Millisecond)), "Duration": cronRunDuration(t0, t0.Add(1500*time.Millisecond)),
		"Process ID": "777", "Database": "app", "User": "alice", "Command": "VACUUM"} {
		if got := staticValue(t, form, label); got != want {
			t.Errorf("%s shows %q, want %q", label, got, want)
		}
	}
	checkReadout(t, form, "Message", "ERROR: boom", "1 row")
}

func TestPublicationTablesReadoutFollowsTheSelection(t *testing.T) {
	f := pgmotest.New(t)
	db := f.Database("app")
	db.On("FROM pg_catalog.pg_publication_rel pr", func(pgmotest.Query) pgmotest.Result {
		return pgmotest.Result{Types: []uint32{pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextArrayOID, pgtype.TextOID},
			Rows: [][]any{{uint32(1), "s", "a", nil, ""}, {uint32(2), "s", "b", []string{"id", "qty"}, "(qty > 0)"}}}
	})
	db.On("pg_publication_namespace", pgmotest.Rows())
	form, _, err := pagePublicationTables(&dbconn.ServerConn{Server: f.Server()}, func(context.Context) (*pgmo.Publication, error) {
		p := f.Server().DatabaseRef("app").PublicationRef("p")
		p.AllTables = true
		return p, nil
	}, "app", "p").load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got := staticValue(t, form, "Row filter"); got != "(none)" {
		t.Errorf("an unfiltered table's filter shows %q", got)
	}
	checkReadout(t, form, "Columns", "(all)", "id, qty")
}

// Filtering the grantees shows the first match's privileges; one that matches
// nobody leaves no cell to cycle; an edit made before survives being hidden,
// and the State column stays under the cursor from one grantee to the next.
func TestPrivilegesFilterRepointsThePrivileges(t *testing.T) {
	var sent []pgmo.PrivilegeChange
	form, apply := buildPrivilegesForm([]*pgmo.Role{{Name: "alice"}, {Name: "bob"}}, schemaPrivs, nil, false,
		func(_ context.Context, c pgmo.PrivilegeChange) error { sent = append(sent, c); return nil })
	grantees, privs := form.Grids()[0], form.Grids()[1]
	var filter *propsheet.TextRow
	for _, r := range form.Rows() {
		if tr, ok := r.(*propsheet.TextRow); ok {
			filter = tr
		}
	}

	privs.SetSelectedCell(1, 1)
	filter.Edit("bob")
	if got := grantees.Row(0); got == nil || got[0] != "bob" || grantees.Row(1) != nil {
		t.Fatalf("filtered list starts %q, want bob alone", got)
	}
	if row, col := privs.SelectedCell(); row != 0 || col != 1 {
		t.Errorf("privileges cursor at %d,%d, want 0,1", row, col)
	}
	privs.OnActivateCell(0, 1) // bob: USAGE
	if got := grantees.Row(0)[2]; got != "USAGE" {
		t.Errorf("bob's summary %q after the toggle", got)
	}

	filter.Edit("nobody")
	if privs.Row(0) != nil {
		t.Errorf("privileges still list %q with no grantee", privs.Row(0))
	}
	privs.OnActivateCell(0, 1)
	filter.Edit("alice")
	if got := privs.Row(0); got == nil || got[1] != "(none)" {
		t.Errorf("alice's USAGE row %q", got)
	}
	if !form.Dirty() {
		t.Error("hiding bob dropped the edit")
	}
	if err := apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || !slices.Equal(sent[0].Grantees, []string{"bob"}) {
		t.Errorf("sent %+v, want bob's grant alone", sent)
	}
	filter.Edit("bob")
	form.Revert()
	if got := privs.Row(0); form.Dirty() || got[1] != "(none)" || grantees.Row(0)[2] != "" {
		t.Errorf("after Revert: dirty %v, USAGE %q, summary %q", form.Dirty(), got, grantees.Row(0)[2])
	}
}

// Revert puts the shown setting's editors back as well as the grid.
func TestSettingsFormRevertRestoresTheEditors(t *testing.T) {
	f := pgmotest.New(t)
	form, _ := settingsForm(f.Server(), testSettings(f), &settingsPlace{name: "work_mem"}, true, false)
	settingValueRow(t, form).Edit("64MB")
	selectSetting(form, 1)
	selectSetting(form, 3) // back: 64MB is now the row's own baseline
	settingResetRow(t, form).Edit(true)
	form.Revert()
	value, reset := settingValueRow(t, form), settingResetRow(t, form)
	if value.Value() != "4096" || reset.Checked() || value.ReadOnly() || form.Dirty() {
		t.Errorf("after Revert: value %q (read-only %v), reset %v, dirty %v", value.Value(), value.ReadOnly(), reset.Checked(), form.Dirty())
	}
	if got := form.Grids()[0].Row(3)[2]; got != "" {
		t.Errorf("Change column keeps %q", got)
	}
}
