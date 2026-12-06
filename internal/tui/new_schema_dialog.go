package tui

import (
	"context"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/propsheet"
)

// new_schema_dialog.go is New Schema (P8.7b, a database's Schemas folder),
// after gossms ffa8e8b6afc7 (new_schema_dialog.go): General (the name and the
// AUTHORIZATION owner), Privileges (USAGE and CREATE per grantee) and Comment,
// the last two run after the CREATE against the typed name. Needs CREATE on
// the database (gate.SchemaCreateRights).

// nschemaPrefetch is everything New Schema reads before it opens.
type nschemaPrefetch struct {
	existing nameSet
	roles    []*pgmo.Role
}

func fetchNewSchemaPrefetch(ctx context.Context, sc *db.ServerConn, at fetchScope) (*nschemaPrefetch, error) {
	dbName := at.database
	schemas, err := sc.Server.DatabaseRef(dbName).Schemas(ctx, pgmo.ObjectFilter{})
	if err != nil {
		return nil, err
	}
	roles, err := sc.Server.Roles(ctx, pgmo.ObjectFilter{})
	if err != nil {
		return nil, err
	}
	return &nschemaPrefetch{
		existing: namesOf(schemas, func(s *pgmo.Schema) string { return s.Name }),
		roles:    roles,
	}, nil
}

// NewSchemaDialog is the New Schema dialog.
type NewSchemaDialog struct {
	dbFolderDialog[nschemaPrefetch]
}

// NewNewSchemaDialog creates the dialog and wires its callbacks.
func NewNewSchemaDialog(app *App) *NewSchemaDialog {
	d := &NewSchemaDialog{}
	d.initInFolder(app, newObjectConfig[nschemaPrefetch]{
		title: "New Schema",
		noun:  "Schema",
		pages: []string{"General", "Privileges", "Comment"},
		fetch: fetchNewSchemaPrefetch,
		build: d.build,
	})
	return d
}

func (d *NewSchemaDialog) build(pf *nschemaPrefetch) {
	sc, dbName := d.sc, d.dbName
	name := newNameRow("Name")
	owner := ownerPicker(pf.roles)
	d.forms[0] = propsheet.NewForm(
		propsheet.Section("Schema"),
		name,
		propsheet.Static("Database", dbName),
		owner,
		propsheet.Note(newNameNote),
		propsheet.Note(ownerNote+" A name starting pg_ is the system's."),
	)
	d.objectName = func() string { return pgsql.QuoteIdent(typedName(name)) }
	d.preflight = func() error {
		return checkNewName("schema", typedName(name), pf.existing.has, "in database "+dbName)
	}
	ref := func() *pgmo.Schema { return sc.Server.DatabaseRef(dbName).SchemaRef(typedName(name)) }
	d.applyFns[0] = func(ctx context.Context) error {
		_, err := sc.Server.DatabaseRef(dbName).CreateSchema(ctx, pgmo.CreateSchemaRequest{
			Name: typedName(name), Owner: pickedOwner(owner)})
		return err
	}
	d.forms[1], d.applyFns[1] = newPrivilegesForm(pf.roles, pgmo.SecurableSchema,
		func(ctx context.Context, c pgmo.PrivilegeChange) error {
			return sc.Server.DatabaseRef(dbName).ApplyPrivileges(ctx, ref().Securable(), c)
		})
	d.forms[2], d.applyFns[2] = newCommentForm(func(ctx context.Context, text string) error {
		return ref().SetComment(ctx, text)
	})
}

// showNewSchemaDialog is the Schemas folder's New Schema....
func (a *App) showNewSchemaDialog(node *explorerNode) {
	sc := resolveConn(node)
	if !a.requireConn(sc) {
		return
	}
	a.newSchemaDialog().show(sc, node)
}
