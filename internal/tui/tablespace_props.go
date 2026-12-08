package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/propsheet"
	"github.com/radix29/tuikit/widgets"
)

// tablespace_props.go is Tablespace Properties (P8.5b): General (the owner,
// static on pg_default and pg_global; the location, fixed at CREATE
// TABLESPACE; the size), Options (ALTER TABLESPACE … SET/RESET of the four
// planner and I/O parameters), Privileges (CREATE) and Comment. gossms has no
// counterpart: SQL Server's filegroups belong to a database. The name is not
// edited here (Rename is the tree's, P8.7).

func tablespacePropPages(sc *db.ServerConn, name string) []propPage {
	return []propPage{
		pageTablespaceGeneral(sc, name),
		pageTablespaceOptions(sc, name),
		pageTablespacePrivileges(sc, name),
		pageTablespaceComment(sc, name),
	}
}

func findTablespace(ctx context.Context, sc *db.ServerConn, name string) (*pgmo.Tablespace, error) {
	return sc.Server.TablespaceByName(ctx, name)
}

// tablespaceSize is the Size row's text: the size, or why it cannot be read
// (pg_global's needs superuser or pg_read_all_stats; another's CREATE on it).
func tablespaceSize(ctx context.Context, t *pgmo.Tablespace) (string, error) {
	n, err := t.Server().TablespaceRef(t.Name).Size(ctx)
	switch {
	case pgmo.IsPermissionDenied(err):
		return "(not readable: needs CREATE on the tablespace, or pg_read_all_stats)", nil
	case err != nil:
		return "", err
	}
	return core.FormatBytes(n), nil
}

func pageTablespaceGeneral(sc *db.ServerConn, name string) propPage {
	return propPage{
		title: "General",
		load: func(ctx context.Context) (*propsheet.Form, propApply, error) {
			t, err := findTablespace(ctx, sc, name)
			if err != nil {
				return nil, nil, err
			}
			roles, err := sc.Server.Roles(ctx, pgmo.ObjectFilter{})
			if err != nil {
				return nil, nil, err
			}
			size, err := tablespaceSize(ctx, t)
			if err != nil {
				return nil, nil, err
			}
			location := t.Location
			if location == "" {
				location = "(data directory)"
			}
			owner, picker := ownerRow(t.Owner, roles, !t.IsSystem)
			rows := []propsheet.Row{
				propsheet.Section("Tablespace"),
				propsheet.Static("Name", t.Name),
				propsheet.Static("OID", strconv.FormatUint(uint64(t.OID), 10)),
				owner,
				propsheet.Static("System", boolStr(t.IsSystem)),
				propsheet.Static("Location", location),
				propsheet.Static("Size", size),
			}
			if t.IsSystem {
				rows = append(rows, propsheet.Note("pg_default and pg_global live in the data directory; their owner is not changed here."))
			} else {
				rows = append(rows, propsheet.Note("The location is fixed when the tablespace is created."))
			}
			f := propsheet.NewForm(rows...)
			if picker == nil {
				return f, nil, nil
			}
			apply := func(ctx context.Context) error {
				to, ok := picker.ChangedTo()
				if !ok {
					return nil
				}
				return sc.Server.TablespaceRef(name).SetOwner(ctx, to)
			}
			return ownerGated(sc, f, apply, t.Owner)
		},
	}
}

// tablespaceOption is one parameter ALTER TABLESPACE … SET takes.
type tablespaceOption struct {
	name, label string
	// integer options take whole numbers 0 to 1000, the others any
	// non-negative number.
	integer bool
}

// tablespaceOptions are the parameters a tablespace takes, in the server's
// documentation order.
var tablespaceOptions = []tablespaceOption{
	{name: "seq_page_cost", label: "Sequential page cost"},
	{name: "random_page_cost", label: "Random page cost"},
	{name: "effective_io_concurrency", label: "Effective I/O concurrency", integer: true},
	{name: "maintenance_io_concurrency", label: "Maintenance I/O concurrency", integer: true},
}

// inputKind is what the option's row accepts while typing: digits for the
// integer options, a decimal for the costs. Both right-align the row.
func (o tablespaceOption) inputKind() widgets.InputKind {
	if o.integer {
		return widgets.InputDigits
	}
	return widgets.InputDecimal
}

// tablespaceOptionValue validates one option row: blank (the server's
// setting), or a value of the option's kind.
func tablespaceOptionValue(o tablespaceOption) func(string) error {
	return func(v string) error {
		v = strings.TrimSpace(v)
		if v == "" {
			return nil
		}
		if o.integer {
			if n, err := strconv.Atoi(v); err != nil || n < 0 || n > 1000 {
				return fmt.Errorf("%s must be a whole number from 0 to 1000, or blank", o.name)
			}
			return nil
		}
		if f, err := strconv.ParseFloat(v, 64); err != nil || f < 0 {
			return fmt.Errorf("%s must be a number of 0 or more, or blank", o.name)
		}
		return nil
	}
}

// tablespaceOptionChanges reads the edited option rows into the SET and RESET
// lists: a row cleared resets its option, one changed to a value sets it.
func tablespaceOptionChanges(rows []*propsheet.TextRow) (set []pgmo.ParameterSetting, reset []string) {
	for i, row := range rows {
		if !row.Dirty() {
			continue
		}
		name := tablespaceOptions[i].name
		if v := strings.TrimSpace(row.Value()); v != "" {
			set = append(set, pgmo.ParameterSetting{Name: name, Value: v})
		} else {
			reset = append(reset, name)
		}
	}
	return set, reset
}

func pageTablespaceOptions(sc *db.ServerConn, name string) propPage {
	return propPage{
		title: "Options",
		load: func(ctx context.Context) (*propsheet.Form, propApply, error) {
			t, err := findTablespace(ctx, sc, name)
			if err != nil {
				return nil, nil, err
			}
			stored := map[string]string{}
			for _, o := range t.Options {
				stored[o.Name] = o.Value
			}
			rows := []propsheet.Row{propsheet.Section("Planner and I/O")}
			edit := make([]*propsheet.TextRow, len(tablespaceOptions))
			for i, o := range tablespaceOptions {
				edit[i] = propsheet.Text(o.label, stored[o.name], 14)
				edit[i].SetInputKind(o.inputKind())
				edit[i].SetValidate(tablespaceOptionValue(o))
				rows = append(rows, edit[i])
				delete(stored, o.name)
			}
			// One this page does not know (a later release's) is shown, not edited.
			for _, o := range t.Options {
				if _, ok := stored[o.Name]; ok {
					rows = append(rows, propsheet.Static(o.Name, o.Value))
				}
			}
			rows = append(rows, propsheet.Note("They override the server's settings of the same names for tables and indexes stored here. Leave one blank to use the server's."))
			f := propsheet.NewForm(rows...)
			apply := func(ctx context.Context) error {
				set, reset := tablespaceOptionChanges(edit)
				ref := sc.Server.TablespaceRef(name)
				if len(reset) > 0 {
					if err := ref.ResetOptions(ctx, reset...); err != nil {
						return err
					}
				}
				if len(set) > 0 {
					return ref.SetOptions(ctx, set...)
				}
				return nil
			}
			return ownerGated(sc, f, apply, t.Owner)
		},
	}
}

func pageTablespacePrivileges(sc *db.ServerConn, name string) propPage {
	return propPage{
		title: "Privileges",
		load: func(ctx context.Context) (*propsheet.Form, propApply, error) {
			t, err := findTablespace(ctx, sc, name)
			if err != nil {
				return nil, nil, err
			}
			roles, err := sc.Server.Roles(ctx, pgmo.ObjectFilter{})
			if err != nil {
				return nil, nil, err
			}
			sec := sc.Server.TablespaceRef(name).Securable()
			f, apply := buildPrivilegesForm(roles, pgmo.SecurableTablespace.Privileges(), t.Privileges, t.PrivilegesDefault,
				func(ctx context.Context, c pgmo.PrivilegeChange) error { return sc.Server.ApplyPrivileges(ctx, sec, c) })
			return privilegesGated(sc, f, apply, t.Owner, t.Privileges)
		},
	}
}

func pageTablespaceComment(sc *db.ServerConn, name string) propPage {
	return propPage{
		title: "Comment",
		load: func(ctx context.Context) (*propsheet.Form, propApply, error) {
			t, err := findTablespace(ctx, sc, name)
			if err != nil {
				return nil, nil, err
			}
			f, apply := commentForm(t.Comment, func(ctx context.Context, text string) error {
				return sc.Server.TablespaceRef(name).SetComment(ctx, text)
			})
			return ownerGated(sc, f, apply, t.Owner)
		},
	}
}

// showTablespacePropertiesFor opens Tablespace Properties.
func (a *App) showTablespacePropertiesFor(sc *db.ServerConn, name string) {
	a.propDialog().show(sc, "", "Tablespace Properties", "Tablespace: "+name, sc.Label(),
		func() []propPage { return tablespacePropPages(sc, name) })
}
