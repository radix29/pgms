//go:build livedb

package dump

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo"
)

// The switches past the defaults, on throwaway databases and a throwaway
// role: a plain script with them all; an archive restored part by part as
// another role; and data alone under a foreign key whose tables come in the
// wrong order, which --disable-triggers lets in.
func TestLiveSwitches(t *testing.T) {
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
	t.Cleanup(srv.Close) // after the drops below
	dumpC, err := Find(ctx, PgDump, "")
	if err != nil {
		t.Skip(err)
	}
	restoreC, err := Find(ctx, PgRestore, "")
	if err != nil {
		t.Skip(err)
	}
	suffix := strconv.FormatInt(time.Now().UnixNano()%1e9, 36)
	src, parts, data, pairs, role := "pgms_test_src_"+suffix, "pgms_test_parts_"+suffix, "pgms_test_data_"+suffix, "pgms_test_pairs_"+suffix, "pgms_test_Role_"+suffix
	exec := func(dbName, sql string) {
		t.Helper()
		if _, err := srv.DatabaseQuerier(dbName).Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	exec(srv.CurrentDatabase(), `CREATE ROLE "`+role+`"`)
	t.Cleanup(func() {
		if _, err := srv.Querier().Exec(context.Background(), `DROP ROLE "`+role+`"`); err != nil {
			t.Error(err)
		}
	})
	for _, name := range []string{src, parts, data, pairs} {
		if _, err := srv.CreateDatabase(ctx, pgmo.CreateDatabaseRequest{Name: name, Template: "template0"}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			ctx := context.Background()
			srv.ReleaseDatabase(ctx, name)
			if err := srv.DatabaseRef(name).Drop(ctx, pgmo.DropDatabaseOptions{Force: true}); err != nil {
				t.Error(err)
			}
		})
	}
	exec(src, `CREATE TABLE a_child (id int PRIMARY KEY, parent_id int);
		CREATE TABLE b_parent (id int PRIMARY KEY);
		CREATE TABLE logs (id int);
		COMMENT ON TABLE a_child IS 'c';
		INSERT INTO b_parent SELECT generate_series(1, 50);
		INSERT INTO a_child SELECT g, g FROM generate_series(1, 50) g;
		INSERT INTO logs VALUES (4242424);
		ALTER TABLE a_child ADD FOREIGN KEY (parent_id) REFERENCES b_parent;`)
	exec(parts, `GRANT CREATE ON SCHEMA public TO "`+role+`"`)

	dir := t.TempDir()
	plain, archive := filepath.Join(dir, "a.sql"), filepath.Join(dir, "a.dump")
	for _, o := range []DumpOptions{
		{Format: FormatPlain, Path: plain, Create: true, Clean: true, IfExists: true, NoOwner: true, NoPrivileges: true,
			NoComments: true, NoTablespaces: true, Inserts: true, ExcludeTableData: []string{"log*"}},
		{Path: archive, Inserts: true, ExcludeTableData: []string{"logs"}},
	} {
		if _, err := dumpC.Dump(ctx, co, srv.Version(), src, o); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(plain)
	if err != nil {
		t.Fatal(err)
	}
	script := string(b)
	for text, want := range map[string]bool{"DROP DATABASE IF EXISTS " + src: true, "CREATE DATABASE " + src: true,
		"CREATE TABLE public.logs": true, "OWNER TO": false, "COMMENT ON": false, "default_tablespace": false, "4242424": false,
		"INSERT INTO public.b_parent VALUES (50);": true, "COPY public.": false} {
		if strings.Contains(script, text) != want {
			t.Errorf("plain script: %q present is %v", text, !want)
		}
	}

	restore := func(dbName string, o RestoreOptions) error {
		o.Path = archive
		_, err := restoreC.Restore(ctx, co, srv.Version(), dbName, o)
		return err
	}
	scan := func(dbName, sql string) (s string) {
		t.Helper()
		if err := srv.DatabaseQuerier(dbName).QueryRow(ctx, sql).Scan(&s); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return s
	}
	const state = `SELECT concat_ws(' ', pg_get_userbyid(c.relowner), obj_description(c.oid, 'pg_class'),
		(SELECT count(*) FROM a_child), (SELECT count(*) FROM logs), (SELECT count(*) FROM pg_constraint WHERE conrelid = c.oid AND contype = 'f'))
		FROM pg_class c WHERE c.oid = 'public.a_child'::regclass`
	for _, step := range []struct {
		c    Contents
		want string
	}{{ContentsPreData, role + " 0 0 0"}, {ContentsData, role + " 50 0 0"}, {ContentsPostData, role + " 50 0 1"}} {
		if err := restore(parts, RestoreOptions{Contents: step.c, Role: role, NoOwner: true, NoComments: true, NoTablespaces: true}); err != nil {
			t.Fatalf("contents %d: %v", step.c, err)
		}
		if got := scan(parts, state); got != step.want {
			t.Errorf("contents %d: %q, want %q", step.c, got, step.want)
		}
	}

	// Two sections at once, each beside the third.
	for _, step := range []struct {
		c    Contents
		want string
	}{{ContentsPreDataData, "c 50 0 0"}, {ContentsPostData, "c 50 0 1"}, {ContentsPreData, "c 0 0 0"}, {ContentsDataPostData, "c 50 0 1"}} {
		if step.c == ContentsPreData {
			exec(pairs, "DROP TABLE a_child, b_parent, logs")
		}
		if err := restore(pairs, RestoreOptions{Contents: step.c}); err != nil {
			t.Fatalf("pairs, contents %d: %v", step.c, err)
		}
		if _, got, _ := strings.Cut(scan(pairs, state), " "); got != step.want { // past the owner
			t.Errorf("pairs, contents %d: %q, want %q", step.c, got, step.want)
		}
	}
	for c, want := range map[Contents][3]bool{ContentsPreDataData: {true, true, false}, ContentsDataPostData: {false, true, true}} {
		path := filepath.Join(dir, "pair"+strconv.Itoa(int(c))+".sql")
		if _, err := dumpC.Dump(ctx, co, srv.Version(), src, DumpOptions{Format: FormatPlain, Path: path, Contents: c}); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for i, text := range []string{"CREATE TABLE", "COPY public.", "FOREIGN KEY"} {
			if strings.Contains(string(b), text) != want[i] {
				t.Errorf("dump of contents %d: %q present is %v", c, text, !want[i])
			}
		}
	}

	if err := restore(data, RestoreOptions{Contents: ContentsSchema}); err != nil {
		t.Fatal(err)
	}
	if err := restore(data, RestoreOptions{Contents: ContentsData}); err == nil || !strings.Contains(err.Error(), "foreign key") {
		t.Errorf("data under a foreign key: %v", err)
	}
	exec(data, "TRUNCATE a_child, b_parent")
	if err := restore(data, RestoreOptions{Contents: ContentsData, DisableTriggers: true}); err != nil {
		t.Errorf("triggers disabled: %v", err)
	}
	if got := scan(data, "SELECT count(*)::text FROM a_child"); got != "50" {
		t.Errorf("triggers disabled: %s rows", got)
	}
}
