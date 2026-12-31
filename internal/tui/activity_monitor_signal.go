package tui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/tui/gate"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
)

// terminateWait is how long Terminate Session waits for the process to exit
// (pgmo.Server.TerminateBackend's wait), so the refresh that follows shows
// it gone rather than still rolling back.
const terminateWait = 5 * time.Second

// processSignaller is Cancel Query and Terminate Session for the Activity
// Monitor tabs that list processes (gossms's sessionKiller): look the process up
// afresh, confirm by what it is now, signal.
type processSignaller struct {
	am *ActivityMonitor
	// refresh reads the tab again once its processes may have changed.
	refresh func()
}

// newDashboardSignaller is the signaller of a tab the activity collector feeds:
// it asks the collector for a sample at once.
func (am *ActivityMonitor) newDashboardSignaller() *processSignaller {
	return &processSignaller{am: am, refresh: func() {
		if am.act.runner != nil {
			am.act.runner.Trigger()
		}
	}}
}

// menuItems is a grid's own part of its cell menu, for the selected row's
// process, ok false when it names none (s nil for one the read did not return):
// Cancel Query and Terminate Session (gossms's Kill Process), then
// Open in Query Window. The two signals
// are disabled with a note on a row that names none, and gated on the
// process's role (gate.SignalRights): a superuser's process and one with no
// role are a superuser's to signal. A blocker the read did not return has
// no role to gate on, so only the server answers for it.
func (ps *processSignaller) menuItems(pid int, s *pgmo.Session, ok bool) []controls.MenuItem {
	cancel := controls.MenuItem{Label: "Cancel Query..."}
	term := controls.MenuItem{Label: "Terminate Session..."}
	sc := ps.am.feedConn
	if !ok || sc == nil || sc.Server == nil {
		for _, it := range []*controls.MenuItem{&cancel, &term} {
			it.Enabled = func() bool { return false }
			it.Note = "no process"
		}
		return []controls.MenuItem{cancel, term, ps.openQueryItem(s)}
	}
	cancel.Action = func() { ps.lookUpProcess(pid, procCancel) }
	term.Action = func() { ps.lookUpProcess(pid, procTerminate) }
	if s == nil {
		return []controls.MenuItem{cancel, term, ps.openQueryItem(s)}
	}
	// Gated on the probed Object Explorer connection: the panel's own is the
	// same login, and no one probes it.
	t := gate.SignalTarget(s)
	return []controls.MenuItem{
		gate.Item(cancel, ps.am.conn, t, gate.SignalRights()...),
		gate.Item(term, ps.am.conn, t, gate.SignalRights()...),
		ps.openQueryItem(s),
	}
}

// openQueryItem opens s's statement in a query window connected to the
// watched server, in s's database, not run (Top Queries' Open in Query
// Window). Show Value has it unconnected, to read.
func (ps *processSignaller) openQueryItem(s *pgmo.Session) controls.MenuItem {
	it := controls.MenuItem{Label: "Open in Query Window"}
	switch {
	case s == nil:
		it.Note = "no process"
	case s.DetailsHidden:
		it.Note = "statement withheld from this role"
	case strings.TrimSpace(s.Query) == "":
		it.Note = "no statement"
	case s.Database == "":
		it.Note = "no database"
	}
	if it.Note != "" {
		it.Enabled = func() bool { return false }
		return it
	}
	it.Action = func() {
		if ps.am.app.requireConn(ps.am.conn) {
			ps.am.app.openQueryWithText(ps.am.conn, s.Database, s.Query)
		}
	}
	return it
}

// procSignal is which of the two signals a menu item sends.
type procSignal int

const (
	procCancel procSignal = iota
	procTerminate
)

// title is the signal's dialog title.
func (sig procSignal) title() string {
	if sig == procTerminate {
		return "Terminate Session"
	}
	return "Cancel Query"
}

// lookUpProcess reads the process afresh before asking: the grid may be
// minutes old and a PID is reused once its process ends, so the
// confirmation names the role, database and query the signal will actually
// hit.
func (ps *processSignaller) lookUpProcess(pid int, sig procSignal) {
	conn := ps.am.feedConn
	if conn == nil || conn.Server == nil {
		return
	}
	ps.am.app.setStatus(fmt.Sprintf("Reading process %d...", pid))
	ps.am.app.safego("reading process "+strconv.Itoa(pid), func() {
		ctx, cancel := context.WithTimeout(conn.Server.Context(), procReadTimeout)
		defer cancel()
		s, err := conn.Server.SessionByPID(ctx, pid)
		ps.am.app.postAndWake(func() { ps.confirmSignal(pid, sig, s, err) })
	})
}

// confirmSignal asks before the signal, or says why there is none to ask
// about.
func (ps *processSignaller) confirmSignal(pid int, sig procSignal, s *pgmo.Session, err error) {
	if !ps.am.app.panelHosted(ps.am) || ps.am.feedConn == nil {
		return
	}
	app := ps.am.app
	app.setStatus("")
	switch {
	case errors.Is(err, pgmo.ErrNotFound):
		app.alertDialog().ShowAlert(sig.title(), fmt.Sprintf("Process %d has ended.", pid))
		ps.refresh()
		return
	case err != nil:
		app.alertDialog().ShowAlert(sig.title(), fmt.Sprintf("Process %d could not be read: %v", pid, err))
		return
	case s.IsCurrent:
		// The read ran on the connection the signal would go out on.
		app.alertDialog().ShowAlert(sig.title(), fmt.Sprintf(
			"Process %d is this Activity Monitor's own connection and cannot be signalled from here.", pid))
		return
	}
	app.confirmDialog().ShowConfirmDefaultNo(sig.title(), signalPrompt(sig, s), func(confirmed bool) {
		if confirmed {
			ps.signal(pid, sig)
		}
	})
}

// signalPrompt names what is about to be signalled and what follows. A
// server process (no role) says so rather than showing blanks; a query cut
// to its first line.
func signalPrompt(sig procSignal, s *pgmo.Session) string {
	q, _, cut := strings.Cut(strings.TrimSpace(s.Query), "\n")
	if cut {
		q += " …"
	}
	q = core.Truncate(q, 60)
	head := fmt.Sprintf("Cancel the query of process %d?", s.PID)
	tail := "The query stops with an error; the session stays connected, and a transaction it was in is left aborted."
	if sig == procTerminate {
		head = fmt.Sprintf("Terminate process %d?", s.PID)
		tail = "The session is disconnected. Any open transaction it has is rolled back, which can take as long as the work it undoes."
	}
	return fmt.Sprintf("%s\n\nRole: %s\nDatabase: %s\nApplication: %s\nClient: %s\nState: %s\nQuery: %s\n\n%s",
		head, orNone(s.Role), orNone(s.Database), orNone(s.ApplicationName), orNone(clientText(s)),
		orNone(s.State), orNone(q), tail)
}

// signal sends sig to pid on the panel's connection, then refreshes the tab.
func (ps *processSignaller) signal(pid int, sig procSignal) {
	conn := ps.am.feedConn
	if conn == nil || conn.Server == nil {
		return
	}
	verb := "Cancelling the query of"
	if sig == procTerminate {
		verb = "Terminating"
	}
	var delivered bool
	ps.am.app.runWithProgress(progressJob{
		title:   sig.title(),
		message: fmt.Sprintf("%s process %d...", verb, pid),
		what:    strings.ToLower(sig.title()) + " " + strconv.Itoa(pid),
		sc:      conn,
	}, func(ctx context.Context, _ progressReport) error {
		var err error
		if sig == procTerminate {
			delivered, err = conn.Server.TerminateBackend(ctx, pid, terminateWait)
		} else {
			delivered, err = conn.Server.CancelBackend(ctx, pid)
		}
		return err
	}, func(err error, cancelled bool) {
		if !ps.am.app.panelHosted(ps.am) || conn.IsEntra() && !conn.EntraActive() {
			return
		}
		ps.am.app.setStatus(signalStatus(pid, sig, delivered, err, cancelled))
		ps.refresh()
	})
}

// signalStatus is the status line after a signal. A false answer without an
// error is the server's "not a backend process" (ended, or an auxiliary
// process no signal reaches), or for a terminate one that has not exited
// within terminateWait.
func signalStatus(pid int, sig procSignal, delivered bool, err error, cancelled bool) string {
	switch {
	case cancelled:
		// The signal may have reached the server before the cancel; the
		// refresh shows which.
		return fmt.Sprintf("%s of process %d cancelled", sig.title(), pid)
	case err != nil:
		return fmt.Sprintf("%s of process %d failed: %s", sig.title(), pid, errorLine(err.Error()))
	case !delivered && sig == procTerminate:
		return fmt.Sprintf("Process %d has not exited: it had ended, is not a backend process, or is still exiting", pid)
	case !delivered:
		return fmt.Sprintf("Process %d was not signalled: it had ended or is not a backend process", pid)
	case sig == procTerminate:
		return fmt.Sprintf("Process %d terminated", pid)
	}
	return fmt.Sprintf("Query of process %d cancelled", pid)
}
