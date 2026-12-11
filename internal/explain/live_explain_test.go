//go:build livedb

package explain

import (
	"context"
	"flag"
	"testing"
	"time"

	"github.com/radix29/pgmo"
)

// livedb is a libpq connection string naming a lab cluster by service
// (docs/verification.md § Credentials in tests): -livedb 'service=pg18'.
var livedb = flag.String("livedb", "", "libpq connection string of a live cluster (service=NAME)")

// TestLiveExplain parses what pgmo's Explain returns from the server, over
// catalog queries: estimated, analyzed with buffers, and without timing. An
// analyzed plan's own times and buffers sum to the root's — which they do
// only when each InitPlan is charged to the node it ran in (charge): the
// statement has a CTE and a scalar subquery the planner puts in a filter or
// an Index Cond, depending on the release.
func TestLiveExplain(t *testing.T) {
	if *livedb == "" {
		t.Skip("no -livedb")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	srv, err := pgmo.Connect(ctx, pgmo.ConnectionOptions{ConnString: *livedb})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	db := srv.DatabaseRef(srv.CurrentDatabase())

	const query = `WITH rels AS MATERIALIZED (SELECT oid, relname, relnamespace FROM pg_catalog.pg_class WHERE relkind = 'r')
SELECT r.relname, (SELECT n.nspname FROM pg_catalog.pg_namespace n WHERE n.oid = r.relnamespace)
FROM rels r JOIN pg_catalog.pg_attribute a ON a.attrelid = r.oid
WHERE a.attnum > (SELECT min(attnum) FROM pg_catalog.pg_attribute WHERE attnum > 0)`
	for _, tc := range []struct {
		name string
		opts pgmo.ExplainOptions
	}{
		{"estimated", pgmo.ExplainOptions{}},
		{"analyzed", pgmo.ExplainOptions{Analyze: true, Buffers: true, Timing: true, Summary: true}},
		{"untimed", pgmo.ExplainOptions{Analyze: true, Buffers: true}},
	} {
		res, err := db.Explain(ctx, query, tc.opts)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		plan, err := Parse(res.JSON)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		st := plan.Statements[0]
		if plan.HasActual() != tc.opts.Analyze || st.Root.Timed() != tc.opts.Timing {
			t.Errorf("%s: actual %v, timed %v", tc.name, plan.HasActual(), st.Root.Timed())
		}
		var own time.Duration
		var hit, read int64
		for _, n := range st.Nodes() {
			if n.Label() == "" {
				t.Errorf("%s: %s unlabelled", tc.name, n.NodeType)
			}
			own += n.ExclusiveTime
			hit += n.ExclusiveBuffers.SharedHit
			read += n.ExclusiveBuffers.SharedRead
			t.Logf("%s: %*s%s  own %v of %v, hit %d", tc.name, 2*n.Depth, "", n.Label(), n.ExclusiveTime, n.InclusiveTime, n.ExclusiveBuffers.SharedHit)
		}
		root := st.Root
		if own < root.InclusiveTime || own-root.InclusiveTime > root.InclusiveTime/50 {
			t.Errorf("%s: own times sum to %v, the root took %v", tc.name, own, root.InclusiveTime)
		}
		if hit != root.Buffers.SharedHit || read != root.Buffers.SharedRead {
			t.Errorf("%s: own buffers %d hit %d read, the root's %d, %d", tc.name, hit, read, root.Buffers.SharedHit, root.Buffers.SharedRead)
		}
	}
}
