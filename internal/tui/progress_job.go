package tui

import (
	"context"
	"time"

	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/dialogs"
)

// progress_job.go runs a menu-driven write behind the progress dialog
// (gossms ffa8e8b6afc7, progress_job.go): Delete, Rename and Move to Schema,
// and the Maintenance cascade's commands.

// progressRevealDelay is how long the progress dialog holds back before it
// draws (dialogs.ProgressDialog.RevealDelay). Long enough that a DROP answered
// at once never flashes a box, short enough that a slow one shows the dialog
// before the user wonders whether the Yes registered.
const progressRevealDelay = 250 * time.Millisecond

// serverWriteTimeout bounds a menu-driven write: long enough for a DROP that
// waits on a lock behind a long transaction, bounded so a dead connection
// still reports. Cancel ends it sooner.
const serverWriteTimeout = 5 * time.Minute

// progressJob is one write run behind the progress dialog: the write a
// confirmation was asked for, from the moment it was answered until the server
// comes back. See App.runWithProgress.
type progressJob struct {
	title   string // the dialog's title, normally the confirmation's
	message string // what the dialog says is happening
	what    string // names the goroutine in a panic report

	// sc is the connection the work runs on; its context is the parent of the one
	// handed to the work.
	sc *db.ServerConn

	// noTimeout drops serverWriteTimeout: for work whose length is the data's
	// (a VACUUM FULL of a large table), which Cancel and the connection's
	// closing still end.
	noTimeout bool
}

// progressReport replaces the dialog's message from the work goroutine (the
// object a batch has reached). Safe from any goroutine.
type progressReport = dialogs.ProgressReport

// runWithProgress runs work on a background goroutine behind the progress dialog,
// then hands its error to done on the UI goroutine once the dialog has closed.
// The lifecycle — Cancel leaving the dialog up until work returns, done's
// cancelled true only when Cancel was pressed *and* work failed, the release on
// a panic, a late report dropped — is dialogs.ProgressDialog.Run. What stays
// here is the context's parent and timeout, and the refusal's status text.
func (a *App) runWithProgress(job progressJob, work func(ctx context.Context, report progressReport) error, done func(err error, cancelled bool)) {
	ctx, stop := context.WithTimeout(job.sc.Server.Context(), serverWriteTimeout)
	if job.noTimeout {
		stop()
		ctx, stop = context.WithCancel(job.sc.Server.Context())
	}
	if !a.progressDialog().Run(ctx, stop, a.runner(), &a.wake, dialogs.ProgressJob{
		Title: job.title, Message: job.message, What: job.what,
	}, work, done) {
		// Unreachable from the keyboard (the dialog takes every key while a job runs),
		// so this is a job started from a callback, and running it unseen behind another
		// job's dialog is the one thing not to do.
		a.setStatus("Another operation is still running — try again when it finishes")
	}
}
