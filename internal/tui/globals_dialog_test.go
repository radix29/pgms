package tui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/dump"
	"github.com/radix29/tuikit/theme"
)

// Back Up Globals (P13.5, pg_dumpall's globals): the menu item, the form's
// rules, Validate, Start and the progress view.

// globalsFixture is a dialog on sc with pg_dumpall found, generating its
// destination in a temporary folder at a fixed time; runs records each
// run's options.
func globalsFixture(t *testing.T, sc *db.ServerConn) (*App, *GlobalsDialog, *[]dump.GlobalsOptions) {
	t.Helper()
	sc.Opts.Password = "s3cret"
	scratchBackupHistory(t)
	a := newTestApp()
	d := NewGlobalsDialog(a)
	d.lastDir = t.TempDir()
	d.now = func() time.Time { return time.Date(2026, 12, 16, 9, 30, 0, 0, time.UTC) }
	d.findPgDumpAll = func(context.Context, string) (*dump.Client, error) {
		return &dump.Client{Tool: dump.PgDumpAll, Path: "/fake/pg_dumpall", Major: 99, Version: "99.1"}, nil
	}
	var runs []dump.GlobalsOptions
	d.runGlobals = func(_ context.Context, _ *dump.Client, _ *db.ServerConn, o dump.GlobalsOptions) (*dump.DumpResult, error) {
		runs = append(runs, o)
		o.Progress("roles")
		return &dump.DumpResult{Bytes: 3072}, nil
	}
	d.show(sc)
	drainUntil(t, a, func() bool { return d.pgDumpAll != nil || d.toolErr != nil }, "the pg_dumpall search")
	return a, d, &runs
}

// A server's menu offers Back Up Globals..., ungated; Entra is refused.
func TestServerMenuOffersBackUpGlobals(t *testing.T) {
	sc, _ := opFake(t)
	a := newTestApp()
	items := a.contextMenuItemsForNode(&explorerNode{label: "srv", data: nodeData{Type: NodeServer, conn: sc}})
	i := slices.Index(menuLabels(items), "Back Up Globals...")
	if i < 0 || items[i].Enabled != nil {
		t.Fatalf("menu = %v", menuLabels(items))
	}

	sc.Opts.AuthMethod = config.AuthEntraMFA
	a.showGlobalsDialog(sc)
	if d, ok := builtDialog[*GlobalsDialog](a); ok && d.Visible() {
		t.Fatal("the dialog opened on an Entra connection")
	}
	if _, err := runGlobals(context.Background(), nil, &db.ServerConn{Opts: sc.Opts}, dump.GlobalsOptions{}); err == nil ||
		err.Error() != entraUnsupportedMessage {
		t.Errorf("runGlobals: %v", err)
	}
}

// The defaults; the passwords box greyed for tablespaces alone, and checked
// and greyed for a role known not to be a superuser.
func TestGlobalsFormRules(t *testing.T) {
	sc, _ := opFake(t)
	_, d, _ := globalsFixture(t, sc)
	if !strings.HasPrefix(d.status, "Ready: pg_dumpall 99.1") || d.statusErr {
		t.Errorf("status %q", d.status)
	}
	if want := filepath.Join(d.lastDir, "_globals_20261216_093000.sql"); !strings.HasSuffix(d.fDest.Value(), filepath.Base(want)) ||
		filepath.Dir(d.fDest.Value()) != d.lastDir {
		t.Errorf("dest %q", d.fDest.Value())
	}
	if d.cbNoPasswd.Checked() || !d.cbNoPasswd.Enabled() || d.mustOmitPasswords {
		t.Errorf("unprobed: passwords box checked %v, enabled %v", d.cbNoPasswd.Checked(), d.cbNoPasswd.Enabled())
	}
	d.contentsChoice.Select(dump.GlobalsTablespaces)
	d.applyRules()
	if d.cbNoPasswd.Enabled() {
		t.Error("tablespaces alone: passwords box enabled")
	}
	d.cbNoPasswd.SetChecked(true)
	if o := d.currentOptions(); o.NoRolePasswords || o.Globals != dump.GlobalsTablespaces {
		t.Errorf("tablespaces options %+v", o)
	}

	_, d, _ = globalsFixture(t, probedConn(t, 180000))
	if !d.mustOmitPasswords || !d.cbNoPasswd.Checked() || d.cbNoPasswd.Enabled() {
		t.Errorf("not a superuser: passwords box checked %v, enabled %v", d.cbNoPasswd.Checked(), d.cbNoPasswd.Enabled())
	}
	if o := d.currentOptions(); !o.NoRolePasswords {
		t.Errorf("not a superuser: %+v", o)
	}
}

// Validate shows the pg_dumpall command without the password, and runs
// nothing.
func TestGlobalsValidate(t *testing.T) {
	sc, _ := opFake(t)
	_, d, runs := globalsFixture(t, sc)
	d.contentsChoice.Select(dump.GlobalsRoles)
	d.cbNoPasswd.SetChecked(true)
	d.cbNoPriv.SetChecked(true)
	d.cbNoComm.SetChecked(true)
	d.validate()
	if d.statusErr || !strings.HasPrefix(d.status, backupValidPrefix+"/fake/pg_dumpall "+shellQuoted("--dbname=")) {
		t.Fatalf("status %q", d.status)
	}
	for _, want := range []string{"--roles-only", "--no-role-passwords", "--no-privileges", "--no-comments", "--verbose"} {
		if !strings.Contains(d.status, want) {
			t.Errorf("missing %s: %s", want, d.status)
		}
	}
	if strings.Contains(d.status, "s3cret") || len(*runs) != 0 || d.mode != backupModeForm {
		t.Errorf("Validate showed the password or ran: %q", d.status)
	}
	d.fDest.SetValue(" ")
	d.validate()
	if !d.statusErr || !strings.Contains(d.status, "destination") {
		t.Errorf("no destination: %q", d.status)
	}
}

// Start runs the form's options as a Background Task: the step its
// message, the size once done; an existing file is asked about first, a
// folder refused.
func TestGlobalsStartRunsATask(t *testing.T) {
	sc, _ := opFake(t)
	a, d, runs := globalsFixture(t, sc)
	d.fDest.SetValue(d.lastDir)
	d.startBackup()
	if !d.statusErr || !strings.Contains(d.status, "is a folder") || d.mode != backupModeForm {
		t.Fatalf("a folder: %q", d.status)
	}
	existing := filepath.Join(d.lastDir, "g.sql")
	os.WriteFile(existing, []byte("old"), 0o600)
	d.fDest.SetValue(existing)
	d.startBackup()
	if d.mode != backupModeForm || !a.confirmDialog().Visible() {
		t.Fatal("an existing file was not asked about")
	}
	a.confirmDialog().Hide()

	d.fDest.SetValue(filepath.Join(d.lastDir, "new.sql"))
	d.startBackup()
	if d.mode != backupModeProgress || lastTask(a) == nil {
		t.Fatalf("not in progress: %q", d.status)
	}
	drainUntil(t, a, func() bool { return lastTaskDone(a) }, "the globals backup")
	if len(*runs) != 1 || (*runs)[0].Path != d.fDest.Value() || (*runs)[0].Globals != dump.GlobalsAll {
		t.Fatalf("runs %+v", *runs)
	}
	if got := config.Backups().All(); len(got) != 1 || got[0].Kind != config.BackupKindGlobals ||
		got[0].Database != "" || got[0].Format != "plain" || got[0].Contents != "roles and tablespaces" ||
		got[0].Bytes != 3072 || got[0].Path != d.fDest.Value() {
		t.Errorf("history %+v, want the globals script", got)
	}
	msg, style := progressMessage(t, d)
	if style != theme.StyleDialog() || msg != "Backup completed successfully: 3.0 KB written." {
		t.Errorf("done message %q", msg)
	}
	d.HandleKey(key(tcell.KeyEnter))
	if d.Visible() {
		t.Error("Close left the dialog open")
	}
}
