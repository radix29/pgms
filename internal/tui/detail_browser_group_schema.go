package tui

import (
	"context"
	"slices"
	"strconv"
	"strings"

	dbconn "github.com/radix29/pgms/internal/db"
)

// detail_browser_group_schema.go is Object Explorer Details under Group by
// Schema (explorer_group_schema.go; gossms's
// detail_browser_group_schema.go at 765e0891e2a3): a grouped folder lists its
// schemas, and a NodeSchemaGroup lists its objects with the columns of the
// folder it groups.
//
// Both run the folder's own Details read and narrow or count its rows, never
// the tree's loaded children: the pane answers for a folder the tree has not
// expanded, and a reload of the folder (which Invalidates it) is reflected
// without the pane waiting on the tree. The toggle invalidates every grouped
// folder and group (App.toggleGroupBySchema), since a cached entry is keyed
// by node and was built in the other mode.

// groupedFolderColumns are a grouped folder's Details columns: one row per
// schema holding at least one of its objects, counted.
var groupedFolderColumns = []string{"Name", "Objects"}

// schemaGroupFolder is the folder a NodeSchemaGroup stands in for, as a
// snapshot the fetch goroutine can read: the folder's type, label and
// filter, the group's database and connection, and no Schema, so the
// folder's loader lists exactly what it does for the folder itself. UI
// goroutine only.
func schemaGroupFolder(group *explorerNode) *explorerNode {
	snap := group.snapshot()
	snap.data.Type = group.data.GroupOf
	snap.data.Schema = ""
	snap.data.Filter = nil
	if group.Parent != nil {
		snap.label = group.Parent.label
		snap.data.Filter = group.Parent.data.Filter
	}
	return snap
}

// schemaGroupDetails is a NodeSchemaGroup as its folder would show, narrowed
// to the group's schema.
func schemaGroupDetails(ctx context.Context, sc *dbconn.ServerConn, folder *explorerNode, schema string) *detailResult {
	r := folderDetails(loaderCtx{ctx: ctx, sc: sc}, folder)
	if r.err == nil {
		r.rows, r.objs = rowsInSchema(r.rows, r.objs, schema)
	}
	return r
}

// rowsInSchema keeps the rows whose object is in schema, with their
// objects. The objects are what say which schema a row is in: a
// Name cell is only a rendering. A sub-folder row (System Tables) has no
// schema and is dropped, as the tree leaves it in the folder.
func rowsInSchema(rows [][]string, objs []nodeData, schema string) ([][]string, []nodeData) {
	if len(objs) != len(rows) {
		return nil, nil
	}
	var keptRows [][]string
	var keptObjs []nodeData
	for i, o := range objs {
		if o.Schema == schema {
			keptRows = append(keptRows, rows[i])
			keptObjs = append(keptObjs, o)
		}
	}
	return keptRows, keptObjs
}

// groupedFolderDetails is a grouped folder as its schemas, each with its
// object count, in the tree's order. Each row stands for the group, so a
// double-click drills into it.
func groupedFolderDetails(ctx context.Context, sc *dbconn.ServerConn, folder *explorerNode) *detailResult {
	r := folderDetails(loaderCtx{ctx: ctx, sc: sc}, folder)
	if r.err != nil {
		return r
	}
	rows, objs := schemaCountRows(folder.data, r.objs)
	return &detailResult{cols: groupedFolderColumns, rows: rows, objs: objs}
}

// schemaCountRows is one {schema, count} row per schema among objs, ordered
// as applyGrouping orders the tree's groups: case-insensitively, first seen
// breaking ties; and the group node each row stands for, keyed as
// ObjectExplorer.schemaGroup keys it. Objects without a schema (a System
// sub-folder) are not counted, as the tree leaves them in the folder.
func schemaCountRows(folder nodeData, objs []nodeData) ([][]string, []nodeData) {
	var schemas []string
	counts := map[string]int{}
	for _, o := range objs {
		if o.Schema == "" {
			continue
		}
		if counts[o.Schema] == 0 {
			schemas = append(schemas, o.Schema)
		}
		counts[o.Schema]++
	}
	slices.SortStableFunc(schemas, func(a, b string) int {
		return strings.Compare(strings.ToLower(a), strings.ToLower(b))
	})
	rows := make([][]string, len(schemas))
	groups := make([]nodeData, len(schemas))
	for i, s := range schemas {
		rows[i] = []string{s, strconv.Itoa(counts[s])}
		groups[i] = nodeData{Type: NodeSchemaGroup, DBName: folder.DBName, Schema: s, GroupOf: folder.Type}
	}
	return rows, groups
}
