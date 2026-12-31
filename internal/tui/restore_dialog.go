package tui

import (
	"context"
	"errors"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/dump"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/dialogs"
	"github.com/radix29/tuikit/propsheet"
	"github.com/radix29/tuikit/widgets"
)

// RestoreDialog is Restore Database (Object Explorer, a database or the
// Databases folder): gossms's dialog (1613e24866d7, restore_dialog.go) — an
// option form, Analyze's view of the backup, then an in-place progress view
// of the restore run as a Background Task, whose Hide leaves it running —
// over the local pg_restore (internal/dump, P13.4) instead of a server-side
// RESTORE. What PostgreSQL changes: the backup is a pg_dump archive on this
// machine, read with pg_restore --list rather than from msdb's history; the
// target is a database pg_restore connects to (created first when it does
// not exist), or with --create the archive's own, created as dumped; there
// is no recovery state, file relocation or point in time — pg_restore's
// clean, single-transaction, jobs, owner and privilege choices instead.
//
// The form is a propsheet.FormDialog's (gossms daa66e5); the inspect and
// progress views replace it in place.
type RestoreDialog struct {
	*propsheet.FormDialog
	app *App
	sc  *db.ServerConn

	mode int

	fFile      *widgets.InputField
	btnBrowse  *widgets.Button
	btnHistory *widgets.Button
	fTarget    *widgets.InputField
	cbCreate   *widgets.CheckBox
	cbClean    *widgets.CheckBox
	cbIfExists *widgets.CheckBox
	cbSingleTx *widgets.CheckBox
	fJobs      *widgets.InputField
	cbNoOwner  *widgets.CheckBox
	cbNoPriv   *widgets.CheckBox
	ddContents *widgets.DropDown
	cbNoTrig   *widgets.CheckBox
	cbNoComm   *widgets.CheckBox
	cbNoTblspc *widgets.CheckBox
	fRole      *widgets.InputField

	contentsChoice *widgets.DropDownBinding[dump.Contents]

	status    string
	statusErr bool

	// lastAutoTarget is the target name the dialog filled in itself (the
	// database it opened on, then an analyzed archive's), so it replaces only
	// an unedited field (gossms's rule). savedTarget is the field's value
	// while --create shows the archive's name in its place.
	lastAutoTarget string
	savedTarget    string

	// toolRun is the search for pg_restore; infoRun Analyze's listing;
	// checkRun Start's listing and database check. Each is superseded by the
	// next of its kind and abandoned by show and Hide.
	toolRun, infoRun, checkRun latest
	// pgRestore is the client found, nil while looking or when none can
	// restore into the server; toolErr says why not, nil while looking.
	pgRestore *dump.Client
	toolErr   error

	// archive is the archive Analyze read, for the inspect view and the
	// --create target's name, nil until then; it stands for the file field
	// while archive.Path is what the field names.
	archive *dump.Archive

	// findPgRestore, listArchive, runRestore and createDatabase are the
	// search, pg_restore --list, the run and CREATE DATABASE: fakes in tests.
	findPgRestore  func(ctx context.Context, dir string) (*dump.Client, error)
	listArchive    func(ctx context.Context, c *dump.Client, path string) (*dump.Archive, error)
	runRestore     func(ctx context.Context, c *dump.Client, sc *db.ServerConn, dbName string, o dump.RestoreOptions) (*dump.RestoreResult, error)
	createDatabase func(ctx context.Context, sc *db.ServerConn, name string) error
}

// RestoreDialog modes: the option form, the archive view Analyze switches
// to, and the progress view once the restore is running.
const (
	restoreModeForm = iota
	restoreModeInspect
	restoreModeProgress
)

// The dialog's geometry: 24 rows fit an 80×24 terminal, as Backup's.
const (
	restoreDialogW    = 76
	restoreDialogH    = 24
	restoreStatusRows = 5
)

// restoreCancelLabel is the progress view's button that stops the restore.
const restoreCancelLabel = "Cancel Restore"

// NewRestoreDialog creates the dialog; its widgets are built per show.
func NewRestoreDialog(app *App) *RestoreDialog {
	d := &RestoreDialog{app: app, findPgRestore: findPgRestore, listArchive: listArchive,
		runRestore: runRestore, createDatabase: createRestoreDatabase}
	d.FormDialog = propsheet.NewFormDialog("Restore Database", restoreDialogW, restoreDialogH, propsheet.NewForm(), nil)
	d.StatusRows = restoreStatusRows
	d.StatusFrame = func() widgets.StateFrame { return formStatus(d.status, d.statusErr) }
	d.OnCancel = d.Hide
	d.SetContainer(true)
	d.setMode(restoreModeForm)
	return d
}

// setMode switches between the form and the inspect view, with their buttons
// (the progress view is showProgress's). Leaving the form retires its held
// press and blurs it; coming back gives the focus to where it was, the field
// or the button row. Enter from a field presses Analyze, as in gossms; Escape
// in the inspect view goes back to the form.
func (d *RestoreDialog) setMode(mode int) {
	d.mode = mode
	if mode != restoreModeForm {
		d.CancelMouseDrag()
		d.Form.Focus(false)
	}
	var group *widgets.ButtonGroup
	switch mode {
	case restoreModeInspect:
		group = widgets.NewButtonGroup([]widgets.ButtonAction{
			{ID: "restore", Label: "Restore", Run: d.startRestore},
			{ID: "back", Label: "Back", Run: d.backToForm},
		})
		group.SetOptions(dialogs.ModalButtonOptions("restore", d.backToForm, nil))
	default:
		group = widgets.NewButtonGroup([]widgets.ButtonAction{
			{ID: "analyze", Label: "Analyze", Run: d.analyze},
			{ID: "validate", Label: "Validate", Run: d.validate},
			{ID: "copy", Label: "Copy", Run: func() { copyValidated(d.app, d.validate, &d.status, &d.statusErr) }},
			{ID: "restore", Label: "Start Restore", Run: d.startRestore},
			{ID: "cancel", Label: "Cancel", Run: d.Hide},
		})
		group.SetOptions(dialogs.ModalButtonOptions("analyze", d.Hide, d.FocusForm))
	}
	d.SetButtonGroup(group)
	if mode == restoreModeForm {
		group.Focus(d.ButtonsFocused())
		d.Form.Focus(!d.ButtonsFocused())
	}
}

// showRestoreDialog opens Restore Database on sc, its target dbName ("" from
// the Databases folder: the analyzed archive's, or typed).
func (a *App) showRestoreDialog(sc *db.ServerConn, dbName string) {
	if sc != nil && sc.IsEntra() {
		// pg_restore would need the Entra token as its password.
		a.setStatus(entraUnsupportedMessage)
		return
	}
	if !a.requireConn(sc) {
		return
	}
	a.restoreDialog().show(sc, dbName)
}

// show resets the dialog to a fresh form for sc and dbName and displays it.
// The pg_restore client arrives asynchronously.
func (d *RestoreDialog) show(sc *db.ServerConn, dbName string) {
	d.sc = sc
	d.setMode(restoreModeForm)
	d.pgRestore, d.toolErr = nil, nil
	d.archive = nil
	d.abandonLoads()
	d.SetTitle("Restore Database")

	d.btnBrowse = widgets.NewButton("Browse", d.browseFile)
	d.btnHistory = widgets.NewButton("History", d.pickFromHistory)
	d.fFile = widgets.NewInputField("", restoreDialogW, false)
	d.fTarget = widgets.NewInputField(backupLabel("Target database:"), 40, false)
	d.cbCreate = widgets.NewCheckBox("Create the database as dumped (--create)")
	d.cbClean = widgets.NewCheckBox("Drop objects before recreating them (--clean)")
	d.cbIfExists = widgets.NewCheckBox("Only those that exist (--if-exists)")
	d.cbSingleTx = widgets.NewCheckBox("Single transaction (--single-transaction)")
	d.fJobs = widgets.NewInputField("Jobs: ", backupJobsWidth, false)
	d.fJobs.SetInputKind(widgets.InputDigits)
	d.fJobs.SetValue("1")
	d.ddContents = widgets.NewDropDown(backupLabel("Contents:"), nil, backupDDWidth)
	d.contentsChoice = widgets.BindDropDown(d.ddContents, backupContents, backupContentsLabel)
	d.cbNoTrig = widgets.NewCheckBox("Disable triggers")
	d.cbNoOwner = widgets.NewCheckBox("No owner (--no-owner)")
	d.cbNoPriv = widgets.NewCheckBox("No privileges (--no-privileges)")
	d.cbNoComm = widgets.NewCheckBox("No comments (--no-comments)")
	d.cbNoTblspc = widgets.NewCheckBox("No tablespaces (--no-tablespaces)")
	d.fRole = widgets.NewInputField(backupLabel("Restore as role:"), 40, false)
	d.lastAutoTarget, d.savedTarget = dbName, ""
	d.fTarget.SetValue(dbName)
	d.applyRules()
	d.setStatusMsg("Looking for pg_restore...", false)

	d.setFormRows()
	d.FormDialog.Show()
	d.loadClient()
}

func (d *RestoreDialog) setFormRows() {
	d.Form.SetRows(
		serverRow(d.sc),
		propsheet.Note("Backup file or folder (on this machine):"),
		pathRow(d.fFile, d.btnBrowse, d.btnHistory),
		propsheet.NewFieldRow(d.fTarget),
		besideRow(d.ddContents, 2, d.cbNoTrig),
		propsheet.NewFieldRow(d.fRole),
		propsheet.NewFieldRow(d.cbCreate),
		propsheet.NewFieldRow(d.cbClean),
		// Indented under --clean, which it qualifies.
		propsheet.Columns(propsheet.FormColumn{Width: 3},
			propsheet.FormColumn{MinWidth: d.cbIfExists.Width(), Rows: fieldRows(d.cbIfExists)}),
		besideRow(d.cbSingleTx, 3, d.fJobs),
		besideRow(d.cbNoOwner, 2, d.cbNoPriv),
		besideRow(d.cbNoComm, 2, d.cbNoTblspc),
	)
}

// Hide closes the dialog and abandons its loads. A running restore is a
// Task, not a load, and carries on.
func (d *RestoreDialog) Hide() {
	d.abandonLoads()
	d.FormDialog.Hide()
}

func (d *RestoreDialog) abandonLoads() {
	for _, l := range []*latest{&d.toolRun, &d.infoRun, &d.checkRun} {
		l.Abandon()
	}
}

func (d *RestoreDialog) setStatusMsg(msg string, isErr bool) {
	d.status, d.statusErr = msg, isErr
}

// restingStatus is the status line when nothing has gone wrong: the client
// the restore will run, or why there is none.
func (d *RestoreDialog) restingStatus() (string, bool) {
	switch {
	case d.toolErr != nil:
		return d.toolErr.Error(), true
	case d.pgRestore == nil:
		return "Looking for pg_restore...", false
	}
	return "Ready: " + d.pgRestore.String() + " (" + d.pgRestore.Path + ")", false
}

// refreshRestingStatus re-renders the resting status after a change. An
// error or Validate's command line is left alone: the user asked for it.
func (d *RestoreDialog) refreshRestingStatus() {
	if !d.statusErr && !strings.HasPrefix(d.status, backupValidPrefix) {
		d.setStatusMsg(d.restingStatus())
	}
}

// analyzed is the archive Analyze read when it is still the file the form
// names, else nil.
func (d *RestoreDialog) analyzed() *dump.Archive {
	if d.archive != nil && d.archive.Path == dump.ArchivePath(d.fFile.Value()) {
		return d.archive
	}
	return nil
}

// autoFillTarget sets the target field to name unless the user has typed
// their own (gossms's autoFillTarget).
func (d *RestoreDialog) autoFillTarget(name string) {
	if d.cbCreate.Checked() {
		return
	}
	if strings.TrimSpace(d.fTarget.Value()) == "" || d.fTarget.Value() == d.lastAutoTarget {
		d.lastAutoTarget = name
		d.fTarget.SetValue(name)
	}
}

// applyRules greys what the choices rule out, pg_restore's own refusals:
// --if-exists without --clean; one transaction with --create, with parallel
// jobs, or where this pg_restore cannot (dump.Client.SingleTransactionError);
// jobs inside one transaction; --clean and --create with contents that hold no
// tables, disabled triggers but for a data-only restore. --create's target is the archive's own
// database, so the field shows its name, greyed, and gets the typed one
// back after.
func (d *RestoreDialog) applyRules() {
	contents := d.contents()
	allowTick(d.cbNoTrig, contents == dump.ContentsData)
	allowTick(d.cbClean, contents != dump.ContentsData)
	allowTick(d.cbCreate, !contents.NeedsTables())
	allowTick(d.cbIfExists, d.cbClean.Checked())
	create := d.cbCreate.Checked()

	txOK := !create
	if d.pgRestore != nil && d.pgRestore.SingleTransactionError(d.sc.Server.Version()) != nil {
		txOK = false
	}
	allowTick(d.cbSingleTx, txOK)
	if d.cbSingleTx.Checked() {
		d.fJobs.SetValue("1")
	}
	d.fJobs.SetEnabled(!d.cbSingleTx.Checked())

	switch {
	case create && d.fTarget.Enabled():
		d.savedTarget = d.fTarget.Value()
		d.fTarget.SetEnabled(false)
	case !create && !d.fTarget.Enabled():
		d.fTarget.SetValue(d.savedTarget)
		d.fTarget.SetEnabled(true)
	}
	if create {
		name := ""
		if a := d.analyzed(); a != nil {
			name = a.Database
		}
		d.fTarget.SetValue(name)
	}
}

// contents is what of the archive is to be restored.
func (d *RestoreDialog) contents() dump.Contents {
	c, _ := d.contentsChoice.Selected()
	return c
}

// syncForm follows every input: the rules, and the resting status.
func (d *RestoreDialog) syncForm() {
	if d.mode != restoreModeForm {
		return
	}
	d.applyRules()
	d.refreshRestingStatus()
}

// loadClient looks for pg_restore off the UI goroutine (Options' client
// tools directory, else PATH and the usual install directories) and checks
// it can restore into the server.
func (d *RestoreDialog) loadClient() {
	app, find, server, dir := d.app, d.findPgRestore, d.sc.Server.Version(), d.app.cfg.ClientToolsDir
	ctx, tok := d.toolRun.BeginTimeout(context.Background(), genScriptsProbeTimeout)
	app.safego("looking for pg_restore", func() {
		c, err := find(ctx, dir)
		if err == nil {
			err = c.CheckServer(server)
		}
		app.postAndWake(func() {
			if !d.toolRun.Done(tok) || !d.Visible() {
				return
			}
			if err != nil {
				d.pgRestore, d.toolErr = nil, err
			} else {
				d.pgRestore, d.toolErr = c, nil
			}
			d.applyRules()
			if !d.statusErr && d.status == "Looking for pg_restore..." {
				d.setStatusMsg(d.restingStatus())
			}
		})
	})
}

// findPgRestore is the dialog's search: dump.Find for pg_restore.
func findPgRestore(ctx context.Context, dir string) (*dump.Client, error) {
	return dump.Find(ctx, dump.PgRestore, dir)
}

// listArchive is Analyze's and Start's read of the archive.
func listArchive(ctx context.Context, c *dump.Client, path string) (*dump.Archive, error) {
	return c.List(ctx, path)
}

// runRestore is the restore's run, on the connection's own options.
func runRestore(ctx context.Context, c *dump.Client, sc *db.ServerConn, dbName string, o dump.RestoreOptions) (*dump.RestoreResult, error) {
	if sc.IsEntra() {
		return nil, errors.New(entraUnsupportedMessage)
	}
	co, err := sc.ToolOptions(ctx, db.RoleExplorer)
	if err != nil {
		return nil, err
	}
	return c.Restore(ctx, co, sc.Server.Version(), dbName, o)
}

// createRestoreDatabase creates the missing target from template0, as
// pg_restore's documentation has it: template1's own additions would
// collide with the archive's objects. Encoding and locale are the server's
// defaults; --create is what keeps the dumped database's.
func createRestoreDatabase(ctx context.Context, sc *db.ServerConn, name string) error {
	_, err := sc.Server.CreateDatabase(ctx, pgmo.CreateDatabaseRequest{Name: name, Template: "template0"})
	return err
}

// FocusClipboardTargetAt implements core.ClipboardFocuser: a right-click on
// one of the form's text fields focuses it. The other views have none.
func (d *RestoreDialog) FocusClipboardTargetAt(x, y int) bool {
	if d.mode != restoreModeForm {
		return false
	}
	return d.FormDialog.FocusClipboardTargetAt(x, y)
}

// FocusedClipboardTarget implements core.ClipboardHost: the focused text
// field of the form; nil in the other views.
func (d *RestoreDialog) FocusedClipboardTarget() core.ClipboardTarget {
	if d.mode != restoreModeForm {
		return nil
	}
	return d.FormDialog.FocusedClipboardTarget()
}
