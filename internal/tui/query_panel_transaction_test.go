package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/tuikit/controls"
)

// transactionItem is Query > Commit Transaction or Rollback Transaction.
func transactionItem(t *testing.T, a *App, label string) controls.MenuItem {
	t.Helper()
	for _, it := range a.queryMenu().Items {
		if it.Label == label {
			return it
		}
	}
	t.Fatalf("no Query > %s", label)
	return controls.MenuItem{}
}

func TestTransactionMarkInTabList(t *testing.T) {
	_, qp := newQueryApp(t)
	for tx, want := range map[query.TxStatus]string{
		query.TxIdle:   "(4242) srv",
		query.TxActive: "(4242) TRAN srv",
		query.TxFailed: "(4242) TRAN FAILED srv",
	} {
		fakeSession(qp, tx)
		if got := qp.ListTitle(); !strings.HasSuffix(got, want) {
			t.Errorf("%v: ListTitle = %q, want it to end %q", tx, got, want)
		}
	}
}

// Commit is withheld in a failed transaction, which COMMIT would roll back.
func TestTransactionMenuItemsFollowTheSession(t *testing.T) {
	a, qp := newQueryApp(t)
	check := func(name string, commit, rollback bool) {
		t.Helper()
		c, r := transactionItem(t, a, "Commit Transaction"), transactionItem(t, a, "Rollback Transaction")
		if c.Enabled() != commit || r.Enabled() != rollback {
			t.Errorf("%s: commit %v, rollback %v; want %v, %v", name, c.Enabled(), r.Enabled(), commit, rollback)
		}
	}
	check("unconnected", false, false)
	fakeSession(qp, query.TxIdle)
	check("idle", false, false)
	qp.tx = query.TxActive
	check("open", true, true)
	qp.executing = true
	check("running", false, false)
	qp.executing, qp.connectingTo = false, "other"
	check("connecting", false, false)
	qp.connectingTo, qp.tx = "", query.TxFailed
	check("failed", false, true)
	if !transactionItem(t, a, "Commit Transaction").NoteWhen() {
		t.Error("the greyed Commit does not say why")
	}
}

// Rollback asks first, and an answer that finds the session gone does nothing.
func TestRollbackTransactionAsks(t *testing.T) {
	a, qp := newQueryApp(t)
	fakeSession(qp, query.TxActive)
	transactionItem(t, a, "Rollback Transaction").Action()
	if cd := a.confirmDialog(); !cd.Visible() || !strings.Contains(cd.Message(), "changes are lost") || qp.executing {
		t.Fatalf("prompt %q, executing %v; want the rollback asked about", cd.Message(), qp.executing)
	}
	fakeSession(qp, query.TxActive) // a new session behind the question
	answerDelete(t, a, false)
	if qp.executing {
		t.Error("rolled back another session's transaction")
	}
}

// What the panel shows after a failure is the state the server reported, not
// the one before it, and a window closed meanwhile gets no alert.
func TestEndTransactionFailed(t *testing.T) {
	refused := errors.New("refused")
	for _, c := range []struct {
		name         string
		commit, lost bool
		tx           query.TxStatus
		err          error
		title, want  string
	}{
		{"rollback refused", false, false, query.TxActive, refused, "Rollback Failed", "still there to deal with"},
		{"commit refused", true, false, query.TxIdle, refused, "Commit Failed", "nothing it did was kept"},
		{"commit of a failed one", true, false, query.TxIdle, query.ErrCommitRolledBack, "Commit Failed", "COMMIT rolled it back"},
		{"rollback lost", false, true, query.TxIdle, refused, "Rollback Failed", "server rolled the transaction back"},
		{"commit unanswered", true, true, query.TxIdle, query.ErrCommitUnknown, "Commit Not Confirmed", "committed or rolled back"},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, qp := newQueryApp(t)
			fakeSession(qp, c.tx)
			qp.endTransactionFailed(qp.session, c.commit, true, c.tx, c.lost, c.err)
			if d := a.alertDialog(); !d.Visible() || d.Title() != c.title || !strings.Contains(d.Message(), c.want) {
				t.Errorf("alert %q %q, want %q with %q", d.Title(), d.Message(), c.title, c.want)
			}
			if qp.connected() == c.lost {
				t.Errorf("connected = %v after lost = %v", qp.connected(), c.lost)
			}
		})
	}
	a, qp := newQueryApp(t)
	fakeSession(qp, query.TxActive)
	qp.endTransactionFailed(&query.Session{}, true, true, query.TxIdle, true, refused)
	if a.alertDialog().Visible() || !strings.Contains(a.statusText, "was closed") || !qp.connected() {
		t.Errorf("closed window: alert %v, status %q", a.alertDialog().Visible(), a.statusText)
	}
}

// The status bar says a run left a transaction open once, on the run that
// opened it, and not with Autocommit off.
func TestRunThatOpensATransactionSaysSoOnce(t *testing.T) {
	a, qp := newQueryApp(t)
	fakeSession(qp, query.TxIdle)
	for i, c := range []struct {
		tx     query.TxStatus
		manual bool
		want   bool
	}{
		{query.TxIdle, false, false}, {query.TxActive, false, true}, {query.TxActive, false, false},
		{query.TxIdle, false, false}, {query.TxActive, true, false}, {query.TxIdle, false, false},
		{query.TxFailed, false, false},
	} {
		qp.manualCommit = c.manual
		qp.launch("a test run", "", nil,
			func(context.Context, *query.Session) *query.Result { return &query.Result{Tx: c.tx, Statements: 1} },
			qp.setResult)
		drainUntil(t, a, func() bool { return !qp.executing }, "the run")
		if got := strings.HasPrefix(a.statusText, "Transaction left open — Query completed"); got != c.want {
			t.Errorf("run %d: status %q, noted want %v", i, a.statusText, c.want)
		}
	}
}
