// Package db wraps pgmo for pgms's connection management: the one
// conversion from a saved config.Connection to the pgmo.ConnectionOptions it
// dials, the application_name each kind of connection reports, the
// ServerConn the UI holds, and what its role may do (capabilities.go).
//
// gossms's internal/db at 765e0891e2a3 adapted.
package db

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/config"
)

// connectTimeout bounds one connection attempt per host (dial, TLS, login,
// pgmo's version read). Written into the options as connect_timeout too, so
// the driver's limit agrees.
const connectTimeout = 30 * time.Second

// Role says what a connection is for, which decides the application_name it
// reports in pg_stat_activity and the server log (D5), as SSMS names its
// sessions per window type.
type Role int

const (
	// RoleExplorer is Object Explorer and everything reading through it.
	RoleExplorer Role = iota
	// RoleQuery is a query panel's own connection.
	RoleQuery
	// RoleActivityMonitor is the Activity Monitor's collectors.
	RoleActivityMonitor
)

// ApplicationName returns the application_name a connection in role r
// reports.
func (r Role) ApplicationName() string {
	switch r {
	case RoleQuery:
		return "pgMS - Query"
	case RoleActivityMonitor:
		return "pgMS - Activity Monitor"
	default:
		return "pgMS"
	}
}

// ServerConn is a connected pgmo.Server plus the saved connection it was
// opened from and what its role may do.
type ServerConn struct {
	Opts   config.Connection
	Server *pgmo.Server

	capabilityFields

	// closed is atomic: Close runs on the UI goroutine while loaders ask
	// IsOpen from theirs. Not derived from Server.Context(), so a bare
	// &ServerConn{} (tests) reads open.
	closed atomic.Bool
}

// Connect opens a connection for role. Cancelling ctx aborts the attempt in
// flight; connectTimeout applies per host too. ctx covers only the attempt:
// the connection lives until Close.
//
// A Custom Properties entry Connect would refuse fails here, before
// anything is dialled, worded for the Connect dialog (ParseExtraProperties).
//
// An Object Explorer connection also probes its cluster-scope capabilities
// under ctx (ProbeCapabilities); other roles would pay a round trip for an
// answer nothing reads.
func Connect(ctx context.Context, opts config.Connection, role Role) (*ServerConn, error) {
	co, err := ToOptions(opts, role)
	if err != nil {
		return nil, err
	}
	srv, err := pgmo.Connect(ctx, co)
	if err != nil {
		return nil, err
	}
	return newServerConn(ctx, opts, srv, role), nil
}

// newServerConn is Connect's tail over a connected srv; ctx is the
// caller's, for the capability probe.
func newServerConn(ctx context.Context, opts config.Connection, srv *pgmo.Server, role Role) *ServerConn {
	sc := &ServerConn{Opts: opts, Server: srv}
	if role == RoleExplorer {
		sc.ProbeCapabilities(ctx)
	}
	return sc
}

// ToOptions is the single conversion from config.Connection to the
// pgmo.ConnectionOptions Connect dials, used by the Connect dialog's preview
// too, so what it shows is what is sent. An empty field stays empty, so
// libpq's chain — the service's entry, PG* variables, the password file —
// supplies it (D7).
func ToOptions(opts config.Connection, role Role) (pgmo.ConnectionOptions, error) {
	params, err := ParseExtraProperties(opts.ExtraProperties)
	if err != nil {
		return pgmo.ConnectionOptions{}, err
	}
	return pgmo.ConnectionOptions{
		Host:            opts.Host,
		Port:            opts.Port,
		Database:        opts.Database,
		User:            opts.User,
		Password:        opts.Password,
		Service:         opts.Service,
		SSLMode:         opts.SSLMode,
		SSLRootCert:     opts.SSLRootCert,
		ApplicationName: role.ApplicationName(),
		ConnectTimeout:  connectTimeout,
		Params:          params,
	}, nil
}

// BuildConnectionString is the Connect dialog's Connection String tab: opts
// as one keyword/value string, password masked (pgmo.MaskedPassword), every
// parameter pgMS sends but application_name and connect_timeout, which the
// dialog does not offer and the user cannot change.
func BuildConnectionString(opts config.Connection) (string, error) {
	co, err := ToOptions(opts, RoleExplorer)
	if err != nil {
		return "", err
	}
	co.ApplicationName, co.ConnectTimeout = "", 0
	return co.ConnectionString(true)
}

// dialogKeywords are the connection keywords a Connect dialog field sets, or
// pgMS itself; Custom Properties refuses them by name rather than leaving
// pgmo to refuse them in its own terms.
var dialogKeywords = map[string]string{
	"host": "Host", "hostaddr": "Host", "port": "Port", "dbname": "Database",
	"database": "Database", "user": "User", "password": "Password",
	"service": "Service", "sslmode": "SSL Mode", "sslrootcert": "Root Certificate",
	"application_name": "", "connect_timeout": "",
}

// ParseExtraProperties reads the Connect dialog's Custom Properties: server
// runtime parameters (search_path, statement_timeout, …) as key=value
// entries separated by ';', '&' or line breaks, surrounding spaces trimmed.
// nil for none.
//
// Refused, each worded for the dialog: an entry that is not key=value, a key
// given twice, a key a dialog field sets, and whatever pgmo refuses as a
// runtime parameter (a connection keyword such as passfile, a name that is
// not a setting's).
func ParseExtraProperties(s string) (map[string]string, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	out := map[string]string{}
	seen := map[string]string{}
	for entry := range strings.FieldsFuncSeq(s, func(r rune) bool {
		return r == ';' || r == '&' || r == '\n' || r == '\r'
	}) {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		k, v, ok := strings.Cut(entry, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			return nil, fmt.Errorf("custom property %q is not key=value", entry)
		}
		lk := strings.ToLower(k)
		if field, reserved := dialogKeywords[lk]; reserved {
			if field == "" {
				return nil, fmt.Errorf("custom property %q is set by pgMS itself", k)
			}
			return nil, fmt.Errorf("custom property %q is the %s field's — set it there", k, field)
		}
		if prev, dup := seen[lk]; dup {
			return nil, fmt.Errorf("custom properties %q and %q name the same setting", prev, k)
		}
		seen[lk] = k
		out[k] = strings.TrimSpace(v)
	}
	// pgmo's own checks (a setting's name, not a connection keyword), with
	// its Go-side wording replaced.
	if _, err := (pgmo.ConnectionOptions{Params: out}).ConnectionString(true); err != nil {
		msg := err.Error()
		if i := strings.Index(msg, "Params key "); i >= 0 {
			msg = msg[i+len("Params key "):]
			msg = strings.Replace(msg, "write it in ConnString", "Custom Properties takes runtime parameters only", 1)
		}
		return nil, errors.New("custom property " + msg)
	}
	return out, nil
}

// PasswordSource names where a connection without a typed password gets one
// from, libpq's chain resolved as pgx resolves it: "PGPASSWORD", "the
// service file" or "the password file". "" when a password is typed, when
// nothing supplies one, and when the options do not resolve (a missing
// service, an unreadable certificate) — the dial will say why.
func PasswordSource(opts config.Connection) string {
	if opts.Password != "" {
		return ""
	}
	co, err := ToOptions(opts, RoleExplorer)
	if err != nil {
		return ""
	}
	cs, err := co.ConnectionString(false)
	if err != nil {
		return ""
	}
	cfg, err := pgconn.ParseConfig(cs)
	if err != nil || cfg.Password == "" {
		return ""
	}
	switch {
	case os.Getenv("PGPASSWORD") != "":
		return "PGPASSWORD"
	case serviceHasPassword(cs):
		return "the service file"
	}
	return "the password file"
}

// serviceHasPassword reports whether the options in connection string cs
// read a password from their service's entry: pgx, with the password file
// pointed at the null device, still finds one.
func serviceHasPassword(cs string) bool {
	cfg, err := pgconn.ParseConfig(cs + " passfile=" + os.DevNull)
	return err == nil && cfg.Password != ""
}

// Close disconnects: pgmo's Close cancels Server.Context() (every statement
// in flight) before closing the pools.
func (sc *ServerConn) Close() {
	sc.closed.Store(true)
	if sc.Server != nil {
		sc.Server.Close()
	}
}

// IsOpen reports whether sc is non-nil and not yet closed. Safe from any
// goroutine.
func (sc *ServerConn) IsOpen() bool {
	return sc != nil && !sc.closed.Load()
}

// Label is the Object Explorer root's text: "host[:port] (user, PostgreSQL
// 18.1)", from what the connection resolved to — the service's host, the
// default user — rather than the fields, which may be empty. Port 5432 is
// not shown. A nil Server falls back to the fields and leaves the version
// out.
func (sc *ServerConn) Label() string {
	name, user := sc.resolved()
	version := ""
	if sc.Server != nil {
		version = sc.Server.Version().String()
	}
	switch {
	case user != "" && version != "":
		return fmt.Sprintf("%s (%s, %s)", name, user, version)
	case user != "":
		return fmt.Sprintf("%s (%s)", name, user)
	}
	return name
}

// Address is Label's "host[:port]" alone: the server, for a heading that
// names its release apart (the Activity Monitor's).
func (sc *ServerConn) Address() string {
	name, _ := sc.resolved()
	return name
}

// resolved is the host[:port] and user the connection resolved to, the
// fields' own for a nil Server (Label).
func (sc *ServerConn) resolved() (name, user string) {
	host, port, user := sc.Opts.Host, sc.Opts.Port, sc.Opts.User
	if sc.Server != nil {
		if p := sc.Server.Pool(); p != nil {
			cc := p.Config().ConnConfig
			host, port, user = cc.Host, int(cc.Port), cc.User
		}
	}
	if host == "" {
		host = sc.Opts.DisplayName()
	}
	name = host
	if port != 0 && port != config.DefaultPort {
		name += ":" + strconv.Itoa(port)
	}
	return name, user
}

// User is the role the connection logged in as: what libpq's chain resolved
// (the service's user, PGUSER, the OS user) when the field is empty. ""
// for a nil Server, which falls back to nothing resolved.
func (sc *ServerConn) User() string {
	if sc.Server != nil {
		if p := sc.Server.Pool(); p != nil {
			return p.Config().ConnConfig.User
		}
	}
	return sc.Opts.User
}
