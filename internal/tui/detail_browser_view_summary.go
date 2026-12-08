package tui

import (
	"context"
	"strings"

	"github.com/radix29/pgmo"
	dbconn "github.com/radix29/pgms/internal/db"
)

// detail_browser_view_summary.go is what the composite View Details shows
// above its folders (gossms's detail_browser_view_summary.go at
// 1613e24866d7, 7a4eea0): a view's or materialized view's CREATE statement,
// in a read-only editor beside the folder selector.

// viewDefinitionText is node's CREATE VIEW or CREATE MATERIALIZED VIEW as
// pgmo scripts it — the statement alone, schema-qualified, with its options
// and the server's rendering of its query; its triggers, rules and indexes
// are the folders below — or, when it cannot be read, why, as SQL comment
// lines. Called off the UI goroutine with a snapshot.
func viewDefinitionText(ctx context.Context, sc *dbconn.ServerConn, node *explorerNode) string {
	d := node.data
	s := pgmo.NewScripter(sc.Server.DatabaseRef(d.DBName), pgmo.ScriptOptions{SchemaQualify: true})
	script := s.ScriptViewDefinition
	if d.Type == NodeMaterializedView {
		script = s.ScriptMaterializedViewDefinition
	}
	body, err := script(ctx, d.Schema, d.Name)
	if err != nil {
		return definitionErrorText(err)
	}
	if body = strings.TrimSpace(body); body == "" {
		return "-- Definition unavailable."
	}
	return body
}
