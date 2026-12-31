//go:build livedb

package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/query"
)

// With AutoReconnect on, a window whose backend is terminated while idle, mid-run
// or in a transaction gets a new session in the same database, with the title
// bar's settings, and without the old one's temporary table and SETs; the run is
// not repeated. Run as TestLiveUsedBy.
func TestLiveAutoReconnect(t *testing.T) {
	if *livedb == "" {
		t.Skip("no -livedb")
	}
	o, err := pgmo.ParseConnectionString(*livedb)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	sc, err := db.Connect(ctx, config.Connection{
		Host: o.Host, Port: o.Port, Database: o.Database, User: o.User,
		Service: o.Service, SSLMode: o.SSLMode, SSLRootCert: o.SSLRootCert,
	}, db.RoleExplorer)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sc.Close)
	a, qp := newQueryApp(t)
	t.Cleanup(qp.Close)
	a.cfg.AutoReconnect = true
	a.connectForQueryPanel(qp, sc, "postgres", nil) // not the service's database
	drainUntil(t, a, func() bool { return !qp.connecting() }, "connect")
	if !qp.connected() {
		t.Fatal(a.statusText)
	}
	idle := func() bool { return !qp.executing && !qp.connecting() }
	run := func(sql string) *query.Result {
		t.Helper()
		qp.editor.SetText(sql)
		qp.Execute()
		drainUntil(t, a, idle, sql)
		return qp.result
	}
	terminate := func() {
		t.Helper()
		if _, err := sc.Server.Pool().Exec(ctx, "SELECT pg_catalog.pg_terminate_backend($1, 5000)", int32(qp.pid)); err != nil {
			t.Fatal(err)
		}
	}
	check := func(what string, pid uint32) {
		t.Helper()
		if !qp.connected() || uint32(qp.pid) == pid || qp.tx != query.TxIdle || qp.settings.SearchPath == "pg_catalog" ||
			qp.settings.StatementTimeout != "50s" {
			t.Fatalf("%s: connected %v, PID %d after %d, tx %v, settings %+v, status %q", what, qp.connected(), qp.pid, pid, qp.tx, qp.settings, a.statusText)
		}
		res := run("SELECT current_database(), to_regclass('pg_temp.pgms_auto') IS NULL")
		if row := res.Sets[0].Rows[0]; row[0] != "postgres" || row[1] != "t" {
			t.Errorf("%s: database, table gone = %v", what, row)
		}
	}
	qp.setSetting(query.SettingStatementTimeout, "50s")
	drainUntil(t, a, func() bool { return len(qp.pins) == 1 }, "the setting")

	for _, sql := range []string{"", "BEGIN;"} {
		run("CREATE TEMP TABLE pgms_auto (a int); SET search_path = pg_catalog;" + sql)
		pid := uint32(qp.pid)
		terminate()
		res := run("SELECT 1")
		if !res.SessionLost || len(res.Sets) != 0 || !strings.Contains(qp.messages.Text(), "Reconnected to") {
			t.Fatalf("lost %v, %d sets, Messages:\n%s", res.SessionLost, len(res.Sets), qp.messages.Text())
		}
		check("idle "+sql, pid)
	}

	pid := uint32(qp.pid)
	qp.editor.SetText("SELECT pg_sleep(20)")
	qp.Execute()
	terminate()
	drainUntil(t, a, idle, "the run cut short")
	check("mid-run", pid)

	run("BEGIN; CREATE TEMP TABLE pgms_auto (a int)")
	pid = uint32(qp.pid)
	terminate()
	transactionItem(t, a, "Commit Transaction").Action()
	drainUntil(t, a, idle, "COMMIT")
	if !strings.Contains(a.alertDialog().Message(), "A new session is being opened") {
		t.Errorf("alert %q", a.alertDialog().Message())
	}
	a.alertDialog().Hide()
	check("commit", pid)
}
