package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
)

// A shows pgaudit's records alone, their fields in columns, and leaves the
// deadlocks view; Show Value opens the audited statement.
func TestLogViewerAudit(t *testing.T) {
	l := newFakeLog()
	l.add("log/cur.log", logLine(0, 1, "LOG", "before")+logLine(1, 1, "ERROR", "x")+
		logLine(2, 7, "LOG", "AUDIT: OBJECT,5,2,READ,SELECT,TABLE,public.t,\"select a,\n\tb from t\",\"1,\"\"x\"\"\",3")+
		logLine(3, 7, "LOG", "AUDIT: SESSION,6,1,ROLE,ALTER ROLE,,,alter role x,<none>"), true)
	lv := hostedLogViewer(t, l)
	lv.Focus(true)
	key := func(r string) { lv.HandleKey(tcell.NewEventKey(tcell.KeyRune, r, 0)) }
	key("d")
	key("a")
	if s := gridText(lv); !strings.Contains(s, "Audit: On") || !strings.Contains(s, "Deadlocks: Off") {
		t.Fatalf("toolbar:\n%s", s)
	}
	if s := lv.Grid.Status(); s != "stderr log cur.log — 2 audit records" {
		t.Errorf("status %q", s)
	}
	want := "Time\tUser\tDatabase\tType\tClass\tCommand\tObject\tRows\tStatement\n" +
		"2026-12-11 09:00:03.000\tradu\tapp\tSESSION\tROLE\tALTER ROLE\t\t\talter role x\n" +
		"2026-12-11 09:00:02.000\tradu\tapp\tOBJECT\tREAD\tSELECT\tpublic.t\t3\tselect a, b from t\n"
	if got := lv.exportText(); got != want {
		t.Errorf("rows:\n%s\nwant\n%s", got, want)
	}
	lines := strings.Join(lv.detailLines(lv.shown[1], 120), "\n")
	for _, w := range []string{"object  statement 5, inside it 2", "READ  SELECT", "TABLE public.t",
		"Audited statement\n  select a,", "b from t", "Parameters\n  1,\"x\""} {
		if !strings.Contains(lines, w) {
			t.Errorf("details lack %q:\n%s", w, lines)
		}
	}
	if strings.Contains(lines, "AUDIT:") {
		t.Errorf("details repeat the message:\n%s", lines)
	}
	if !lv.showValue(0, logColAuditStatement.header, "") {
		t.Error("Show Value does not open the audited statement")
	}
	lv.filter.SetValue("public.t")
	lv.applyFilter()
	if s := lv.Grid.Status(); !strings.Contains(s, "1 of 2 audit records") {
		t.Errorf("filtered: %q", s)
	}
	// As shown, not with the quotes doubled as the message has them.
	lv.filter.SetValue(`1,"x"`)
	lv.applyFilter()
	if len(lv.shown) != 1 {
		t.Errorf("a quoted text matches %d records, want 1", len(lv.shown))
	}
	lv.filter.SetValue("")
	key("a")
	if len(lv.shown) != 4 {
		t.Errorf("back in the log: %d shown", len(lv.shown))
	}
}

// None says what writes them.
func TestLogViewerNoAudit(t *testing.T) {
	l := newFakeLog()
	l.add("log/cur.log", logLine(0, 1, "LOG", "x"), true)
	lv := hostedLogViewer(t, l)
	lv.narrow(false, true)
	if s := lv.Grid.Status(); !strings.Contains(s, "no audit records in 1 entries") || !strings.Contains(s, "pgaudit.log") {
		t.Errorf("status %q", s)
	}
}
