package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/propsheet"
)

// new_in_schema.go is what the P8.7c New dialogs for an object in a schema
// share (Table, View, Materialized View, Function, Procedure, Type, Domain):
// the prefetch of the schemas, the names in use and the roles; the Name and
// Schema rows and their checks; and relFolderDialog, the shell of a dialog
// opened from a relation's folder (Index, Trigger, Policy).

// usedNames are the names taken in the database's schemas
// (pgmo.Database.UsedNames), by pgsql.QualifiedName: relations (pg_class)
// and types (pg_type).
type usedNames struct{ relations, types nameSet }

// usedNamesOf sorts names into their namespaces.
func usedNamesOf(names []pgmo.UsedName) usedNames {
	u := usedNames{relations: nameSet{}, types: nameSet{}}
	for _, n := range names {
		if n.Type {
			u.types[pgsql.QualifiedName(n.Schema, n.Name)] = true
		} else {
			u.relations[pgsql.QualifiedName(n.Schema, n.Name)] = true
		}
	}
	return u
}

// relationTaken reports a name a table, view or materialized view cannot
// take: one a relation or a type has (a relation's row type takes its
// name). An index's is relations alone, a type's or domain's types alone
// (pgmo.UsedName).
func (u usedNames) relationTaken(schema, name string) bool {
	q := pgsql.QualifiedName(schema, name)
	return u.relations[q] || u.types[q]
}

func (u usedNames) indexTaken(schema, name string) bool {
	return u.relations[pgsql.QualifiedName(schema, name)]
}

func (u usedNames) typeTaken(schema, name string) bool {
	return u.types[pgsql.QualifiedName(schema, name)]
}

// inSchemaPrefetch is what every New dialog for an object in a schema reads
// before it opens.
type inSchemaPrefetch struct {
	// schemas are the database's non-system schemas, in the server's order.
	schemas []*pgmo.Schema
	used    usedNames
	roles   []*pgmo.Role
}

// fetchInSchema reads the inSchemaPrefetch of database dbName.
func fetchInSchema(ctx context.Context, sc *db.ServerConn, dbName string) (inSchemaPrefetch, error) {
	d := sc.Server.DatabaseRef(dbName)
	system := false
	schemas, err := d.Schemas(ctx, pgmo.ObjectFilter{System: &system})
	if err != nil {
		return inSchemaPrefetch{}, err
	}
	used, err := d.UsedNames(ctx)
	if err != nil {
		return inSchemaPrefetch{}, err
	}
	roles, err := sc.Server.Roles(ctx, pgmo.ObjectFilter{})
	if err != nil {
		return inSchemaPrefetch{}, err
	}
	return inSchemaPrefetch{schemas: schemas, used: usedNamesOf(used), roles: roles}, nil
}

// inSchemaRows are a New dialog's Name and Schema rows.
type inSchemaRows struct {
	name   *propsheet.TextRow
	schema *propsheet.SelectRow
}

// newInSchemaRows are the rows, the Schema picker at start (the schema
// group the dialog was opened from), else public, else the first.
func newInSchemaRows(schemas []*pgmo.Schema, start string) inSchemaRows {
	names, at := schemaPickerItems(schemas, start)
	return inSchemaRows{name: newNameRow("Name"), schema: propsheet.Select("Schema", names, at)}
}

// qualified is the typed name as SQL writes it, for the messages.
func (r inSchemaRows) qualified() string {
	return pgsql.QualifiedName(r.schema.Value(), typedName(r.name))
}

// check refuses the typed name and schema as the CREATE would be refused:
// no schema, a name checkNewName refuses (taken: taken's answer, nil for no
// check — a routine's overloads share a name), or a schema the role may not
// create in. It returns the schema and the folded name.
func (r inSchemaRows) check(sc *db.ServerConn, what string, schemas []*pgmo.Schema,
	taken func(schema, name string) bool) (schema, name string, err error) {
	schema = r.schema.Value()
	i := slices.IndexFunc(schemas, func(s *pgmo.Schema) bool { return s.Name == schema })
	if i < 0 {
		return "", "", fmt.Errorf("the database has no schema to create the %s in", what)
	}
	name = typedName(r.name)
	var exists func(string) bool
	if taken != nil {
		exists = func(n string) bool { return taken(schema, n) }
	}
	if err := checkNewName(what, name, exists, "in schema "+pgsql.QuoteIdent(schema)); err != nil {
		return "", "", err
	}
	if why := schemaCreateRefusal(sc, schemas[i]); why != "" {
		return "", "", errors.New(why)
	}
	return schema, name, nil
}

// identifierList reads a row of names typed as SQL writes them,
// comma-separated (pgsql.SplitIdentifiers), "" for none. what names the
// row in the refusal.
func identifierList(what, text string) ([]string, error) {
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	names, err := pgsql.SplitIdentifiers(text, ',')
	if err != nil {
		return nil, fmt.Errorf("%s: %v", what, err)
	}
	return names, nil
}

// qualifiedObjectName reads a name typed as SQL writes it, bare or
// schema-qualified (pgsql.SplitIdentifiers on '.'), "" for none. A bare one
// is left unqualified: the server looks it up through the search_path.
func qualifiedObjectName(what, text string) (pgmo.ObjectName, error) {
	if strings.TrimSpace(text) == "" {
		return pgmo.ObjectName{}, nil
	}
	parts, err := pgsql.SplitIdentifiers(text, '.')
	switch {
	case err != nil:
		return pgmo.ObjectName{}, fmt.Errorf("%s: %v", what, err)
	case len(parts) == 1:
		return pgmo.ObjectName{Name: parts[0]}, nil
	case len(parts) == 2:
		return pgmo.ObjectName{Schema: parts[0], Name: parts[1]}, nil
	}
	return pgmo.ObjectName{}, fmt.Errorf("%s: %s names more than a schema and an object", what, strings.TrimSpace(text))
}

// relFolderDialog is a New dialog opened from a relation's folder (its
// Indexes, Triggers or Policies): the object is created on that relation,
// and the folder is reloaded once it exists.
type relFolderDialog[P any] struct {
	newObjectDialog[P]

	// dbName, schema and table name the relation (newObjectDialog's
	// relationType its node type), owner its owner as the tree read it,
	// folder the folder's type. All are set by show before the embedded show
	// runs the prefetch.
	dbName, schema, table string
	folder                NodeType
	owner                 string
}

// initOnRelation is init with cfg.refresh reloading the relation's folder
// show was given, matched by what it is (as initInFolder).
func (d *relFolderDialog[P]) initOnRelation(app *App, cfg newObjectConfig[P]) {
	cfg.refresh = func(sc *db.ServerConn) {
		d.app.explorer.ReloadFolders(sc, func(n nodeData) bool {
			return n.Type == d.folder && n.DBName == d.dbName && n.Schema == d.schema && n.Name == d.table
		})
	}
	d.init(app, cfg)
}

// show opens the dialog for node, a relation's folder.
func (d *relFolderDialog[P]) show(sc *db.ServerConn, node *explorerNode) {
	d.dbName, d.schema, d.table = node.data.DBName, node.data.Schema, node.data.Name
	d.relationType, d.folder, d.owner = node.data.Relation, node.data.Type, node.data.Owner
	d.relation = pgmo.ObjectName{Schema: d.schema, Name: d.table}
	d.newObjectDialog.show(sc, d.dbName)
}

// relationNoun is the relation's kind in lower case, for the rows.
func (d *relFolderDialog[P]) relationNoun() string {
	return strings.ToLower(nodeTypeName(d.relationType))
}

// relationRow is the Static row naming the relation the object goes on.
func (d *relFolderDialog[P]) relationRow() *propsheet.StaticRow {
	return propsheet.Static(nodeTypeName(d.relationType), pgsql.QualifiedName(d.schema, d.table))
}
