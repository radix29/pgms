package tui

import (
	"context"
	"math"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/propsheet"
)

// new_database_dialog.go is New Database (P8.7b, the server node and the
// Databases folder), after gossms ffa8e8b6afc7 (new_database_dialog.go,
// new_database_pages.go): General (name, owner, template, encoding and
// locale, default tablespace, strategy), Options (connections, template
// flag) — one CREATE DATABASE — then Privileges and Comment. Needs CREATEDB
// (gate.DatabaseCreateRights). PostgreSQL has no files or filegroups to
// place, and the options a database is created with are its template's,
// so every row left at "(template's)" is left out of the statement.

// templateDefaultItem is a picker's "leave the clause off" entry: the value
// comes from the template database.
const templateDefaultItem = "(template's)"

// ndbPrefetch is everything New Database reads before it opens.
type ndbPrefetch struct {
	existing nameSet
	// templates lists the databases that may be cloned, template1 first (the
	// default), then the other templates, then the rest — which only their
	// owner or a superuser may copy, and only while nobody is connected.
	templates   []string
	tablespaces []string
	roles       []*pgmo.Role
}

func fetchNewDatabasePrefetch(ctx context.Context, sc *db.ServerConn, _ fetchScope) (*ndbPrefetch, error) {
	dbs, err := sc.Server.Databases(ctx, pgmo.ObjectFilter{})
	if err != nil {
		return nil, err
	}
	tss, err := sc.Server.Tablespaces(ctx, pgmo.ObjectFilter{})
	if err != nil {
		return nil, err
	}
	roles, err := sc.Server.Roles(ctx, pgmo.ObjectFilter{})
	if err != nil {
		return nil, err
	}
	pf := &ndbPrefetch{existing: namesOf(dbs, func(d *pgmo.Database) string { return d.Name }), roles: roles}
	pf.templates = databaseTemplates(dbs)
	pf.tablespaces = []string{templateDefaultItem}
	for _, t := range tss {
		// pg_global holds the shared catalogs alone: CREATE DATABASE refuses it.
		if t.Name != "pg_global" {
			pf.tablespaces = append(pf.tablespaces, t.Name)
		}
	}
	return pf, nil
}

// databaseTemplates is the Template picker's items: template1 first (what
// CREATE DATABASE names no template for), the other templates, then the
// other databases, each group in the server's order.
func databaseTemplates(dbs []*pgmo.Database) []string {
	items := []string{"template1"}
	for _, pass := range []bool{true, false} {
		for _, d := range dbs {
			if d.IsTemplate == pass && d.Name != "template1" {
				items = append(items, d.Name)
			}
		}
	}
	return items
}

// NewDatabaseDialog is the New Database dialog.
type NewDatabaseDialog struct {
	newObjectDialog[ndbPrefetch]
}

// NewNewDatabaseDialog creates the dialog and wires its callbacks.
func NewNewDatabaseDialog(app *App) *NewDatabaseDialog {
	d := &NewDatabaseDialog{}
	d.init(app, newObjectConfig[ndbPrefetch]{
		title: "New Database",
		noun:  "Database",
		pages: []string{"General", "Options", "Privileges", "Comment"},
		fetch: fetchNewDatabasePrefetch,
		build: d.build,
		// Is template decides which folder lists it.
		refresh: func(sc *db.ServerConn) {
			app.explorer.ReloadFolders(sc, folderOf("", NodeDatabases, NodeTemplateDatabases))
		},
	})
	return d
}

// ndbRows are the General and Options pages' rows, which the request is read
// from.
type ndbRows struct {
	name, encoding, locale, collate, ctype, icuLocale, icuRules, builtinLocale *propsheet.TextRow
	owner, template, provider, tablespace, strategy                            *propsheet.SelectRow
	allowConn, isTemplate                                                      *propsheet.CheckRow
	connLimit                                                                  *propsheet.TextRow
}

// databaseProviders is the Locale provider picker's items on a server at v:
// builtin is 17's.
func databaseProviders(v pgmo.ServerVersion) []string {
	items := []string{templateDefaultItem, pgmo.LocaleProviderLibc.String(), pgmo.LocaleProviderICU.String()}
	if v >= pgmo.PostgreSQL17 {
		items = append(items, pgmo.LocaleProviderBuiltin.String())
	}
	return items
}

// databaseStrategies is the Strategy picker's items.
var databaseStrategies = []string{"(server's: WAL_LOG)", string(pgmo.DatabaseStrategyWALLog), string(pgmo.DatabaseStrategyFileCopy)}

func (d *NewDatabaseDialog) build(pf *ndbPrefetch) {
	sc := d.sc
	v := sc.Server.Version()
	var r ndbRows
	r.name = newNameRow("Name")
	r.owner = ownerPicker(pf.roles)
	r.template = propsheet.Select("Template", pf.templates, 0)
	r.tablespace = propsheet.Select("Default tablespace", pf.tablespaces, 0)
	r.strategy = propsheet.Select("Strategy", databaseStrategies, 0)
	r.encoding = propsheet.Text("Encoding", "", 16)
	r.provider = propsheet.Select("Locale provider", databaseProviders(v), 0)
	r.locale = propsheet.Text("Locale", "", 24)
	r.collate = propsheet.Text("LC_COLLATE", "", 24)
	r.ctype = propsheet.Text("LC_CTYPE", "", 24)
	r.icuLocale = propsheet.Text("ICU locale", "", 24)
	r.icuRules = propsheet.Text("ICU rules", "", 24)
	r.builtinLocale = propsheet.Text("Builtin locale", "", 24)
	r.allowConn = propsheet.Check("Allow connections", true)
	r.isTemplate = propsheet.Check("Is template", false)
	r.connLimit = propsheet.Int("Connection limit", -1, -1, math.MaxInt32, "(-1: no limit)")

	locale := []propsheet.Row{
		propsheet.Section("Encoding and locale"),
		r.encoding, r.provider, r.locale, r.collate, r.ctype, r.icuLocale,
	}
	if v >= pgmo.PostgreSQL16 {
		locale = append(locale, r.icuRules)
	}
	if v >= pgmo.PostgreSQL17 {
		locale = append(locale, r.builtinLocale)
	}
	locale = append(locale, propsheet.Note("Leave a field blank for the template's. An encoding or locale other than the template's needs template0. "+
		"Locale sets LC_COLLATE and LC_CTYPE, and the provider's own locale too; the others set one each."))
	rows := []propsheet.Row{
		propsheet.Section("Database"),
		r.name,
		r.owner,
		r.template,
		r.tablespace,
		r.strategy,
		propsheet.Note(newNameNote),
		propsheet.Note(ownerNote + " A database other than a template is copied only by its owner, and only while nobody is connected to it."),
	}
	d.forms[0] = propsheet.NewForm(append(rows, locale...)...)
	d.forms[1] = propsheet.NewForm(
		propsheet.Section("Connections"),
		r.allowConn,
		r.connLimit,
		propsheet.Section("Template"),
		r.isTemplate,
		propsheet.Note("A template may be cloned by any role with CREATEDB; it is listed under Template Databases."),
	)

	var req pgmo.CreateDatabaseRequest
	d.objectName = func() string { return pgsql.QuoteIdent(typedName(r.name)) }
	d.preflight = func() error {
		name := typedName(r.name)
		if err := checkNewName("database", name, pf.existing.has, ""); err != nil {
			return err
		}
		if err := r.connLimit.Validate(); err != nil {
			return err
		}
		req = newDatabaseRequest(name, r)
		return nil
	}
	d.applyFns[0] = func(ctx context.Context) error {
		_, err := sc.Server.CreateDatabase(ctx, req)
		return err
	}
	ref := func() *pgmo.Database { return sc.Server.DatabaseRef(req.Name) }
	d.forms[2], d.applyFns[2] = newPrivilegesForm(pf.roles, pgmo.SecurableDatabase,
		func(ctx context.Context, c pgmo.PrivilegeChange) error {
			return sc.Server.ApplyPrivileges(ctx, ref().Securable(), c)
		})
	d.forms[3], d.applyFns[3] = newCommentForm(func(ctx context.Context, text string) error {
		return ref().SetComment(ctx, text)
	})
}

// newDatabaseRequest reads the rows into CREATE DATABASE: a field left blank
// or at "(template's)", and an option left as the server's default, is left
// out.
func newDatabaseRequest(name string, r ndbRows) pgmo.CreateDatabaseRequest {
	text := func(row *propsheet.TextRow) string { return strings.TrimSpace(row.Value()) }
	req := pgmo.CreateDatabaseRequest{
		Name:          name,
		Owner:         pickedOwner(r.owner),
		Encoding:      text(r.encoding),
		Locale:        text(r.locale),
		Collate:       text(r.collate),
		CType:         text(r.ctype),
		ICULocale:     text(r.icuLocale),
		ICURules:      text(r.icuRules),
		BuiltinLocale: text(r.builtinLocale),
	}
	// template1 is what CREATE DATABASE copies naming none.
	if t := r.template.Value(); t != "template1" {
		req.Template = t
	}
	if t := r.tablespace.Value(); t != templateDefaultItem {
		req.Tablespace = t
	}
	if r.strategy.Selected() > 0 {
		req.Strategy = pgmo.DatabaseStrategy(r.strategy.Value())
	}
	switch r.provider.Value() {
	case pgmo.LocaleProviderLibc.String():
		req.LocaleProvider = pgmo.LocaleProviderLibc
	case pgmo.LocaleProviderICU.String():
		req.LocaleProvider = pgmo.LocaleProviderICU
	case pgmo.LocaleProviderBuiltin.String():
		req.LocaleProvider = pgmo.LocaleProviderBuiltin
	}
	if !r.allowConn.Checked() {
		req.AllowConnections = new(false)
	}
	if r.isTemplate.Checked() {
		req.IsTemplate = new(true)
	}
	if n, err := r.connLimit.IntValue(); err == nil && n != -1 {
		req.ConnectionLimit = new(int(n))
	}
	return req
}

// showNewDatabaseDialog is the server node's and the Databases folder's New
// Database....
func (a *App) showNewDatabaseDialog(node *explorerNode) {
	sc := resolveConn(node)
	if !a.requireConn(sc) {
		return
	}
	a.newDatabaseDialog().show(sc, "")
}
