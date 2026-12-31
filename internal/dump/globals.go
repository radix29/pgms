package dump

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/radix29/pgmo"
)

// globals.go is Back Up Globals' run (P13.5): pg_dumpall --globals-only,
// the cluster's roles and tablespaces as an SQL script — what a database's
// dump leaves out, and a restore of one into a new cluster needs first.

// Globals is which of the cluster's global objects a globals dump holds.
type Globals int

// The globals, in the order Back Up Globals lists them.
const (
	// GlobalsAll is roles, their memberships and settings, tablespaces and
	// the privileges on configuration parameters (--globals-only).
	GlobalsAll Globals = iota
	// GlobalsRoles is the roles alone (--roles-only).
	GlobalsRoles
	// GlobalsTablespaces is the tablespaces alone (--tablespaces-only).
	GlobalsTablespaces
)

// globalsFlags are the globals' pg_dumpall switches, by Globals.
var globalsFlags = [...]string{"--globals-only", "--roles-only", "--tablespaces-only"}

// GlobalsOptions are what DumpGlobals passes pg_dumpall.
type GlobalsOptions struct {
	// Path is the SQL script written.
	Path    string
	Globals Globals
	// NoRolePasswords leaves the roles' password hashes out
	// (--no-role-passwords): pg_dumpall then reads pg_roles rather than
	// pg_authid, which only a superuser can read.
	NoRolePasswords bool
	// NoPrivileges leaves out GRANT and REVOKE (--no-privileges): the
	// privileges on tablespaces and configuration parameters.
	NoPrivileges bool
	// NoComments leaves out COMMENT ON (--no-comments): the comments on
	// roles and tablespaces.
	NoComments bool
	// Progress, when set, receives what pg_dumpall is dumping ("roles",
	// "tablespaces") each time that changes, read from its --verbose
	// queries, on the run's own goroutine.
	Progress func(step string)
}

// globalsArgs is DumpGlobals' pg_dumpall arguments but the connection, with
// path the file pg_dumpall writes (the staging path, or o.Path for a
// command line shown).
func globalsArgs(o GlobalsOptions, path string) ([]string, error) {
	if strings.TrimSpace(o.Path) == "" {
		return nil, errors.New("a destination is required")
	}
	if o.Globals < GlobalsAll || o.Globals > GlobalsTablespaces {
		return nil, fmt.Errorf("unknown globals %d", o.Globals)
	}
	args := []string{globalsFlags[o.Globals], "--file=" + path}
	if o.NoRolePasswords && o.Globals != GlobalsTablespaces {
		args = append(args, "--no-role-passwords")
	}
	if o.NoPrivileges {
		args = append(args, "--no-privileges")
	}
	if o.NoComments {
		args = append(args, "--no-comments")
	}
	return append(args, "--verbose"), nil
}

// GlobalsCommandLine is the pg_dumpall command DumpGlobals runs for o on
// co, for the user to read (CommandLine's rules).
func (c *Client) GlobalsCommandLine(co pgmo.ConnectionOptions, o GlobalsOptions) (string, error) {
	cl := *c
	cl.Tool = PgDumpAll
	args, err := globalsArgs(o, o.Path)
	if err != nil {
		return "", err
	}
	return cl.commandLine(co, co.Database, args)
}

// globalsSteps name what a pg_dumpall --verbose query reads, by the
// catalog it reads from: the first match wins, so a role membership query,
// which joins pg_authid, is matched before the roles'.
var globalsSteps = []struct{ catalog, step string }{
	{"pg_auth_members", "role memberships"},
	{"pg_db_role_setting", "role settings"},
	{"pg_parameter_acl", "parameter privileges"},
	{"pg_tablespace", "tablespaces"},
	{"pg_authid", "roles"},
	{"pg_roles", "roles"},
}

// globalsStep is what a pg_dumpall --verbose line ("executing SELECT … FROM
// pg_authid …") says it is dumping, "" for a line naming none.
func globalsStep(line string) string {
	q, ok := strings.CutPrefix(line, "executing ")
	if !ok {
		return ""
	}
	for _, s := range globalsSteps {
		if strings.Contains(q, s.catalog) {
			return s.step
		}
	}
	return ""
}

// errAuthidDenied is the server's error to a role that is not a superuser
// reading role passwords.
const errAuthidDenied = "permission denied for table pg_authid"

// DumpGlobals runs pg_dumpall on the cluster co connects to, writing
// o.Path, an SQL script for psql (Dump's staging, version recheck and
// cancellation; the script holds the roles' password hashes, so it is the
// staging file's 0600 that it keeps). A role that cannot read pg_authid is
// told to leave the passwords out.
func (c *Client) DumpGlobals(ctx context.Context, co pgmo.ConnectionOptions, server pgmo.ServerVersion,
	o GlobalsOptions) (*DumpResult, error) {
	cur := *c
	c = &cur
	c.Tool = PgDumpAll
	if err := c.Recheck(ctx, server); err != nil {
		return nil, err
	}
	if _, err := globalsArgs(o, o.Path); err != nil {
		return nil, err
	}
	exists, err := CheckDestination(DumpOptions{Format: FormatPlain, Path: o.Path})
	if err != nil {
		return nil, err
	}
	var progress func(string)
	if o.Progress != nil {
		last := ""
		progress = func(line string) {
			if step := globalsStep(line); step != "" && step != last {
				last = step
				o.Progress(step)
			}
		}
	}
	res, err := c.runStaged(ctx, co, o.Path, false, exists, progress,
		func(stage string) ([]string, error) { return globalsArgs(o, stage) })
	if err != nil && strings.Contains(err.Error(), errAuthidDenied) {
		return nil, fmt.Errorf("%w (only a superuser can read role passwords: back up without them)", err)
	}
	return res, err
}
