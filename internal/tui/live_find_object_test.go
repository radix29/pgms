//go:build livedb

package tui

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/health"
)

// Every kind Find Object finds is where locateObject says Object Explorer
// lists it, in both tree layouts: the real loaders, walked by Reveal. Run as
// TestLiveOpenSeveralFiles.
func TestLiveRevealFoundObjects(t *testing.T) {
	if *livedb == "" {
		t.Skip("no -livedb")
	}
	o, err := pgmo.ParseConnectionString(*livedb)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	sc, err := db.Connect(ctx, config.Connection{
		Host: o.Host, Port: o.Port, Database: o.Database, User: o.User,
		Service: o.Service, SSLMode: o.SSLMode, SSLRootCert: o.SSLRootCert,
	}, db.RoleExplorer)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sc.Close)
	pool := sc.Server.Pool()
	schema := fmt.Sprintf("pgms_test_%08x W", rand.Uint32())
	q, fdw := pgsql.QuoteIdent(schema), pgsql.QuoteIdent(strings.TrimSuffix(schema, " W"))
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+q+"; CREATE FOREIGN DATA WRAPPER "+fdw+"; CREATE SERVER "+fdw+" FOREIGN DATA WRAPPER "+fdw); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), "DROP FOREIGN DATA WRAPPER "+fdw+" CASCADE; DROP SCHEMA "+q+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	if _, err := pool.Exec(ctx, strings.NewReplacer("@", q, "#", fdw).Replace(`
		CREATE TABLE @.zq_t (id int, zq_col text);
		CREATE TABLE @.zq_p (id int, at int) PARTITION BY RANGE (at);
		CREATE TABLE @.zq_p1 PARTITION OF @.zq_p FOR VALUES FROM (0) TO (9) PARTITION BY RANGE (id);
		CREATE TABLE @.zq_p11 PARTITION OF @.zq_p1 FOR VALUES FROM (0) TO (9);
		CREATE FOREIGN TABLE @.zq_pf PARTITION OF @.zq_p FOR VALUES FROM (9) TO (19) SERVER #;
		CREATE FOREIGN TABLE @.zq_ft (a int) SERVER #;
		CREATE VIEW @.zq_v AS SELECT id AS zq_col FROM @.zq_t;
		CREATE MATERIALIZED VIEW @.zq_mv AS SELECT id AS zq_col FROM @.zq_t;
		CREATE FUNCTION @.zq_f(int) RETURNS int LANGUAGE sql AS 'SELECT 1';
		CREATE FUNCTION @.zq_f(int, text) RETURNS int LANGUAGE sql AS 'SELECT 1';
		CREATE PROCEDURE @.zq_pr() LANGUAGE sql AS 'SELECT 1';
		CREATE AGGREGATE @.zq_a(int) (sfunc = int4pl, stype = int);
		CREATE FUNCTION @.touch() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RETURN new; END$$;
		CREATE TRIGGER zq_tr BEFORE INSERT ON @.zq_p11 FOR EACH ROW EXECUTE FUNCTION @.touch();
		CREATE TRIGGER zq_tv INSTEAD OF INSERT ON @.zq_v FOR EACH ROW EXECUTE FUNCTION @.touch();
		CREATE SEQUENCE @.zq_s; CREATE DOMAIN @.zq_d AS int; CREATE TYPE @.zq_e AS ENUM ('a');
		CREATE TYPE @.zq_r AS RANGE (subtype = int4);
		CREATE INDEX zq_it ON @.zq_t (id); CREATE INDEX zq_ip ON @.zq_p11 (id); CREATE INDEX zq_im ON @.zq_mv (zq_col)`)); err != nil {
		t.Fatal(err)
	}

	a := newTestApp()
	a.connections = append(a.connections, sc)
	root := a.explorer.AddRoot(sc)
	dbName := sc.Server.CurrentDatabase()
	l := loaderCtx{ctx: ctx, sc: sc}
	inSchema := func(q findQuery) []foundObject {
		all, _, err := q.run(ctx, sc.Server.DatabaseRef(dbName))
		if err != nil {
			t.Fatal(err)
		}
		var out []foundObject
		for _, h := range all {
			if h.schema == schema || q.system {
				out = append(out, h)
			}
		}
		return out
	}
	hits := append(inSchema(findQuery{text: "zq_"}), inSchema(findQuery{text: "zq_col", mode: findColumns})...)
	if len(hits) < 25 {
		t.Fatalf("%d hits, want at least 25: %+v", len(hits), hits)
	}
	for _, kind := range findNames.kinds() { // one system object of each kind there is
		if sys := inSchema(findQuery{text: "a", kind: kind, system: true}); kind != NodeServer && len(sys) > 0 && sys[len(sys)-1].system {
			hits = append(hits, sys[len(sys)-1])
		}
	}
	for _, c := range []struct {
		q    findQuery
		want int
	}{
		{findQuery{text: q + ".zq_mv"}, 1}, {findQuery{text: q + "."}, 25}, {findQuery{text: "public.zq_mv"}, 0},
		{findQuery{text: "zq_v.zq_col", mode: findColumns}, 1}, {findQuery{text: q + ".zq_t.", mode: findColumns}, 2},
	} {
		if got := inSchema(c.q); len(got) != c.want {
			t.Errorf("%v %q found %d, want %d: %+v", c.q.mode, c.q.text, len(got), c.want, got)
		}
	}
	reveal := func(what string, steps []nodeKey) {
		t.Helper()
		a.explorer.tree.Select(root)
		a.explorer.Reveal(sc, dbName, false, steps)
		want := steps[len(steps)-1]
		deadline := time.Now().Add(10 * time.Second)
		for a.explorer.Selected() == root && time.Now().Before(deadline) {
			a.drainPending()
			time.Sleep(time.Millisecond)
		}
		if got := a.explorer.Selected(); got == nil || got.data.key() != want {
			t.Errorf("grouped %v, %s: selected %q, want %+v; status %q", a.groupBySchema, what, FormatNodePath(got), want, a.statusText)
		}
	}
	// What the Health Report goes to besides.
	objects := []health.Object{
		{Kind: health.KindSchema, Name: schema},
		{Kind: health.KindTable, Schema: schema, Name: "zq_p11"},
		{Kind: health.KindMaterializedView, Schema: schema, Name: "zq_mv"},
		{Kind: health.KindSequence, Schema: schema, Name: "zq_s"},
		{Kind: health.KindIndex, Schema: schema, Name: "zq_it", Table: "zq_t"},
		{Kind: health.KindIndex, Schema: schema, Name: "zq_ip", Table: "zq_p11"},
		{Kind: health.KindIndex, Schema: schema, Name: "zq_im", Table: "zq_mv", OnView: true},
	}
	for _, grouped := range []bool{false, true} {
		a.groupBySchema = grouped
		a.explorer.regroupAll()
		for _, o := range objects {
			steps, _, err := healthObjectSteps(ctx, sc, dbName, o)
			if err != nil {
				t.Errorf("%+v: %v", o, err)
				continue
			}
			reveal(o.String(), steps)
		}
		for _, h := range hits {
			p, err := locateObject(l, dbName, h)
			if err != nil {
				t.Errorf("%+v: %v", h, err)
				continue
			}
			if h.column == "" && p.node.data.key() != p.steps[len(p.steps)-1] {
				t.Errorf("%+v: node %+v is not the last of %+v", h, p.node.data.key(), p.steps)
			}
			reveal(nodeTypeName(h.typ)+" "+h.name, p.steps)
		}
	}
}
