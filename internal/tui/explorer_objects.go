package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/radix29/pgmo"
)

// explorer_objects.go is the database-scope half of Object Explorer's
// loaders: a database's folders and the objects each lists. A folder is read
// through its database's own pool (pgmo opens it on first use, capped and
// least-recently-used, D13), since PostgreSQL binds a connection to one
// database.
//
// The layout is goSSMS's: each family is one folder of schema.name rows, its
// system objects (pg_catalog, information_schema, pg_toast, every session's
// pg_temp_N) in a "System …" folder first, as SSMS's System Tables. Which
// objects are system is pgmo's ObjectFilter.System, never a test here
// (docs/db-rules.md). An extension's members are user objects, shown with the
// extension's name after them.

// databaseFolders is a database's folders, in tree order.
var databaseFolders = []NodeType{
	NodeSchemas, NodeTables, NodeViews, NodeMaterializedViews, NodeForeignTables,
	NodeFunctions, NodeProcedures, NodeAggregates, NodeSequences, NodeDataTypes,
	NodeDomains, NodeExtensions, NodeEventTriggers, NodeForeignDataWrappers,
}

// loadDatabaseChildren is a database's folders. A database no one may connect
// to (datallowconn false: template0, one closed with ALTER DATABASE; or one a
// failed DROP left invalid) gets a note saying so instead: each folder would
// dial it and fail with the server's less helpful refusal.
func loadDatabaseChildren(l loaderCtx, node *explorerNode) ([]*explorerNode, error) {
	if node.data.Disabled {
		return nil, fmt.Errorf("database %q does not allow connections", node.data.DBName)
	}
	return l.folders(node.data.DBName, databaseFolders...), nil
}

// lister is a pgmo.Database listing method expression, such as
// (*pgmo.Database).Tables.
type lister[T any] func(*pgmo.Database, context.Context, pgmo.ObjectFilter) ([]T, error)

// familyLoader lists one family's folder through list. When systemFolder is
// a folder type, the folder is the user half: the objects not in a system
// schema, after a systemFolder node. When systemFolder is zero (NodeServer,
// never a folder), every object is listed: the family has no system objects
// worth a folder of their own, and a session's temporary ones stay in view.
func familyLoader[T any](list lister[T], filter pgmo.ObjectFilter, systemFolder NodeType, toNode func(l loaderCtx, dbName string, it T) *explorerNode) childLoader {
	return func(l loaderCtx, node *explorerNode) ([]*explorerNode, error) {
		dbName := node.data.DBName
		items, err := listChildren(
			func() ([]T, error) { return list(l.database(dbName), l.ctx, filter) },
			func(it T) *explorerNode { return toNode(l, dbName, it) })
		if err != nil || systemFolder == NodeServer {
			return items, err
		}
		return append([]*explorerNode{l.folder(systemFolder, dbName)}, items...), nil
	}
}

// systemHalf is the filter and system folder of a family with a System
// folder: the System folder's own listing when system is set (no further
// folder), the user one otherwise.
func systemHalf(system bool, folder NodeType) (pgmo.ObjectFilter, NodeType) {
	f := pgmo.ObjectFilter{System: &system}
	if system {
		return f, NodeServer
	}
	return f, folder
}

// memberLabel is label marked with the extension owning the object, if any.
func memberLabel(label, extension string) string {
	if extension == "" {
		return label
	}
	return label + " [" + extension + "]"
}

// schemaNode is the node of a schema-scoped object, labelled schema.name.
func (l loaderCtx) schemaNode(t NodeType, dbName, schema, name, extension string) *explorerNode {
	n := l.node(memberLabel(schema+"."+name, extension), t, schema, name, dbName)
	n.data.Extension = extension
	return n
}

// routineNode is the node of a function, procedure or aggregate: labelled
// with its arguments (pg_get_function_identity_arguments), since overloads
// share a name, and keyed by their types.
func (l loaderCtx) routineNode(t NodeType, dbName string, r *pgmo.RoutineIdentity, extension string) *explorerNode {
	n := l.schemaNode(t, dbName, r.Schema, r.Name, extension)
	n.label = memberLabel(r.Schema+"."+r.Name+"("+r.IdentityArguments+")", extension)
	n.data.Args = strings.Join(r.ArgumentTypeNames, ", ")
	return n
}

func schemasLoader(system bool) childLoader {
	f, sys := systemHalf(system, NodeSystemSchemas)
	return familyLoader((*pgmo.Database).Schemas, f, sys, func(l loaderCtx, dbName string, s *pgmo.Schema) *explorerNode {
		n := l.node(memberLabel(s.Name, s.Extension), NodeSchema, "", s.Name, dbName)
		n.data.Extension = s.Extension
		return n
	})
}

// tablesLoader lists ordinary and partitioned tables. A partition is left to
// its parent's Partitions folder (explorer_relations.go): a table split by
// day can have thousands, which would bury the tables themselves.
func tablesLoader(system bool) childLoader {
	f, sys := systemHalf(system, NodeSystemTables)
	return familyLoader((*pgmo.Database).Tables, f, sys, func(l loaderCtx, dbName string, t *pgmo.Table) *explorerNode {
		if t.IsPartition {
			return nil
		}
		n := l.schemaNode(NodeTable, dbName, t.Schema, t.Name, t.Extension)
		n.data.Partitioned = t.IsPartitioned()
		return n
	})
}

func viewsLoader(system bool) childLoader {
	f, sys := systemHalf(system, NodeSystemViews)
	return familyLoader((*pgmo.Database).Views, f, sys, func(l loaderCtx, dbName string, v *pgmo.View) *explorerNode {
		return l.schemaNode(NodeView, dbName, v.Schema, v.Name, v.Extension)
	})
}

var loadMaterializedViewsChildren = familyLoader((*pgmo.Database).MaterializedViews, pgmo.ObjectFilter{}, NodeServer,
	func(l loaderCtx, dbName string, v *pgmo.MaterializedView) *explorerNode {
		return l.schemaNode(NodeMaterializedView, dbName, v.Schema, v.Name, v.Extension)
	})

// loadForeignTablesChildren leaves a foreign partition to its parent's
// Partitions folder, as tablesLoader does.
var loadForeignTablesChildren = familyLoader((*pgmo.Database).ForeignTables, pgmo.ObjectFilter{}, NodeServer,
	func(l loaderCtx, dbName string, t *pgmo.ForeignTable) *explorerNode {
		if t.IsPartition {
			return nil
		}
		return l.schemaNode(NodeForeignTable, dbName, t.Schema, t.Name, t.Extension)
	})

func functionsLoader(system bool) childLoader {
	f, sys := systemHalf(system, NodeSystemFunctions)
	return familyLoader((*pgmo.Database).Functions, f, sys, func(l loaderCtx, dbName string, fn *pgmo.Function) *explorerNode {
		return l.routineNode(NodeFunction, dbName, &fn.RoutineIdentity, fn.Extension)
	})
}

var loadProceduresChildren = familyLoader((*pgmo.Database).Procedures, pgmo.ObjectFilter{}, NodeServer,
	func(l loaderCtx, dbName string, p *pgmo.Procedure) *explorerNode {
		return l.routineNode(NodeProcedure, dbName, &p.RoutineIdentity, p.Extension)
	})

func aggregatesLoader(system bool) childLoader {
	f, sys := systemHalf(system, NodeSystemAggregates)
	return familyLoader((*pgmo.Database).Aggregates, f, sys, func(l loaderCtx, dbName string, a *pgmo.Aggregate) *explorerNode {
		return l.routineNode(NodeAggregate, dbName, &a.RoutineIdentity, a.Extension)
	})
}

var loadSequencesChildren = familyLoader((*pgmo.Database).Sequences, pgmo.ObjectFilter{}, NodeServer,
	func(l loaderCtx, dbName string, s *pgmo.Sequence) *explorerNode {
		return l.schemaNode(NodeSequence, dbName, s.Schema, s.Name, s.Extension)
	})

func typesLoader(system bool) childLoader {
	f, sys := systemHalf(system, NodeSystemDataTypes)
	return familyLoader((*pgmo.Database).Types, f, sys, func(l loaderCtx, dbName string, t *pgmo.Type) *explorerNode {
		return l.schemaNode(NodeDataType, dbName, t.Schema, t.Name, t.Extension)
	})
}

func domainsLoader(system bool) childLoader {
	f, sys := systemHalf(system, NodeSystemDomains)
	return familyLoader((*pgmo.Database).Domains, f, sys, func(l loaderCtx, dbName string, d *pgmo.Domain) *explorerNode {
		return l.schemaNode(NodeDomain, dbName, d.Schema, d.Name, d.Extension)
	})
}

var loadExtensionsChildren = familyLoader((*pgmo.Database).Extensions, pgmo.ObjectFilter{}, NodeServer,
	func(l loaderCtx, dbName string, e *pgmo.Extension) *explorerNode {
		return l.node(e.Name, NodeExtension, "", e.Name, dbName)
	})

// loadEventTriggersChildren marks a disabled event trigger, which fires on
// nothing, as gossms marks a disabled DDL trigger.
var loadEventTriggersChildren = familyLoader((*pgmo.Database).EventTriggers, pgmo.ObjectFilter{}, NodeServer,
	func(l loaderCtx, dbName string, t *pgmo.EventTrigger) *explorerNode {
		disabled := t.Enabled == pgmo.TriggerDisabled
		n := l.node(disabledLabel(memberLabel(t.Name, t.Extension), disabled), NodeEventTrigger, "", t.Name, dbName)
		n.data.Extension, n.data.Disabled = t.Extension, disabled
		return n
	})

var loadForeignDataWrappersChildren = familyLoader((*pgmo.Database).ForeignDataWrappers, pgmo.ObjectFilter{}, NodeServer,
	func(l loaderCtx, dbName string, w *pgmo.ForeignDataWrapper) *explorerNode {
		n := l.node(memberLabel(w.Name, w.Extension), NodeForeignDataWrapper, "", w.Name, dbName)
		n.data.Extension = w.Extension
		return n
	})
