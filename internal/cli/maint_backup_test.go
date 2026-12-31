package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"

	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/dump"
)

// runDumpTool runs a maint command over a server holding the database app,
// with fake client tools: Dump writes its destination, List answers an
// archive of app, Restore records the database it connects to in *ran.
func runDumpTool(t *testing.T, ran *[]string, argv ...string) (int, map[string]any) {
	t.Helper()
	h := newQueryHarness(t)
	f := pgmotest.New(t)
	f.On("pg_control_system", pgmotest.Rows([]any{int64(77)}))
	f.On("JOIN pg_catalog.pg_tablespace t", func(q pgmotest.Query) pgmotest.Result {
		if name, ok := q.Arg(0).(string); ok && name != "app" {
			return pgmotest.Result{Types: databaseTypes}
		}
		return pgmotest.Result{Types: databaseTypes, Rows: [][]any{databaseRow("app", false, true)}}
	})
	d := h.deps(t)
	d.Connect = func(context.Context, config.Connection, db.Role) (*db.ServerConn, error) {
		return &db.ServerConn{Server: f.Server()}, nil
	}
	d.Tools.Find = func(_ context.Context, tool dump.Tool, _ string) (*dump.Client, error) {
		return &dump.Client{Tool: tool, Path: "/bin/" + string(tool), Major: 19}, nil
	}
	d.Tools.Dump = func(_ *dump.Client, _ context.Context, _ pgmo.ConnectionOptions, _ pgmo.ServerVersion,
		name string, o dump.DumpOptions) (*dump.DumpResult, error) {
		*ran = append(*ran, "dump "+name)
		return &dump.DumpResult{Bytes: 4}, os.WriteFile(o.Path, []byte("dump"), 0o600)
	}
	d.Tools.Unmatched = func(_ *dump.Client, _ context.Context, _ pgmo.ConnectionOptions, _ string, o dump.DumpOptions) ([]string, error) {
		if slices.Contains(o.ExcludeTables, "a.b.c.d") {
			return nil, errors.New("improper qualified name")
		}
		return o.ExcludeSchemas, nil
	}
	d.Tools.Globals = func(_ *dump.Client, _ context.Context, _ pgmo.ConnectionOptions, _ pgmo.ServerVersion,
		o dump.GlobalsOptions) (*dump.DumpResult, error) {
		if !o.NoRolePasswords {
			return nil, errors.New("pg_dumpall: error: permission denied for table pg_authid")
		}
		*ran = append(*ran, "globals")
		return &dump.DumpResult{Bytes: 7}, os.WriteFile(o.Path, []byte("globals"), 0o600)
	}
	d.Tools.List = func(_ *dump.Client, _ context.Context, path string) (*dump.Archive, error) {
		if path == "plain.sql" {
			return nil, fmt.Errorf("%s is %w", path, dump.ErrPlainScript)
		}
		return &dump.Archive{Path: path, Database: "app", Entries: make([]dump.TOCEntry, 2)}, nil
	}
	d.Tools.Restore = func(_ *dump.Client, _ context.Context, _ pgmo.ConnectionOptions, _ pgmo.ServerVersion,
		name string, _ dump.RestoreOptions) (*dump.RestoreResult, error) {
		*ran = append(*ran, "restore "+name)
		return &dump.RestoreResult{}, nil
	}
	argv = append(append([]string{"maint"}, argv...), "--server", "db1", "-o", "json")
	r := runTree(t, context.Background(), newCommandTree(d), argv...)
	return r.exit, envelope(t, r.stdout)
}

// useHistory gives the test a backup history of its own.
func useHistory(t *testing.T) {
	old := config.Backups()
	config.UseBackupHistory(config.LoadBackupHistoryFrom(filepath.Join(t.TempDir(), "h.json")))
	t.Cleanup(func() { config.UseBackupHistory(old) })
}

func TestMaintBackupAndHistory(t *testing.T) {
	useHistory(t)
	file := filepath.Join(t.TempDir(), "app.dump")
	for _, c := range []struct {
		argv []string
		exit int
		ran  []string
	}{
		{[]string{"backup", "app", "--to", file}, 7, nil},
		{[]string{"backup", "app", "--to", file, "--allow", "admin", "--init"}, 7, nil},
		{[]string{"backup", "app", "--to", file, "--allow", "admin", "--confirm", "app"}, 2, nil},
		{[]string{"backup", "app", "--jobs", "2", "--allow", "admin"}, 2, nil},
		{[]string{"backup", "app", "--no-owner", "--allow", "admin"}, 2, nil}, // an archive's is the restore's choice
		{[]string{"backup", "app", "--no-tablespaces", "--allow", "admin"}, 2, nil},
		{[]string{"backup", "app", "--no-comments", "--allow", "admin", "--dry-run"}, 0, nil},
		{[]string{"backup", "app", "--format", "plain", "--if-exists", "--allow", "admin"}, 2, nil},
		{[]string{"backup", "app", "--format", "plain", "--clean", "--if-exists", "--create", "--no-owner", "--no-privileges",
			"--no-comments", "--no-tablespaces",
			"--exclude-table-data", "log*", "--contents", "pre-data", "--allow", "admin", "--dry-run"}, 0, nil},
		{[]string{"backup", "app", "--inserts", "--contents", "data", "--allow", "admin", "--dry-run"}, 0, nil},
		{[]string{"backup", "app", "--inserts", "--contents", "data+post-data", "--allow", "admin", "--dry-run"}, 0, nil},
		{[]string{"backup", "app", "--inserts", "--contents", "schema", "--allow", "admin"}, 2, nil},
		{[]string{"backup", "app", "--compression", "zstd", "--compression-level", "19", "--allow", "admin", "--dry-run"}, 0, nil},
		{[]string{"backup", "app", "--compression", "gzip", "--compression-level", "10", "--allow", "admin"}, 2, nil},
		{[]string{"backup", "app", "--compression", "gzip", "--compression-level", "0", "--allow", "admin"}, 2, nil},
		{[]string{"backup", "app", "--compression-level", "5", "--allow", "admin"}, 2, nil}, // of which method?
		{[]string{"backup", "app", "--role", " ", "--allow", "admin"}, 2, nil},
		{[]string{"backup", "nope", "--allow", "admin"}, 8, nil},
		{[]string{"backup", "app", "--to", file, "--allow", "admin", "--dry-run"}, 0, nil},
		{[]string{"backup", "app", "--to", file, "--allow", "admin"}, 0, []string{"dump app"}},
		// The file now exists.
		{[]string{"backup", "app", "--to", file, "--allow", "admin"}, 2, nil},
		{[]string{"backup", "app", "--to", file, "--allow", "admin", "--init", "--confirm", "app"}, 0, []string{"dump app"}},
	} {
		var ran []string
		exit, env := runDumpTool(t, &ran, c.argv...)
		if exit != c.exit || !slices.Equal(ran, c.ran) {
			t.Errorf("%q: exit %d, ran %q; want %d, %q\n%v", c.argv, exit, ran, c.exit, c.ran, env["errors"])
		}
	}
	for _, c := range []struct {
		argv []string
		rows int
	}{
		{[]string{"backup-history", "app"}, 2},
		{[]string{"backup-history", "--all", "--top", "1"}, 1},
		{[]string{"backup-history", "app", "--last"}, 1},
		{[]string{"backup-history", "app", "--since", "2999-01-01"}, 0},
	} {
		var ran []string
		exit, env := runDumpTool(t, &ran, c.argv...)
		if exit != 0 {
			t.Fatalf("%q: exit %d, %v", c.argv, exit, env["errors"])
		}
		if rows := contextSet(t, env, "backups"); len(rows) != c.rows {
			t.Errorf("%q: %d rows, want %d", c.argv, len(rows), c.rows)
		}
	}
	// A time without a zone is this machine's, not log_timezone's.
	var ran []string
	if exit, env := runDumpTool(t, &ran, "backup-history", "app", "--since", "soon"); exit != 2 ||
		!strings.Contains(firstError(t, env)["hint"].(string), "this machine's time zone") {
		t.Errorf("--since soon: exit %d, %v", exit, env["errors"])
	}
	// Its argument is a database, not a relation.
	for _, argv := range [][]string{{"backup-history"}, {"backup-history", "app", "--all"}} {
		var ran []string
		exit, env := runDumpTool(t, &ran, argv...)
		if exit != 2 || !strings.Contains(fmt.Sprint(env["errors"]), "give a database <name> or --all") {
			t.Errorf("%q: exit %d, %v", argv, exit, env["errors"])
		}
	}
}

func TestMaintBackupGlobals(t *testing.T) {
	useHistory(t)
	file := filepath.Join(t.TempDir(), "globals.sql")
	const noPasswords = "--no-role-passwords"
	for _, c := range []struct {
		argv []string
		exit int
		ran  []string
	}{
		{[]string{noPasswords, "--to", file}, 7, nil},
		{[]string{noPasswords, "--to", file, "--allow", "admin", "--contents", "tablespaces"}, 2, nil},
		{[]string{noPasswords, "--to", file, "--allow", "admin", "--dry-run"}, 0, nil},
		{[]string{"--to", file, "--allow", "admin"}, 9, nil}, // the hashes are a superuser's
		{[]string{noPasswords, "--to", file, "--allow", "admin", "--contents", "roles"}, 0, []string{"globals"}},
		{[]string{noPasswords, "--to", file, "--allow", "admin"}, 2, nil}, // the file now exists
	} {
		var ran []string
		exit, env := runDumpTool(t, &ran, append([]string{"backup-globals"}, c.argv...)...)
		if exit != c.exit || !slices.Equal(ran, c.ran) {
			t.Errorf("%q: exit %d, ran %q; want %d, %q\n%v", c.argv, exit, ran, c.exit, c.ran, env["errors"])
		}
	}
	var ran []string
	exit, env := runDumpTool(t, &ran, "backup-globals", noPasswords, "--no-comments", "--allow", "admin", "--dry-run")
	if exit != 0 || !strings.Contains(fmt.Sprint(env), " --no-comments ") {
		t.Errorf("--no-comments: exit %d, %v", exit, env)
	}
	_, env = runDumpTool(t, &ran, "backup-history", "--all")
	if rows := contextSet(t, env, "backups"); len(rows) != 1 || rows[0][0] != nil || rows[0][1] != "globals" || rows[0][3] != "roles only" {
		t.Errorf("history %v", rows)
	}
}

// An exclude pattern that matches nothing is a warning of the backup made; a
// check that fails makes none.
func TestMaintBackupWarnsOfUnmatchedExcludes(t *testing.T) {
	useHistory(t)
	file := filepath.Join(t.TempDir(), "app.dump")
	args := []string{"backup", "app", "--to", file, "--allow", "admin"}
	var ran []string
	if exit, env := runDumpTool(t, &ran, append(args, "--exclude-table", "a.b.c.d")...); exit != 1 || len(ran) != 0 {
		t.Errorf("failed check: exit %d, ran %q, %v", exit, ran, env["errors"])
	}
	exit, env := runDumpTool(t, &ran, append(args, "--exclude-schema", "nosuch")...)
	if exit != 0 || !slices.Equal(ran, []string{"dump app"}) || !strings.Contains(fmt.Sprint(env["warnings"]), "nosuch") {
		t.Errorf("exit %d, ran %q, warnings %v", exit, ran, env["warnings"])
	}
}

// The history tells a backup of part of the database from one of the whole.
func TestMaintBackupHistoryMarksPartial(t *testing.T) {
	useHistory(t)
	for _, c := range []struct {
		opts []string
		want string
	}{
		{nil, "schema and data"},
		{[]string{"--no-privileges"}, "schema and data"},
		{[]string{"--schema", "public"}, "schema and data, partial"},
		{[]string{"--table", "t"}, "schema and data, partial"},
		{[]string{"--exclude-schema", "s"}, "schema and data, partial"},
		{[]string{"--exclude-table", "t", "--contents", "schema"}, "schema only, partial"},
		{[]string{"--exclude-table-data", "t"}, "schema and data, partial"},
	} {
		var ran []string
		argv := append([]string{"backup", "app", "--to", filepath.Join(t.TempDir(), "app.dump"), "--allow", "admin"}, c.opts...)
		if exit, env := runDumpTool(t, &ran, argv...); exit != 0 {
			t.Fatalf("%q: exit %d, %v", c.opts, exit, env["errors"])
		}
		_, env := runDumpTool(t, &ran, "backup-history", "app", "--last")
		if rows := contextSet(t, env, "backups"); len(rows) != 1 || rows[0][3] != c.want {
			t.Errorf("%q: history %v, want contents %q", c.opts, rows, c.want)
		}
	}
}

// A history that could not be read is no history without backups.
func TestMaintBackupHistoryUnread(t *testing.T) {
	for _, c := range []struct {
		name, file string
		exit, rows int
		want       string // in the error, or in a warning
	}{
		{"missing", "", 0, 0, ""},
		{"not JSON", `{"backups": [`, 1, 0, "did not parse"},
		{"another shape", `[]`, 1, 0, "did not parse"},
		{"one bad value", `{"backups": [5, {"server": "db1:5432", "system_id": "77", "database": "app", "kind": "database", "format": "custom", "path": "/a"}]}`,
			0, 1, "read only in part"},
	} {
		useHistory(t)
		if c.file != "" {
			path := filepath.Join(t.TempDir(), "h.json")
			if err := os.WriteFile(path, []byte(c.file), 0o600); err != nil {
				t.Fatal(err)
			}
			config.UseBackupHistory(config.LoadBackupHistoryFrom(path))
		}
		var ran []string
		exit, env := runDumpTool(t, &ran, "backup-history", "app")
		said := fmt.Sprint(env["errors"], env["warnings"])
		if exit != c.exit || !strings.Contains(said, c.want) || c.want == "" && said != "[] []" {
			t.Errorf("%s: exit %d, %s; want %d, %q", c.name, exit, said, c.exit, c.want)
		}
		if exit != 0 {
			continue
		}
		if rows := contextSet(t, env, "backups"); len(rows) != c.rows {
			t.Errorf("%s: %d rows, want %d", c.name, len(rows), c.rows)
		}
	}
}

func TestMaintRestore(t *testing.T) {
	for _, c := range []struct {
		argv []string
		exit int
		ran  []string
	}{
		{[]string{"restore", "app", "--from", "a.dump"}, 7, nil},
		{[]string{"restore", "app", "--allow", "admin"}, 2, nil},
		{[]string{"restore", "app", "--from", "a.dump", "--allow", "admin", "--if-exists"}, 2, nil},
		// An existing database needs its name again.
		{[]string{"restore", "app", "--from", "a.dump", "--allow", "admin"}, 7, nil},
		{[]string{"restore", "app", "--from", "a.dump", "--allow", "admin", "--confirm", "App"}, 7, nil},
		{[]string{"restore", "app", "--from", "a.dump", "--allow", "admin", "--confirm", "app"}, 0, []string{"restore app"}},
		{[]string{"restore", "app", "--from", "a.dump", "--allow", "admin", "--confirm", "app", "--create"}, 2, nil},
		{[]string{"restore", "other", "--from", "a.dump", "--allow", "admin", "--create"}, 2, nil},
		{[]string{"restore", "new", "--from", "a.dump", "--allow", "admin", "--confirm", "new"}, 2, nil},
		{[]string{"restore", "app", "--from", "a.dump", "--allow", "admin", "--disable-triggers"}, 2, nil},
		{[]string{"restore", "app", "--from", "a.dump", "--allow", "admin", "--role", " "}, 2, nil},
		{[]string{"restore", "new", "--from", "a.dump", "--allow", "admin", "--contents", "data"}, 8, nil},
		{[]string{"restore", "app", "--from", "a.dump", "--allow", "admin", "--confirm", "app", "--contents", "data",
			"--disable-triggers", "--role", "app_owner", "--no-comments", "--no-tablespaces"}, 0, []string{"restore app"}},
		{[]string{"restore", "new", "--from", "a.dump", "--allow", "admin", "--dry-run"}, 0, nil},
	} {
		var ran []string
		exit, env := runDumpTool(t, &ran, c.argv...)
		if exit != c.exit || !slices.Equal(ran, c.ran) {
			t.Errorf("%q: exit %d, ran %q; want %d, %q\n%v", c.argv, exit, ran, c.exit, c.ran, env["errors"])
		}
		if slices.Contains(c.argv, "--dry-run") {
			data, _ := env["data"].(map[string]any)
			if data["sql"] != "CREATE DATABASE new WITH TEMPLATE = template0;\n" {
				t.Errorf("sql %q", data["sql"])
			}
		}
	}
}

// A backup is recorded with the server's system identifier, and the history
// lists one taken at another address of it, naming the address.
func TestMaintBackupHistoryJoinsAddresses(t *testing.T) {
	useHistory(t)
	var ran []string
	for _, argv := range [][]string{
		{"backup", "app", "--to", filepath.Join(t.TempDir(), "app.dump"), "--allow", "admin"},
		{"backup-globals", "--to", filepath.Join(t.TempDir(), "g.sql"), "--no-role-passwords", "--allow", "admin"},
	} {
		if exit, env := runDumpTool(t, &ran, argv...); exit != 0 {
			t.Fatalf("%q: exit %d, %v", argv, exit, env["errors"])
		}
	}
	for _, r := range config.Backups().All() {
		if r.SystemID != "77" {
			t.Errorf("%s recorded with system identifier %q, want 77", r.Kind, r.SystemID)
		}
	}
	for id, label := range map[string]string{"77": "10.0.0.1", "88": "other"} {
		config.Backups().Record(config.BackupRecord{Server: label + ":5432", ServerLabel: label, SystemID: id,
			Database: "app", Kind: config.BackupKindDatabase, Format: "custom", Path: "/x.dump", Started: time.Now()})
	}
	_, env := runDumpTool(t, &ran, "backup-history", "app")
	rows := contextSet(t, env, "backups")
	if len(rows) != 2 || rows[0][len(rows[0])-1] != "10.0.0.1" {
		t.Errorf("history %v, want the two of this server, the newest from 10.0.0.1", rows)
	}
}

// A plain script is psql's to run: pg_dump writes \restrict and COPY FROM
// stdin into it, which query run refuses.
func TestMaintRestorePlainScript(t *testing.T) {
	var ran []string
	exit, env := runDumpTool(t, &ran, "restore", "app", "--from", "plain.sql", "--allow", "admin")
	if exit != 2 || len(ran) != 0 {
		t.Fatalf("exit %d, ran %q; want 2 and nothing run\n%v", exit, ran, env["errors"])
	}
	errs := fmt.Sprint(env["errors"])
	if !strings.Contains(errs, "a plain script is run with psql -f") || strings.Contains(errs, "query run") {
		t.Errorf("the hint does not name psql -f: %s", errs)
	}
}

// The configured client tools directory holds without --profile.
func TestMaintClientToolsDirWithoutProfile(t *testing.T) {
	h := newQueryHarness(t)
	h.cfg.ClientToolsDir = "/opt/pg19/bin"
	d := h.deps(t)
	f := pgmotest.New(t)
	d.Connect = func(context.Context, config.Connection, db.Role) (*db.ServerConn, error) {
		return &db.ServerConn{Server: f.Server()}, nil
	}
	var dir string
	d.Tools.Find = func(_ context.Context, _ dump.Tool, in string) (*dump.Client, error) {
		dir = in
		return nil, errors.New("stop here")
	}
	runTree(t, context.Background(), newCommandTree(d),
		"maint", "backup-globals", "--allow", "admin", "--server", "db1", "-o", "json")
	if dir != h.cfg.ClientToolsDir {
		t.Errorf("Find was given %q, want %q", dir, h.cfg.ClientToolsDir)
	}
}
