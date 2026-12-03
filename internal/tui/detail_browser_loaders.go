package tui

import (
	"context"
	"fmt"
	"slices"
	"strconv"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	dbconn "github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/core"
)

// detail_browser_loaders.go is what Object Explorer Details reads for a node
// (gossms's fetchNodeDetails and its per-family loaders): the server's
// record, a folder's list of its objects, an object's Property/Value
// record. Both lists and records come from the tree's own loaders — the
// rows each object carries (detail_browser_rows.go) — re-run by the pane,
// so what the pane shows is as fresh as its fetch, not as the tree's last
// expand.

// detailListing is, for an object node, a snapshot of the folder whose
// loader lists it, narrowed to that object where the folder takes a filter:
// Name equal to the object's (and Schema to its schema), on top of the
// folder's own filter. One small read rather than the whole folder's for
// every arrow key through it. nil for a folder or the server root, which
// read themselves. UI goroutine only, as it reads the tree.
func detailListing(n *explorerNode) *explorerNode {
	if isContainerNode(n.data.Type) {
		return nil
	}
	p := n.listingParent()
	if p == nil {
		return nil
	}
	snap := p.snapshot()
	snap.data.Filter = narrowFilter(p.data.Filter, p.data.Type, n.data)
	return snap
}

// narrowFilter is f narrowed to the object d in a folder of type t, or f
// itself when the folder takes no filter. A stored name is passed quoted,
// which folds back to it exactly; a setting's bare, as pgmo compares one
// case-insensitively, as the server does.
func narrowFilter(f *nodeFilter, t NodeType, d nodeData) *nodeFilter {
	props := filterProps(t)
	if len(props) == 0 {
		return f
	}
	var out nodeFilter
	if f != nil {
		out.criteria = append(out.criteria, f.criteria...)
	}
	for _, p := range props {
		switch {
		case p.id == fpName:
			name := pgsql.QuoteIdent(d.Name)
			if t == NodeSettings {
				name = d.Name
			}
			out.criteria = append(out.criteria, filterCriterion{prop: p, op: opEquals, value: name})
		case p.id == fpSchema && d.Schema != "":
			out.criteria = append(out.criteria, filterCriterion{prop: p, op: opEquals, value: pgsql.QuoteIdent(d.Schema)})
		}
	}
	return &out
}

// fetchNodeDetails reads node's Details. Called from a background goroutine,
// so it must not touch DetailBrowser or other UI state: node and listing are
// snapshots (see detailListing). ctx bounds the whole call.
func fetchNodeDetails(ctx context.Context, sc *dbconn.ServerConn, node, listing *explorerNode) *detailResult {
	l := loaderCtx{ctx: ctx, sc: sc}
	switch {
	case node.data.Type == NodeServer:
		return serverDetails(l, node)
	case isContainerNode(node.data.Type):
		return folderDetails(l, node)
	case listing != nil:
		return objectDetails(l, node, listing)
	}
	return &detailResult{cols: propertyValueColumns, rows: node.detailProps(nil)}
}

// folderDetails lists a folder's children as its loader builds them: one row
// each, an object's its cells, a sub-folder's (a System folder) its label.
// The rows are objects, so the drill-down finds each in the tree. A folder
// with size columns (sizeColumns) has them "…", for the fetch to fill.
func folderDetails(l loaderCtx, folder *explorerNode) *detailResult {
	cols := folderColumns(folder.data.Type)
	load, ok := childLoaders[folder.data.Type]
	if !ok {
		return &detailResult{cols: cols}
	}
	children, err := load(l, folder)
	if err != nil {
		return &detailResult{err: err}
	}
	sizeCols, fill := sizeColumns(l, folder)
	rows := make([][]string, 0, len(children))
	objs := make([]nodeData, 0, len(children))
	for _, c := range children {
		row := c.detailRow(cols)
		if fill != nil {
			// A copy: the fill writes into the row, and detailRow returns
			// the node's own cells.
			row = slices.Concat(row, fill.fillCells(c.data.Type))
		}
		rows = append(rows, row)
		objs = append(objs, c.data)
	}
	return &detailResult{cols: slices.Concat(cols, sizeCols), rows: rows, objs: objs, fill: fill}
}

// objectDetails is an object's record: its folders first, where it has any
// (a database's, a table's), as the drill-down rows SSMS lists them as, then
// its properties as its listing reads them now. An object the listing no
// longer has was dropped or renamed since the tree read it.
func objectDetails(l loaderCtx, node, listing *explorerNode) *detailResult {
	load, ok := childLoaders[listing.data.Type]
	if !ok {
		return &detailResult{cols: propertyValueColumns, rows: node.detailProps(nil)}
	}
	children, err := load(l, listing)
	if err != nil {
		return &detailResult{err: err}
	}
	key := node.data.key()
	for _, c := range children {
		if c.data.key() != key {
			continue
		}
		rows := childFolderRows(l.ctx, l.sc, node)
		rows = append(rows, c.detailProps(folderColumns(listing.data.Type))...)
		r := &detailResult{cols: propertyValueColumns, rows: rows}
		if node.data.Type == NodeDatabase {
			addDatabaseUsage(l, node.data.DBName, r)
		}
		return r
	}
	return &detailResult{err: fmt.Errorf("%s %s no longer exists — refresh %s",
		nodeTypeName(node.data.Type), node.label, listing.label)}
}

// addDatabaseUsage adds to a database's record r its size and the chart
// strip: two reads in the database's own pool, each read on demand as the
// server stats every file. A database that takes no connections (template0)
// answers neither: its size is then Database.Size's, read from this
// connection as the Databases folder's is, and the strip is left off, as
// the properties are still worth showing. A read that did answer keeps its
// bar; a size no read answers is N/A.
func addDatabaseUsage(l loaderCtx, dbName string, r *detailResult) {
	d := l.database(dbName)
	size := "N/A"
	var spp *pgmo.DatabaseSpace
	if sp, err := d.SpaceByKind(l.ctx); err == nil {
		size, spp = core.FormatBytes(sp.Total), &sp
	} else if n, err := d.Size(l.ctx); err == nil {
		size = core.FormatBytes(n)
	}
	var rowsp *pgmo.TupleCounts
	if rows, err := d.TupleCounts(l.ctx); err == nil {
		rowsp = &rows
	}
	r.rows = append(r.rows, []string{"Size", size})
	r.charts = databaseCharts(spp, rowsp)
}

// serverDetails is the server node's record: its folders, then what
// pgmo.ServerInfo reads of the cluster.
func serverDetails(l loaderCtx, node *explorerNode) *detailResult {
	info, err := l.sc.Server.Info(l.ctx)
	if err != nil {
		return &detailResult{err: err}
	}
	path := func(p string) string {
		if info.PathsHidden {
			return "N/A (needs pg_read_all_settings)"
		}
		return p
	}
	managed := string(info.Managed)
	if managed == "" {
		managed = "None detected"
	}
	rows := childFolderRows(l.ctx, l.sc, node)
	rows = append(rows, [][]string{
		{"Name", node.label},
		{"Version", info.VersionString},
		{"Server", info.Banner},
		{"In Recovery", boolStr(info.InRecovery)},
		{"Max Connections", strconv.Itoa(info.MaxConnections)},
		{"Superuser Reserved Connections", strconv.Itoa(info.SuperuserReservedConnections)},
		{"Start Time", formatTime(info.StartTime)},
		{"Configuration Loaded", formatTime(info.ConfigLoadTime)},
		{"Cluster Name", info.ClusterName},
		{"Server Encoding", info.Encoding},
		{"Data Checksums", boolStr(info.DataChecksums)},
		{"Data Directory", path(info.DataDirectory)},
		{"Configuration File", path(info.ConfigFile)},
		{"HBA File", path(info.HBAFile)},
		{"Managed Service", managed},
	}...)
	return &detailResult{cols: propertyValueColumns, rows: rows}
}
