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
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/gssapi"
	"github.com/radix29/pgms/internal/config"
)

// A server whose pg_hba.conf says gss is signed in to with the user's Kerberos
// ticket, whatever the connection's password: the server chooses the method.
func init() { gssapi.Register() }

// connectTimeout bounds one connection attempt per host (dial, TLS, login),
// as connect_timeout. pgmo's version read after it is bounded by Connect's
// ctx alone.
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
	// RoleCLI is a command-line call's connection (internal/cli): one per
	// process, so agents' sessions are told apart from the TUI's in
	// pg_stat_activity.
	RoleCLI
	// RoleCLIRead is RoleCLI for a call held at reading: its sessions start
	// read-only (readOnly).
	RoleCLIRead
)

// ApplicationName returns the application_name a connection in role r
// reports.
func (r Role) ApplicationName() string {
	switch r {
	case RoleQuery:
		return "pgMS - Query"
	case RoleActivityMonitor:
		return "pgMS - Activity Monitor"
	case RoleCLI, RoleCLIRead:
		return "pgMS - CLI"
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
	// systemID is the cluster's system identifier, 0 until read
	// (ProbeSystemID).
	systemID atomic.Uint64
	// iam makes an IAM connection's tokens (iam.go); nil for any other.
	iam       iamTokens
	entra     *entraOwner
	entraPool *pgxpool.Config
	entraRoot bool
	// tunnel is an SSH connection's reference on its shared SSH session,
	// ended once by Close.
	tunnel     *sshTunnel
	tunnelOnce sync.Once

	// closed is atomic: Close runs on the UI goroutine while loaders ask
	// IsOpen from theirs. Not derived from Server.Context(), so a bare
	// &ServerConn{} (tests) reads open.
	closed atomic.Bool
}

// Connect opens a connection for role. Cancelling ctx aborts the attempt in
// flight; connectTimeout applies per host. ctx covers only the attempt:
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
	return dial(ctx, opts, co, role, nil)
}

// Redial is Connect for a connection dialled without the user asking, in place
// of lost, which is closed: an SSH password the bastion refused since, for this
// connection or another through it, is not sent again.
func Redial(ctx context.Context, lost *ServerConn, opts config.Connection, role Role) (*ServerConn, error) {
	co, err := ToOptions(opts, role)
	if err != nil {
		return nil, err
	}
	return dial(ctx, opts, co, role, lost.tunnel)
}

// dial is Connect once opts have become co; lost is Redial's old tunnel, nil
// for a connect the user asked for.
func dial(ctx context.Context, opts config.Connection, co pgmo.ConnectionOptions, role Role, lost *sshTunnel) (*ServerConn, error) {
	if opts.UsesSSH() {
		return dialSSH(ctx, opts, co, role, lost)
	}
	iam := newIAMTokens(opts)
	srv, err := pgmo.Connect(ctx, co, pgmo.WithPoolConfig(iam.configure))
	if err != nil {
		return nil, err
	}
	sc := newServerConn(ctx, opts, srv, role)
	sc.iam = iam
	return sc, nil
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
	if !opts.AuthMethod.Ordinary() {
		return pgmo.ConnectionOptions{}, errors.New("manual server Connect is required for Entra; ordinary connection options are unavailable")
	}
	params, err := ParseExtraProperties(opts.ExtraProperties)
	if err != nil {
		return pgmo.ConnectionOptions{}, err
	}
	co := pgmo.ConnectionOptions{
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
	}
	if opts.AuthMethod.IsIAM() {
		if err := iamOptions(&co); err != nil {
			return pgmo.ConnectionOptions{}, err
		}
	}
	if role == RoleCLIRead {
		readOnly(&co)
	}
	return co, nil
}

// readOnly makes every session of co start with default_transaction_read_only
// on, over a Custom Properties entry of that name. It is a startup parameter,
// not a SET, so RESET ALL and DISCARD ALL return to it, and it wins over the
// server's, the database's and the role's own setting.
//
// target_session_attrs' read-write and read-only test that very setting, so
// one would refuse every server and the other accept any: they become primary
// and standby, which test recovery instead.
func readOnly(co *pgmo.ConnectionOptions) {
	const setting = "default_transaction_read_only"
	params := map[string]string{setting: "on"}
	for k, v := range co.Params {
		if !strings.EqualFold(k, setting) {
			params[k] = v
		}
	}
	co.Params = params
	cs, err := co.ConnectionString(false)
	if err != nil {
		return // the dial says why
	}
	cfg, err := pgconn.ParseConfig(cs) // resolves the service file and PGTARGETSESSIONATTRS
	if err != nil || cfg.ValidateConnect == nil {
		return
	}
	switch reflect.ValueOf(cfg.ValidateConnect).Pointer() {
	case reflect.ValueOf(pgconn.ValidateConnectTargetSessionAttrsReadWrite).Pointer():
		co.TargetSessionAttrs = pgmo.TargetSessionPrimary
	case reflect.ValueOf(pgconn.ValidateConnectTargetSessionAttrsReadOnly).Pointer():
		co.TargetSessionAttrs = pgmo.TargetSessionStandby
	}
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
	if opts.Password != "" || opts.AuthMethod != config.AuthPassword {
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
	if sc == nil {
		return
	}
	sc.closed.Store(true)
	if sc.entraRoot {
		sc.InvalidateEntra()
	}
	if sc.Server != nil {
		sc.Server.Close()
	}
	if sc.tunnel != nil {
		sc.tunnelOnce.Do(sc.tunnel.release)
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
// not shown. An SSH connection's bastion follows the address ("db1 via
// bastion (…)"), ahead of what a narrow tree cuts. A nil Server falls back to
// the fields and leaves the version out.
func (sc *ServerConn) Label() string {
	name, user := sc.Address(), sc.User()
	if sc.Opts.UsesSSH() {
		name += " via " + sc.Opts.SSH.Address()
	}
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
	host, port := sc.Endpoint()
	if host == "" {
		host = sc.Opts.DisplayName()
	}
	return config.HostPort(host, port)
}

// ShortAddress is Address for a heading with no saved profile to name it:
// an Azure Database for PostgreSQL or Fabric HorizonDB host is cut to its
// first label ("orders" for orders.postgres.database.azure.com), the port
// kept; any other host — an IP literal, an on-premises name — is Address
// unchanged. gossms ff18f68's short Azure/Fabric name.
func (sc *ServerConn) ShortAddress() string {
	host, port := sc.Endpoint()
	lower := strings.ToLower(host)
	if !strings.HasSuffix(lower, azureHostSuffix) && !strings.HasSuffix(lower, fabricHostSuffix) {
		return sc.Address()
	}
	short, _, _ := strings.Cut(host, ".")
	return config.HostPort(short, port)
}

// ClusterKey keys the cluster the connection reached: config.InstanceKey of
// its Endpoint, so two connections to one address share it whatever their
// fields said; through an SSH tunnel, plus the route, as the same address
// behind two bastions is two clusters.
func (sc *ServerConn) ClusterKey() string {
	key := config.InstanceKey(sc.Endpoint())
	if sc.Opts.UsesSSH() {
		key += " via " + sc.Opts.SSH.RouteKey()
	}
	return key
}

// Cluster is what the backup history finds the cluster's backups by: its
// address, and its system identifier once ProbeSystemID has read it.
func (sc *ServerConn) Cluster() config.Cluster {
	c := config.Cluster{Key: sc.ClusterKey()}
	if id := sc.systemID.Load(); id != 0 {
		c.SystemID = strconv.FormatUint(id, 10)
	}
	return c
}

// ProbeSystemID reads the cluster's system identifier for Cluster, once, best
// effort: a role may be refused it, and the address then stands alone.
// ProbeCapabilities calls it; a connection of another role does so itself.
func (sc *ServerConn) ProbeSystemID(ctx context.Context) {
	if sc.systemID.Load() != 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, capabilityProbeTimeout)
	defer cancel()
	if id, err := sc.Server.SystemIdentifier(ctx); err == nil {
		sc.systemID.Store(id)
	}
}

// Endpoint is the host and port the connection is on, a service's or the
// environment's included; of several hosts, the one that answered. A nil
// Server falls back to the fields: host "" when they name none, port
// DefaultPort when it is blank.
func (sc *ServerConn) Endpoint() (host string, port int) {
	if sc.Server != nil {
		if ep := sc.Server.Endpoint(); ep != (pgmo.Endpoint{}) {
			return ep.Host, ep.Port
		}
	}
	host, port = sc.Opts.Host, sc.Opts.Port
	if port == 0 {
		port = config.DefaultPort
	}
	return host, port
}

// Options is ToOptions of the connection's own fields for something else
// that must reach the same server — pg_dump, another connection: pinned to
// the Endpoint, since of several hosts another could answer this time. An
// SSH connection has none (ErrToolsDirectOnly).
func (sc *ServerConn) Options(role Role) (pgmo.ConnectionOptions, error) {
	if sc.Opts.UsesSSH() {
		return pgmo.ConnectionOptions{}, ErrToolsDirectOnly
	}
	return sc.pinnedOptions(sc.Opts, role)
}

// ToolOptions is Options with what the sign-in needs, for a client tool about to
// run: an IAM connection's holds a token made now, which may ask the cloud, so
// not on the UI goroutine. A token is good for the tool's own connections, made
// as it starts.
func (sc *ServerConn) ToolOptions(ctx context.Context, role Role) (pgmo.ConnectionOptions, error) {
	co, err := sc.Options(role)
	if err != nil || sc.iam == nil {
		return co, err
	}
	host, port := sc.Endpoint()
	co.Password, err = sc.iam.token(ctx, iamTarget{host: host, port: port, user: sc.User()})
	return co, err
}

// pinnedOptions is ToOptions, pinned to sc's Endpoint while sc is open. A
// closed sc pins nothing: Reconnect resolves the hosts again.
func (sc *ServerConn) pinnedOptions(opts config.Connection, role Role) (pgmo.ConnectionOptions, error) {
	co, err := ToOptions(opts, role)
	if err != nil || sc.Server == nil || !sc.IsOpen() {
		return co, err
	}
	ep := sc.Server.Endpoint()
	if ep == (pgmo.Endpoint{}) {
		return co, nil
	}
	return co.PinnedTo(ep)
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
