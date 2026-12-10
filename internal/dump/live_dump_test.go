//go:build livedb

package dump

import (
	"context"
	"flag"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo"
)

// livedb is a libpq connection string naming a lab cluster by service
// (docs/verification.md § Credentials in tests): -livedb 'service=pg18'.
var livedb = flag.String("livedb", "", "libpq connection string of a live cluster (service=NAME)")

// The local pg_dump dumps the lab cluster's database through the options
// pgMS connects with: the service, the password from ~/.pgpass.
func TestLiveSchemaOnly(t *testing.T) {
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
	c, err := FindPgDump(ctx)
	if err != nil {
		t.Skip(err)
	}
	if err := c.CheckServer(srv.Version()); err != nil {
		t.Skip(err)
	}
	text, err := c.SchemaOnly(ctx, co, srv.Version(), srv.CurrentDatabase(), SchemaOptions{})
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
	if _, err := c.SchemaOnly(ctx, wrong, srv.Version(), srv.CurrentDatabase(), SchemaOptions{}); err == nil ||
		!strings.Contains(err.Error(), "password authentication failed") {
		t.Errorf("a wrong password: %v", err)
	}

	if _, err := c.SchemaOnly(ctx, co, srv.Version(), "no_such_database_pgms", SchemaOptions{}); err == nil ||
		!strings.Contains(err.Error(), "no_such_database_pgms") {
		t.Errorf("a missing database: %v", err)
	}
}
