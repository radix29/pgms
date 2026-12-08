package tui

import (
	"context"
	"errors"
	"fmt"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/propsheet"
)

// new_object_dialog.go is the shell every "New <object>" dialog is built on
// (P8.7b), ported from gossms ffa8e8b6afc7 (new_object_dialog.go): one
// prefetch, one propsheet.PropertySheet whose pages are all built from it at
// once, and an OK/Apply/Script Changes pipeline running each page's apply in
// order — the CREATE first, then what follows it on the created object
// (privileges, a comment). Each per-dialog file is a newObjectConfig plus a
// build method.
//
// PropDialog (prop_dialog.go) is deliberately separate: it loads pages lazily
// and applies a dirty-diff, neither of which a create dialog needs.
//
// Not ported: the peer probes and the Connect prompt (Availability Groups,
// endpoints), the created-object handoff between steps (New Schedule's), the
// after-create hook (New Session's), the script-only mode (Shrink Database)
// and gossms's permission advice — PostgreSQL's refusal names the object and
// the privilege, and the gate withholds what it knows will fail.

// newObjectConfig is everything that differs between create dialogs, passed
// to newObjectDialog.init.
type newObjectConfig[P any] struct {
	// title is the dialog's window title, e.g. "New Schema".
	title string
	// noun names the created object in the messages, e.g. "Schema" ->
	// `Schema "sales" created`.
	noun string
	// pages are the page names, in order; forms and applyFns share the
	// indexing.
	pages []string
	// fetch loads the prefetch payload: everything the pages need from the
	// server. at is the showing's scope (newObjectDialog.scope), read on the
	// UI goroutine: fetch runs on another, and a reopen rewrites the
	// dialog's fields.
	fetch func(ctx context.Context, sc *db.ServerConn, at fetchScope) (*P, error)
	// build populates forms, applyFns, objectName and preflight from a
	// completed prefetch. All four close over the same rows, so one function
	// makes them.
	build func(*P)
	// refresh reloads the Object Explorer folders the new object is listed
	// in, once it exists.
	refresh func(*db.ServerConn)
}

// fetchScope is where a showing creates its object, as its fetch reads it:
// the database ("" for a cluster-wide object), and for an object on a
// relation (an index, a trigger, a policy) that relation.
type fetchScope struct {
	database     string
	relation     pgmo.ObjectName
	relationType NodeType
}

// pageRequest is one outstanding OnLoadPage call, held until its prefetch
// completes. seq goes back to SetPageForm unchanged, which drops it if the
// page has been reloaded since.
type pageRequest struct{ page, seq int }

// newObjectDialog is the shared state and behaviour behind every create
// dialog. P is the prefetch payload type; concrete dialogs embed it and add a
// build method.
type newObjectDialog[P any] struct {
	*propsheet.PropertySheet
	newObjectConfig[P]

	app *App
	sc  *db.ServerConn
	// database is the database Script Changes names ("" for a cluster-wide
	// object): PostgreSQL has no USE, so the script says where it runs.
	// relation is the relation an object on one goes on, set by
	// relFolderDialog.show before this show; zero elsewhere.
	database     string
	relation     pgmo.ObjectName
	relationType NodeType

	// ctx spans one show..close, derived from the connection's Context so a
	// disconnect tears down in-flight work; cancel ends it (onClose).
	ctx    context.Context
	cancel context.CancelFunc

	prefetch *P
	forms    []*propsheet.Form
	applyFns []propApply

	// fetching guards against a second prefetch: the sheet asks for a page
	// whenever one is selected, and switching pages mid-fetch would start
	// another and rebuild every form. waiting collects the pages asked for
	// meanwhile, all served from the one prefetch.
	fetching bool
	waiting  []pageRequest

	// prefetchRun is the prefetch in flight, superseded by each new showing.
	// A prefetch outlives its showing when the dialog is closed and reopened
	// before it lands; the sheet's per-page seq keeps the stale result off
	// the new pages but not off this dialog's own state (onLoadPage).
	prefetchRun latest

	// objectName returns the typed name for the messages, as SQL writes it
	// (objectDataName's form: "Sales".orders); preflight refuses
	// what the CREATE would be refused for before anything is sent, on the
	// first page unless the refusal is wrapped by onPage. Both are assigned
	// by build.
	objectName func() string
	preflight  func() error

	// created is set once the pipeline has run through. Apply leaves the
	// dialog open, so without it a second Apply, or Apply then OK, re-issues
	// the CREATE and fails with "already exists".
	created bool

	// run is the OK/Apply/Script pipeline in flight, if any.
	run applyRun
}

// init wires cfg into d and hooks up the PropertySheet callbacks. Call it
// from the concrete dialog's constructor after the concrete value exists;
// cfg.build is normally that value's build method.
func (d *newObjectDialog[P]) init(app *App, cfg newObjectConfig[P]) {
	d.app = app
	d.newObjectConfig = cfg
	d.PropertySheet = propsheet.NewPropertySheet(cfg.title)
	d.OnLoadPage = d.onLoadPage
	d.OnApply = func() { d.runApply(false) }
	d.OnOK = func() { d.runApply(true) }
	d.OnClose = d.onClose
	d.ConfirmDiscard = d.onConfirmDiscard
	d.OnScript = d.runScript
	d.OnCancelApply = d.run.cancel
}

// show opens the dialog against sc, discarding the previous showing's state:
// a create dialog always starts empty. database is where the object goes ("" for
// a cluster-wide one), named at the header's left end; the connection is at
// its right, as Properties has them.
func (d *newObjectDialog[P]) show(sc *db.ServerConn, database string) {
	cancelIfSet(d.cancel)
	d.prefetchRun.Abandon()
	d.ctx, d.cancel = context.WithCancel(sc.Server.Context())
	d.sc = sc
	d.database = database
	d.prefetch = nil
	d.forms = make([]*propsheet.Form, len(d.pages))
	d.applyFns = make([]propApply, len(d.pages))
	d.objectName = nil
	d.preflight = nil
	d.created = false
	d.fetching = false
	d.waiting = nil
	left := ""
	if database != "" {
		left = "Database: " + database
	}
	d.SetHeader(left, sc.Label())
	d.SetPages(d.pages)
	d.Show()
}

// dbFolderDialog is a New dialog opened from one database's Object Explorer
// folder: the object is created in that database, through its pool, and the
// folder is reloaded once the create succeeds.
type dbFolderDialog[P any] struct {
	newObjectDialog[P]

	// dbName is the database the object is created in, folder the folder's
	// type (its listing, not a schema group under it), schema the group's
	// schema when opened from one, which a schema picker starts at. All are
	// set by show before the embedded show runs the prefetch that reads them.
	dbName string
	folder NodeType
	schema string
}

// initInFolder is init with cfg.refresh reloading the folder show was given.
// Matched by what it is rather than held: a Refresh above it while the create
// ran retires the node (ObjectExplorer.ReloadFolders).
func (d *dbFolderDialog[P]) initInFolder(app *App, cfg newObjectConfig[P]) {
	cfg.refresh = func(sc *db.ServerConn) { d.app.explorer.ReloadFolders(sc, folderOf(d.dbName, d.folder)) }
	d.init(app, cfg)
}

// show opens the dialog for node, a folder of one database or a schema group
// under one.
func (d *dbFolderDialog[P]) show(sc *db.ServerConn, node *explorerNode) {
	d.dbName = node.data.DBName
	d.folder, d.schema = node.data.Type, ""
	if node.data.Type == NodeSchemaGroup {
		d.folder, d.schema = node.data.GroupOf, node.data.Schema
	}
	d.newObjectDialog.show(sc, d.dbName)
}

func (d *newObjectDialog[P]) onClose() { cancelIfSet(d.cancel) }

// onLoadPage serves page from the built forms, or runs the one prefetch and
// builds every page from it. Unlike PropDialog's on-demand pages, all of a
// create dialog's pages come from one fetch, so the first requested pays for
// all.
func (d *newObjectDialog[P]) onLoadPage(page, seq int) {
	if d.prefetch != nil {
		d.SetPageForm(page, seq, d.forms[page])
		return
	}
	d.waiting = append(d.waiting, pageRequest{page: page, seq: seq})
	if d.fetching {
		return
	}
	d.fetching = true
	sc, at := d.sc, fetchScope{database: d.database, relation: d.relation, relationType: d.relationType}
	fetch := d.fetch
	// Derived from d.ctx, so closing or disconnecting tears the prefetch down
	// as well as its own timeout.
	ctx, token := d.prefetchRun.BeginTimeout(d.ctx, propFetchTimeout)
	d.app.safegoRepair("loading a new-object page", func() { d.fetchPanicked(token) }, func() {
		pf, err := fetch(ctx, sc, at)
		d.app.postAndWake(func() {
			// Without this guard the stale callback consumes the *new* showing's
			// waiting list and clears fetching, and the live fetch then lands with
			// nothing waiting and never calls SetPageForm.
			if !d.prefetchRun.Done(token) {
				return
			}
			d.fetching = false
			waiting := d.waiting
			d.waiting = nil
			if err != nil {
				for _, r := range waiting {
					d.SetPageError(r.page, r.seq, displayError(err))
				}
				return
			}
			d.prefetch = pf
			d.build(pf)
			for _, f := range d.forms {
				autoAlignFormGrids(f)
			}
			for _, r := range waiting {
				d.SetPageForm(r.page, r.seq, d.forms[r.page])
			}
		})
	})
}

// fetchPanicked releases the prefetch latch after a panic in onLoadPage's
// goroutine. d.fetching makes the fetch single-flight, so leaving it set
// means no page ever loads again, and queued requests must be failed too or
// they sit blank. Guarded by the run token like the normal completion: a
// reopened dialog has its own fetch out.
func (d *newObjectDialog[P]) fetchPanicked(token int) {
	if !d.prefetchRun.Done(token) {
		return
	}
	d.fetching = false
	waiting := d.waiting
	d.waiting = nil
	for _, r := range waiting {
		d.SetPageError(r.page, r.seq, errPageLoadPanicked)
	}
}

// applyPanicked releases the applying latch after a panic in runPipeline's
// goroutine; see PropDialog.applyPanicked for what the latch disables.
func (d *newObjectDialog[P]) applyPanicked() {
	d.SetApplying(false)
	d.SetMessage("Create stopped unexpectedly — see the log for details.", true)
}

func (d *newObjectDialog[P]) onConfirmDiscard(_ int, proceed func()) {
	d.app.confirmDiscardChanges(proceed)
}

// runPipeline validates the dialog and, if it passes, runs every page's apply
// in order on a background goroutine, stopping at the first error. runCtx is
// d.ctx for a real Apply/OK and a pgmo.WithScript context for Script Changes,
// the only difference between the paths.
func (d *newObjectDialog[P]) runPipeline(runCtx context.Context, onSuccess func()) {
	if d.prefetch == nil {
		d.SetMessage("Still loading — try again in a moment.", true)
		return
	}
	// Here on the UI goroutine: the apply functions run on the pipeline's, so
	// a page's editor fields must reach its model now (propsheet.Form.SetCommit).
	// preflight builds its request after it. d.forms rather than the sheet's:
	// every page's apply runs, opened or not.
	for _, f := range d.forms {
		if f != nil {
			f.Commit()
		}
	}
	if err := d.preflight(); err != nil {
		// The refusal's page is shown with it: the first, where the identity
		// fields are, unless the check was another page's.
		page := 0
		if pe, ok := errors.AsType[*pageError](err); ok {
			page = pe.page
		}
		d.SelectPage(page)
		d.SetMessage(err.Error(), true)
		return
	}
	if page, err := d.Validate(); err != nil {
		d.SelectPage(page)
		d.SetMessage(err.Error(), true)
		return
	}
	d.app.runApplyPipeline(applyHost{
		sheet:    d.PropertySheet,
		run:      &d.run,
		spinner:  "animating the create dialog spinner",
		work:     "creating the object",
		panicked: d.applyPanicked,
	}, runCtx, d.applyFns, func(runCtx context.Context, progress applyProgress, runErr error) {
		if runErr != nil {
			d.createFailed(runCtx, runErr, progress)
			return
		}
		onSuccess()
	})
}

// createFailed reports a run that stopped at runErr. A create is usually
// several statements (the CREATE, then grants and a comment), so a failure or
// cancel can land after the CREATE committed and leave the object
// half-configured.
//
// Once the first page ran to the end the object exists: the dialog counts as
// created (a second Apply doesn't re-send the CREATE into "already exists"),
// the folder is refreshed, and the message names the page that did not land.
// A first page that failed after some statements ran leaves it unknown
// whether the object exists, so the dialog stays uncreated and the message
// points at Object Explorer.
func (d *newObjectDialog[P]) createFailed(runCtx context.Context, runErr error, progress applyProgress) {
	if pgmo.Scripting(runCtx) {
		if d.run.cancelled {
			d.SetMessage("Script Changes cancelled.", false)
			return
		}
		d.SetMessage(displayError(runErr).Error(), true)
		return
	}
	created := progress.completed > 0
	if created {
		d.created = true
	}
	if d.run.cancelled || created || progress.wrote {
		d.refresh(d.sc)
	}
	what := fmt.Sprintf("%s %s was created", d.noun, d.objectName())
	switch {
	case d.run.cancelled && created:
		d.SetMessage("Create cancelled after "+what+" — open its Properties to finish.", false)
	case d.run.cancelled:
		d.SetMessage("Create cancelled. Part of it may already have run — check Object Explorer before trying again.", false)
	case created:
		// The note leads: the message line hard-clips, and the server's own
		// reason is long enough to push anything appended off the end.
		d.SetMessage(fmt.Sprintf("%s, but %s failed — open its Properties to finish: %v",
			what, d.stepName(progress.stopped), displayError(runErr)), true)
	case progress.wrote:
		d.SetMessage("Part of it ran before it failed — check Object Explorer before trying again: "+
			displayError(runErr).Error(), true)
	default:
		d.SetMessage(displayError(runErr).Error(), true)
	}
}

// stepName names applyFns[i]'s page for a message.
func (d *newObjectDialog[P]) stepName(i int) string {
	if i >= 0 && i < len(d.pages) {
		return "its " + d.pages[i] + " page"
	}
	return "a later page"
}

// runApply creates the object for real. hideOnSuccess distinguishes Apply
// (stay open) from OK (close on success); on error neither closes.
func (d *newObjectDialog[P]) runApply(hideOnSuccess bool) {
	if d.created {
		// OK after a successful Apply just closes; a second Apply says why
		// nothing happened. Editing what was created is Properties' job.
		if hideOnSuccess {
			d.Dismiss()
			return
		}
		d.SetMessage(fmt.Sprintf("%s %s has already been created — close this dialog and use its Properties to change it further.",
			d.noun, d.objectName()), true)
		return
	}
	d.runPipeline(d.ctx, func() {
		d.created = true
		d.app.setStatus(fmt.Sprintf("%s %s created", d.noun, d.objectName()))
		d.refresh(d.sc)
		if hideOnSuccess {
			d.Dismiss()
		}
	})
}

// runScript re-runs every page's apply under pgmo.WithScript, showing the
// collected statements instead of executing them (the create-dialog half of
// PropDialog.runScript). Reads still reach the server; the applies read
// nothing, building every statement from what was typed. The script is never
// empty: the first page's CREATE always collects.
func (d *newObjectDialog[P]) runScript() {
	scriptCtx, script := pgmo.WithScript(d.ctx)
	sc, database := d.sc, d.database
	d.runPipeline(scriptCtx, func() { d.app.showScript(sc, database, script.String()) })
}

// pageError is a preflight refusal over a field of page rather than the
// first: runPipeline shows that page with it.
type pageError struct {
	page int
	err  error
}

func (e *pageError) Error() string { return e.err.Error() }
func (e *pageError) Unwrap() error { return e.err }

// onPage marks err, when there is one, as page's refusal.
func onPage(page int, err error) error {
	if err == nil {
		return nil
	}
	return &pageError{page: page, err: err}
}
