package tui

import (
	"context"
	"strings"

	dbconn "github.com/radix29/pgms/internal/db"
)

// detail_browser_module_definition.go is what Object Explorer Details reads
// for a function, procedure, trigger or event trigger (gossms's
// detail_browser_module_definition.go at 1613e24866d7, d049b49 and 959fac1):
// its CREATE statement, shown in place of the record grid
// (detail_browser_object_pane.go). Aggregates and rules keep their record:
// an aggregate has no server-rendered definition, and a rule's is a cell of
// its record already.

// moduleDefinitionText is node's CREATE statement as the server renders it
// — pg_get_functiondef for a routine, pg_get_triggerdef for a trigger;
// pgmo's EventTrigger.Definition for an event trigger, which PostgreSQL has
// no function for — or, when it cannot be read, why, as SQL comment lines.
// Called from a background goroutine: node is a snapshot.
func moduleDefinitionText(ctx context.Context, sc *dbconn.ServerConn, node *explorerNode) string {
	body, err := readModuleDefinition(ctx, sc, node.data)
	if err != nil {
		return definitionErrorText(err)
	}
	if body = strings.TrimRight(body, " \t\r\n"); strings.TrimSpace(body) == "" {
		return "-- Definition unavailable."
	}
	return body
}

// readModuleDefinition reads d's definition through its database's pool. A
// routine is found by its overload's argument types (findFunction), as its
// Properties are.
func readModuleDefinition(ctx context.Context, sc *dbconn.ServerConn, d nodeData) (string, error) {
	switch d.Type {
	case NodeFunction:
		f, err := findFunction(ctx, routineKey{sc: sc, dbName: d.DBName, schema: d.Schema, name: d.Name, args: d.Args})
		if err != nil {
			return "", err
		}
		body, err := f.Body(ctx)
		return body.Definition, err
	case NodeProcedure:
		p, err := findProcedure(ctx, routineKey{sc: sc, dbName: d.DBName, schema: d.Schema, name: d.Name, args: d.Args})
		if err != nil {
			return "", err
		}
		body, err := p.Body(ctx)
		return body.Definition, err
	case NodeTrigger:
		t, err := sc.Server.DatabaseRef(d.DBName).TriggerByName(ctx, d.Schema, d.Table, d.Name)
		if err != nil {
			return "", err
		}
		return t.Definition, nil
	case NodeEventTrigger:
		e, err := sc.Server.DatabaseRef(d.DBName).EventTriggerByName(ctx, d.Name)
		if err != nil {
			return "", err
		}
		return e.Definition(), nil
	}
	return "", nil
}

// definitionErrorText is err as the definition viewer shows it: every line
// a SQL comment, a CR or CRLF line break included (959fac1), so neither the
// screen nor a copy of it reads as SQL.
func definitionErrorText(err error) string {
	message := strings.ReplaceAll(displayError(err).Error(), "\r\n", "\n")
	message = strings.ReplaceAll(message, "\r", "\n")
	return "-- Definition unavailable: " + strings.ReplaceAll(message, "\n", "\n-- ")
}
