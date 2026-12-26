package cli

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"

	"github.com/radix29/pgms/internal/maintenance"
)

// runMaint runs a maint command over newObjectFake; Maintain records the
// statements the run would send and answers one notice. The fake has no
// statistics or index reads, so only --all and refusals go through here; the
// per-relation reads are checked live.
func runMaint(t *testing.T, sent *[]string, argv ...string) (int, map[string]any) {
	t.Helper()
	h := newQueryHarness(t)
	d := newObjectFake().deps(t, h)
	d.Maintain = func(ctx context.Context, _ *pgmo.Server, op maintenance.Op) (maintenance.Result, error) {
		script, err := maintenance.Script(ctx, pgmotest.New(t).Server(), op)
		*sent = append(*sent, strings.TrimSpace(script))
		return maintenance.Result{Notices: []string{"skipping it"}}, err
	}
	argv = append(append([]string{"maint"}, argv...), "--server", "db1", "-o", "json")
	r := runTree(t, context.Background(), newCommandTree(d), argv...)
	return r.exit, envelope(t, r.stdout)
}

func TestMaintDatabase(t *testing.T) {
	for _, c := range []struct {
		argv []string
		want []string
		exit int
	}{
		{[]string{"vacuum", "--all", "--full", "--analyze", "--allow", "ddl"}, []string{"VACUUM (FULL, ANALYZE);"}, 0},
		{[]string{"update-stats", "--all", "--allow", "ddl"}, []string{"ANALYZE;"}, 0},
		{[]string{"repack", "--all", "--allow", "ddl"}, []string{"REPACK;"}, 0},
		{[]string{"repack", "--all", "--using-index", "--allow", "ddl"}, []string{"REPACK USING INDEX;"}, 0},
		// Refused before anything is sent.
		{[]string{"repack", "--all"}, nil, 7},
		{[]string{"repack", "--all", "--concurrently", "--allow", "ddl"}, nil, 2},
		{[]string{"repack", "--all", "--analyze", "--allow", "ddl"}, nil, 2},
		{[]string{"repack", "--all", "--index", "i", "--allow", "ddl"}, nil, 2},
		{[]string{"repack", "app.Orders", "--index", "", "--allow", "ddl"}, nil, 2},
		{[]string{"repack", "app.Orders", "--index", "i", "--using-index", "--allow", "ddl"}, nil, 2},
		{[]string{"vacuum", "--all"}, nil, 7},
		{[]string{"vacuum", "--allow", "ddl"}, nil, 2},
		{[]string{"update-stats", "app.Orders", "--all", "--allow", "ddl"}, nil, 2},
		{[]string{"update-stats", "seq", "--allow", "ddl"}, nil, 8},
		{[]string{"index-rebuild", "app.Orders", "--index", "", "--allow", "ddl"}, nil, 2},
	} {
		var sent []string
		exit, env := runMaint(t, &sent, c.argv...)
		if exit != c.exit || !slices.Equal(sent, c.want) {
			t.Errorf("%q: exit %d, sent %q; want %d, %q\n%v", c.argv, exit, sent, c.exit, c.want, env["errors"])
		}
		if c.exit == 0 && !slices.Equal(warnings(env), []string{"skipping it"}) {
			t.Errorf("%q: warnings %q", c.argv, warnings(env))
		}
	}
}

func TestMaintDryRun(t *testing.T) {
	var sent []string
	exit, env := runMaint(t, &sent, "vacuum", "--all", "--freeze", "--allow", "ddl", "--dry-run")
	data, _ := env["data"].(map[string]any)
	if exit != 0 || len(sent) != 0 || data["sql"] != "VACUUM (FREEZE);\n" || data["dryRun"] != "true" {
		t.Errorf("exit %d, sent %q, %v", exit, sent, env)
	}
}
