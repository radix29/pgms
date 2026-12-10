// Package dump runs PostgreSQL's client tools — pg_dump today, pg_restore
// and pg_dumpall with P13 — for pgMS (D12): pgmo stays a pure SQL library,
// so what shells out lives here. Headless: the standard library and pgmo's
// connection options only.
//
// A tool is found on PATH and its version read before every run: pg_dump
// refuses a server of a newer major version than its own, and saying so
// before it starts names the fix (install a newer client) rather than
// relaying its error.
//
// The connection goes on the command line as keyword/value text without
// the password, which goes in a password file of the run's own (PGPASSFILE,
// mode 0600, removed after), so no other user of the machine reads it from
// the process list or the process environment.
package dump

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"github.com/radix29/pgmo"
)

// Client is one client tool found and its version.
type Client struct {
	// Path is the executable's absolute path.
	Path string
	// Major and Minor are its version, 18 and 7 for 18.7; Minor is 0 for a
	// development build ("19devel", "19beta1").
	Major, Minor int
	// Version is the version as the tool prints it ("18.7 (Ubuntu
	// 18.7-0ubuntu0.26.04.1)"), for a message.
	Version string
}

// String is "pg_dump 18.7" for a message.
func (c *Client) String() string {
	if f := strings.Fields(c.Version); len(f) > 0 {
		return "pg_dump " + f[0]
	}
	return fmt.Sprintf("pg_dump %d", c.Major)
}

// ErrNotFound is FindPgDump's error when no pg_dump is on PATH.
var ErrNotFound = errors.New("pg_dump was not found on PATH")

// FindPgDump locates pg_dump on PATH and reads its version (`pg_dump
// --version`). A configured path is P13.1's.
func FindPgDump(ctx context.Context) (*Client, error) {
	path, err := exec.LookPath("pg_dump")
	if err != nil {
		return nil, ErrNotFound
	}
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return nil, fmt.Errorf("%s --version: %w", path, err)
	}
	c, err := parseVersion(string(out))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	c.Path = path
	return c, nil
}

// versionLine matches what --version prints: "pg_dump (PostgreSQL) 18.7
// (Ubuntu 18.7-0ubuntu0.26.04.1)", "pg_dump (PostgreSQL) 19devel".
var versionLine = regexp.MustCompile(`\(PostgreSQL\) ((\d+)(?:\.(\d+))?\S*.*)`)

// parseVersion reads a --version line.
func parseVersion(s string) (*Client, error) {
	m := versionLine.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return nil, fmt.Errorf("unrecognised version %q", strings.TrimSpace(s))
	}
	c := &Client{Version: strings.TrimSpace(m[1])}
	c.Major, _ = strconv.Atoi(m[2])
	if m[3] != "" {
		c.Minor, _ = strconv.Atoi(m[3])
	}
	return c, nil
}

// CheckServer refuses a server whose major version is newer than the
// client's, which pg_dump cannot dump ("server version mismatch").
func (c *Client) CheckServer(server pgmo.ServerVersion) error {
	if sm := int(server) / 10000; sm > c.Major {
		return fmt.Errorf("%s cannot dump a PostgreSQL %d server: install pg_dump %d or later", c, sm, sm)
	}
	return nil
}

// SchemaOptions are what SchemaOnly passes pg_dump.
type SchemaOptions struct {
	// NoPrivileges leaves out GRANT and REVOKE (--no-privileges).
	NoPrivileges bool
}

// SchemaOnly runs `pg_dump --schema-only` on dbName of the cluster co
// connects to and returns its script, UTF-8 whatever the database's
// encoding. co is the connection's own options (db.ToOptions): its database
// is replaced by dbName, its runtime parameters (Custom Properties) left
// out — pg_dump sets the session it needs — and its password, if any,
// passed in a password file of its own (one with none reads ~/.pgpass, as
// pgMS's own connection did). server is the connected server's version,
// checked against the client first. Cancelling ctx kills pg_dump.
func (c *Client) SchemaOnly(ctx context.Context, co pgmo.ConnectionOptions, server pgmo.ServerVersion,
	dbName string, o SchemaOptions) (string, error) {
	if err := c.CheckServer(server); err != nil {
		return "", err
	}
	password := co.Password
	args, err := schemaOnlyArgs(co, dbName, o)
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, c.Path, args...)
	cmd.Env = os.Environ()
	if password != "" {
		passfile, err := writePassFile(password)
		if err != nil {
			return "", err
		}
		defer os.Remove(passfile)
		cmd.Env = append(cmd.Env, "PGPASSFILE="+passfile)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", fmt.Errorf("%s: %s", c, msg)
		}
		return "", fmt.Errorf("%s: %w", c, err)
	}
	return stdout.String(), nil
}

// appName is the application_name pg_dump's session reports.
const appName = "pgMS - pg_dump"

// schemaOnlyArgs is SchemaOnly's arguments: never the password.
func schemaOnlyArgs(co pgmo.ConnectionOptions, dbName string, o SchemaOptions) ([]string, error) {
	co.Password, co.Database, co.Params, co.ApplicationName = "", dbName, nil, appName
	conn, err := co.ConnectionString(false)
	if err != nil {
		return nil, err
	}
	args := []string{"--schema-only", "--encoding=UTF8", "--dbname=" + conn}
	if o.NoPrivileges {
		args = append(args, "--no-privileges")
	}
	return args, nil
}

// writePassFile writes a password file matching every host, port, database
// and user with password, readable by its owner alone (os.CreateTemp's
// 0600), and returns its path; the caller removes it.
func writePassFile(password string) (string, error) {
	f, err := os.CreateTemp("", "pgms-*.pgpass")
	if err != nil {
		return "", fmt.Errorf("password file: %w", err)
	}
	_, werr := f.WriteString(passFileLine(password))
	cerr := f.Close()
	if err := errors.Join(werr, cerr); err != nil {
		os.Remove(f.Name())
		return "", fmt.Errorf("password file: %w", err)
	}
	return f.Name(), nil
}

// passFileLine is the password file's one line: every field a wildcard but
// the password, whose ':' and '\' are escaped as libpq reads them.
func passFileLine(password string) string {
	esc := strings.NewReplacer(`\`, `\\`, ":", `\:`).Replace(password)
	return "*:*:*:*:" + esc + "\n"
}

// restrictLine is one of the psql meta-commands pg_dump 17.6 and later
// writes around a dump (\restrict KEY, \unrestrict KEY).
var restrictLine = regexp.MustCompile(`(?m)^\\(?:un)?restrict [^\n]*\n?`)

// StripRestrict removes pg_dump's \restrict and \unrestrict lines: psql
// meta-commands guarding a replay through psql, which a query window would
// send to the server as SQL and fail on. A file keeps them, for psql.
func StripRestrict(script string) string {
	return restrictLine.ReplaceAllString(script, "")
}
