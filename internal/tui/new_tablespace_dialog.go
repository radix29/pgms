package tui

import (
	"context"
	"errors"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/propsheet"
)

// new_tablespace_dialog.go is New Tablespace (P8.7b, the Tablespaces folder):
// General (name, owner, location), Options (the planner and I/O parameters,
// as Tablespace Properties has them) — one CREATE TABLESPACE — then
// Privileges and Comment. Needs a superuser (gate.TablespaceCreateRights).
// gossms has no counterpart: SQL Server's filegroups belong to a database.

// ntsPrefetch is everything New Tablespace reads before it opens.
type ntsPrefetch struct {
	existing nameSet
	roles    []*pgmo.Role
}

func fetchNewTablespacePrefetch(ctx context.Context, sc *db.ServerConn, _ fetchScope) (*ntsPrefetch, error) {
	tss, err := sc.Server.Tablespaces(ctx, pgmo.ObjectFilter{})
	if err != nil {
		return nil, err
	}
	roles, err := sc.Server.Roles(ctx, pgmo.ObjectFilter{})
	if err != nil {
		return nil, err
	}
	return &ntsPrefetch{existing: namesOf(tss, func(t *pgmo.Tablespace) string { return t.Name }), roles: roles}, nil
}

// NewTablespaceDialog is the New Tablespace dialog.
type NewTablespaceDialog struct {
	newObjectDialog[ntsPrefetch]
}

// NewNewTablespaceDialog creates the dialog and wires its callbacks.
func NewNewTablespaceDialog(app *App) *NewTablespaceDialog {
	d := &NewTablespaceDialog{}
	d.init(app, newObjectConfig[ntsPrefetch]{
		title: "New Tablespace",
		noun:  "Tablespace",
		pages: []string{"General", "Options", "Privileges", "Comment"},
		fetch: fetchNewTablespacePrefetch,
		build: d.build,
		refresh: func(sc *db.ServerConn) {
			app.explorer.ReloadFolders(sc, folderOf("", NodeTablespaces))
		},
	})
	return d
}

func (d *NewTablespaceDialog) build(pf *ntsPrefetch) {
	sc := d.sc
	name := newNameRow("Name")
	owner := ownerPicker(pf.roles)
	location := propsheet.Text("Location", "", 40)
	d.forms[0] = propsheet.NewForm(
		propsheet.Section("Tablespace"),
		name,
		owner,
		location,
		propsheet.Note(newNameNote+" A name starting pg_ is the system's."),
		propsheet.Note("Location is an absolute path on the server's host: an existing, empty directory the server's account owns. "+
			"It cannot be changed afterwards."),
	)
	rows := []propsheet.Row{propsheet.Section("Planner and I/O")}
	options := make([]*propsheet.TextRow, len(tablespaceOptions))
	for i, o := range tablespaceOptions {
		options[i] = propsheet.Text(o.label, "", 14)
		options[i].SetInputKind(o.inputKind())
		options[i].SetValidate(tablespaceOptionValue(o))
		rows = append(rows, options[i])
	}
	d.forms[1] = propsheet.NewForm(append(rows,
		propsheet.Note("They override the server's settings of the same names for tables and indexes stored here. Leave one blank to use the server's."))...)

	var req pgmo.CreateTablespaceRequest
	d.objectName = func() string { return pgsql.QuoteIdent(typedName(name)) }
	d.preflight = func() error {
		n := typedName(name)
		if err := checkNewName("tablespace", n, pf.existing.has, ""); err != nil {
			return err
		}
		if strings.HasPrefix(n, "pg_") {
			return errors.New("a tablespace name starting pg_ is reserved")
		}
		loc := strings.TrimSpace(location.Value())
		if loc == "" {
			return errors.New("location is required: the directory the tablespace's files go in")
		}
		set, _ := tablespaceOptionChanges(options)
		req = pgmo.CreateTablespaceRequest{Name: n, Owner: pickedOwner(owner), Location: loc, Options: set}
		return nil
	}
	d.applyFns[0] = func(ctx context.Context) error {
		_, err := sc.Server.CreateTablespace(ctx, req)
		return err
	}
	ref := func() *pgmo.Tablespace { return sc.Server.TablespaceRef(req.Name) }
	d.forms[2], d.applyFns[2] = newPrivilegesForm(pf.roles, pgmo.SecurableTablespace,
		func(ctx context.Context, c pgmo.PrivilegeChange) error {
			return sc.Server.ApplyPrivileges(ctx, ref().Securable(), c)
		})
	d.forms[3], d.applyFns[3] = newCommentForm(func(ctx context.Context, text string) error {
		return ref().SetComment(ctx, text)
	})
}

// showNewTablespaceDialog is the Tablespaces folder's New Tablespace....
func (a *App) showNewTablespaceDialog(node *explorerNode) {
	sc := resolveConn(node)
	if !a.requireConn(sc) {
		return
	}
	a.newTablespaceDialog().show(sc, "")
}
