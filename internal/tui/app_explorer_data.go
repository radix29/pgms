package tui

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/controls"
)

// app_explorer_data.go is the App's side of Object Explorer: loading a
// node's children in the background, what a selection does, and the context
// menu (gossms's app_explorer_data.go, the parts whose action exists).

// childFetchTimeout bounds one Object Explorer expand/refresh: enough for a
// slow server, short enough that a dead connection doesn't leave
// "Loading..." forever.
const childFetchTimeout = 30 * time.Second

// loadChildren loads an explorer node's children in the background. A load
// already in flight (double expand, Refresh during load) is cancelled by the
// node's latest, which also discards its late result.
//
// A retired node (replaced by a Reload, expanded from its stale row) isn't
// loaded; SetChildren would refuse it.
func (a *App) loadChildren(node *explorerNode) {
	if node.Retired() {
		return
	}
	sc := resolveConn(node)
	if sc == nil || sc.Server == nil {
		// What fetchChildren answers too; nothing to read, so no goroutine.
		a.explorer.SetChildren(node, []*explorerNode{errExplorerNode(errNotConnected)})
		return
	}
	ctx, seq := node.load.BeginTimeout(sc.Server.Context(), childFetchTimeout)
	// The fetch reads a snapshot; node itself is used only by the posted
	// callback on the UI goroutine.
	snap := node.snapshot()
	// safegoRepair, not safego: the node is latched at "Loading..." and only
	// SetChildren below clears it. A panic skips the posted callback, so
	// without repair the node spins silently until re-expanded.
	a.safegoRepair("loading Object Explorer children", func() { a.childFetchPanicked(node, seq) }, func() {
		children := a.fetchChildren(ctx, snap)
		a.postAndWake(func() {
			if !node.load.Done(seq) {
				return // superseded by a newer fetch for this node
			}
			a.explorer.SetChildren(node, children)
		})
	})
}

// errChildFetchPanicked is shown when a loader panicked; the stack is already
// logged (see reportPanic).
var errChildFetchPanicked = errors.New("loading failed unexpectedly — see the log for details")

// childFetchPanicked ends a panicked load, replacing "Loading..." with an
// error note like an ordinary loader failure. SetChildren marks the node
// Loaded, so Refresh retries, as with ordinary errors. Guarded by seq like the
// success path, so a newer expand's children aren't overwritten.
func (a *App) childFetchPanicked(node *explorerNode, seq int) {
	if !node.load.Done(seq) {
		return
	}
	a.explorer.SetChildren(node, []*explorerNode{errExplorerNode(errChildFetchPanicked)})
}

func (a *App) onNodeSelected(node *explorerNode) {
	a.setStatus(a.nodePath(node))
	a.primeDatabasePrivileges(node)
	a.detailBrowser.ShowNodeDetails(a, node)
}

// onNodeReselected is onNodeSelected for a selection Object Explorer moved
// itself (off a node a rebuild no longer shows; controls.TreeModel.Rebuild).
// Details follows; the status bar only while it still shows from's path, so
// a write's message isn't replaced by the reload that follows.
func (a *App) onNodeReselected(from, node *explorerNode) {
	if a.statusText == a.nodePath(from) {
		a.setStatus(a.nodePath(node))
	}
	a.primeDatabasePrivileges(node)
	a.detailBrowser.ShowNodeDetails(a, node)
}

// primeDatabasePrivileges warms the connection's database-privilege cache
// off the UI goroutine when a node inside a database is selected: menu
// Enabled predicates only read the cache (CachedDatabasePrivileges), and
// selection precedes opening a menu. One read covers every database
// (db.ServerConn.DatabasePrivileges), so once it is cached this starts
// nothing.
func (a *App) primeDatabasePrivileges(node *explorerNode) {
	sc, dbName := resolveConn(node), node.data.DBName
	if sc == nil || sc.Server == nil || dbName == "" {
		return
	}
	if _, known := sc.CachedDatabasePrivileges(dbName); known {
		return
	}
	a.safego("priming database privileges", func() {
		sc.DatabasePrivileges(sc.Server.Context(), dbName)
	})
}

// refreshSelected is View > Refresh and F5 with Object Explorer focused.
func (a *App) refreshSelected() { a.explorer.RefreshSelected() }

func (a *App) showContextMenu(node *explorerNode, x, y int) {
	a.schemaMoveRun.Abandon()
	a.contextMenu.Show(x, y, a.contextMenuItemsForNode(node))
	a.contextMenu.MarkContext()
}

// contextMenuItemsForNode is a node's context menu. P8.1 brings Refresh on
// every node and Disconnect on the server's, P8.4 the folder filter, P8.5
// Properties (last, after Refresh), P8.7a Rename / Move to Schema / Delete,
// P8.7b a folder's New <object>..., P9.4 New Query (first, on every node of
// an open connection, in the node's database), P9.8 Use Database above it
// on a database, P10.2 Script <Noun> as above Rename / Delete, as gossms
// has it, P10.4 Maintenance above Script <Noun> as, P11.2 Activity Monitor
// below a server's New Database, Select Top 1000 Rows below New Query on a
// relation. Shared groups are spliced above
// Refresh (insertBeforeRefresh), as SSMS does; which types get one is
// decided by its own predicate (filterProps), not here.
func (a *App) contextMenuItemsForNode(node *explorerNode) []controls.MenuItem {
	refresh := controls.MenuItem{Label: refreshMenuLabel, Shortcut: "F5", Action: func() { a.explorer.Reload(node) }}
	items := []controls.MenuItem{refresh}
	if node.data.Type == NodeServer {
		sc := node.data.conn
		items = []controls.MenuItem{
			{Label: "Disconnect", Action: func() { a.disconnect(sc) }},
			{Divider: true},
			refresh,
		}
	}
	items = insertBeforeRefresh(items, a.newObjectMenuItems(node))
	if node.data.Type == NodeServer {
		// Below New Database, as gossms's serverMenuItems has it (P11.2); Server
		// Log where gossms's View SQL Server Log is (P11.6).
		sc := node.data.conn
		items = insertBeforeRefresh(items, []controls.MenuItem{
			{Label: "Activity Monitor", Action: func() { a.showActivityMonitorFor(sc) }},
			{Label: "Top Queries", Action: func() { a.showTopQueriesFor(sc, "") }},
			{Label: "Server Log", Action: func() { a.showLogViewerFor(sc) }}})
		// pg_dumpall's globals (P13.5), its own group: what Back Up Database
		// leaves out. Ungated, as that is.
		items = insertBeforeRefresh(items, []controls.MenuItem{
			{Label: "Back Up Globals...", Action: func() { a.showGlobalsDialog(sc) }},
			// The cluster's backups by pgMS, its globals' included (P13.6).
			{Label: "View Backup History", Action: func() { a.showServerBackupHistory(sc) }}})
	}
	if node.data.Type == NodeDatabase {
		// pg_stat_statements read through this database, its statements alone
		// (P11.5); gossms opens Query Store from a database's folder.
		sc, dbName := resolveConn(node), node.data.DBName
		// Back Up Database... and Restore Database... where gossms's
		// databaseMenuItems has them, after New Query; pg_dump and pg_restore
		// are clients of the server's, so they are not gated: what the role
		// cannot read or create, the tool reports.
		items = insertBeforeRefresh(items, []controls.MenuItem{
			{Label: "Find Object...", Action: func() { a.showFindObject(sc, dbName) }}})
		items = insertBeforeRefresh(items, []controls.MenuItem{
			{Label: "Back Up Database...", Action: func() { a.showBackupDialog(sc, dbName) }},
			{Label: "Restore Database...", Action: func() { a.showRestoreDialog(sc, dbName) }},
			// gossms's View Backup History, over the local history (P13.6).
			{Label: "View Backup History", Action: func() { a.showBackupHistoryFor(sc, dbName) }},
			{Label: "Top Queries", Action: func() { a.showTopQueriesFor(sc, dbName) }},
			{Label: "Health Report", Action: func() { a.showHealthReportFor(sc, dbName) }}})
	}
	if node.data.Type == NodeDatabases {
		// gossms's databasesMenuItems: Back Up opens on the list's first
		// database, Restore on no target (the analyzed archive's).
		sc := resolveConn(node)
		items = insertBeforeRefresh(items, []controls.MenuItem{
			{Label: "Back Up Database...", Action: func() { a.showBackupDialog(sc, "") }},
			{Label: "Restore Database...", Action: func() { a.showRestoreDialog(sc, "") }}})
	}
	// Show Dashboard on the replication family (P14.3), its own group as
	// gossms's Launch Replication Monitor.
	items = insertBeforeRefresh(items, a.replicationMenuItems(node))
	// pg_cron's New Job, Enable/Disable, View History and Delete (P14.5),
	// gossms's Agent menus.
	items = insertBeforeRefresh(items, a.cronMenuItems(node))
	items = insertBeforeRefresh(items, a.maintenanceMenuItems(node))
	items = insertBeforeRefresh(items, a.scriptMenuItems(node))
	items = insertBeforeRefresh(items, a.objectOpsMenuItems(node))
	items = insertBeforeRefresh(items, a.filterMenuItems(node))
	if show := a.propertiesAction(node); show != nil {
		// Last, after Refresh, as gossms's propertiesOnlyMenu and SSMS put it.
		items = append(items, controls.MenuItem{Label: propertiesMenuLabel, Action: show})
	}
	if sc := resolveConn(node); isConnected(sc) && node.data.Type != NodeLoading && node.data.Type != NodeError {
		dbName := node.data.DBName
		newQuery := controls.MenuItem{Label: "New Query", Action: func() { a.openQueryWithText(sc, dbName, "") }}
		lead := []controls.MenuItem{newQuery, {Divider: true}}
		if sel := selectTopMenuItem(a, sc, node.data); sel != nil {
			// Below New Query, its own group, as gossms's tableMenuItems and
			// viewMenuItems have it.
			lead = append(lead, *sel, controls.MenuItem{Divider: true})
		}
		if node.data.Type == NodeDatabase {
			// Above New Query, as gossms's databaseMenuItems has it (P9.8).
			lead = append([]controls.MenuItem{a.useDatabaseMenuItem(sc, node)}, lead...)
		}
		items = append(lead, items...)
	}
	return items
}

// selectTopRows is how many rows Select Top 1000 Rows reads, as gossms.
const selectTopRows = 1000

// selectTopMenuItem is a relation's Select Top 1000 Rows, nil for any other
// node: every column of its first rows, run at once in a new query window on
// the relation's database. Tables (partitions included), views, materialized
// views and foreign tables all read with SELECT; PostgreSQL has no TOP, so
// LIMIT. Ungated, as gossms: what the role cannot read, the server reports.
func selectTopMenuItem(a *App, sc *db.ServerConn, d nodeData) *controls.MenuItem {
	switch d.Type {
	case NodeTable, NodeView, NodeMaterializedView, NodeForeignTable:
	default:
		return nil
	}
	text := selectTopText(d.Schema, d.Name)
	dbName := d.DBName
	return &controls.MenuItem{Label: fmt.Sprintf("Select Top %d Rows", selectTopRows), Action: func() {
		a.openQueryWithTextAndExecute(sc, dbName, text)
	}}
}

// selectTopText is Select Top 1000 Rows' query on schema.name.
func selectTopText(schema, name string) string {
	return fmt.Sprintf("SELECT *\nFROM %s\nLIMIT %d", pgsql.QualifiedName(schema, name), selectTopRows)
}

// propertiesMenuLabel is every node's Properties item.
const propertiesMenuLabel = "Properties..."

// propertiesAction opens node's Properties, or is nil for a node with none
// yet. P8.5a: schemas and sequences; P8.5b: databases, roles, tablespaces and
// extensions; P8.5c: tables, views, materialized views, indexes, functions and
// procedures; P8.5d the Settings folder and each setting.
func (a *App) propertiesAction(node *explorerNode) func() {
	sc, d := resolveConn(node), node.data
	switch d.Type {
	case NodeDatabase:
		return func() { a.showDatabasePropertiesFor(sc, d.Name) }
	case NodeLoginRole, NodeGroupRole:
		return func() { a.showRolePropertiesFor(sc, d.Name) }
	case NodeTablespace:
		return func() { a.showTablespacePropertiesFor(sc, d.Name) }
	case NodeSettings:
		return func() { a.showSettingsPropertiesFor(sc, "") }
	case NodeSetting:
		// The one sheet, opened on this parameter.
		return func() { a.showSettingsPropertiesFor(sc, d.Name) }
	case NodeExtension:
		return func() { a.showExtensionPropertiesFor(sc, d.DBName, d.Name) }
	case NodePublication:
		return func() { a.showPublicationPropertiesFor(sc, d.DBName, d.Name) }
	case NodeSubscription:
		return func() { a.showSubscriptionPropertiesFor(sc, d.DBName, d.Name) }
	case NodeCronJob:
		return func() { a.showCronJobPropertiesFor(sc, d.DBName, cronJobID(node), cronJobName(node)) }
	case NodeSchema:
		return func() { a.showSchemaPropertiesFor(sc, d.DBName, d.Name) }
	case NodeSequence:
		return func() { a.showSequencePropertiesFor(sc, d.DBName, d.Schema, d.Name) }
	case NodeTable:
		return func() { a.showTablePropertiesFor(sc, d.DBName, d.Schema, d.Name) }
	case NodeView:
		return func() { a.showViewPropertiesFor(sc, d.DBName, d.Schema, d.Name) }
	case NodeMaterializedView:
		return func() { a.showMatviewPropertiesFor(sc, d.DBName, d.Schema, d.Name) }
	case NodeIndex:
		// A table's or a materialized view's; a foreign table has none.
		if d.Relation != NodeTable && d.Relation != NodeMaterializedView {
			return nil
		}
		r := indexRelation{sc: sc, dbName: d.DBName, schema: d.Schema, rel: d.Table, matview: d.Relation == NodeMaterializedView}
		return func() { a.showIndexPropertiesFor(r, d.Name) }
	case NodeFunction:
		return func() {
			a.showFunctionPropertiesFor(routineKey{sc: sc, dbName: d.DBName, schema: d.Schema, name: d.Name, args: d.Args})
		}
	case NodeProcedure:
		return func() {
			a.showProcedurePropertiesFor(routineKey{sc: sc, dbName: d.DBName, schema: d.Schema, name: d.Name, args: d.Args})
		}
	}
	return nil
}

// filterMenuItems is a filterable folder's Filter pair, or nil.
func (a *App) filterMenuItems(node *explorerNode) []controls.MenuItem {
	if len(filterProps(node.data.Type)) == 0 {
		return nil
	}
	return []controls.MenuItem{
		{Label: "Filter Settings...", Action: func() { a.showFilterDialog(node) }},
		{
			Label:   "Remove Filter",
			Enabled: func() bool { return node.data.Filter.active() },
			Action:  func() { a.applyNodeFilter(node, nil) },
		},
	}
}

// refreshMenuLabel is every menu's Refresh label, which insertBeforeRefresh
// anchors on.
const refreshMenuLabel = "Refresh"

// insertBeforeRefresh splices extra above Refresh as its own divided group,
// leaving Refresh last as SSMS does. Dividers are added only where missing:
// none above a group that opens the menu. A menu without Refresh gets extra
// appended.
func insertBeforeRefresh(items, extra []controls.MenuItem) []controls.MenuItem {
	if len(extra) == 0 {
		return items
	}
	for i, it := range items {
		if it.Label != refreshMenuLabel {
			continue
		}
		group := extra
		if i > 0 && !items[i-1].Divider {
			group = append([]controls.MenuItem{{Divider: true}}, group...)
		}
		group = append(slices.Clone(group), controls.MenuItem{Divider: true})
		out := make([]controls.MenuItem, 0, len(items)+len(group))
		out = append(out, items[:i]...)
		out = append(out, group...)
		return append(out, items[i:]...)
	}
	return append(items, append([]controls.MenuItem{{Divider: true}}, extra...)...)
}
