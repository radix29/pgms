package cli

import (
	"strings"
	"testing"

	"github.com/radix29/pgmo/pgmotest"
)

// newHealthFake is a server with one authentication line that lets anyone
// in and a database long past its freeze age, whose role reads no password.
func newHealthFake() *contextFake {
	c := newDBFake()
	c.extra = func(f *pgmotest.Fake) {
		f.On("FROM pg_catalog.pg_stat_database", pgmotest.Rows())
		f.On("pg_hba_file_rules", pgmotest.Rows([]any{"/pg_hba.conf", int32(9), "host", []string{"all"}, []string{"all"},
			"10.0.0.0", "255.0.0.0", "trust", []string{}, ""}))
		f.On("pg_authid", pgFail("42501", "permission denied for table pg_authid"))
		f.On("datminmxid", pgmotest.Rows([]any{uint32(5), "shop", true, int64(500_000_000), int64(9), int64(200_000_000), int64(400_000_000)}))
	}
	return c
}

// Findings are an answer, the most severe first; --min-severity keeps the
// worse ones, and says what it left out.
func TestMaintHealthFindings(t *testing.T) {
	exit, env := runServer(t, newHealthFake(), "maint", "health", "--server", "db1", "--check", "hba-rules,database-age")
	if exit != 0 {
		t.Fatalf("exit %d: %v", exit, env)
	}
	rows := contextSet(t, env, "findings")
	if len(rows) != 2 || rows[0][0] != "critical" || rows[0][1] != "hba-rules" || rows[0][4] != "/pg_hba.conf:9" ||
		rows[1][0] != "warning" || rows[1][2] != "database" || !strings.Contains(rows[1][10].(string), "VACUUM (FREEZE, VERBOSE);") {
		t.Errorf("findings %v", rows)
	}
	checks := contextSet(t, env, "checks")
	if len(checks) != 2 || checks[0][0] != "database-age" || checks[0][3] != "found" {
		t.Errorf("checks %v", checks)
	}

	exit, env = runServer(t, newHealthFake(), "maint", "health", "--server", "db1", "--check", "hba-rules,database-age", "--min-severity", "critical")
	if rows := contextSet(t, env, "findings"); exit != 0 || len(rows) != 1 || rows[0][1] != "hba-rules" {
		t.Errorf("exit %d, findings %v", exit, rows)
	}
	if w := strings.Join(warnings(env), "\n"); !strings.Contains(w, "1 finding below critical not listed") {
		t.Errorf("warnings %s", w)
	}
}

// A check asked for by name that could not run is PARTIAL, never passed, and
// the others' answers stand.
func TestMaintHealthNotChecked(t *testing.T) {
	exit, env := runServer(t, newHealthFake(), "maint", "health", "--server", "db1", "--check", "hba-rules", "--check", "md5-passwords")
	if exit != 10 {
		t.Fatalf("exit %d: %v", exit, env)
	}
	checks := contextSet(t, env, "checks")
	if len(checks) != 2 || checks[1][0] != "md5-passwords" || checks[1][3] != "not_checked" || checks[1][5] != "needs a superuser" {
		t.Errorf("checks %v", checks)
	}
	if rows := contextSet(t, env, "findings"); len(rows) != 1 {
		t.Errorf("findings %v", rows)
	}

	if exit, _ := runServer(t, newHealthFake(), "maint", "health", "--server", "db1", "--check", "nope"); exit != 2 {
		t.Errorf("an unknown check: exit %d, want 2", exit)
	}
}
