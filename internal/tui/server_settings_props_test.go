package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
	dbconn "github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/propsheet"
)

// answerConfigLoads answers pg_conf_load_time() on f, a second later from
// the after-th read on (1-based), and counts the reads.
func answerConfigLoads(f *pgmotest.Fake, after int32) *atomic.Int32 {
	var reads atomic.Int32
	t0 := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	f.On("pg_conf_load_time", func(pgmotest.Query) pgmotest.Result {
		loaded := t0
		if reads.Add(1) >= after {
			loaded = t0.Add(time.Second)
		}
		return pgmotest.Result{Rows: [][]any{{loaded}}}
	})
	return &reads
}

// systemWrites is what the fake was sent of ALTER SYSTEM and the reload.
func systemWrites(f *pgmotest.Fake) []string {
	var out []string
	for _, q := range f.Queries() {
		if strings.HasPrefix(q.Text, "ALTER SYSTEM") || strings.Contains(q.Text, "pg_reload_conf") {
			out = append(out, q.Text)
		}
	}
	return out
}

// testSettings are four parameters over f: an integer with a unit, a list
// string, an internal one and a bool, the first two with a line in
// postgresql.auto.conf.
func testSettings(f *pgmotest.Fake) []*settingEdit {
	srv := f.Server()
	mk := func(name, value string, typ pgmo.SettingType, ctx pgmo.SettingContext) *pgmo.Setting {
		st := srv.SettingRef(name)
		st.Value, st.Type, st.Context, st.Source = value, typ, ctx, "default"
		st.CanAlterSystem = true // as a superuser reads it
		return st
	}
	work := mk("work_mem", "4096", pgmo.SettingInteger, pgmo.ContextUser)
	work.Unit, work.Min, work.Max = "kB", "64", "2147483647"
	path := mk("search_path", `"$user", public`, pgmo.SettingString, pgmo.ContextUser)
	block := mk("block_size", "8192", pgmo.SettingInteger, pgmo.ContextInternal)
	fsync := mk("fsync", "on", pgmo.SettingBool, pgmo.ContextSighup)
	return settingEdits([]*pgmo.Setting{block, fsync, path, work},
		[]pgmo.FileSetting{
			{SourceFile: "/etc/postgresql.conf", Name: "work_mem", Value: "1MB"},
			{SourceFile: "/data/postgresql.auto.conf", Name: "work_mem", Value: "8MB"},
			{SourceFile: "/data/postgresql.auto.conf", Name: "search_path", Value: "app"},
		}, true)
}

func settingValueRow(t *testing.T, f *propsheet.Form) *propsheet.TextRow {
	t.Helper()
	for _, r := range f.Rows() {
		if tr, ok := r.(*propsheet.TextRow); ok && tr.Label() == "New value" {
			return tr
		}
	}
	t.Fatal("no New value row")
	return nil
}

func settingResetRow(t *testing.T, f *propsheet.Form) *propsheet.CheckRow {
	t.Helper()
	for _, r := range f.Rows() {
		if c, ok := r.(*propsheet.CheckRow); ok && strings.HasPrefix(c.Label(), "Reset") {
			return c
		}
	}
	t.Fatal("no Reset row")
	return nil
}

func settingFilterRow(t *testing.T, f *propsheet.Form) *propsheet.TextRow {
	t.Helper()
	for _, r := range f.Rows() {
		if tr, ok := r.(*propsheet.TextRow); ok && tr.Label() == "Filter" {
			return tr
		}
	}
	t.Fatal("no Filter row")
	return nil
}

// selectSetting moves the grid's cursor to row as the arrow keys would.
func selectSetting(f *propsheet.Form, row int) {
	g := f.Grids()[0]
	g.SetSelectedRow(row)
	g.OnSelectRow(row)
}

// An untouched page sends nothing; a changed value is ALTER SYSTEM SET (a
// list parameter one element each), a reset ALTER SYSTEM RESET, in list
// order, then one reload.
func TestSettingsFormWrites(t *testing.T) {
	f := pgmotest.New(t)
	f.On("pg_reload_conf", pgmotest.Rows([]any{true}))
	answerConfigLoads(f, 2)
	edits := testSettings(f)
	form, apply := settingsForm(f.Server(), edits, &settingsPlace{}, true, false)
	if err := apply(t.Context()); err != nil || form.Dirty() || len(systemWrites(f)) != 0 {
		t.Fatalf("untouched page: err %v, dirty %v, sent %q", err, form.Dirty(), systemWrites(f))
	}
	selectSetting(form, 3) // work_mem
	settingValueRow(t, form).Edit(" 64MB ")
	selectSetting(form, 2) // search_path: the move commits work_mem
	settingValueRow(t, form).Edit(`"$user", app`)
	selectSetting(form, 1) // fsync: commits search_path, then reset below
	selectSetting(form, 3)
	if got := settingValueRow(t, form).Value(); got != " 64MB " {
		t.Errorf("work_mem shows %q after moving away and back", got)
	}
	settingResetRow(t, form).Edit(true)
	if got := form.Grids()[0].Row(3)[2]; got != "→ (reset)" {
		t.Errorf("Change column shows %q while ticking Reset", got)
	}
	// Moving on carries neither the tick nor the value to fsync.
	selectSetting(form, 1)
	form.Commit()
	if !form.Dirty() {
		t.Fatal("page not dirty")
	}
	if err := form.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := apply(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := []string{
		`ALTER SYSTEM SET search_path = '$user', 'app'`,
		`ALTER SYSTEM RESET work_mem`,
		`SELECT pg_catalog.pg_reload_conf()`,
	}
	if got := systemWrites(f); !slices.Equal(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
	form.Revert()
	if form.Dirty() {
		t.Error("dirty after Revert")
	}
}

// A write the server refuses after another landed still reloads, so the one
// that landed is in effect; one refused first reloads nothing.
func TestSettingsApplyFailureReloadsWhatLanded(t *testing.T) {
	for _, tc := range []struct {
		fail string
		want []string
	}{
		{"SET work_mem", []string{`ALTER SYSTEM SET search_path = 'app'`, `ALTER SYSTEM SET work_mem = '1TB'`, `SELECT pg_catalog.pg_reload_conf()`}},
		{"SET search_path", []string{`ALTER SYSTEM SET search_path = 'app'`}},
	} {
		f := pgmotest.New(t)
		f.On("pg_reload_conf", pgmotest.Rows([]any{true}))
		answerConfigLoads(f, 2)
		f.OnExec(tc.fail, pgmotest.Fail(errors.New("refused")))
		edits := testSettings(f)
		edits[2].cur = "app"
		edits[3].cur = " 1TB " // trimmed: not a string parameter
		if err := applySettings(t.Context(), f.Server(), edits, true); err == nil || !strings.Contains(err.Error(), "refused") {
			t.Errorf("%s: err %v, want the refusal", tc.fail, err)
		}
		if got := systemWrites(f); !slices.Equal(got, tc.want) {
			t.Errorf("%s: sent %q, want %q", tc.fail, got, tc.want)
		}
	}
}

// An internal parameter is shown, not edited; Reset is offered only for a
// parameter postgresql.auto.conf sets, when the files are readable.
func TestSettingsFormEditability(t *testing.T) {
	f := pgmotest.New(t)
	form, _ := settingsForm(f.Server(), testSettings(f), &settingsPlace{}, true, false)
	value, reset := settingValueRow(t, form), settingResetRow(t, form)
	for _, tc := range []struct {
		row              int
		valueRO, resetRO bool
		what             string
	}{
		{0, true, true, "block_size (internal)"},
		{1, false, true, "fsync (no auto.conf line)"},
		{3, false, false, "work_mem (in auto.conf)"},
	} {
		selectSetting(form, tc.row)
		if value.ReadOnly() != tc.valueRO || reset.ReadOnly() != tc.resetRO {
			t.Errorf("%s: value read-only %v, reset read-only %v; want %v, %v",
				tc.what, value.ReadOnly(), reset.ReadOnly(), tc.valueRO, tc.resetRO)
		}
	}
	reset.Edit(true)
	if !value.ReadOnly() {
		t.Error("value still editable with Reset ticked")
	}

	unknown := testSettings(f)
	for _, e := range unknown {
		e.autoKnown, e.inAuto = false, false
	}
	form, _ = settingsForm(f.Server(), unknown, &settingsPlace{name: "fsync"}, true, false)
	if settingResetRow(t, form).ReadOnly() {
		t.Error("Reset refused while the files could not be read")
	}
}

// A parameter the role may not ALTER SYSTEM (has_parameter_privilege false)
// is shown, not edited, while one granted to it stays editable; with none
// granted the page says so.
func TestSettingsFormWithoutAlterSystem(t *testing.T) {
	f := pgmotest.New(t)
	edits := testSettings(f)
	edits[3].st.CanAlterSystem = false // work_mem
	form, _ := settingsForm(f.Server(), edits, &settingsPlace{}, true, false)
	value, reset := settingValueRow(t, form), settingResetRow(t, form)
	selectSetting(form, 3)
	if !value.ReadOnly() || !reset.ReadOnly() {
		t.Errorf("work_mem not granted: value read-only %v, reset read-only %v; want both", value.ReadOnly(), reset.ReadOnly())
	}
	selectSetting(form, 1)
	if value.ReadOnly() {
		t.Error("fsync granted: value read-only")
	}
	if formHasNote(form, "ALTER SYSTEM none") {
		t.Error("the none-granted note shown while one is granted")
	}

	for _, e := range edits {
		e.st.CanAlterSystem = false
	}
	form, _ = settingsForm(f.Server(), edits, &settingsPlace{}, true, false)
	if !formHasNote(form, "ALTER SYSTEM none") {
		t.Error("no note with no parameter granted")
	}
}

// The sheet opened from a setting's node selects it; a filter matching
// nothing leaves no parameter to edit, so typing there changes nothing; a
// reload keeps the filter and the selection.
func TestSettingsFormFocusAndFilter(t *testing.T) {
	f := pgmotest.New(t)
	edits := testSettings(f)
	place := &settingsPlace{name: "Search_Path"}
	form, _ := settingsForm(f.Server(), edits, place, true, false)
	if got := form.Grids()[0].SelectedRow(); got != 2 {
		t.Errorf("focus selected row %d, want search_path's 2", got)
	}
	// Laid out with room for two rows, the grid shows search_path's.
	g := form.Grids()[0]
	g.SetBounds(0, 0, 80, 5)
	if top := g.ScrollRow(); 2 < top || 2 >= top+2 {
		t.Errorf("laid out scrolled to row %d: search_path's 2 not in view", top)
	}
	if got := settingValueRow(t, form).Value(); got != `"$user", public` {
		t.Errorf("value shows %q, want search_path's", got)
	}
	// A value typed before filtering is kept for its own parameter.
	settingValueRow(t, form).Edit("app")
	settingFilterRow(t, form).Edit("no such parameter")
	if edits[2].cur != "app" {
		t.Errorf("search_path's typed value lost to the filter: %q", edits[2].cur)
	}
	value := settingValueRow(t, form)
	if !value.ReadOnly() || value.Value() != "" {
		t.Errorf("empty filter left value %q editable %v", value.Value(), !value.ReadOnly())
	}
	form.Commit()
	for _, e := range edits {
		if e.changed() && e != edits[2] {
			t.Errorf("%s changed by an empty filter", e.st.Name)
		}
	}
	settingFilterRow(t, form).Edit("work")
	if got := settingValueRow(t, form).Value(); got != "4096" {
		t.Errorf("filter on work shows %q, want work_mem's", got)
	}

	// A reload (Apply, F5) builds the page again where it was.
	form, _ = settingsForm(f.Server(), testSettings(f), place, true, false)
	if got := settingFilterRow(t, form).Value(); got != "work" {
		t.Errorf("reloaded filter %q, want work", got)
	}
	if got := form.Grids()[0].Row(0)[0]; got != "work_mem" || form.Grids()[0].Row(1) != nil {
		t.Errorf("reloaded grid starts %q, want work_mem alone", got)
	}
	if got := settingValueRow(t, form).Value(); got != "4096" {
		t.Errorf("reloaded value %q, want work_mem's", got)
	}
	settingFilterRow(t, form).Edit("")
	selectSetting(form, 1)
	form, _ = settingsForm(f.Server(), testSettings(f), place, true, false)
	if got := form.Grids()[0].SelectedRow(); got != 1 {
		t.Errorf("reloaded selection row %d, want fsync's 1", got)
	}
}

// A bool's word and a plain number's range are checked before anything is
// sent; a number with a unit, an enum and a string are the server's to judge.
func TestValidateSettingValue(t *testing.T) {
	f := pgmotest.New(t)
	edits := testSettings(f)
	fsync, path, work := edits[1].st, edits[2].st, edits[3].st
	enum := f.Server().SettingRef("synchronous_commit")
	enum.Type, enum.EnumValues = pgmo.SettingEnum, []string{"local", "on", "off"}
	for _, tc := range []struct {
		st *pgmo.Setting
		v  string
		ok bool
	}{
		{fsync, "of", true}, {fsync, "TRUE", true}, {fsync, "y", true}, {fsync, "0", true},
		{fsync, "o", false}, {fsync, "maybe", false}, {fsync, "", false},
		{work, "64", true}, {work, "63", false}, {work, "64MB", true}, {work, " ", false},
		{path, "", true},
		{enum, "true", true},
	} {
		if err := validateSettingValue(tc.st, tc.v); (err == nil) != tc.ok {
			t.Errorf("%s = %q: err %v, want ok %v", tc.st.Name, tc.v, err, tc.ok)
		}
	}
	form, _ := settingsForm(f.Server(), edits, &settingsPlace{name: "fsync"}, true, false)
	settingValueRow(t, form).Edit("maybe")
	if err := form.Validate(); err == nil {
		t.Error("an invalid bool passed the page's validation")
	}
}

// The Configuration Files page lists pg_file_settings' lines, and says so
// rather than failing when the role may not read them.
func TestConfigFilesPage(t *testing.T) {
	form := configFilesForm([]pgmo.FileSetting{{SourceFile: "/data/postgresql.auto.conf", SourceLine: 3, Name: "wal_level",
		Value: "logical", Error: "setting could not be applied"}})
	if got := form.Grids()[0].Row(0); len(got) != len(configFileColumns) || got[1] != "3" || got[2] != "wal_level" || got[4] != "False" {
		t.Errorf("row %q", got)
	}
}

// Apply's reload waits until a session reports the configuration loaded
// later than before it, so the page's re-read sees the new values.
func TestApplySettingsWaitsForTheReload(t *testing.T) {
	f := pgmotest.New(t)
	f.On("pg_reload_conf", pgmotest.Rows([]any{true}))
	reads := answerConfigLoads(f, 4)
	edits := testSettings(f)
	edits[3].cur = "8MB"
	if err := applySettings(t.Context(), f.Server(), edits, true); err != nil {
		t.Fatal(err)
	}
	if got := reads.Load(); got != 4 {
		t.Errorf("%d reads of the load time, want 4: before, then until it moved", got)
	}
}

// A parameter pending a restart starts New value at what the files now give
// it, so typing the running value back is a change — the write and reload
// that clear the pending restart; one not pending starts at its value, a
// differently spelt file line notwithstanding.
func TestSettingEditsPendingRestartBaseline(t *testing.T) {
	f := pgmotest.New(t)
	srv := f.Server()
	pending := srv.SettingRef("max_prepared_transactions")
	pending.Value, pending.Type, pending.PendingRestart = "0", pgmo.SettingInteger, true
	steady := srv.SettingRef("work_mem")
	steady.Value, steady.Type = "8192", pgmo.SettingInteger
	files := []pgmo.FileSetting{
		{SourceFile: "/etc/postgresql.conf", Name: "max_prepared_transactions", Value: "2"},
		{SourceFile: "/data/postgresql.auto.conf", Name: "max_prepared_transactions", Value: "5"},
		{SourceFile: "/data/postgresql.auto.conf", Name: "work_mem", Value: "8MB"},
	}
	edits := settingEdits([]*pgmo.Setting{pending, steady}, files, true)
	if e := edits[0]; e.cur != "5" || e.changed() {
		t.Errorf("pending: New value %q (changed %v), want the file's 5, unchanged", e.cur, e.changed())
	}
	edits[0].cur = "0"
	if !edits[0].changed() || edits[0].change() != "→ 0" {
		t.Errorf("typing the running value back: changed %v, Change %q", edits[0].changed(), edits[0].change())
	}
	if e := edits[1]; e.cur != "8192" || e.changed() {
		t.Errorf("steady: New value %q (changed %v), want its value 8192, unchanged", e.cur, e.changed())
	}
	if e := settingEdits([]*pgmo.Setting{pending}, nil, false)[0]; e.cur != "0" || e.autoKnown {
		t.Errorf("files unreadable: New value %q, autoKnown %v", e.cur, e.autoKnown)
	}
}

// A role that may not read pg_file_settings still gets both pages: Settings
// with the auto.conf rows unknown (Reset left to the server), Configuration
// Files saying why it is empty.
func TestSettingsPagesWithoutFileSettings(t *testing.T) {
	f := pgmotest.New(t)
	f.On("pg_file_settings", pgmotest.Fail(&pgconn.PgError{Code: "42501", Message: "permission denied for view pg_file_settings"}))
	f.On("FROM pg_catalog.pg_settings s", pgmotest.Rows([]any{"work_mem", "4096", "kB", "Resource Usage / Memory", "d", "",
		"user", "integer", "default", "64", "2147483647", []string{}, "4096", "4096", "", int64(0), false, true}))
	f.On("has_function_privilege('pg_catalog.pg_reload_conf()'", pgmotest.Rows([]any{false}))
	sc := &dbconn.ServerConn{Server: f.Server()}
	form, _, err := pageSettings(sc, "").load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if settingResetRow(t, form).ReadOnly() || settingValueRow(t, form).Value() != "4096" {
		t.Error("Settings without the files: Reset refused, or work_mem not shown")
	}
	if !formHasNote(form, "may not reload") {
		t.Error("no note that the role may not reload")
	}
	form, apply, err := pageConfigFiles(sc).load(t.Context())
	if err != nil || apply != nil || len(form.Grids()) != 0 {
		t.Errorf("Configuration Files: err %v, apply %v, %d grids; want the note alone", err, apply != nil, len(form.Grids()))
	}
}

// Without the right to reload, Apply writes, sends no reload and notes that
// the change waits; a refused write says the earlier ones landed. The page says
// so beforehand, unless it is read-only as a whole.
func TestSettingsWithoutReload(t *testing.T) {
	f := pgmotest.New(t)
	edits := testSettings(f)
	form, apply := settingsForm(f.Server(), edits, &settingsPlace{}, false, false)
	if !formHasNote(form, "may not reload") || formHasNote(form, "and reloads the configuration") {
		t.Error("the page does not say that Apply will not reload")
	}
	if can, _ := settingsForm(f.Server(), testSettings(f), &settingsPlace{}, true, false); formHasNote(can, "may not reload") {
		t.Error("the note shown to a role that may reload")
	}
	edits[3].cur = "8MB"
	notes := &applyNotes{}
	if err := apply(context.WithValue(t.Context(), applyNotesKey{}, notes)); err != nil {
		t.Fatal(err)
	}
	if got := systemWrites(f); !slices.Equal(got, []string{`ALTER SYSTEM SET work_mem = '8MB'`}) {
		t.Errorf("sent %q, want the write alone", got)
	}
	if notes.text() != settingsWaitNote {
		t.Errorf("noted %q, want %q", notes.text(), settingsWaitNote)
	}

	f = pgmotest.New(t)
	f.OnExec("SET work_mem", pgmotest.Fail(errors.New("refused")))
	edits = testSettings(f)
	edits[2].cur, edits[3].cur = "app", "8MB"
	err := applySettings(t.Context(), f.Server(), edits, false)
	if err == nil || !strings.Contains(err.Error(), "refused") || !strings.Contains(err.Error(), "were written") {
		t.Errorf("half way: %v, want the refusal and what landed", err)
	}

	for _, e := range edits {
		e.st.CanAlterSystem = false
	}
	if form, _ = settingsForm(f.Server(), edits, &settingsPlace{}, false, false); formHasNote(form, "may not reload") {
		t.Error("the reload note shown on a read-only page")
	}
}

// A reload that fails for another reason is an error saying the write landed.
func TestSettingsReloadFailureSaysWhatLanded(t *testing.T) {
	f := pgmotest.New(t)
	f.On("pg_reload_conf", pgmotest.Fail(errors.New("lost")))
	answerConfigLoads(f, 2)
	edits := testSettings(f)
	edits[3].cur = "8MB"
	err := applySettings(t.Context(), f.Server(), edits, true)
	if err == nil || !strings.Contains(err.Error(), "were written") || !strings.Contains(err.Error(), "lost") {
		t.Errorf("err %v, want the failure and that the write landed", err)
	}
}
