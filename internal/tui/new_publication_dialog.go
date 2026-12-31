package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/gokit/slicex"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/tui/gate"
	"github.com/radix29/tuikit/propsheet"
)

// new_publication_dialog.go is New Publication (a database's Publications
// folder, P16.3): General (name, owner, what is published, the options),
// Tables (the FOR TABLE members with their column lists and row filters, and
// the schemas) and Comment; one CREATE PUBLICATION. The option rows and the
// Tables page are Publication Properties' too (replication_props.go).

// npubPrefetch is everything New Publication reads before it opens.
type npubPrefetch struct {
	existing nameSet
	roles    []*pgmo.Role
}

func fetchNewPublicationPrefetch(ctx context.Context, sc *db.ServerConn, at fetchScope) (*npubPrefetch, error) {
	pubs, err := sc.Server.DatabaseRef(at.database).Publications(ctx, pgmo.ObjectFilter{})
	if err != nil {
		return nil, err
	}
	roles, err := sc.Server.Roles(ctx, pgmo.ObjectFilter{})
	if err != nil {
		return nil, err
	}
	return &npubPrefetch{existing: namesOf(pubs, func(p *pgmo.Publication) string { return p.Name }), roles: roles}, nil
}

// NewPublicationDialog is the New Publication dialog.
type NewPublicationDialog struct {
	dbFolderDialog[npubPrefetch]
}

// NewNewPublicationDialog creates the dialog and wires its callbacks.
func NewNewPublicationDialog(app *App) *NewPublicationDialog {
	d := &NewPublicationDialog{}
	d.initInFolder(app, newObjectConfig[npubPrefetch]{
		title: "New Publication",
		noun:  "Publication",
		pages: []string{"General", "Tables", "Comment"},
		fetch: fetchNewPublicationPrefetch,
		build: d.build,
	})
	return d
}

// pubOptionRows are a publication's option rows; generated is nil before 18.
type pubOptionRows struct {
	insert, update, del, truncate, viaRoot *propsheet.CheckRow
	generated                              *propsheet.SelectRow
}

var generatedColumnsItems = []string{"none", "stored"}

// newPubOptionRows are the rows over p's options, on a server of version v.
func newPubOptionRows(p *pgmo.Publication, v pgmo.ServerVersion) pubOptionRows {
	r := pubOptionRows{
		insert:   propsheet.Check("Insert", p.Insert),
		update:   propsheet.Check("Update", p.Update),
		del:      propsheet.Check("Delete", p.Delete),
		truncate: propsheet.Check("Truncate", p.Truncate),
		viaRoot:  propsheet.Check("Via partition root", p.ViaRoot),
	}
	if v >= pgmo.PostgreSQL18 {
		r.generated = propsheet.Select("Generated columns", generatedColumnsItems, max(slices.Index(generatedColumnsItems, p.GeneratedColumns), 0))
	}
	return r
}

func (r pubOptionRows) rows() []propsheet.Row {
	rows := []propsheet.Row{
		propsheet.Section("Operations published"),
		r.insert, r.update, r.del, r.truncate,
		propsheet.Section("Options"),
		r.viaRoot,
	}
	if r.generated != nil {
		rows = append(rows, r.generated)
	}
	return append(rows, propsheet.Note("A table whose updates or deletes are published needs a replica identity: its primary key, unless set otherwise. "+
		"Without one, UPDATE and DELETE on it fail."))
}

// changes are the options edited.
func (r pubOptionRows) changes() pgmo.PublicationOptions {
	var o pgmo.PublicationOptions
	if r.insert.Dirty() || r.update.Dirty() || r.del.Dirty() || r.truncate.Dirty() {
		o.Operations = &pgmo.PublicationOperations{Insert: r.insert.Checked(), Update: r.update.Checked(),
			Delete: r.del.Checked(), Truncate: r.truncate.Checked()}
	}
	if r.viaRoot.Dirty() {
		o.ViaRoot = new(r.viaRoot.Checked())
	}
	if r.generated != nil && r.generated.Dirty() {
		o.GeneratedColumns = new(r.generated.Value())
	}
	return o
}

// pubTableItem is one FOR TABLE member: columns and filter as typed.
type pubTableItem struct {
	table           pgmo.ObjectName
	columns, filter string
}

// pubMembersPage is the Tables page of a publication that names its members.
type pubMembersPage struct {
	list    *itemList[pubTableItem]
	schemas *propsheet.TextRow
}

// quotedList is names as SQL writes a list of them.
func quotedList(names []string) string {
	return strings.Join(slicex.Map(names, pgsql.QuoteIdent), ", ")
}

// newPubMembersPage builds the page over the members a publication has.
func newPubMembersPage(tables []*pgmo.PublicationTable, schemas []string) (*pubMembersPage, *propsheet.Form) {
	p := &pubMembersPage{schemas: propsheet.Text("Schemas", quotedList(schemas), 40)}
	columns := propsheet.Text("Columns", "", 40)
	filter := propsheet.Text("Row filter", "", 40)
	loaded := slicex.Map(tables, func(t *pgmo.PublicationTable) *pubTableItem {
		return &pubTableItem{table: pgmo.ObjectName{Schema: t.Schema, Name: t.Name}, columns: quotedList(t.Columns), filter: t.RowFilter}
	})
	var f *propsheet.Form
	p.list, f = newItemList(itemListSpec[pubTableItem]{
		noun:    "table",
		loaded:  loaded,
		same:    func(a, b *pubTableItem) bool { return *a == *b },
		headers: publicationTableColumns,
		cells: func(i *pubTableItem) []string {
			cols := i.columns
			if strings.TrimSpace(cols) == "" {
				cols = "(all)"
			}
			return []string{i.table.QualifiedName(), cols, i.filter}
		},
		newItem: func(name string) (*pubTableItem, error) {
			n, err := qualifiedObjectName("New table", name)
			if err != nil {
				return nil, err
			}
			if n.Schema == "" || n.Name == "" {
				return nil, errors.New("type the table with its schema: schema.table")
			}
			if slices.ContainsFunc(p.list.items, func(i *pubTableItem) bool { return i.table == n }) {
				return nil, fmt.Errorf("%s is in the list already", n.QualifiedName())
			}
			return &pubTableItem{table: n}, nil
		},
		detail:        []propsheet.Row{columns, filter},
		show:          func(i *pubTableItem) { columns.SetValue(i.columns); filter.SetValue(i.filter) },
		commit:        func(i *pubTableItem) { i.columns, i.filter = columns.Value(), filter.Value() },
		blank:         func() { columns.SetValue(""); filter.SetValue("") },
		heading:       "Tables",
		detailHeading: "Selected table",
		note: "Columns are names, comma-separated; blank is every column, those added later too. The row filter is a condition as SQL; " +
			"blank is every row. A table inheriting from one listed is published only if listed itself; a partitioned table's partitions are published with it.",
	})
	f.Add(propsheet.Section("Schemas"))
	f.Add(p.schemas)
	f.Add(propsheet.Note("Every table of these schemas, now and later, is published whole. It takes a superuser."))
	return p, f
}

// members are the page's members as typed, or why they cannot be read.
func (p *pubMembersPage) members() (pgmo.PublicationMembers, error) {
	var m pgmo.PublicationMembers
	var err error
	if m.Schemas, err = identifierList("Schemas", p.schemas.Value()); err != nil {
		return m, err
	}
	for _, i := range p.list.items {
		t := &pgmo.PublicationTable{Schema: i.table.Schema, Name: i.table.Name, RowFilter: strings.TrimSpace(i.filter)}
		if t.Columns, err = identifierList(i.table.QualifiedName()+": Columns", i.columns); err != nil {
			return m, err
		}
		m.Tables = append(m.Tables, t)
	}
	return m, nil
}

// publicationScopeItems are New Publication's Publish choices: what the
// Tables page names, and from 19 the sequences too.
func publicationScopeItems(v pgmo.ServerVersion) []string {
	items := []string{"The tables and schemas listed", "All tables"}
	if v >= pgmo.PostgreSQL19 {
		items = append(items, "All sequences", "All tables and all sequences")
	}
	return items
}

func (d *NewPublicationDialog) build(pf *npubPrefetch) {
	sc, dbName := d.sc, d.dbName
	version := gate.FactsOf(sc).Version
	name := newNameRow("Name")
	owner := ownerPicker(pf.roles)
	scope := propsheet.Select("Publish", publicationScopeItems(version), 0)
	scope.SetFitItems(true)
	options := newPubOptionRows(&pgmo.Publication{Insert: true, Update: true, Delete: true, Truncate: true, GeneratedColumns: "none"}, version)
	rows := []propsheet.Row{
		propsheet.Section("Publication"),
		name,
		propsheet.Static("Database", dbName),
		owner,
		scope,
		propsheet.Note(newNameNote),
		propsheet.Note("The tables and schemas are the Tables page's. Publishing a table takes its ownership, all of them a superuser."),
	}
	d.forms[0] = propsheet.NewForm(append(rows, options.rows()...)...)
	var page *pubMembersPage
	page, d.forms[1] = newPubMembersPage(nil, nil)

	var req pgmo.CreatePublicationRequest
	d.objectName = func() string { return pgsql.QuoteIdent(typedName(name)) }
	d.preflight = func() error {
		n := typedName(name)
		if err := checkNewName("publication", n, pf.existing.has, "in database "+dbName); err != nil {
			return err
		}
		m, err := page.members()
		if err != nil {
			return onPage(1, err)
		}
		if at := max(scope.Selected(), 0); at > 0 {
			if len(m.Tables)+len(m.Schemas) > 0 {
				return onPage(1, errors.New("the publication is for all tables or sequences: list none here, or change Publish on General"))
			}
			m = pgmo.PublicationMembers{AllTables: at != 2, AllSequences: at >= 2}
		}
		req = pgmo.CreatePublicationRequest{Name: n, Members: m, Options: options.changes()}
		return nil
	}
	ref := func() *pgmo.Publication { return sc.Server.DatabaseRef(dbName).PublicationRef(req.Name) }
	d.applyFns[0] = func(ctx context.Context) error {
		_, err := sc.Server.DatabaseRef(dbName).CreatePublication(ctx, req)
		return err
	}
	var comment propApply
	d.forms[2], comment = newCommentForm(func(ctx context.Context, text string) error { return ref().SetComment(ctx, text) })
	d.applyFns[2] = func(ctx context.Context) error {
		if err := comment(ctx); err != nil {
			return err
		}
		// Last: the role may not comment on it once it is another's.
		if to := pickedOwner(owner); to != "" {
			return ref().SetOwner(ctx, to)
		}
		return nil
	}
}

// showNewPublicationDialog is a Publications folder's New Publication....
func (a *App) showNewPublicationDialog(node *explorerNode) {
	sc := resolveConn(node)
	if !a.requireConn(sc) {
		return
	}
	a.newPublicationDialog().show(sc, node)
}
