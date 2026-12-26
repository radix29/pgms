package cmd

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/cli/spec"
	"github.com/radix29/pgms/internal/objsearch"
)

// The object commands' options (--schema and --name are db table-sizes' and
// server config list's).
const (
	optType          = "type"
	optIn            = "in"
	optIncludeSystem = "include-system"
)

// The object kinds, as `object list --type` takes them and every object
// command's type column and field print them: the Object Explorer folders
// of a schema, and schemas. A partitioned table is a table.
const (
	kindTable            = "table"
	kindView             = "view"
	kindMaterializedView = "materialized_view"
	kindForeignTable     = "foreign_table"
	kindSequence         = "sequence"
	kindFunction         = "function"
	kindProcedure        = "procedure"
	kindAggregate        = "aggregate"
	kindTrigger          = "trigger"
	kindType             = "type"
	kindDomain           = "domain"
	kindSchema           = "schema"
)

// objectKinds is --type's enum, in the order object list prints the kinds.
var objectKinds = []string{kindTable, kindView, kindMaterializedView, kindForeignTable, kindSequence,
	kindFunction, kindProcedure, kindAggregate, kindTrigger, kindType, kindDomain, kindSchema}

// The places object search looks, --in's enum.
const (
	searchName       = "name"
	searchDefinition = "definition"
	searchColumn     = "column"
)

// kindOf is the kind word for pgmo's SearchResult.Type ("materialized
// view" is materialized_view).
func kindOf(searchType string) string { return strings.ReplaceAll(searchType, " ", "_") }

// ObjectCommands is the object group: its node and its read commands.
//
// Ported from gossms's object.go, object_describe.go and objectname.go.
// gossms's synonym kind has no PostgreSQL counterpart; materialized views,
// foreign tables, aggregates and domains are PostgreSQL's own. object
// dependencies, indexes and stats are object_dependencies.go's and
// object_indexes.go's.
func ObjectCommands(d Deps) []*spec.Command {
	nameArg := spec.Arg{Name: "object", Required: true, Format: "schema.name",
		Help: "The object: schema.name, or a name alone when one schema has it; f(int, text) for a routine's " +
			"overload, trg ON schema.table for a trigger"}
	typeOpt := spec.Option{Name: optType, Type: spec.TypeEnum, Enum: objectKinds[:len(objectKinds)-1],
		Help: "The object's kind, when the name is another kind's too"}
	return []*spec.Command{
		{
			Path:    []string{"object"},
			Summary: "List, find and describe the objects in the connection's database",
			Class:   spec.ClassRead,
		},
		{
			Path: []string{"object", "list"},
			Summary: "List objects: tables, views, materialized views, foreign tables, sequences, functions, " +
				"procedures, aggregates, triggers, types, domains, schemas",
			Description: "One row per object of the connection's database (-d, or the profile's), by kind as --type " +
				"lists them, then schema and name. identity is the object as PostgreSQL identifies it, " +
				"schema-qualified, a routine with its argument types and a trigger with its table — what the other " +
				"object commands take. --schema keeps the one schema and --name the names containing the text, " +
				"each folded as PostgreSQL folds an identifier (unquoted lower-cased, \"Quoted\" kept) — no " +
				"wildcards. Objects in the system schemas (pg_catalog, information_schema, pg_toast) and those " +
				"schemas only with --include-system. extension names the extension an object belongs to. A type " +
				"is an enum, composite, range or base type: a table's row type and the array types are left out.",
			Options: append(ConnectOptions(),
				spec.Option{Name: optType, Type: spec.TypeList, Enum: objectKinds, Help: "Only these kinds (default: all)"},
				spec.Option{Name: optSchema, Type: spec.TypeString, Help: "Only objects in this schema (folded as an identifier)"},
				spec.Option{Name: optName, Type: spec.TypeString, Help: "Only names containing this text (folded as an identifier)"},
				spec.Option{Name: optIncludeSystem, Type: spec.TypeBool, Help: "Also list the system schemas and their objects"},
			),
			Class: spec.ClassRead,
			Run:   d.objectList,
			Examples: []string{
				"pgms object list -p dev --type table --schema sales",
				"pgms object list -p dev --type function,procedure --name order -o json",
				"pgms object list -p dev --type view --schema pg_catalog --name stat --include-system",
			},
		},
		{
			Path:    []string{"object", "search"},
			Summary: "Find objects by name, by text in their definition, or by column name",
			Description: "Looks in the connection's database for <text>, outside the system schemas unless " +
				"--include-system. --in name (default) finds the objects object list lists, schemas aside, whose " +
				"name contains the text, folded as an identifier (unquoted lower-cased, \"Quoted\" kept). --in " +
				"definition finds the views, materialized views, functions and procedures whose definition " +
				"contains the text as written, case and all — a view's query as the server renders it, a " +
				"routine's body (a C or internal function has none). --in column finds the columns of tables, " +
				"views, materialized views and foreign tables whose name contains the text, folded as an " +
				"identifier, adding the column and its data type to each row. % and _ are literal. A name may be " +
				"qualified, what is before a dot matched exactly: schema.name, or for a column table.column or " +
				"schema.table.column; \"app.\" finds all of schema app.",
			Args: []spec.Arg{{Name: "text", Help: "The text to find", Required: true}},
			Options: append(ConnectOptions(),
				spec.Option{Name: optIn, Type: spec.TypeEnum, Enum: []string{searchName, searchDefinition, searchColumn},
					Default: searchName, Help: "Where to look"},
				spec.Option{Name: optIncludeSystem, Type: spec.TypeBool, Help: "Also search the system schemas"},
			),
			Class: spec.ClassRead,
			Run:   d.objectSearch,
			Examples: []string{
				`pgms object search -p dev customer`,
				`pgms object search -p dev app.customer`,
				`pgms object search -p dev customer_id --in column`,
				`pgms object search -p dev "now()" --in definition -o json`,
			},
		},
		{
			Path: []string{"object", "describe"},
			Summary: "Describe one object: columns, constraints, indexes and triggers, a routine's parameters, " +
				"a type's or sequence's facts",
			Description: "A record — schema, name, type, identity, oid, owner, isSystem, extension, comment, then " +
				"what the kind adds — and the sets that kind has. A table: sets columns, constraints, indexes, " +
				"triggers. A view: columns, triggers; a materialized view: columns, indexes; a foreign table: " +
				"columns. A function, procedure or aggregate: parameters. A composite type: attributes; a domain: " +
				"constraints. A trigger, sequence, enum or range type is the record alone. The name is looked up " +
				"in the system schemas too (pg_catalog.pg_class). Names in definitions and types are as the " +
				"session's search_path shows them, as psql's \\d shows them.",
			Args:    []spec.Arg{nameArg},
			Options: append(ConnectOptions(), typeOpt),
			Class:   spec.ClassRead,
			Run:     d.objectDescribe,
			Examples: []string{
				"pgms object describe -p dev sales.orders",
				"pgms object describe -p dev sales.orders -o json",
				`pgms object describe -p dev "sales.total(int, date)"`,
				`pgms object describe -p dev "audit ON sales.orders"`,
			},
		},
		{
			Path:    []string{"object", "definition"},
			Summary: "Show the SQL of a view, materialized view, function, procedure or trigger",
			Description: "A record — schema, name, type, identity — and the definition as the server renders it: " +
				"a view's or materialized view's query (pg_get_viewdef), a routine's CREATE OR REPLACE statement " +
				"(pg_get_functiondef), a trigger's CREATE TRIGGER (pg_get_triggerdef). Text prints it after the " +
				"record under an === DEFINITION (n lines) === marker, line breaks kept, and --max-col-width does " +
				"not cut it; JSON gives it as one string. Any other kind is a usage error: pgms script object " +
				"(not yet ported) scripts the rest. Names inside it are as the session's search_path shows them.",
			Args:    []spec.Arg{nameArg},
			Options: append(ConnectOptions(), typeOpt),
			Class:   spec.ClassRead,
			Run:     d.objectDefinition,
			Examples: []string{
				"pgms object definition -p dev sales.order_totals",
				`pgms object definition -p dev "sales.total(int, date)" -o json`,
			},
		},
		d.objectDependenciesCommand(nameArg, typeOpt),
		d.objectIndexesCommand(),
		d.objectStatsCommand(),
	}
}

// connectDatabase connects (connectServer) and is the connection's
// database: what every object command reads in. The caller closes sc.
func (d Deps) connectDatabase(ctx context.Context, inv *spec.Invocation, res *output.Result) (*pgmo.Database, func(), error) {
	sc, err := d.connectServer(ctx, inv, res)
	if err != nil {
		return nil, nil, err
	}
	return sc.Server.DatabaseRef(sc.Server.CurrentDatabase()), sc.Close, nil
}

// systemFilter is --include-system as an ObjectFilter: nil keeps both.
func systemFilter(inv *spec.Invocation) *bool {
	if inv.Values[optIncludeSystem].(bool) {
		return nil
	}
	return new(false)
}

// listedObject is one object list row.
type listedObject struct {
	kind, schema, name, identity, table, extension string
	system                                         bool
}

func (d Deps) objectList(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	res := &output.Result{}
	dbase, done, err := d.connectDatabase(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer done()

	kinds, _ := inv.Values[optType].([]string)
	if len(kinds) == 0 {
		kinds = objectKinds
	}
	f := pgmo.ObjectFilter{System: systemFilter(inv)}
	if s := inv.Values[optSchema].(string); strings.TrimSpace(s) != "" {
		f.Schema = []pgmo.TextCriterion{{Op: pgmo.TextEquals, Value: s}}
	}
	if s := inv.Values[optName].(string); strings.TrimSpace(s) != "" {
		f.Name = []pgmo.TextCriterion{{Op: pgmo.TextContains, Value: s}}
	}
	var rows []listedObject
	if slices.ContainsFunc(kinds, func(k string) bool { return k != kindSchema }) {
		found, err := dbase.Search(ctx, f)
		if err != nil {
			return res, readError(err)
		}
		for _, r := range found {
			if k := kindOf(r.Type); slices.Contains(kinds, k) {
				rows = append(rows, listedObject{k, r.Schema, r.Name, r.Identity, r.Table, r.Extension, r.IsSystem})
			}
		}
	}
	if slices.Contains(kinds, kindSchema) {
		// A schema is in no schema: --schema and --name both match its name,
		// as pgmo's schema listing applies them.
		ss, err := dbase.Schemas(ctx, f)
		if err != nil {
			return res, readError(err)
		}
		for _, s := range ss {
			rows = append(rows, listedObject{kindSchema, "", s.Name, pgsql.QuoteIdent(s.Name), "", s.Extension, s.IsSystem})
		}
	}
	slices.SortStableFunc(rows, func(a, b listedObject) int {
		return cmp.Or(cmp.Compare(slices.Index(objectKinds, a.kind), slices.Index(objectKinds, b.kind)),
			cmp.Compare(a.schema, b.schema), cmp.Compare(a.name, b.name), cmp.Compare(a.identity, b.identity))
	})

	set := output.Set{Columns: []output.Column{
		{Name: "schema", Type: "text", Nullable: true}, {Name: "name", Type: "text"}, {Name: "type", Type: "text"},
		{Name: "identity", Type: "text"}, {Name: "table", Type: "text", Nullable: true},
		{Name: "is_system", Type: "bool"}, {Name: "extension", Type: "text", Nullable: true},
	}}
	for _, r := range rows {
		set.Rows = append(set.Rows, []*string{nonEmpty(r.schema), ptr(r.name), ptr(r.kind), ptr(r.identity),
			nonEmpty(r.table), boolCell(r.system), nonEmpty(r.extension)})
	}
	set.TotalRowCount = len(set.Rows)
	res.Sets = []output.Set{set}
	return res, nil
}

func (d Deps) objectSearch(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	text := inv.Args[0]
	in := inv.Values[optIn].(string)
	if strings.TrimSpace(text) == "" || in != searchDefinition && objsearch.Blank(text) {
		return nil, usageError("the search text is empty", "Give the text to find: pgms object search <text>.")
	}
	var f pgmo.ObjectFilter
	var contains []pgmo.TextCriterion
	if in != searchDefinition {
		name, qualified, err := objsearch.Parse(text, in == searchColumn)
		if err != nil {
			return nil, usageError(fmt.Sprintf("the name %s has too many parts", text), strings.ToUpper(err.Error()[:1])+err.Error()[1:]+".")
		}
		f = qualified
		contains = []pgmo.TextCriterion{{Op: pgmo.TextContains, Value: name}}
	}
	f.System = systemFilter(inv)
	res := &output.Result{}
	dbase, done, err := d.connectDatabase(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer done()

	set := output.Set{Columns: []output.Column{
		{Name: "schema", Type: "text"}, {Name: "name", Type: "text"}, {Name: "type", Type: "text"},
	}}
	switch in {
	case searchColumn:
		found, err := dbase.SearchColumns(ctx, contains, f)
		if err != nil {
			return res, readError(err)
		}
		set.Columns = append(set.Columns, output.Column{Name: "column", Type: "text"},
			output.Column{Name: "column_number", Type: "int2"}, output.Column{Name: "data_type", Type: "text"})
		for _, c := range found {
			set.Rows = append(set.Rows, []*string{ptr(c.Schema), ptr(c.Name), ptr(kindOf(c.Type)), ptr(c.Column),
				ptr(strconv.Itoa(c.Number)), ptr(c.DataType)})
		}
	default:
		var found []pgmo.SearchResult
		if in == searchDefinition {
			found, err = dbase.SearchDefinitions(ctx, text, f)
		} else {
			f.Name = contains
			found, err = dbase.Search(ctx, f)
		}
		if err != nil {
			return res, readError(err)
		}
		set.Columns = append(set.Columns, output.Column{Name: "identity", Type: "text"},
			output.Column{Name: "table", Type: "text", Nullable: true})
		for _, r := range found {
			set.Rows = append(set.Rows, []*string{ptr(r.Schema), ptr(r.Name), ptr(kindOf(r.Type)), ptr(r.Identity),
				nonEmpty(r.Table)})
		}
	}
	set.TotalRowCount = len(set.Rows)
	res.Sets = []output.Set{set}
	return res, nil
}

// lookupObject is the start of every command naming one object: connect to
// the connection's database and resolve inv's object argument there,
// narrowed by --type. The caller closes the connection through the returned
// func.
func (d Deps) lookupObject(ctx context.Context, inv *spec.Invocation, res *output.Result) (*pgmo.Database, *pgmo.SearchResult, func(), error) {
	dbase, done, err := d.connectDatabase(ctx, inv, res)
	if err != nil {
		return nil, nil, nil, err
	}
	kind, _ := inv.Values[optType].(string)
	n, err := parseObjectName(inv.Args[0], dbase.Name)
	if err == nil {
		var o *pgmo.SearchResult
		if o, err = resolveObject(ctx, dbase, n, kind); err == nil {
			return dbase, o, done, nil
		}
	}
	done()
	return nil, nil, nil, err
}

// objectFields is the record every object command starts with.
func objectFields(o *pgmo.SearchResult) []output.Field {
	return []output.Field{
		{Key: "schema", Value: o.Schema},
		{Key: "name", Value: o.Name},
		{Key: "type", Value: kindOf(o.Type)},
		{Key: "identity", Value: o.Identity},
	}
}

func (d Deps) objectDefinition(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	res := &output.Result{}
	dbase, o, done, err := d.lookupObject(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer done()

	var text string
	switch kindOf(o.Type) {
	case kindView:
		var v *pgmo.View
		if v, err = dbase.ViewByName(ctx, o.Schema, o.Name); err == nil {
			text = v.Definition
		}
	case kindMaterializedView:
		var m *pgmo.MaterializedView
		if m, err = dbase.MaterializedViewByName(ctx, o.Schema, o.Name); err == nil {
			text = m.Definition
		}
	case kindFunction, kindProcedure:
		text, err = routineDefinition(ctx, dbase, o)
	case kindTrigger:
		var t *pgmo.Trigger
		if t, err = dbase.TriggerByName(ctx, o.Schema, o.Table, o.Name); err == nil {
			text = t.Definition
		}
	default:
		return res, usageError(fmt.Sprintf("%s (%s) has no definition to show", o.Identity, kindOf(o.Type)),
			"Run `pgms object describe` for its structure; a definition is a view's, materialized view's, "+
				"function's, procedure's or trigger's.")
	}
	if err != nil {
		return res, readError(err)
	}
	res.Fields = append(objectFields(o), output.Field{Key: "definition", Value: text, Verbatim: true})
	return res, nil
}

// routineDefinition is o's CREATE OR REPLACE statement, o a function or
// procedure: the overload o's OID names.
func routineDefinition(ctx context.Context, dbase *pgmo.Database, o *pgmo.SearchResult) (string, error) {
	var body pgmo.RoutineBody
	if kindOf(o.Type) == kindProcedure {
		p, err := findRoutine(ctx, o, dbase.Procedures, func(p *pgmo.Procedure) pgmo.OID { return p.OID })
		if err != nil {
			return "", err
		}
		body, err = p.Body(ctx)
		return body.Definition, err
	}
	f, err := findRoutine(ctx, o, dbase.Functions, func(f *pgmo.Function) pgmo.OID { return f.OID })
	if err != nil {
		return "", err
	}
	body, err = f.Body(ctx)
	return body.Definition, err
}

// findRoutine reads the overload of o, a routine, that o's OID names,
// listing schema.name's overloads (pgmo's ByName reads refuse an overloaded
// name without its argument types).
func findRoutine[T any](ctx context.Context, o *pgmo.SearchResult,
	list func(context.Context, pgmo.ObjectFilter) ([]T, error), oid func(T) pgmo.OID) (T, error) {
	var zero T
	items, err := list(ctx, pgmo.ObjectFilter{
		Name:   []pgmo.TextCriterion{{Op: pgmo.TextEquals, Value: pgsql.QuoteIdent(o.Name)}},
		Schema: []pgmo.TextCriterion{{Op: pgmo.TextEquals, Value: pgsql.QuoteIdent(o.Schema)}},
	})
	if err != nil {
		return zero, err
	}
	for _, it := range items {
		if oid(it) == o.OID {
			return it, nil
		}
	}
	return zero, fmt.Errorf("%s: %w (dropped since it was found)", o.Identity, pgmo.ErrNotFound)
}
