package dump

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/pgmo"
)

func TestGlobalsArgs(t *testing.T) {
	for _, tc := range []struct {
		o    GlobalsOptions
		want []string
	}{
		{GlobalsOptions{Path: "g.sql"}, []string{"--globals-only", "--file=s", "--verbose"}},
		{GlobalsOptions{Path: "g.sql", Globals: GlobalsRoles, NoRolePasswords: true, NoPrivileges: true, NoComments: true},
			[]string{"--roles-only", "--file=s", "--no-role-passwords", "--no-privileges", "--no-comments", "--verbose"}},
		// Tablespaces have no passwords to leave out.
		{GlobalsOptions{Path: "g.sql", Globals: GlobalsTablespaces, NoRolePasswords: true},
			[]string{"--tablespaces-only", "--file=s", "--verbose"}},
	} {
		got, err := globalsArgs(tc.o, "s")
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%+v: %q, %v", tc.o, got, err)
		}
	}
	if _, err := globalsArgs(GlobalsOptions{Path: " "}, "s"); err == nil {
		t.Error("no destination accepted")
	}
	if _, err := globalsArgs(GlobalsOptions{Path: "g", Globals: 7}, "s"); err == nil {
		t.Error("unknown globals accepted")
	}
}

func TestGlobalsStep(t *testing.T) {
	for line, want := range map[string]string{
		"executing SELECT oid, rolname FROM pg_authid WHERE rolname !~ '^pg_' ORDER BY 2":                                  "roles",
		"executing SELECT oid, rolname FROM pg_roles WHERE rolname !~ '^pg_' ORDER BY 2":                                   "roles",
		"executing SELECT provider, label FROM pg_catalog.pg_shseclabel WHERE classoid = 'pg_catalog.pg_authid'::regclass": "roles",
		"executing SELECT unnest(setconfig) FROM pg_db_role_setting WHERE setrole = (SELECT oid FROM pg_authid)":           "role settings",
		"executing SELECT ur.rolname AS role FROM pg_auth_members a LEFT JOIN pg_authid ur on ur.oid = a.roleid":           "role memberships",
		"executing SELECT parname, paracl FROM pg_catalog.pg_parameter_acl ORDER BY 1":                                     "parameter privileges",
		"executing SELECT oid, spcname, pg_catalog.pg_get_userbyid(spcowner) FROM pg_catalog.pg_tablespace":                "tablespaces",
		"executing SELECT pg_catalog.set_config('search_path', '', false);":                                                "",
		"warning: something about pg_authid": "",
	} {
		if got := globalsStep(line); got != want {
			t.Errorf("%q: %q, want %q", line, got, want)
		}
	}
}

func TestGlobalsCommandLine(t *testing.T) {
	c := &Client{Tool: PgDump, Path: "/opt/pg/pg_dumpall", Major: 18}
	co := pgmo.ConnectionOptions{Host: "h1", Port: 5418, Database: "radu", User: "u", Password: "s3cret"}
	got, err := c.GlobalsCommandLine(co, GlobalsOptions{Path: "/tmp/g.sql", NoRolePasswords: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "s3cret") || strings.Contains(got, "passfile") {
		t.Errorf("password shown: %s", got)
	}
	for _, want := range []string{"/opt/pg/pg_dumpall ", "dbname=radu", "'pgMS - pg_dumpall'", "--no-password",
		"--globals-only", "--file=/tmp/g.sql", "--no-role-passwords", "--verbose"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s: %s", want, got)
		}
	}
}

// fakeDumpAll writes a pg_dumpall that reports 18.7 and prints verbose
// queries; it writes its --file, or, with denied, fails as a role that
// cannot read pg_authid does.
func fakeDumpAll(t *testing.T, denied bool) *Client {
	t.Helper()
	path := fakeTool(t, t.TempDir(), PgDumpAll, "18.7")
	script := `#!/bin/sh
case "$1" in --version) echo 'pg_dumpall (PostgreSQL) 18.7'; exit 0;; esac
for a in "$@"; do
  case "$a" in --file=*) f="${a#--file=}";; esac
done
echo "pg_dumpall: executing SELECT pg_catalog.set_config('search_path', '', false);" >&2
`
	if denied {
		script += `echo 'pg_dumpall: error: query failed: ERROR:  permission denied for table pg_authid' >&2
echo 'pg_dumpall: detail: Query was: SELECT oid FROM pg_authid' >&2
exit 1
`
	} else {
		script += `echo 'pg_dumpall: executing SELECT oid, rolname FROM pg_authid' >&2
echo 'pg_dumpall: executing SELECT provider FROM pg_shseclabel WHERE classoid = pg_authid' >&2
echo 'pg_dumpall: executing SELECT oid, spcname FROM pg_catalog.pg_tablespace' >&2
echo 'CREATE ROLE r;' > "$f"
`
	}
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return &Client{Tool: PgDumpAll, Path: path, Major: 18, Minor: 7}
}

// The script is written through a staging file (0600: it holds password
// hashes), each step said once; a role refused pg_authid is told to leave
// the passwords out, and the file it was to replace is kept.
func TestDumpGlobals(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "globals.sql")
	os.WriteFile(dest, []byte("old"), 0o644)
	var steps []string
	res, err := fakeDumpAll(t, false).DumpGlobals(context.Background(), pgmo.ConnectionOptions{Service: "x"}, 180000,
		GlobalsOptions{Path: dest, Progress: func(s string) { steps = append(steps, s) }})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dest); string(b) != "CREATE ROLE r;\n" || res.Bytes != 15 {
		t.Errorf("dest %q, %d bytes", b, res.Bytes)
	}
	if st, _ := os.Stat(dest); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	if !slices.Equal(steps, []string{"roles", "tablespaces"}) {
		t.Errorf("steps %q", steps)
	}

	os.WriteFile(dest, []byte("old"), 0o644)
	_, err = fakeDumpAll(t, true).DumpGlobals(context.Background(), pgmo.ConnectionOptions{Service: "x"}, 180000,
		GlobalsOptions{Path: dest})
	if err == nil || !strings.Contains(err.Error(), "permission denied for table pg_authid") ||
		!strings.Contains(err.Error(), "back up without them") {
		t.Errorf("denied: %v", err)
	}
	if b, _ := os.ReadFile(dest); string(b) != "old" {
		t.Errorf("dest %q", b)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("left in the folder: %v", entries)
	}
	if _, err := fakeDumpAll(t, false).DumpGlobals(context.Background(), pgmo.ConnectionOptions{}, 190000,
		GlobalsOptions{Path: dest}); err == nil || !strings.Contains(err.Error(), "pg_dumpall 18.7 cannot dump") {
		t.Errorf("a newer server: %v", err)
	}
	if _, err := fakeDumpAll(t, false).DumpGlobals(context.Background(), pgmo.ConnectionOptions{}, 180000,
		GlobalsOptions{Path: dir}); err == nil || !strings.Contains(err.Error(), "is a folder") {
		t.Errorf("a folder: %v", err)
	}
}
