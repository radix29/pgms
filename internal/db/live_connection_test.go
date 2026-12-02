//go:build livedb

package db

import (
	"context"
	"flag"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/config"
)

// livedb is a libpq connection string naming a lab cluster by service
// (docs/verification.md § Credentials in tests): -livedb 'service=pg18'.
var livedb = flag.String("livedb", "", "libpq connection string of a live cluster (service=NAME)")

// liveConnection is -livedb as the Connect dialog would save it.
func liveConnection(t *testing.T) config.Connection {
	t.Helper()
	if *livedb == "" {
		t.Skip("no -livedb")
	}
	o, err := pgmo.ParseConnectionString(*livedb)
	if err != nil {
		t.Fatal(err)
	}
	return config.Connection{
		Host: o.Host, Port: o.Port, Database: o.Database, User: o.User,
		Service: o.Service, SSLMode: o.SSLMode, SSLRootCert: o.SSLRootCert,
	}
}

// TestLiveConnectReportsRoleAndParams dials as each role and reads back the
// application_name the session reports and a Custom Properties setting.
func TestLiveConnectReportsRoleAndParams(t *testing.T) {
	c := liveConnection(t)
	c.ExtraProperties = "statement_timeout=12345"
	for _, role := range []Role{RoleExplorer, RoleQuery, RoleActivityMonitor} {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		sc, err := Connect(ctx, c, role)
		if err != nil {
			cancel()
			t.Fatalf("%s: %v", role.ApplicationName(), err)
		}
		var app, timeout string
		err = sc.Server.Pool().QueryRow(ctx,
			"SELECT pg_catalog.current_setting('application_name'), pg_catalog.current_setting('statement_timeout')").
			Scan(&app, &timeout)
		cancel()
		label := sc.Label()
		sc.Close()
		if err != nil {
			t.Fatal(err)
		}
		if app != role.ApplicationName() || timeout != "12345ms" {
			t.Errorf("%s: application_name %q, statement_timeout %q", role.ApplicationName(), app, timeout)
		}
		if !strings.Contains(label, "PostgreSQL ") {
			t.Errorf("label %q has no version", label)
		}
	}
}

// TestLiveCapabilityProbe checks the probe against a real server: an
// Object Explorer connection knows its role at connect, a query connection
// does not ask, and one read answers for every database — template0 refuses
// connections, the connected database takes them.
func TestLiveCapabilityProbe(t *testing.T) {
	c := liveConnection(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	sc, err := Connect(ctx, c, RoleExplorer)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	var user, dbname string
	if err := sc.Server.Pool().QueryRow(ctx, "SELECT current_user, pg_catalog.current_database()").Scan(&user, &dbname); err != nil {
		t.Fatal(err)
	}
	caps := sc.Capabilities()
	if !caps.Probed() || caps.Role != user || !caps.Defines("pg_monitor") {
		t.Errorf("Capabilities = %+v, want a probed answer for %s", caps, user)
	}

	if p, known := sc.DatabasePrivileges(ctx, "template0"); !known || p.CanConnect() {
		t.Errorf("template0 = %+v, %v; want known, refusing connections", p, known)
	}
	if p, known := sc.CachedDatabasePrivileges(dbname); !known || !p.CanConnect() {
		t.Errorf("%s = %+v, %v; want known from the same read, connectable", dbname, p, known)
	}

	qc, err := Connect(ctx, c, RoleQuery)
	if err != nil {
		t.Fatal(err)
	}
	defer qc.Close()
	if qc.Capabilities() != nil {
		t.Error("a query connection probed the cluster-scope capabilities")
	}
}
