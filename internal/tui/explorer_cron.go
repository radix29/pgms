package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/controls"
)

// explorer_cron.go is pg_cron in Object Explorer (P14.5), gossms's
// agent_explorer.go and agent_menu.go for the one scheduler PostgreSQL has.
// The server's pg_cron folder, after Replication as gossms's SQL Server
// Agent node closes its server's list, holds Jobs, one leaf per job, and the
// Job History leaf, whose Details list the newest runs of every job.
//
// pg_cron lives in one database per cluster (cron.database_name), so the
// folder is the server's but reads through that database's pool: its
// DBName, which every node under it carries. The folder is listed only
// where the extension is installed. A role that may not read
// cron.database_name (neither a superuser nor pg_read_all_settings) is
// shown the connected database's pg_cron, which is no folder unless it
// connected to that database (docs/decisions.md § Accepted limitations).
//
// gossms's Start Job and Stop Job have no counterpart: pg_cron runs a job
// on its schedule only. Schedules, alerts and operators have none either —
// a job's schedule is one of its columns.

// cronFolder is the server's pg_cron folder, or nil where the extension is
// not installed. A failed read keeps the folder, unbound to a database: its
// expand reads again and shows why.
func cronFolder(l loaderCtx) *explorerNode {
	c, err := l.sc.Server.Cron(l.ctx)
	switch {
	case err != nil:
		return l.folder(NodeCron, "")
	case !c.Installed:
		return nil
	}
	return l.folder(NodeCron, c.Database().Name)
}

// loadCronChildren is the pg_cron folder's Jobs and Job History, bound to
// the database pg_cron lives in, read again so a refresh follows a changed
// cron.database_name. An extension older than pgmo reads (1.4) answers
// with why.
func loadCronChildren(l loaderCtx, _ *explorerNode) ([]*explorerNode, error) {
	c, err := l.sc.Server.Cron(l.ctx)
	if err != nil {
		return nil, err
	}
	if err := c.Available(); err != nil {
		return nil, err
	}
	dbName := c.Database().Name
	return []*explorerNode{l.folder(NodeCronJobs, dbName), l.node(nodeTypeName(NodeCronJobHistory), NodeCronJobHistory, "", "", dbName)}, nil
}

// cronOf is the lookup-free pg_cron handle of node's database.
func cronOf(sc *db.ServerConn, node *explorerNode) *pgmo.Cron {
	return sc.Server.DatabaseRef(node.data.DBName).CronRef()
}

// loadCronJobsChildren lists the jobs the role sees — every job for a
// superuser, its own otherwise (pg_cron's row-level security) — an inactive
// one dimmed and marked as a disabled trigger is.
func loadCronJobsChildren(l loaderCtx, node *explorerNode) ([]*explorerNode, error) {
	c := cronOf(l.sc, node)
	return listChildren(func() ([]*pgmo.CronJob, error) { return c.Jobs(l.ctx) },
		func(j *pgmo.CronJob) *explorerNode {
			n := l.node(disabledLabel(cronJobLabel(j.Name, j.JobID), !j.Active), NodeCronJob, "",
				strconv.FormatInt(j.JobID, 10), node.data.DBName)
			n.data.Disabled = !j.Active
			n.data.Owner = j.Username
			n.detail = cronJobDetail(j)
			return n
		})
}

// cronJobLabel is a job's name, or its id for one scheduled without a name.
func cronJobLabel(name string, id int64) string {
	if name == "" {
		return fmt.Sprintf("(job %d)", id)
	}
	return name
}

// cronJobID is a job node's id, its Name.
func cronJobID(node *explorerNode) int64 {
	id, _ := strconv.ParseInt(node.data.Name, 10, 64)
	return id
}

// cronJobName is a job node's label without the inactive mark: its name, as
// the messages say it.
func cronJobName(node *explorerNode) string {
	return strings.TrimSuffix(node.label, disabledLabel("", true))
}

// cronMenuItems is a pg_cron node's own items, or nil: New Job... on the
// folders, and on a job Enable/Disable, View History and Delete Job...,
// gossms's agentJobMenuItems less Start and Stop. Not gated: what the role
// may do is pg_cron's EXECUTE grants and row-level security, which the
// server's refusal names (docs/db-rules.md).
func (a *App) cronMenuItems(node *explorerNode) []controls.MenuItem {
	sc := resolveConn(node)
	switch node.data.Type {
	case NodeCron, NodeCronJobs:
		if node.data.DBName == "" {
			return nil
		}
		return []controls.MenuItem{{Label: "New Job...", Action: func() { a.showNewCronJobDialog(node) }}}
	case NodeCronJobHistory:
		return []controls.MenuItem{{Label: "View History", Action: func() { a.showCronJobHistory(sc, node.data.DBName, 0) }}}
	case NodeCronJob:
		enable := node.data.Disabled
		label := "Disable Job"
		if enable {
			label = "Enable Job"
		}
		id := cronJobID(node)
		return []controls.MenuItem{
			{Label: label, Action: func() { a.setCronJobEnabled(sc, node, enable) }},
			{Divider: true},
			{Label: "View History", Action: func() { a.showCronJobHistory(sc, node.data.DBName, id) }},
			{Divider: true},
			{Label: "Delete Job...", Action: func() { a.deleteCronJob(sc, node) }},
		}
	}
	return nil
}

// showCronJobHistory is View History: the job's runs (id 0: every job's)
// read in a query window in pg_cron's database and run, as gossms's
// showAgentJobHistory, so they can be sorted, filtered and saved. The id is
// an integer, written as a literal.
func (a *App) showCronJobHistory(sc *db.ServerConn, dbName string, id int64) {
	if !a.requireConn(sc) {
		return
	}
	var qp *QueryPanel
	qp = a.openQueryWithTextThen(sc, dbName, cronJobHistoryQuery(id), func() { qp.Execute() })
}

// cronJobHistoryQuery is View History's SELECT: one job's runs, or every
// job's for id 0, newest first (a run not yet started has no start time).
func cronJobHistoryQuery(id int64) string {
	where := ""
	if id != 0 {
		where = fmt.Sprintf("\nWHERE  d.jobid = %d", id)
	}
	return `SELECT d.runid                     AS "Run ID",
       d.jobid                     AS "Job ID",
       j.jobname                   AS "Job Name",
       d.status                    AS "Status",
       d.start_time                AS "Start",
       d.end_time                  AS "End",
       d.end_time - d.start_time   AS "Duration",
       d.database                  AS "Database",
       d.username                  AS "User",
       d.command                   AS "Command",
       d.return_message            AS "Message"
FROM   cron.job_run_details d
LEFT   JOIN cron.job j ON j.jobid = d.jobid` + where + `
ORDER  BY d.start_time DESC NULLS FIRST, d.runid DESC;
`
}

// setCronJobEnabled switches a job on or off (cron.alter_job), unconfirmed
// as gossms's setAgentEnabled, then relists its folder: the label and the
// dimming are the listing's.
func (a *App) setCronJobEnabled(sc *db.ServerConn, node *explorerNode, enable bool) {
	if !a.requireConn(sc) {
		return
	}
	j := cronOf(sc, node).JobRef(cronJobID(node))
	name := cronJobName(node)
	word, doing, title := "disable", "Disabling", "Disable Job"
	if enable {
		word, doing, title = "enable", "Enabling", "Enable Job"
	}
	a.runWithProgress(progressJob{
		title:   title,
		message: fmt.Sprintf("%s job %q...", doing, name),
		what:    "enabling/disabling a pg_cron job",
		sc:      sc,
	}, func(ctx context.Context, _ progressReport) error {
		return j.SetEnabled(ctx, enable)
	}, func(err error, cancelled bool) {
		switch {
		case cancelled:
			// Re-read rather than assumed: the cancel may have arrived after
			// the change committed.
			a.setStatus(fmt.Sprintf("%s %q cancelled", doing, name))
		case err != nil:
			a.setStatus(fmt.Sprintf("Failed to %s %q: %v", word, name, displayError(err)))
			return
		default:
			a.setStatus(fmt.Sprintf("Job %q is now %sd", name, word))
		}
		a.explorer.ReloadFolders(sc, folderOf(node.data.DBName, NodeCronJobs))
	})
}

// deleteCronJob confirms, then unschedules the job (cron.unschedule); its
// runs stay in cron.job_run_details, as pg_cron keeps them.
func (a *App) deleteCronJob(sc *db.ServerConn, node *explorerNode) {
	if !a.requireConn(sc) {
		return
	}
	j := cronOf(sc, node).JobRef(cronJobID(node))
	name := cronJobName(node)
	a.confirmDialog().ShowConfirmDefaultNo("Delete Job",
		fmt.Sprintf("Delete pg_cron job %q (id %d)? A run under way is cancelled. Its run history is kept.", name, j.JobID),
		func(confirmed bool) {
			if !confirmed {
				return
			}
			a.runWithProgress(progressJob{
				title:   "Delete Job",
				message: fmt.Sprintf("Deleting job %q...", name),
				what:    "deleting a pg_cron job",
				sc:      sc,
			}, func(ctx context.Context, _ progressReport) error {
				return j.Drop(ctx)
			}, func(err error, cancelled bool) {
				switch {
				case cancelled:
					// Refresh anyway: the cancel may have arrived after the
					// delete committed.
					a.setStatus(fmt.Sprintf("Delete of %q cancelled", name))
				case err != nil:
					a.setStatus(fmt.Sprintf("Delete failed: %v", displayError(err)))
					return
				default:
					a.setStatus(fmt.Sprintf("Job %q deleted", name))
				}
				a.explorer.ReloadFolders(sc, folderOf(node.data.DBName, NodeCronJobs))
			})
		})
}
