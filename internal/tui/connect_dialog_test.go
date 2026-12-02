package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/tuikittest"
)

// isolateLibpq points the service and password files at a temp service file
// with two entries and an empty password file, and clears the PG* variables
// that would otherwise decide what a dialog shows.
func isolateLibpq(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "PG") {
			t.Setenv(name, "")
			os.Unsetenv(name)
		}
	}
	dir := t.TempDir()
	svc := filepath.Join(dir, "svc.conf")
	if err := os.WriteFile(svc, []byte("[pg18]\nhost=h18\nport=5418\n[pg15]\nhost=h15\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pass := filepath.Join(dir, "pgpass")
	if err := os.WriteFile(pass, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PGSERVICEFILE", svc)
	t.Setenv("PGPASSFILE", pass)
}

// newConnectApp is a frame App wide enough for the two-pane dialog, with
// the libpq files isolated and the config's saves sandboxed.
func newConnectApp(t *testing.T, saved ...config.Connection) (*App, *ConnectDialog) {
	t.Helper()
	isolateLibpq(t)
	scratchConfigHome(t)
	a := newFrameApp(140, 40)
	for _, c := range saved {
		a.cfg.AddOrUpdate(c)
	}
	d := a.connectDialog()
	return a, d
}

// History rows fit the pane, and the port and user — what tells two entries
// for one host apart — are never cut, a profile prefix included.
func TestMatchLabelKeepsPortAndUser(t *testing.T) {
	long := strings.Repeat("h", 40)
	for _, c := range []config.Connection{
		{Host: "db1", Database: "app", User: "alice"},
		{Host: long, Port: 5433, Database: strings.Repeat("d", 40), User: "alice"},
		{Host: "ubusql2", Port: 5415, Database: "radu", User: "radu", Profile: "lab15"},
		{Host: long, Port: 5415, Database: long, User: "radu", Profile: "a-long-profile-name"},
		{Service: "pg18"},
	} {
		got := matchLabel(c)
		if w := core.DisplayWidth(got); w > historyLabelWidth {
			t.Errorf("%+v: %q is %d columns, budget %d", c, got, w, historyLabelWidth)
		}
		if c.User != "" && !strings.HasSuffix(got, " "+c.User) {
			t.Errorf("%+v: %q cut the user", c, got)
		}
		if c.Port != 0 && !strings.Contains(got, ":5415") && !strings.Contains(got, ":5433") {
			t.Errorf("%+v: %q cut the port", c, got)
		}
	}
	if got := matchLabel(config.Connection{Service: "pg18"}); got != "service pg18" {
		t.Errorf("service-only label %q", got)
	}
	if got := matchLabel(config.Connection{Host: "db1", Port: 5432, Database: "app", User: "u"}); got != "db1/app u" {
		t.Errorf("default port shown: %q", got)
	}
}

// A connection string, URI or keyword/value, fills the fields; Custom
// Properties takes its runtime parameters; the masked password keeps the one
// typed.
func TestConnectionStringFillsTheFields(t *testing.T) {
	_, d := newConnectApp(t)
	d.fPassword.SetValue("typed")
	if err := d.applyConnString("postgres://alice:" + pgmo.MaskedPassword + "@db1:5433/app?sslmode=verify-full&sslrootcert=/ca.pem&search_path=app&service=pg18"); err != nil {
		t.Fatal(err)
	}
	opts, err := d.currentOptions()
	if err != nil {
		t.Fatal(err)
	}
	want := config.Connection{
		Host: "db1", Port: 5433, Database: "app", User: "alice", Password: "typed",
		Service: "pg18", SSLMode: pgmo.SSLModeVerifyFull, SSLRootCert: "/ca.pem",
		ExtraProperties: "search_path=app",
	}
	if opts != want {
		t.Errorf("got  %+v\nwant %+v", opts, want)
	}

	// A real password replaces it; a string without one clears it.
	if err := d.applyConnString("host=db2 password=new"); err != nil {
		t.Fatal(err)
	}
	if d.fPassword.Value() != "new" || d.fDatabase.Value() != "" || d.service() != "" {
		t.Errorf("after host=db2: password %q, database %q, service %q", d.fPassword.Value(), d.fDatabase.Value(), d.service())
	}
	if err := d.applyConnString("host=db2"); err != nil || d.fPassword.Value() != "" {
		t.Errorf("no password in the string: %q, %v", d.fPassword.Value(), err)
	}
}

// What the dialog has no field for is refused, not dropped, and the form is
// left as it was.
func TestConnectionStringRefusesWhatNoFieldHolds(t *testing.T) {
	_, d := newConnectApp(t)
	d.fHost.SetValue("keep")
	for in, want := range map[string]string{
		"host=db1 application_name=x":           "application_name",
		"host=db1 target_session_attrs=any":     "target_session_attrs",
		"host=db1 channel_binding=require":      "channel_binding",
		"postgres://db1:5432,db2:5433/app":      "a different port per host",
		"host=db1 sslcert=/c.crt sslkey=/c.key": "sslcert",
		"host=db1 port=99999":                   "port",
	} {
		err := d.applyConnString(in)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want it to name %q", in, err, want)
		}
		if d.fHost.Value() != "keep" {
			t.Fatalf("%q changed Host to %q", in, d.fHost.Value())
		}
	}
}

// Text typed on the Connection String tab is applied when the tab is left;
// text that does not parse keeps the tab, with the reason shown.
func TestLeavingTheStringTabAppliesIt(t *testing.T) {
	_, d := newConnectApp(t)
	d.Show()
	d.setTab(connectTabString)
	d.fConnStr.SetText("host=db9 dbname=x")
	d.setTab(connectTabProperties)
	if d.tab != connectTabProperties || d.fHost.Value() != "db9" || d.fDatabase.Value() != "x" {
		t.Fatalf("tab %v, host %q, database %q", d.tab, d.fHost.Value(), d.fDatabase.Value())
	}
	d.setTab(connectTabString)
	if got := d.fConnStr.Text(); got != "host=db9 dbname=x" {
		t.Errorf("rebuilt string %q", got)
	}
	d.fConnStr.SetText("host='unterminated")
	d.setTab(connectTabProperties)
	if d.tab != connectTabString || d.connStrErr == "" {
		t.Errorf("a bad string left the tab (%v) or showed no error (%q)", d.tab, d.connStrErr)
	}
	if d.fHost.Value() != "db9" {
		t.Errorf("a bad string changed Host to %q", d.fHost.Value())
	}
}

// The string is rebuilt from the fields when one is left, password masked.
func TestConnectionStringFollowsTheFields(t *testing.T) {
	_, d := newConnectApp(t)
	d.Show()
	d.fHost.SetValue("db1")
	d.fPassword.SetValue("s3cret")
	d.fPort.SetValue("5433")
	d.moveFocus(+1)
	want := "host=db1 port=5433 password=" + pgmo.MaskedPassword
	if got := d.fConnStr.Text(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	d.fPort.SetValue("abc")
	d.moveFocus(+1)
	if got := d.fConnStr.Text(); !strings.Contains(got, `the port "abc"`) {
		t.Errorf("a bad port previewed as %q", got)
	}
}

// Show pre-fills the most recent saved connection into an empty form only,
// with History focused; an empty History leaves focus on Host, where Enter
// connects.
func TestShowPrefillsOnlyAnEmptyForm(t *testing.T) {
	_, d := newConnectApp(t)
	d.Show()
	if d.focusedWidget() != focusable(d.fHost) {
		t.Errorf("empty History: focus on %T, want Host", d.focusedWidget())
	}
	d.Hide()

	_, d = newConnectApp(t,
		config.Connection{Host: "old", User: "u"},
		config.Connection{Service: "pg18", SSLMode: "sometimes"})
	d.Show()
	if d.service() != "pg18" || d.focusedWidget() != focusable(d.history) {
		t.Errorf("service %q, focus %T", d.service(), d.focusedWidget())
	}
	// A saved sslmode the dialog does not offer is shown as it is, selected.
	if d.sslMode() != "sometimes" || d.ddSSLMode.Value() != "sometimes" {
		t.Errorf("unknown sslmode shown as %q (%q)", d.ddSSLMode.Value(), d.sslMode())
	}
	d.Hide()
	d.resetForm()
	d.fHost.SetValue("typing")
	d.Show()
	if d.fHost.Value() != "typing" {
		t.Errorf("Show replaced a half-typed host with %q", d.fHost.Value())
	}
}

// Delete asks first, then removes the entry and moves the form onto the row
// that took its place.
func TestDeleteRemovesTheHighlightedEntry(t *testing.T) {
	a, d := newConnectApp(t,
		config.Connection{Host: "first", User: "u"},
		config.Connection{Host: "second", User: "u"})
	d.Show()
	if d.fHost.Value() != "second" {
		t.Fatalf("prefilled %q", d.fHost.Value())
	}
	d.btnFocus = connectBtnDelete
	d.doButton()
	a.modals.Sync()
	if len(a.cfg.Connections) != 2 {
		t.Fatal("deleted before the confirmation")
	}
	a.handleKey(key(tcell.KeyEnter)) // Yes
	waitForSaves(t, a)
	if len(a.cfg.Connections) != 1 || a.cfg.Connections[0].Host != "first" {
		t.Errorf("saved connections %+v", a.cfg.Connections)
	}
	if d.fHost.Value() != "first" || d.history.Selected() != 0 {
		t.Errorf("form on %q, highlight %d", d.fHost.Value(), d.history.Selected())
	}
}

// While an attempt runs only Cancel answers; Cancel aborts the dial and the
// dialog closes with nothing added.
func TestCancelAbortsTheAttempt(t *testing.T) {
	a, d := newConnectApp(t)
	d.Show()
	a.modals.Sync()
	// A dial that waits for its context: a non-routable address with no
	// timeout of its own before the attempt's.
	d.fHost.SetValue("10.255.255.1")
	d.btnFocus = connectBtnConnect
	d.doButton()
	if !d.connecting {
		t.Fatal("Connect did not start an attempt")
	}
	gated := d.buttonsDisabled()
	if !gated[connectBtnConnect] || !gated[connectBtnNew] || gated[connectBtnCancel] {
		t.Errorf("gating while connecting: %v", gated)
	}
	d.fHost.SetValue("x")
	d.HandleKey(tuikittest.Rune('y'))
	if d.fHost.Value() != "x" {
		t.Error("a key reached a field mid-attempt")
	}
	d.HandleKey(key(tcell.KeyEscape))
	if d.connecting || d.Visible() {
		t.Errorf("after Escape: connecting %v, visible %v", d.connecting, d.Visible())
	}
	drainUntil(t, a, func() bool { return strings.HasPrefix(a.statusText, "Cancelled connecting") }, "the cancel to be reported")
	if len(a.connections) != 0 || len(a.cfg.Connections) != 0 {
		t.Errorf("a cancelled attempt left %d connections, %d saved", len(a.connections), len(a.cfg.Connections))
	}
}
