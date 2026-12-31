package tui

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/query"
)

// fakeDial is dialQueryPanelUsing's background half succeeding at once with a
// session nothing runs on; conn is the connection it made, ctx the dial's.
// hold, if set, keeps it dialling until closed.
type fakeDial struct {
	conn *db.ServerConn
	ctx  context.Context
	hold chan struct{}
}

func (f *fakeDial) open(ctx context.Context, _ *db.ServerConn, _ config.Connection, _ []sessionPin) (*db.ServerConn, *query.Session, query.SessionState, []string, error) {
	f.ctx = ctx
	if f.hold != nil {
		<-f.hold
	}
	f.conn = &db.ServerConn{Opts: config.Connection{Host: "srv"}}
	return f.conn, &query.Session{}, query.SessionState{Database: "app", PID: 7, Tx: query.TxIdle}, nil, nil
}

// A connection made before its source was disconnected, delivered after, is
// closed rather than attached, and the generated query does not run (gossms
// 3dbb39e). So is one whose panel closed or dialled again meanwhile.
func TestQueuedConnectionOfACancelledDialIsDropped(t *testing.T) {
	for _, tc := range []struct {
		name   string
		attach bool
		status string // what the status bar then says
		then   func(a *App, qp *QueryPanel, disconnect context.CancelFunc)
	}{
		{"wanted", true, "Opened query session 7 on", func(*App, *QueryPanel, context.CancelFunc) {}},
		{"source disconnected", false, "Cancelled connecting to", func(_ *App, _ *QueryPanel, disconnect context.CancelFunc) { disconnect() }},
		{"panel closed", false, "", func(a *App, qp *QueryPanel, _ context.CancelFunc) { a.closePanelByPointer(qp) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, qp := newQueryApp(t)
				ctx, disconnect := context.WithCancel(t.Context())
				defer disconnect()
				var f fakeDial
				ran := false
				a.dialQueryPanelUsing(ctx, qp, config.Connection{Host: "srv"}, "", nil, nil, func() { ran = true }, f.open)
				synctest.Wait() // the result is queued, not delivered
				tc.then(a, qp, disconnect)
				a.drainPending()
				synctest.Wait()
				if f.conn == nil {
					t.Fatal("nothing was dialled")
				}
				if (qp.conn == f.conn) != tc.attach || (qp.session != nil) != tc.attach || ran != tc.attach {
					t.Errorf("attached %v, session %v, ran %v; want all %v", qp.conn == f.conn, qp.session != nil, ran, tc.attach)
				}
				if qp.connectingTo != "" {
					t.Errorf("still connecting to %q", qp.connectingTo)
				}
				if !strings.Contains(a.statusText, tc.status) {
					t.Errorf("status %q, want %q", a.statusText, tc.status)
				}
			})
		})
	}
}

// Closing a panel aborts its dial, rather than leave it to its timeout.
func TestClosingAPanelCancelsItsDial(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, qp := newQueryApp(t)
		f := fakeDial{hold: make(chan struct{})}
		a.dialQueryPanelUsing(t.Context(), qp, config.Connection{Host: "srv"}, "", nil, nil, nil, f.open)
		synctest.Wait()
		a.closePanelByPointer(qp)
		if f.ctx.Err() == nil {
			t.Error("the dial is still running for a closed panel")
		}
		close(f.hold)
		synctest.Wait()
		a.drainPending()
		synctest.Wait()
	})
}

// A newer dial of the same panel wins, and the older one's result, delivered
// while it is still dialling, leaves its connecting state alone.
func TestNewerDialSupersedesTheQueuedOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, qp := newQueryApp(t)
		var first fakeDial
		second := fakeDial{hold: make(chan struct{})}
		var ran []string
		a.dialQueryPanelUsing(t.Context(), qp, config.Connection{Host: "srv"}, "", nil, nil, func() { ran = append(ran, "first") }, first.open)
		synctest.Wait()
		a.dialQueryPanelUsing(t.Context(), qp, config.Connection{Host: "srv"}, "", nil, nil, func() { ran = append(ran, "second") }, second.open)
		synctest.Wait()
		a.drainPending()
		if qp.connectingTo != "srv" || !strings.HasPrefix(a.statusText, "Connecting to") {
			t.Errorf("the older dial ended the newer one's wait: connecting to %q, status %q", qp.connectingTo, a.statusText)
		}
		close(second.hold)
		synctest.Wait()
		a.drainPending()
		synctest.Wait()
		if qp.conn != second.conn || strings.Join(ran, ",") != "second" {
			t.Errorf("ran %q, attached the second %v; want the second only", ran, qp.conn == second.conn)
		}
	})
}

// A generated query's window opened on a connection closed meanwhile keeps
// its text and dials nothing (gossms 8a3071a).
func TestQueryOnAClosedConnectionOpensUnconnected(t *testing.T) {
	a := newFrameApp(120, 40)
	sc := &db.ServerConn{Opts: config.Connection{Host: "srv"}}
	sc.Close()
	qp := a.openQueryWithText(sc, "app", "SELECT 1")
	if qp.connectingTo != "" || qp.editor.Text() != "SELECT 1" {
		t.Errorf("connecting to %q with text %q; want no dial", qp.connectingTo, qp.editor.Text())
	}
}

// Under Results To File a generated query's run opens a file prompt, which
// must not take over what the user moved to while the window connected
// (gossms 31516bc).
func TestExecuteGeneratedFilePromptKeepsToItsContext(t *testing.T) {
	const sql = "SELECT 1"
	for _, tc := range []struct {
		name   string
		prompt bool
		then   func(a *App)
	}{
		{"unchanged", true, func(*App) {}},
		{"a dialog", false, func(a *App) { a.alertDialog().ShowAlert("Newer", "Keep this dialog") }},
		{"another tab", false, func(a *App) { a.openQueryWithText(nil, "", "") }},
		{"Object Explorer", false, func(a *App) { a.focusExplorer() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, qp := newQueryApp(t)
			fakeSession(qp, query.TxIdle)
			qp.resultsMode = ResultsModeFile
			qp.editor.SetText(sql)
			tc.then(a)
			qp.executeGenerated(sql)
			if got := a.fileDialog().Visible(); got != tc.prompt {
				t.Errorf("file prompt visible = %v, want %v", got, tc.prompt)
			}
			if qp.executing {
				t.Error("ran without a file")
			}
		})
	}
}

// The run commands are greyed, and F5 is a no-op, while the panel's dial is in
// flight; a panel with no connection keeps them, since running there opens the
// Connect dialog (gossms 15e9aab5). What waits for the dial still runs.
func TestRunCommandsGreyWhileThePanelConnects(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, qp := newQueryApp(t)
		check := func(when string, want bool) {
			t.Helper()
			seen := map[string]bool{}
			gate := func(what string, enabled func() bool) {
				t.Helper()
				seen[what] = true
				if got := enabled == nil || enabled(); got != want {
					t.Errorf("%s: %s enabled = %v, want %v", when, what, got, want)
				}
			}
			for _, it := range a.queryMenu().Items {
				if slices.Contains([]string{"Execute", "Estimated Execution Plan"}, it.Label) {
					gate("Query > "+it.Label, it.Enabled)
				}
			}
			for _, b := range a.queryToolbar() {
				if slices.Contains([]string{"Execute", "Execute Selection", "Show Estimated Execution Plan"}, b.Tooltip) {
					gate("toolbar "+b.Tooltip, b.Enabled)
				}
			}
			for _, act := range a.queryStatusActions(qp) {
				if act.key == "execute" || act.key == "execute-selection" {
					gate("footer", act.Enabled)
				}
			}
			if len(seen) != 6 {
				t.Errorf("%s: checked %v, want 6 commands", when, seen)
			}
		}
		check("unconnected", true)

		f := fakeDial{hold: make(chan struct{})}
		landed := false
		a.dialQueryPanelUsing(t.Context(), qp, config.Connection{Host: "srv"}, "", nil, nil, func() {
			landed = true
			check("in the dial's own callback", true)
		}, f.open)
		synctest.Wait()
		check("connecting", false)
		qp.editor.SetText("SELECT 1")
		qp.editor.SelectAll()
		check("connecting, text selected", false)
		a.handleKey(key(tcell.KeyF5))
		if qp.executing || qp.resultsNotice != "" || a.connectDialog().Visible() {
			t.Errorf("F5 while connecting: executing %v, notice %q, Connect dialog %v; want nothing",
				qp.executing, qp.resultsNotice, a.connectDialog().Visible())
		}

		close(f.hold)
		synctest.Wait()
		a.drainPending()
		synctest.Wait()
		if !landed {
			t.Fatal("the dial did not land")
		}
		check("connected", true)
	})
}
