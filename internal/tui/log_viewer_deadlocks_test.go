package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo/pgmotest"
)

// logDeadlock is a deadlock's stderr entry at second sec, victim 11.
func logDeadlock(sec int) string {
	return logLine(sec, 11, "ERROR", "deadlock detected") +
		logLine(sec, 11, "DETAIL", "Process 11 waits for ShareLock on transaction 745; blocked by process 12.\n"+
			"\tProcess 12 waits for RowExclusiveLock on tuple (0,1) of relation 16384 of database 16390; blocked by process 11.\n"+
			"\tProcess 11: update a\n\t  set x = 1\n\tProcess 12: update b") +
		logLine(sec, 11, "HINT", "See server log for query details.") +
		logLine(sec, 11, "STATEMENT", "update a")
}

// D shows the deadlocks alone, a row each, the cycle in the details, and puts
// the log back with the cursor on the same entry.
func TestLogViewerDeadlocks(t *testing.T) {
	l := newFakeLog()
	l.extra = func(f *pgmotest.Fake) {
		f.On("FROM pg_catalog.pg_database d", rowsOf(databaseTypes, databaseRow("app", false, true, -1)))
		f.Database("app").On("FROM pg_catalog.pg_class c", rowsOf([]uint32{pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID},
			[]any{uint32(16384), "public", "b"}))
	}
	l.add("log/cur.log", logLine(0, 1, "LOG", "before")+logDeadlock(1)+logLine(2, 1, "LOG", "after"), true)
	lv := hostedLogViewer(t, l)
	lv.Focus(true)
	d := func() { lv.HandleKey(tcell.NewEventKey(tcell.KeyRune, "d", 0)) }
	d()
	if len(lv.shown) != 1 || !strings.Contains(gridText(lv), "Deadlocks: On") {
		t.Fatalf("%d shown:\n%s", len(lv.shown), gridText(lv))
	}
	if s := lv.Grid.Status(); s != "stderr log cur.log — 1 deadlock" {
		t.Errorf("status %q", s)
	}
	want := "Time\tVictim\tProcesses\tUser\tDatabase\tWaited for\tStatement\n" +
		"2026-12-11 09:00:01.000\t11\t11, 12\tradu\tapp\tShareLock on transaction 745; RowExclusiveLock on tuple (0,1) of relation public.b (16384) of database app\tupdate a\n"
	if got := lv.exportText(); got != want {
		t.Errorf("rows:\n%s\nwant\n%s", got, want)
	}
	lines := strings.Join(lv.detailLines(lv.shown[0], 120), "\n")
	for _, w := range []string{"11 (victim: its statement was ended) waited for ShareLock on transaction 745, blocked by 12",
		"      update a\n", "\n  12 waited for RowExclusiveLock", "      update b", "Statement\n"} {
		if !strings.Contains(lines, w) {
			t.Errorf("details lack %q:\n%s", w, lines)
		}
	}
	if strings.Contains(lines, "See server log") {
		t.Errorf("details repeat the entry's texts:\n%s", lines)
	}
	lv.filter.SetValue("Public.B")
	lv.applyFilter()
	if len(lv.shown) != 1 {
		t.Error("the filter does not match what was locked")
	}
	lv.filter.SetValue("")
	d()
	if r, _ := lv.selectedLogRow(); len(lv.shown) != 3 || r.deadlock == nil {
		t.Errorf("back in the log: %d shown, the cursor on %+v", len(lv.shown), r.entry)
	}
}

// None in the file says where older ones are.
func TestLogViewerNoDeadlocks(t *testing.T) {
	l := newFakeLog()
	l.add("log/cur.log", logLine(0, 1, "LOG", "x"), true)
	lv := hostedLogViewer(t, l)
	lv.narrow(true, false)
	if s := lv.Grid.Status(); !strings.Contains(s, "no deadlocks in 1 entries") || !strings.Contains(s, "Select Files") {
		t.Errorf("status %q", s)
	}
}
