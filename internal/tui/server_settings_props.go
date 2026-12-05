package tui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/propsheet"
)

// server_settings_props.go is Server Settings (P8.5d): the server's
// configuration parameters as pg_settings shows them, each changed with ALTER
// SYSTEM SET or removed from postgresql.auto.conf with ALTER SYSTEM RESET, the
// configuration reloaded after (pg_reload_conf); and the configuration files as
// the server would read them now (pg_file_settings). gossms's counterpart is
// Server Properties' Advanced page (server_props_advanced.go), whose
// sp_configure grid is read-only and edited through per-option rows, and whose
// apply ends in RECONFIGURE as this one ends in the reload. PostgreSQL has some
// 350 parameters, so here the grid is the editor: a filter, the grid, and the
// selected parameter's details and new value below it.
//
// pg_settings is this session's view: a value its database, its role or the
// connection set shows as that, Source saying so, and ALTER SYSTEM does not
// change what this session reads for it.

// settingsPropPages are Server Settings' pages; focus is the parameter
// selected when the sheet opens ("" for the first).
func settingsPropPages(sc *db.ServerConn, focus string) []propPage {
	return []propPage{
		pageSettings(sc, focus),
		pageConfigFiles(sc),
	}
}

// settingEdit is one parameter as loaded and as the page now says.
type settingEdit struct {
	st *pgmo.Setting
	// orig is what New value starts at: st.Value, but for a parameter pending
	// a restart the value the files now give it, so that typing the running
	// value back is a change (writing it and reloading is what clears the
	// pending restart). cur is the value typed for ALTER SYSTEM SET.
	orig, cur string
	// reset asks for ALTER SYSTEM RESET instead, and wins over cur.
	reset bool
	// auto is the parameter's line in postgresql.auto.conf: its value, and
	// whether there is one; autoKnown is false when the role may not read
	// pg_file_settings.
	auto              string
	inAuto, autoKnown bool
}

func (e *settingEdit) changed() bool { return e.reset || e.cur != e.orig }

// change is the grid's Change column: what Apply will write.
func (e *settingEdit) change() string {
	switch {
	case e.reset:
		return "→ (reset)"
	case e.cur != e.orig:
		return "→ " + e.cur
	}
	return ""
}

// fixed reports a parameter this page cannot change: one set when the server
// was built or initialised, or one the connected role may not ALTER SYSTEM
// (P8.6's gate, per row: the server's own answer, has_parameter_privilege,
// read with the setting — a superuser, or a role granted ALTER SYSTEM on it).
func (e *settingEdit) fixed() bool {
	return e.st.Context == pgmo.ContextInternal || !e.st.CanAlterSystem
}

// settingColumns are the Details pane's, the pending change beside Value where
// it is seen without scrolling.
var settingColumns = []string{"Name", "Value", "Change", "Unit", "Source", "Context", "Pending Restart"}

// settingValueWidth is the Value column's width, padding included; Change
// takes about half.
const settingValueWidth = 22

func (e *settingEdit) cells() []string {
	return []string{e.st.Name, e.st.Value, e.change(), e.st.Unit, e.st.Source, string(e.st.Context), boolStr(e.st.PendingRestart)}
}

// settingContextText says what a context means for a change.
func settingContextText(c pgmo.SettingContext) string {
	switch c {
	case pgmo.ContextInternal:
		return "internal — fixed when the server was built or initialised"
	case pgmo.ContextPostmaster:
		return "postmaster — takes a server restart"
	case pgmo.ContextSighup:
		return "sighup — takes a configuration reload"
	case pgmo.ContextSuperuserBackend, pgmo.ContextBackend:
		return string(c) + " — a reload changes it for sessions started after"
	case pgmo.ContextSuperuser:
		return "superuser — a reload changes the default; a superuser's session may SET it"
	case pgmo.ContextUser:
		return "user — a reload changes the default; any session may SET it"
	}
	return string(c)
}

// settingAllowedText is the values a parameter takes.
func settingAllowedText(st *pgmo.Setting) string {
	switch st.Type {
	case pgmo.SettingBool:
		return "on, off"
	case pgmo.SettingEnum:
		return strings.Join(st.EnumValues, ", ")
	case pgmo.SettingInteger, pgmo.SettingReal:
		text := st.Min + " to " + st.Max
		if st.Unit != "" {
			text += " (" + st.Unit + ")"
		}
		return text
	}
	return "any text"
}

// settingSourceText is Source, and the line that set the value when the role
// may see it.
func settingSourceText(st *pgmo.Setting) string {
	if st.SourceFile == "" {
		return st.Source
	}
	return fmt.Sprintf("%s (%s:%d)", st.Source, st.SourceFile, st.SourceLine)
}

func (e *settingEdit) autoText() string {
	switch {
	case !e.autoKnown:
		return "(not readable: needs superuser)"
	case !e.inAuto:
		return "(none)"
	}
	return e.auto
}

// validateSettingValue checks a typed value the way the server would refuse it
// before writing anything, where that is certain: a bool's word, a plain
// number outside the range. A number with a unit ('64MB') and an enum (which
// also takes values pg_settings does not list, synchronous_commit's 'true')
// are left to the server.
func validateSettingValue(st *pgmo.Setting, v string) error {
	if st.Type == pgmo.SettingString {
		return nil
	}
	v = strings.TrimSpace(v)
	if v == "" {
		return fmt.Errorf("%s needs a value; tick Reset to remove it from postgresql.auto.conf", st.Name)
	}
	switch st.Type {
	case pgmo.SettingBool:
		if !isPgBool(v) {
			return fmt.Errorf("%s takes on or off, not %q", st.Name, v)
		}
	case pgmo.SettingInteger, pgmo.SettingReal:
		n, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return nil
		}
		lo, errLo := strconv.ParseFloat(st.Min, 64)
		hi, errHi := strconv.ParseFloat(st.Max, 64)
		if errLo == nil && errHi == nil && (n < lo || n > hi) {
			return fmt.Errorf("%s takes %s", st.Name, settingAllowedText(st))
		}
	}
	return nil
}

// isPgBool reports v a boolean the server reads (parse_bool): a prefix of
// true, false, yes or no; on; of or off; 1 or 0 — any case.
func isPgBool(v string) bool {
	l := strings.ToLower(v)
	switch {
	case l == "":
		return false
	case l == "1", l == "0":
		return true
	case len(l) >= 2 && (strings.HasPrefix("on", l) || strings.HasPrefix("off", l)):
		return true
	}
	for _, w := range []string{"true", "false", "yes", "no"} {
		if strings.HasPrefix(w, l) {
			return true
		}
	}
	return false
}

// settingWrites is what Apply sends for edits, in list order: ALTER SYSTEM
// RESET or SET per changed parameter.
func settingWrites(ctx context.Context, edits []*settingEdit) (wrote bool, err error) {
	for _, e := range edits {
		if !e.changed() {
			continue
		}
		if e.reset {
			err = e.st.AlterSystemReset(ctx)
		} else {
			v := e.cur
			if e.st.Type != pgmo.SettingString {
				v = strings.TrimSpace(v)
			}
			err = e.st.AlterSystemSet(ctx, pgmo.ParameterSetting{Name: e.st.Name, Value: v}.Values()...)
		}
		if err != nil {
			return wrote, err
		}
		wrote = true
	}
	return wrote, nil
}

// applySettings writes edits and then reloads the configuration, which is
// what applies them: a parameter of postmaster context is then pending a
// restart. A write that fails after others landed still reloads, so what
// landed is in effect as the reloaded page shows it, not sitting in the file.
func applySettings(ctx context.Context, srv *pgmo.Server, edits []*settingEdit) error {
	wrote, err := settingWrites(ctx, edits)
	if !wrote {
		return err
	}
	if _, rerr := srv.ReloadConfigurationAndWait(ctx, configLoadWait); err == nil {
		err = rerr
	}
	return err
}

// configLoadWait is how long Apply waits for its reload to take effect, so
// the page's re-read sees the new values and pending restarts
// (pgmo.Server.ReloadConfigurationAndWait).
const configLoadWait = 2 * time.Second

// settingEdits pairs each parameter with the configuration files' lines for
// it (pg_file_settings, in the order the server reads them; filesRead false
// when the role may not read them): the postgresql.auto.conf line ALTER
// SYSTEM wrote, and the last line of any file, the one in effect after a
// reload — what a parameter pending a restart starts its New value at.
func settingEdits(settings []*pgmo.Setting, files []pgmo.FileSetting, filesRead bool) []*settingEdit {
	auto, last := map[string]string{}, map[string]string{}
	for _, f := range files {
		if f.Name == "" {
			continue
		}
		name := strings.ToLower(f.Name)
		last[name] = f.Value
		if strings.HasSuffix(f.SourceFile, "postgresql.auto.conf") {
			auto[name] = f.Value
		}
	}
	out := make([]*settingEdit, len(settings))
	for i, st := range settings {
		name := strings.ToLower(st.Name)
		e := &settingEdit{st: st, orig: st.Value, autoKnown: filesRead}
		e.auto, e.inAuto = auto[name]
		if v, ok := last[name]; ok && st.PendingRestart {
			e.orig = v
		}
		e.cur = e.orig
		out[i] = e
	}
	return out
}

// settingsPlace is where the Settings page was — its filter and the selected
// parameter — kept across the page's reloads (Apply, F5), which would
// otherwise put the user back at the top of some 350 rows. Written on the UI
// goroutine, read by the next load on its own.
type settingsPlace struct {
	mu         sync.Mutex
	term, name string
}

func (p *settingsPlace) get() (term, name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.term, p.name
}

func (p *settingsPlace) setTerm(term string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.term = term
}

func (p *settingsPlace) setName(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.name = name
}

// settingsForm builds the Settings page over edits, filtered and selected as
// place says and keeping it up to date, and the apply writing its changes
// through srv.
func settingsForm(srv *pgmo.Server, edits []*settingEdit, place *settingsPlace) (*propsheet.Form, propApply) {
	term, focus := place.get()
	view := propsheet.NewFilterIndex(func(e *settingEdit, term string) bool {
		return core.MatchesAny(term, e.st.Name, e.st.Category, e.st.Description)
	})
	view.SetItems(edits)
	view.Apply(term)
	rowsFor := func() [][]string { return view.Rows((*settingEdit).cells) }

	grid := controls.NewDataGrid()
	grid.SetData(settingColumns, rowsFor())
	// A long value (a preload list, a file path) would push Change off the
	// page; New value below shows it whole, and a drag widens the column.
	grid.SetColumnWidth(1, settingValueWidth)
	// Change starts empty, so its computed width would be the header's and
	// "→ (reset)" cut short.
	grid.SetColumnWidth(2, settingValueWidth/2+2)

	section := propsheet.Section("Selected setting")
	details := []*propsheet.StaticRow{
		propsheet.Static("Description", ""),
		propsheet.Static("Category", ""),
		propsheet.Static("Context", ""),
		propsheet.Static("Type", ""),
		propsheet.Static("Allowed values", ""),
		propsheet.Static("Default", ""),
		propsheet.Static("Value at session start", ""),
		propsheet.Static("Source", ""),
		propsheet.Static("In postgresql.auto.conf", ""),
		propsheet.Static("ALTER SYSTEM allowed", ""),
	}
	block := propsheet.NewStaticBlock(details...)
	value := propsheet.Text("New value", "", 40)
	reset := propsheet.Check("Reset (ALTER SYSTEM RESET)", false)

	var current *settingEdit
	value.SetValidate(func(v string) error {
		if current == nil || reset.Checked() {
			return nil
		}
		return validateSettingValue(current.st, v)
	})
	// Each edit lands at once, so the grid's Change column follows the typing
	// (show's SetValue and SetChecked fire neither callback).
	edited := func() {
		if current != nil && !current.fixed() {
			current.cur, current.reset = value.Value(), reset.Checked()
			redrawGrid(grid, settingColumns, rowsFor())
		}
	}
	value.SetOnChange(func(string) { edited() })
	reset.SetOnChange(func(on bool) {
		value.SetReadOnly(on || current == nil || current.fixed())
		edited()
	})

	commit := func() {
		if current != nil && !current.fixed() {
			current.cur = value.Value()
			current.reset = reset.Checked()
		}
	}
	show := func() {
		e, ok := view.At(grid.SelectedRow())
		if !ok {
			current = nil
			section.SetTitle("Selected setting")
			block.Set()
			value.SetValue("")
			value.SetReadOnly(true)
			reset.SetChecked(false)
			reset.SetReadOnly(true)
			return
		}
		current = e
		place.setName(e.st.Name)
		st := e.st
		section.SetTitle("Selected setting: " + st.Name)
		desc := st.Description
		if st.ExtraDescription != "" {
			desc += " " + st.ExtraDescription
		}
		block.Set(desc, st.Category, settingContextText(st.Context), string(st.Type), settingAllowedText(st),
			orDash(st.BootValue), orDash(st.ResetValue), settingSourceText(st), e.autoText(), boolStr(st.CanAlterSystem))
		value.SetValue(e.cur)
		reset.SetChecked(e.reset)
		value.SetReadOnly(e.fixed() || e.reset)
		// Nothing to remove is known only when the files are readable.
		reset.SetReadOnly(e.fixed() || e.autoKnown && !e.inAuto)
	}
	reload := propsheet.BindGridDetail(grid, settingColumns, rowsFor, commit, show)
	if focus != "" {
		for i, e := range view.Visible() {
			if strings.EqualFold(e.st.Name, focus) {
				// Scrolled into view when the grid is first laid out.
				grid.SetSelectedRow(i)
				reload()
				break
			}
		}
	}

	filter := view.FilterRow("Filter", 28, func() {
		place.setTerm(view.Term())
		commit()
		redrawGrid(grid, settingColumns, rowsFor())
		grid.SetSelectedRow(0)
		show()
	})
	filter.SetValue(term)

	gridRow := propsheet.NewGridRow(grid, 14)
	gridRow.DirtyFn = func() bool {
		for _, e := range edits {
			if e.changed() {
				return true
			}
		}
		return false
	}
	gridRow.RevertFn = func() {
		for _, e := range edits {
			e.cur, e.reset = e.orig, false
		}
		reload()
	}
	gridRow.ValidateFn = func() error {
		for _, e := range edits {
			if e.changed() && !e.reset {
				if err := validateSettingValue(e.st, e.cur); err != nil {
					return err
				}
			}
		}
		return nil
	}

	pending := 0
	for _, e := range edits {
		if e.st.PendingRestart {
			pending++
		}
	}
	rows := []propsheet.Row{
		propsheet.Section("Settings (pg_settings)"),
		filter,
		gridRow,
	}
	if len(edits) > 0 && !slices.ContainsFunc(edits, func(e *settingEdit) bool { return e.st.CanAlterSystem }) {
		rows = append(rows, propsheet.Note("Read-only: this role may ALTER SYSTEM none of these parameters. It needs SUPERUSER, or ALTER SYSTEM granted on a parameter."))
	}
	if pending > 0 {
		rows = append(rows, propsheet.Note(fmt.Sprintf("%d changed in the configuration files wait for a server restart (Pending Restart): Value is still the running one, New value the files'. Apply the running value to undo the change.", pending)))
	}
	// The editors first, a Tab from the grid: the details below are browsable
	// rows, ten Tabs.
	rows = append(rows, section, value, reset)
	for _, r := range details {
		rows = append(rows, r)
	}
	rows = append(rows,
		propsheet.Note("Apply writes each change to postgresql.auto.conf (ALTER SYSTEM) and reloads the configuration; a postmaster parameter then waits for a restart. Value is this session's: one its database, role or connection set (Source) does not follow the file."),
	)
	f := propsheet.NewForm(rows...)
	f.SetCommit(commit)
	apply := func(ctx context.Context) error { return applySettings(ctx, srv, edits) }
	return f, apply
}

func pageSettings(sc *db.ServerConn, focus string) propPage {
	place := &settingsPlace{name: focus}
	return propPage{
		title: "Settings",
		load: func(ctx context.Context) (*propsheet.Form, propApply, error) {
			settings, err := sc.Server.Settings(ctx, pgmo.ObjectFilter{})
			if err != nil {
				return nil, nil, err
			}
			files, err := sc.Server.FileSettings(ctx)
			filesRead := !pgmo.IsPermissionDenied(err)
			if filesRead && err != nil {
				return nil, nil, err
			}
			f, apply := settingsForm(sc.Server, settingEdits(settings, files, filesRead), place)
			return f, apply, nil
		},
	}
}

var configFileColumns = []string{"File", "Line", "Parameter", "Value", "Applied", "Error"}

// configFilesForm is the Configuration Files page over pg_file_settings' rows.
func configFilesForm(files []pgmo.FileSetting) *propsheet.Form {
	rows := make([][]string, len(files))
	for i, f := range files {
		rows[i] = []string{f.SourceFile, strconv.Itoa(f.SourceLine), f.Name, f.Value, boolStr(f.Applied), f.Error}
	}
	grid := controls.NewDataGrid()
	grid.SetData(configFileColumns, rows)
	return propsheet.NewForm(
		propsheet.Section("Configuration files (pg_file_settings)"),
		propsheet.NewGridRow(grid, min(max(len(rows), 3)+2, 20)),
		propsheet.Note("Every line that sets a parameter, in the order the server reads them, as a reload would read them now: a later line for the same parameter wins (Applied no). Error says why a line would not apply — \"setting could not be applied\" is one waiting for a restart."),
	)
}

func pageConfigFiles(sc *db.ServerConn) propPage {
	return propPage{
		title: "Configuration Files",
		load: func(ctx context.Context) (*propsheet.Form, propApply, error) {
			files, err := sc.Server.FileSettings(ctx)
			if pgmo.IsPermissionDenied(err) {
				return propsheet.NewForm(
					propsheet.Section("Configuration files (pg_file_settings)"),
					propsheet.Note("Only a superuser may read the configuration files, unless SELECT on pg_file_settings was granted."),
				), nil, nil
			}
			if err != nil {
				return nil, nil, err
			}
			return configFilesForm(files), nil, nil
		},
	}
}

// showSettingsPropertiesFor opens Server Settings, focus selected. After a
// write the Settings folder reloads: its nodes mark a pending restart.
func (a *App) showSettingsPropertiesFor(sc *db.ServerConn, focus string) {
	a.propDialog().showReloading(sc, "", "Server Settings", "Settings", sc.Label(),
		func() []propPage { return settingsPropPages(sc, focus) },
		folderOf("", NodeSettings))
}
