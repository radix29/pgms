package tui

import (
	"context"
	"fmt"

	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/maintenance"
	"github.com/radix29/pgms/internal/tui/gate"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/dialogs"
)

// maintenance.go is Object Explorer's Maintenance cascade (P10.4): VACUUM,
// ANALYZE, REINDEX, CLUSTER and REFRESH MATERIALIZED VIEW on a database, a
// table, a materialized view or an index — PostgreSQL's counterpart of
// gossms's index Rebuild/Reorganize and Update Statistics
// (explorer_index_actions.go), and run as gossms runs those: confirmed,
// then behind the progress dialog. The confirmation offers Script, as
// Delete's does. What runs, and the progress sentence, are
// internal/maintenance's; the menu, the gate and the dialogs are here.

// maintenanceVerb is one item of the cascade: its label and the op it runs,
// the target filled in from the node (maintenanceTarget).
type maintenanceVerb struct {
	label string
	op    maintenance.Op
}

// The verbs, by what they act on. A relation's VACUUM and ANALYZE are also
// the database owner's (VacuumRights); REINDEX, CLUSTER and REFRESH its
// owner's alone (MaintainRights); a database's its owner's
// (DatabaseMaintainRights).
var (
	vacuumVerbs = []maintenanceVerb{
		{label: "Vacuum...", op: maintenance.Op{Command: maintenance.Vacuum}},
		{label: "Vacuum Analyze...", op: maintenance.Op{Command: maintenance.Vacuum, Analyze: true}},
		{label: "Vacuum Freeze...", op: maintenance.Op{Command: maintenance.Vacuum, Freeze: true}},
		{label: "Vacuum Full...", op: maintenance.Op{Command: maintenance.Vacuum, Full: true}},
		{label: "Analyze...", op: maintenance.Op{Command: maintenance.Analyze}},
	}
	reindexVerbs = []maintenanceVerb{
		{label: "Reindex...", op: maintenance.Op{Command: maintenance.Reindex}},
		{label: "Reindex Concurrently...", op: maintenance.Op{Command: maintenance.Reindex, Concurrently: true}},
	}
	refreshVerbs = []maintenanceVerb{
		{label: "Refresh Data...", op: maintenance.Op{Command: maintenance.Refresh}},
		{label: "Refresh Data Concurrently...", op: maintenance.Op{Command: maintenance.Refresh, Concurrently: true}},
	}
	clusterVerb = maintenanceVerb{label: "Cluster on This Index...", op: maintenance.Op{Command: maintenance.Cluster}}
	// databaseVerbs leave out FULL and FREEZE: a whole database rewritten
	// under exclusive locks, or every row frozen, is a script's job.
	databaseVerbs = []maintenanceVerb{
		{label: "Vacuum...", op: maintenance.Op{Command: maintenance.Vacuum}},
		{label: "Vacuum Analyze...", op: maintenance.Op{Command: maintenance.Vacuum, Analyze: true}},
		{label: "Analyze...", op: maintenance.Op{Command: maintenance.Analyze}},
		{label: "Reindex...", op: maintenance.Op{Command: maintenance.Reindex}},
	}
)

// maintenanceTarget is the target n's maintenance acts on, and whether n
// has any: a database, a table, a materialized view, or an index on one of
// those two.
func maintenanceTarget(n nodeData) (maintenance.Target, bool) {
	switch n.Type {
	case NodeDatabase:
		return maintenance.Target{Scope: maintenance.ScopeDatabase, DBName: n.Name}, true
	case NodeTable, NodeMaterializedView:
		return maintenance.Target{Scope: maintenance.ScopeRelation, DBName: n.DBName, Schema: n.Schema,
			Relation: n.Name, MaterializedView: n.Type == NodeMaterializedView}, true
	case NodeIndex:
		if n.Relation != NodeTable && n.Relation != NodeMaterializedView {
			return maintenance.Target{}, false
		}
		return maintenance.Target{Scope: maintenance.ScopeIndex, DBName: n.DBName, Schema: n.Schema,
			Relation: n.Table, Index: n.Name, MaterializedView: n.Relation == NodeMaterializedView}, true
	}
	return maintenance.Target{}, false
}

// maintenanceVerbsFor is n's cascade, groups separated by nil.
func maintenanceVerbsFor(n nodeData) [][]maintenanceVerb {
	switch n.Type {
	case NodeDatabase:
		return [][]maintenanceVerb{databaseVerbs}
	case NodeTable:
		return [][]maintenanceVerb{vacuumVerbs, reindexVerbs}
	case NodeMaterializedView:
		return [][]maintenanceVerb{refreshVerbs, vacuumVerbs, reindexVerbs}
	case NodeIndex:
		return [][]maintenanceVerb{reindexVerbs, {clusterVerb}}
	}
	return nil
}

// maintenanceRights is the right set op needs on n's kind of target.
func maintenanceRights(sc *db.ServerConn, t maintenance.Target, op maintenance.Op) []gate.Right {
	v := gate.FactsOf(sc).Version
	switch {
	case t.Scope == maintenance.ScopeDatabase:
		return gate.DatabaseMaintainRights(v)
	case op.Command == maintenance.Vacuum || op.Command == maintenance.Analyze:
		return gate.VacuumRights(v)
	}
	return gate.MaintainRights(v)
}

// maintenanceGateTarget is the gate's Target for n: its (or its relation's)
// owner and ACL, and the owner of the database it is in, read from the
// tree's database node above it ("" when n is not under one: unknown,
// which the gate offers).
func maintenanceGateTarget(node *explorerNode) gate.Target {
	d := node.data
	t := gate.Target{Owner: d.Owner, Grants: d.Grants, Database: d.DBName}
	for p := node; p != nil; p = p.Parent {
		if p.data.Type == NodeDatabase {
			t.DatabaseOwner = p.data.Owner
			break
		}
	}
	return t
}

// maintenanceWithheld is why n's maintenance is withheld whatever the role
// holds, "" when it is not: a database no one may connect to cannot run a
// statement.
func maintenanceWithheld(n nodeData) string {
	if n.Type == NodeDatabase && n.Disabled {
		return "it allows no connections"
	}
	return ""
}

// maintenanceMenuItems is the Maintenance cascade for node, or nil. A
// system object has none: the database-wide commands cover the catalogs,
// and a menu offering to rewrite pg_class is one to misclick.
func (a *App) maintenanceMenuItems(node *explorerNode) []controls.MenuItem {
	d := node.data
	target, ok := maintenanceTarget(d)
	if !ok || d.System {
		return nil
	}
	sc := resolveConn(node)
	gt := maintenanceGateTarget(node)
	why := maintenanceWithheld(d)
	var sub []controls.MenuItem
	for i, group := range maintenanceVerbsFor(d) {
		if i > 0 {
			sub = append(sub, controls.MenuItem{Divider: true})
		}
		for _, v := range group {
			op := v.op
			op.Target = target
			item := controls.MenuItem{Label: v.label, Action: func() { a.confirmMaintenance(node, op) }}
			if why != "" {
				item.Enabled = func() bool { return false }
				item.Note = why
			} else {
				item = gate.Item(item, sc, gt, maintenanceRights(sc, target, op)...)
			}
			sub = append(sub, item)
		}
	}
	return []controls.MenuItem{{Label: "Maintenance", Sub: sub}}
}

// maintenancePrompt is op's confirmation title and text: what it does to
// the object, and what it blocks while it runs — the locks as the
// PostgreSQL documentation gives them.
func maintenancePrompt(op maintenance.Op) (title, prompt string) {
	t := op.Target
	obj := t.Object()
	rel := pgsql.QualifiedName(t.Schema, t.Relation)
	switch op.Command {
	case maintenance.Vacuum:
		title = "Vacuum"
		if t.Scope == maintenance.ScopeDatabase {
			prompt = fmt.Sprintf("Vacuum every table in database %s? Reads and writes go on meanwhile. "+
				"A table the role may not vacuum is skipped, with a warning.", obj)
			if op.Analyze {
				prompt = fmt.Sprintf("Vacuum every table in database %s and update its statistics? Reads and writes go on meanwhile. "+
					"A table the role may not vacuum is skipped, with a warning.", obj)
			}
			return
		}
		switch {
		case op.Full:
			prompt = fmt.Sprintf("Vacuum %s with FULL? It is rewritten without its dead space, which goes back to the "+
				"operating system, under an ACCESS EXCLUSIVE lock: every read and write of %s waits until it finishes. "+
				"It needs free disk for the new copy.", obj, obj)
		case op.Freeze:
			prompt = fmt.Sprintf("Vacuum %s with FREEZE? Every row is frozen, as an anti-wraparound vacuum does, "+
				"reading the whole table; reads and writes go on meanwhile.", obj)
		case op.Analyze:
			prompt = fmt.Sprintf("Vacuum %s and update its statistics? Dead rows are removed and their space kept for "+
				"reuse; reads and writes go on meanwhile.", obj)
		default:
			prompt = fmt.Sprintf("Vacuum %s? Dead rows are removed and their space kept for reuse; reads and writes "+
				"go on meanwhile.", obj)
		}
	case maintenance.Analyze:
		title = "Analyze"
		if t.Scope == maintenance.ScopeDatabase {
			prompt = fmt.Sprintf("Update the statistics of every table in database %s? Reads and writes go on meanwhile. "+
				"A table the role may not analyze is skipped, with a warning.", obj)
			return
		}
		prompt = fmt.Sprintf("Update the statistics of %s from a sample of its rows? Reads and writes go on meanwhile.", obj)
	case maintenance.Reindex:
		title = "Reindex"
		switch {
		case t.Scope == maintenance.ScopeDatabase:
			prompt = fmt.Sprintf("Rebuild every index in database %s? Each table's writes wait while its indexes are "+
				"rebuilt, as do the reads that would use them.", obj)
		case t.Scope == maintenance.ScopeIndex && op.Concurrently:
			prompt = fmt.Sprintf("Rebuild index %s concurrently? It is built beside the old one while reads and writes "+
				"of %s go on, then swapped in; slower, and a failure leaves an invalid index named …_ccnew to drop.", obj, rel)
		case t.Scope == maintenance.ScopeIndex:
			prompt = fmt.Sprintf("Rebuild index %s? Writes to %s wait until it finishes, as do the reads that would "+
				"use this index.", obj, rel)
		case op.Concurrently:
			prompt = fmt.Sprintf("Rebuild every index of %s concurrently? Each is built beside the old one while reads "+
				"and writes go on, then swapped in; slower, and a failure leaves an invalid index named …_ccnew to drop.", obj)
		default:
			prompt = fmt.Sprintf("Rebuild every index of %s? Writes to %s wait until it finishes, as do the reads "+
				"that would use an index.", obj, obj)
		}
	case maintenance.Cluster:
		title = "Cluster"
		prompt = fmt.Sprintf("Rewrite %s in the order of index %s? It runs under an ACCESS EXCLUSIVE lock: every "+
			"read and write of %s waits until it finishes. It needs free disk for the new copy, and the index is "+
			"marked as the one a later CLUSTER of %s uses.", rel, obj, rel, rel)
	case maintenance.Refresh:
		title = "Refresh Materialized View"
		if op.Concurrently {
			prompt = fmt.Sprintf("Refresh materialized view %s concurrently? Its query runs again and the rows that "+
				"changed are replaced while reads go on. It needs a unique index on plain columns covering every row, "+
				"and the view populated.", obj)
			return
		}
		prompt = fmt.Sprintf("Refresh materialized view %s? Its query runs again and its rows are replaced under an "+
			"ACCESS EXCLUSIVE lock: every read of %s waits until it finishes.", obj, obj)
	}
	return
}

// maintenanceAllowed re-checks, before anything runs, what the menu item
// was gated on: the item is only the first of two guards.
func maintenanceAllowed(node *explorerNode, op maintenance.Op) bool {
	sc := resolveConn(node)
	if maintenanceWithheld(node.data) != "" || node.data.System {
		return false
	}
	return gate.RightsAllow(gate.FactsOf(sc), maintenanceGateTarget(node), maintenanceRights(sc, op.Target, op)...)
}

// confirmMaintenance asks before op runs on node's object; Script shows
// the statement instead.
func (a *App) confirmMaintenance(node *explorerNode, op maintenance.Op) {
	sc := resolveConn(node)
	if !a.requireConn(sc) || !maintenanceAllowed(node, op) {
		return
	}
	title, prompt := maintenancePrompt(op)
	a.confirmDialog().ShowConfirmScript(title, prompt, "", false, func(ans dialogs.ConfirmAnswer, _ bool) {
		switch ans {
		case dialogs.ConfirmYes:
			a.runMaintenance(sc, node, title, op)
		case dialogs.ConfirmScript:
			a.scriptMaintenance(sc, op)
		}
	})
}

// scriptMaintenance shows the statement op would run, collected through
// pgmo.WithScript from the same write the Yes would make.
func (a *App) scriptMaintenance(sc *db.ServerConn, op maintenance.Op) {
	a.safego("scripting maintenance", func() {
		ctx, cancel := context.WithTimeout(sc.Server.Context(), childFetchTimeout)
		defer cancel()
		text, err := maintenance.Script(ctx, sc.Server, op)
		a.postAndWake(func() {
			if err != nil {
				a.setStatus(fmt.Sprintf("Script failed: %v", displayError(err)))
				return
			}
			a.showScript(sc, op.Target.DBName, text)
		})
	})
}

// maintenanceDone is the status sentence of a finished run: "VACUUM (FULL)
// of app.t".
func maintenanceDone(op maintenance.Op) string {
	what := op.Target.Object()
	switch op.Target.Scope {
	case maintenance.ScopeDatabase:
		what = "database " + what
	case maintenance.ScopeIndex:
		if op.Command == maintenance.Cluster {
			what = pgsql.QualifiedName(op.Target.Schema, op.Target.Relation) + " using " + pgsql.QuoteIdent(op.Target.Index)
		} else {
			what = "index " + what
		}
	}
	return op.Statement() + " of " + what
}

// runMaintenance runs op behind the progress dialog, which says what
// pg_stat_progress_* says of it once a second (maintenance.Run). No
// timeout: a VACUUM FULL of a large table takes as long as it takes, and
// Cancel ends it. The server's notices — the relations a VACUUM skipped —
// are shown once it finishes; the tree and the Details pane re-read what
// the command changed.
func (a *App) runMaintenance(sc *db.ServerConn, node *explorerNode, title string, op maintenance.Op) {
	var res maintenance.Result
	done := maintenanceDone(op)
	a.runWithProgress(progressJob{
		title:     title,
		message:   maintenance.Doing(op),
		what:      "running maintenance",
		sc:        sc,
		noTimeout: true,
	}, func(ctx context.Context, report progressReport) error {
		var err error
		res, err = maintenance.Run(ctx, sc.Server, op, maintenance.PollInterval, report)
		return err
	}, func(err error, cancelled bool) {
		switch {
		case cancelled:
			a.setStatus(done + " cancelled")
		case err != nil:
			a.setStatus(fmt.Sprintf("Failed: %s: %v", done, displayError(err)))
		case len(res.Notices) > 0:
			noun := "notices"
			if len(res.Notices) == 1 {
				noun = "notice"
			}
			a.setStatus(fmt.Sprintf("%s finished with %d server %s", done, len(res.Notices), noun))
			a.scriptDialog().showLines(a, done+" — server notices", res.Notices)
		default:
			a.setStatus(done + " finished")
		}
		a.afterMaintenance(sc, node, op)
	})
}

// afterMaintenance re-reads what op may have changed, after a cancel too
// (it may have arrived once the command was done): the Details pane's
// statistics (last vacuum, row and size estimates); an index folder after a
// REINDEX or CLUSTER (an index CONCURRENTLY failed to swap is left behind,
// invalid, and CLUSTER marks one); a materialized view's listing after
// REFRESH (populated).
func (a *App) afterMaintenance(sc *db.ServerConn, node *explorerNode, op maintenance.Op) {
	a.detailBrowser.Invalidate(a, node)
	t := op.Target
	switch {
	case t.Scope == maintenance.ScopeIndex:
		if folder := node.listingParent(); folder != nil {
			a.explorer.ReloadFolders(sc, sameFolderAs(folder))
		}
	case t.Scope == maintenance.ScopeRelation && op.Command == maintenance.Reindex:
		a.explorer.ReloadFolders(sc, func(d nodeData) bool {
			return d.Type == NodeIndexes && d.DBName == t.DBName && d.Schema == t.Schema && d.Name == t.Relation
		})
	case op.Command == maintenance.Refresh:
		if folder := node.listingParent(); folder != nil {
			a.explorer.ReloadFolders(sc, sameFolderAs(folder))
		}
	}
}
