package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/query"
)

// refusingSession is fakeSession on an address that refuses a dial at once, so
// an attempt shows as a failed one.
func refusingSession(qp *QueryPanel, tx query.TxStatus) {
	fakeSession(qp, tx)
	qp.conn.Opts = config.Connection{Host: "127.0.0.1", Port: 1, User: "alice", SSLMode: "disable"}
}

// A lost run's panel dials a new session in the database it was in; Messages
// says it is new and what is gone, and the header shows the new session's
// settings (gossms 363ee613).
func TestLostSessionReconnectsWhenAsked(t *testing.T) {
	a, qp := newQueryApp(t)
	a.cfg.AutoReconnect = true
	fakeSession(qp, query.TxActive)
	qp.settings.SearchPath = "old"
	qp.pin(query.SettingStatementTimeout, "5s")
	old := qp.conn
	res := &query.Result{SessionLost: true}
	qp.noteSessionState(qp.session, res)
	if got := res.Messages[0].Text; !strings.Contains(got, "reconnecting") || strings.Contains(got, "Query > Reconnect") {
		t.Errorf("lost message = %q, want it to say a new session is coming", got)
	}
	qp.setResult(res, false)
	var asked string
	var pinned []sessionPin
	qp.reconnectLost(res, func(_ context.Context, lost *db.ServerConn, opts config.Connection, pins []sessionPin) (
		*db.ServerConn, *query.Session, query.SessionState, []string, error) {
		if lost != old {
			t.Error("the dial was not told which connection it replaces")
		}
		asked, pinned = opts.Database, pins
		return &db.ServerConn{Opts: opts}, &query.Session{}, query.SessionState{
			Database: "app", PID: 62, Tx: query.TxIdle, Settings: query.Settings{SearchPath: "new"}}, nil, nil
	})
	drainUntil(t, a, func() bool { return !qp.connecting() }, "the reconnect")
	if asked != "app" || len(pinned) != 1 || !qp.connected() || qp.pid != 62 || qp.tx != query.TxIdle || qp.settings.SearchPath != "new" {
		t.Errorf("dialled %q with pins %v; connected %v, PID %d, tx %v, settings %+v", asked, pinned, qp.connected(), qp.pid, qp.tx, qp.settings)
	}
	for _, want := range []string{"Reconnected to srv", "PID 62", "database app", "temporary tables, prepared statements", "but those set in the title bar"} {
		if !strings.Contains(qp.messages.Text(), want) {
			t.Errorf("Messages lacks %q:\n%s", want, qp.messages.Text())
		}
	}
	if !strings.HasPrefix(a.statusText, "Reconnected") {
		t.Errorf("status %q", a.statusText)
	}
}

// A run that comes back lost dials again only when Options asks, and never for
// Entra. The failure is in the run's Messages, a What-If run's (which installs
// a copy of its result) included, and in no alert.
func TestLostRunReconnectsOnlyWhenAsked(t *testing.T) {
	for _, c := range []struct {
		name                string
		auto, entra, whatIf bool
		dials               bool
	}{
		{name: "off"},
		{name: "on", auto: true, dials: true},
		{name: "what-if", auto: true, whatIf: true, dials: true},
		{name: "entra", auto: true, entra: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, qp := newQueryApp(t)
			a.cfg.AutoReconnect = c.auto
			refusingSession(qp, query.TxIdle)
			run := func(context.Context, *query.Session) *query.Result { return &query.Result{SessionLost: true} }
			finish := qp.setResult
			if c.whatIf {
				finish = func(res *query.Result, cancelled bool) {
					qp.setWhatIf(&query.WhatIfResult{Result: res, HypoPG: query.HypoPGUsable}, cancelled)
				}
			}
			if c.entra {
				qp.conn.Opts.AuthMethod = config.AuthEntraMFA
				qp.executing = true
				res := run(t.Context(), nil)
				qp.noteSessionState(qp.session, res)
				qp.executing = false
				finish(res, false)
				if qp.autoReconnects() {
					t.Error("an Entra tab would reconnect")
				}
			} else {
				qp.launch("a lost run", "", nil, run, finish)
				drainUntil(t, a, func() bool { return !qp.executing && !qp.connecting() }, "the lost run")
			}
			text := qp.messages.Text()
			if got := strings.Contains(text, "Reconnecting failed: ") && strings.Contains(text, "use Query > Reconnect to try again"); got != c.dials {
				t.Errorf("dialled = %v, want %v; Messages:\n%s", got, c.dials, text)
			}
			if got := strings.Contains(text, "use Query > Reconnect to start"); got != (!c.auto) {
				t.Errorf("pointed at Reconnect = %v:\n%s", got, text)
			}
			if qp.connected() || a.alertDialog().Visible() {
				t.Errorf("connected %v, alert %q; want neither", qp.connected(), a.alertDialog().Message())
			}
		})
	}
}

// The Query menu's COMMIT that finds the session lost dials a new one and its
// alert says so, still there when the dial fails; a close's does not dial.
func TestCommitOnALostSessionReconnectsOnlyFromTheMenu(t *testing.T) {
	for _, menu := range []bool{true, false} {
		a, qp := newQueryApp(t)
		a.cfg.AutoReconnect = true
		refusingSession(qp, query.TxActive)
		qp.endTransactionFailed(qp.session, true, menu, query.TxIdle, true, errors.Join(query.ErrCommitUnknown))
		if qp.connecting() != menu {
			t.Errorf("menu %v: connecting = %v", menu, qp.connecting())
		}
		drainUntil(t, a, func() bool { return !qp.connecting() }, "the reconnect")
		msg, status, next := a.alertDialog().Message(), "Connection lost", "use Query > Reconnect to start"
		if menu {
			status, next = "Connection error", "A new session is being opened"
		}
		if !strings.Contains(msg, "check the data") || !strings.Contains(msg, next) || !strings.HasPrefix(a.statusText, status) {
			t.Errorf("menu %v: alert %q, status %q", menu, msg, a.statusText)
		}
	}
}
