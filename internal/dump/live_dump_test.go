//go:build livedb

package dump

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/pgmo"
)

// livedb is a libpq connection string naming a lab cluster by service
// (docs/verification.md § Credentials in tests): -livedb 'service=pg18'.
var livedb = flag.String("livedb", "", "libpq connection string of a live cluster (service=NAME)")

// The local pg_dump dumps the lab cluster's database through the options
// pgMS connects with: the service, the password from ~/.pgpass.
func TestLiveSchemaScript(t *testing.T) {
	if *livedb == "" {
		t.Skip("-livedb not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	co := pgmo.ConnectionOptions{ConnString: *livedb}
	srv, err := pgmo.Connect(ctx, co)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	c, err := Find(ctx, PgDump, "")
	if err != nil {
		t.Skip(err)
	}
	if err := c.CheckServer(srv.Version()); err != nil {
		t.Skip(err)
	}
	text, err := scriptText(c, ctx, co, srv.Version(), srv.CurrentDatabase(), ScriptOptions{Schema: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "PostgreSQL database dump complete") {
		t.Fatalf("not a complete dump:\n%.500s", text)
	}
	if strings.Contains(StripRestrict(text), "\\restrict") {
		t.Error("a \\restrict line survived StripRestrict")
	}

	// A password given is the one sent, from the run's own password file,
	// over the ~/.pgpass the service would read: a wrong one fails.
	wrong := co
	wrong.Password = "not-the-password:pgms"
	if _, err := scriptText(c, ctx, wrong, srv.Version(), srv.CurrentDatabase(), ScriptOptions{Schema: true}); err == nil ||
		!strings.Contains(err.Error(), "password authentication failed") {
		t.Errorf("a wrong password: %v", err)
	}
	// ... over a passfile the connection names, too (libpq takes the last
	// passfile keyword, the run's own).
	home, _ := os.UserHomeDir()
	wrong.ConnString += " passfile=" + quoteValue(filepath.Join(home, ".pgpass"))
	if _, err := scriptText(c, ctx, wrong, srv.Version(), srv.CurrentDatabase(), ScriptOptions{Schema: true}); err == nil ||
		!strings.Contains(err.Error(), "password authentication failed") {
		t.Errorf("a wrong password over a passfile: %v", err)
	}

	// ... and over a password in the service's own entry.
	t.Run("service password", func(t *testing.T) {
		cfg, err := pgconn.ParseConfig(*livedb)
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(t.TempDir(), "services.conf")
		entry := fmt.Sprintf("[pgms_test]\nhost=%s\nport=%d\nuser=%s\ndbname=%s\npassword=not-the-password\n",
			cfg.Host, cfg.Port, cfg.User, cfg.Database)
		if err := os.WriteFile(file, []byte(entry), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PGSERVICEFILE", file)
		given := pgmo.ConnectionOptions{Service: "pgms_test", Password: cfg.Password}
		if _, err := scriptText(c, ctx, given, srv.Version(), srv.CurrentDatabase(), ScriptOptions{Schema: true}); err != nil {
			t.Errorf("a password given over the service's: %v", err)
		}
	})

	if _, err := scriptText(c, ctx, co, srv.Version(), "no_such_database_pgms", ScriptOptions{Schema: true}); err == nil ||
		!strings.Contains(err.Error(), "no_such_database_pgms") {
		t.Errorf("a missing database: %v", err)
	}
}

// Each tool is found on this machine (docs/testing.md's client is v18) and
// checked against the lab cluster's server: the client must be at least
// its major version.
func TestLiveFindEveryTool(t *testing.T) {
	if *livedb == "" {
		t.Skip("-livedb not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	srv, err := pgmo.Connect(ctx, pgmo.ConnectionOptions{ConnString: *livedb})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	for _, tool := range []Tool{PgDump, PgRestore, PgDumpAll} {
		c, err := Find(ctx, tool, "")
		if err != nil {
			t.Errorf("%s: %v", tool, err)
			continue
		}
		if !strings.HasPrefix(c.String(), string(tool)+" ") || c.Major < 15 {
			t.Errorf("%s: %s at %s", tool, c, c.Path)
		}
		if err := c.Recheck(ctx, srv.Version()); err != nil {
			t.Errorf("%s against %d: %v", tool, srv.Version(), err)
		}
	}
}

// Every format of the lab cluster's database, through the options pgMS
// connects with: a file or directory with something in it, the verbose
// lines handed on, and pg_dump's own error for a pattern matching nothing.
func TestLiveDump(t *testing.T) {
	if *livedb == "" {
		t.Skip("-livedb not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	co := pgmo.ConnectionOptions{ConnString: *livedb}
	srv, err := pgmo.Connect(ctx, co)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	c, err := Find(ctx, PgDump, "")
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	for _, o := range []DumpOptions{
		{Format: FormatCustom, Path: filepath.Join(dir, "a.dump")},
		{Format: FormatDirectory, Path: filepath.Join(dir, "d"), Jobs: 2, Compression: CompressLZ4, CompressionLevel: 3},
		{Format: FormatCustom, Path: filepath.Join(dir, "z.dump"), Contents: ContentsSchema, Compression: CompressZstd, CompressionLevel: 22},
		{Format: FormatTar, Path: filepath.Join(dir, "a.tar"), Contents: ContentsSchema},
		{Format: FormatPlain, Path: filepath.Join(dir, "a.sql.gz"), Compression: CompressGzip, CompressionLevel: 1,
			Schemas: []string{"public"}, ExcludeTables: []string{"*.nosuch*"}},
	} {
		var lines int
		o.Progress = func(string) { lines++ }
		res, err := c.Dump(ctx, co, srv.Version(), srv.CurrentDatabase(), o)
		if err != nil {
			t.Errorf("%s: %v", o.Format, err)
			continue
		}
		if res.Bytes == 0 || lines < 10 {
			t.Errorf("%s: %d bytes, %d lines", o.Format, res.Bytes, lines)
		}
	}
	_, err = c.Dump(ctx, co, srv.Version(), srv.CurrentDatabase(),
		DumpOptions{Path: filepath.Join(dir, "none.dump"), Schemas: []string{"no_such_schema_pgms"}})
	if err == nil || !strings.Contains(err.Error(), "no matching schemas were found") {
		t.Errorf("no matching schema: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "none.dump")); !os.IsNotExist(err) {
		t.Errorf("a failed dump left its file: %v", err)
	}
}

// pg_restore through the options pgMS connects with, in every way the
// Restore dialog runs it, on throwaway databases: a source with a table, its
// data, a view and a foreign key dumped in each archive format and listed;
// restored into an empty database in parallel without owners or privileges,
// again over itself with --clean --if-exists in one transaction, and with
// --create into the source's own name after the source was dropped, then
// once more with --clean over it.
func TestLiveRestore(t *testing.T) {
	if *livedb == "" {
		t.Skip("-livedb not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	co := pgmo.ConnectionOptions{ConnString: *livedb}
	srv, err := pgmo.Connect(ctx, co)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	dumpC, err := Find(ctx, PgDump, "")
	if err != nil {
		t.Skip(err)
	}
	restoreC, err := Find(ctx, PgRestore, "")
	if err != nil {
		t.Skip(err)
	}
	suffix := strconv.FormatInt(time.Now().UnixNano()%1e9, 36)
	src, tgt := "pgms_test_src_"+suffix, "pgms_test_tgt_"+suffix
	created := map[string]bool{}
	create := func(name string) {
		t.Helper()
		if _, err := srv.CreateDatabase(ctx, pgmo.CreateDatabaseRequest{Name: name, Template: "template0"}); err != nil {
			t.Fatal(err)
		}
		created[name] = true
	}
	drop := func(name string) {
		t.Helper()
		srv.ReleaseDatabase(ctx, name)
		if err := srv.DatabaseRef(name).Drop(ctx, pgmo.DropDatabaseOptions{Force: true}); err != nil {
			t.Fatal(err)
		}
	}
	defer func() {
		for name := range created {
			if db, err := srv.DatabaseByName(ctx, name); err == nil && db != nil {
				drop(name)
			}
		}
	}()
	create(src)
	if _, err := srv.DatabaseQuerier(src).Exec(ctx, `
		CREATE SCHEMA app;
		CREATE TABLE app.parent (id int PRIMARY KEY, name text);
		CREATE TABLE app.child (id int PRIMARY KEY, parent_id int REFERENCES app.parent);
		INSERT INTO app.parent SELECT g, 'p' || g FROM generate_series(1, 100) g;
		INSERT INTO app.child SELECT g, g FROM generate_series(1, 100) g;
		CREATE VIEW app.v AS SELECT p.name FROM app.parent p JOIN app.child c ON c.parent_id = p.id;`); err != nil {
		t.Fatal(err)
	}
	// A statement of one 2 MiB line, which pg_restore prints whole when it
	// fails (the restore over existing objects below).
	if _, err := srv.DatabaseQuerier(src).Exec(ctx, "CREATE FUNCTION app.long() RETURNS text LANGUAGE sql AS $$SELECT '"+
		strings.Repeat("x", 2<<20)+"'$$"); err != nil {
		t.Fatal(err)
	}
	count := func(dbName string) int {
		t.Helper()
		var n int
		if err := srv.DatabaseQuerier(dbName).QueryRow(ctx, "SELECT count(*) FROM app.v").Scan(&n); err != nil {
			t.Fatalf("%s: %v", dbName, err)
		}
		return n
	}
	dir := t.TempDir()
	archives := map[Format]string{}
	for _, f := range []Format{FormatCustom, FormatDirectory, FormatTar} {
		path := filepath.Join(dir, "a"+f.Ext())
		if f == FormatDirectory {
			path = filepath.Join(dir, "d")
		}
		if _, err := dumpC.Dump(ctx, co, srv.Version(), src, DumpOptions{Format: f, Path: path}); err != nil {
			t.Fatal(err)
		}
		a, err := restoreC.List(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		if a.Format != f || a.Database != src || a.ServerMajor != int(srv.Version())/10000 {
			t.Errorf("%s: %+v", f, a)
		}
		kinds := map[string]int{}
		for _, k := range a.Kinds() {
			kinds[k.Kind] = k.Count
		}
		if kinds["TABLE"] != 2 || kinds["TABLE DATA"] != 2 || kinds["VIEW"] != 1 || kinds["FK CONSTRAINT"] != 1 {
			t.Errorf("%s kinds %v", f, kinds)
		}
		archives[f] = path
	}

	run := func(dbName string, o RestoreOptions) {
		t.Helper()
		steps := 0
		o.Progress = func(l string) {
			if RestoreStep(l) {
				steps++
			}
		}
		if _, err := restoreC.Restore(ctx, co, srv.Version(), dbName, o); err != nil {
			t.Fatalf("%+v: %v", o, err)
		}
		if steps < 5 {
			t.Errorf("%+v: %d steps", o, steps)
		}
	}
	create(tgt)
	run(tgt, RestoreOptions{Path: filepath.Join(archives[FormatDirectory], "toc.dat"), Jobs: 2, NoOwner: true,
		NoPrivileges: true})
	if n := count(tgt); n != 100 {
		t.Errorf("restored %d rows", n)
	}
	// One transaction where this pg_restore can (SingleTransactionError).
	oneTx := restoreC.SingleTransactionError(srv.Version()) == nil
	run(tgt, RestoreOptions{Path: archives[FormatTar], Clean: true, IfExists: true, SingleTransaction: oneTx})
	if n := count(tgt); n != 100 {
		t.Errorf("over itself: %d rows", n)
	}
	// Into a database holding the objects already, without --clean: the
	// errors pg_restore went past are the failure.
	_, err = restoreC.Restore(ctx, co, srv.Version(), tgt, RestoreOptions{Path: archives[FormatCustom]})
	if err == nil || !strings.Contains(err.Error(), "the rest restored; the first: ") ||
		!strings.Contains(err.Error(), "already exists") {
		t.Errorf("over existing objects: %v", err)
	}

	drop(src)
	run("postgres", RestoreOptions{Path: archives[FormatCustom], Create: true})
	if n := count(src); n != 100 {
		t.Errorf("--create: %d rows", n)
	}
	srv.ReleaseDatabase(ctx, src)
	run("postgres", RestoreOptions{Path: archives[FormatCustom], Create: true, Clean: true, IfExists: true, Jobs: 2})
	if n := count(src); n != 100 {
		t.Errorf("--create --clean: %d rows", n)
	}
}

// The cluster's globals through the options pgMS connects with: every kind,
// a script psql would replay; and as a role that is not a superuser (SET
// ROLE through the connection's options), refused pg_authid unless the
// passwords are left out.
func TestLiveDumpGlobals(t *testing.T) {
	if *livedb == "" {
		t.Skip("-livedb not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	co := pgmo.ConnectionOptions{ConnString: *livedb}
	srv, err := pgmo.Connect(ctx, co)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	c, err := Find(ctx, PgDumpAll, "")
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	for i, o := range []GlobalsOptions{
		{Globals: GlobalsAll},
		{Globals: GlobalsRoles, NoRolePasswords: true, NoPrivileges: true},
		{Globals: GlobalsTablespaces},
	} {
		o.Path = filepath.Join(dir, "g"+strconv.Itoa(i)+".sql")
		var steps []string
		o.Progress = func(s string) { steps = append(steps, s) }
		if _, err := c.DumpGlobals(ctx, co, srv.Version(), o); err != nil {
			t.Fatalf("%+v: %v", o, err)
		}
		b, _ := os.ReadFile(o.Path)
		script := string(b)
		hasRoles := strings.Contains(script, "CREATE ROLE ")
		if !strings.Contains(script, "PostgreSQL database cluster dump complete") ||
			hasRoles != (o.Globals != GlobalsTablespaces) || len(steps) == 0 {
			t.Errorf("%+v: roles %v, steps %q:\n%.400s", o, hasRoles, steps, script)
		}
		if o.NoRolePasswords && strings.Contains(script, "PASSWORD 'SCRAM") {
			t.Errorf("%+v: a password hash dumped", o)
		}
	}

	const role = "pgms_globals_probe"
	if _, err := srv.Pool().Exec(ctx, "CREATE ROLE "+role+" NOLOGIN"); err != nil {
		t.Fatal(err)
	}
	defer srv.Pool().Exec(context.Background(), "DROP ROLE "+role)
	if _, err := srv.Pool().Exec(ctx, "COMMENT ON ROLE "+role+" IS 'probe'"); err != nil {
		t.Fatal(err)
	}
	for _, noComments := range []bool{false, true} {
		o := GlobalsOptions{Globals: GlobalsRoles, NoComments: noComments, Path: filepath.Join(dir, "c"+strconv.FormatBool(noComments)+".sql")}
		if _, err := c.DumpGlobals(ctx, co, srv.Version(), o); err != nil {
			t.Fatalf("%+v: %v", o, err)
		}
		b, _ := os.ReadFile(o.Path)
		if !strings.Contains(string(b), "CREATE ROLE "+role) || strings.Contains(string(b), "COMMENT ON ROLE "+role) == noComments {
			t.Errorf("%+v: the role or its comment is wrong", o)
		}
	}
	low := co
	low.ConnString += " options='-c role=" + role + "'"
	path := filepath.Join(dir, "low.sql")
	if _, err := c.DumpGlobals(ctx, low, srv.Version(), GlobalsOptions{Path: path}); err == nil ||
		!strings.Contains(err.Error(), "back up without them") {
		t.Errorf("a role not a superuser, with passwords: %v", err)
	}
	if _, err := c.DumpGlobals(ctx, low, srv.Version(), GlobalsOptions{Path: path, NoRolePasswords: true}); err != nil {
		t.Errorf("a role not a superuser, without passwords: %v", err)
	}
}

// scriptText is Script's script as a string.
func scriptText(c *Client, ctx context.Context, co pgmo.ConnectionOptions, server pgmo.ServerVersion, dbName string, o ScriptOptions) (string, error) {
	var b strings.Builder
	_, err := c.Script(ctx, co, server, dbName, o, &b)
	return b.String(), err
}
