package cmd

import (
	"context"
	"log"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/cli/spec"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/dump"
)

// maint backup-globals: pg_dumpall's globals, as the TUI's Back Up Globals
// runs it. gossms has no counterpart: SQL Server's logins are in master, a
// database like any other.

const optNoRolePasswords = "no-role-passwords"

// globalsContents are --contents' values; history is the TUI's wording.
var globalsContents = []struct {
	name, history string
	g             dump.Globals
}{
	{"all", "roles and tablespaces", dump.GlobalsAll},
	{"roles", "roles only", dump.GlobalsRoles},
	{"tablespaces", "tablespaces only", dump.GlobalsTablespaces},
}

func globalsCommand(d Deps) *spec.Command {
	return &spec.Command{
		Path:    []string{"maint", "backup-globals"},
		Summary: "Back up the cluster's roles and tablespaces with pg_dumpall to an SQL script on this machine",
		Description: "pg_dumpall --globals-only: the roles, their memberships and settings, the tablespaces and the " +
			"privileges on parameters, which maint backup leaves out and a restore into a new cluster needs first. " +
			"Written on the machine pgms runs on, through a staging file. Without --to the file is " +
			"<server>_globals_<yyyymmdd_hhmmss>.sql in the current directory; an existing file is refused (exit 2). The " +
			"script holds the roles' password hashes, which only a superuser can read: another role adds " +
			"--no-role-passwords (without: exit 9). Run it with psql -f. Needs --allow admin, and pg_dumpall of the " +
			"server's major version or newer (exit 11). --dry-run prints the command. The backup is added to the backup " +
			"history (maint backup-history --all, kind globals).",
		Options: append(append(ConnectOptions(), writeOptions()...),
			spec.Option{Name: optTo, Type: spec.TypeString, Help: "File to write"},
			spec.Option{Name: optContents, Type: spec.TypeEnum, Enum: []string{"all", "roles", "tablespaces"}, Default: "all",
				Help: "Roles and tablespaces, or one of them"},
			spec.Option{Name: optNoRolePasswords, Type: spec.TypeBool, Help: "Leave the password hashes out"},
			spec.Option{Name: optNoPrivileges, Type: spec.TypeBool, Help: "Leave GRANT and REVOKE out (tablespaces, parameters)"},
			spec.Option{Name: optNoComments, Type: spec.TypeBool, Help: "Leave COMMENT ON out (roles, tablespaces)"},
		),
		Class: spec.ClassAdmin,
		Run:   d.maintBackupGlobals,
		Examples: []string{
			"pgms maint backup-globals -p dev --allow admin --dry-run",
			"pgms maint backup-globals --to globals.sql --no-role-passwords -p dev --allow admin",
		},
	}
}

func (d Deps) maintBackupGlobals(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	o := dump.GlobalsOptions{NoRolePasswords: inv.Values[optNoRolePasswords].(bool), NoPrivileges: inv.Values[optNoPrivileges].(bool),
		NoComments: inv.Values[optNoComments].(bool)}
	contents, history := inv.Values[optContents].(string), ""
	for _, c := range globalsContents {
		if c.name == contents {
			o.Globals, history = c.g, c.history
		}
	}
	if o.NoRolePasswords && o.Globals == dump.GlobalsTablespaces {
		return nil, usageError("--no-role-passwords is not for --contents tablespaces", "Leave it out: a tablespace has no password.")
	}
	if inv.Given[optTo] {
		if o.Path = inv.Values[optTo].(string); strings.TrimSpace(o.Path) == "" {
			return nil, usageError("--to: empty path", "Name the backup file, or leave --to out.")
		}
	}
	res := &output.Result{}
	cfg, profile, err := d.gate(inv, res)
	if err != nil {
		return res, err
	}
	_, sc, err := d.dial(ctx, inv, cfg, profile, false, res)
	if err != nil {
		return res, err
	}
	defer sc.Close()

	now := backupNow()
	if o.Path == "" {
		o.Path = fileNamePart(sc.Address()+"_globals_"+now.Format(backupFileTimeForm)) + dump.FormatPlain.Ext()
	}
	if o.Path, err = filepath.Abs(o.Path); err != nil {
		return res, output.NewError(output.CodeGeneralError, err.Error(), "")
	}
	exists, err := dump.CheckDestination(dump.DumpOptions{Format: dump.FormatPlain, Path: o.Path})
	if err != nil {
		return res, usageError(err.Error(), "")
	}
	if exists {
		return res, usageError(o.Path+" already exists", "Write to another file.")
	}
	co, err := toolConnection(ctx, sc)
	if err != nil {
		return res, err
	}
	client, err := d.findTool(ctx, dump.PgDumpAll)
	if err != nil {
		return res, err
	}
	if err := client.CheckServer(sc.Server.Version()); err != nil {
		return res, output.NewError(output.CodeUnsupported, err.Error(), "")
	}
	command, err := client.GlobalsCommandLine(co, o)
	if err != nil {
		return res, usageError(err.Error(), "")
	}
	res.Fields = []output.Field{
		{Key: "to", Value: o.Path},
		{Key: "contents", Value: contents},
		{Key: "rolePasswords", Value: boolText(!o.NoRolePasswords && o.Globals != dump.GlobalsTablespaces)},
		{Key: "client", Value: client.String()},
		{Key: "dryRun", Value: boolText(dryRun(inv))},
	}
	if dryRun(inv) {
		res.Fields = append(res.Fields, output.Field{Key: "command", Value: command, Verbatim: true})
		return res, nil
	}

	o.Progress = func(step string) { log.Printf("maint backup-globals: %s", step) }
	r, err := d.Tools.Globals(client, ctx, co, sc.Server.Version(), o)
	if err != nil {
		return res, toolError(err)
	}
	res.Warnings = append(res.Warnings, r.Warnings...)
	finished := backupNow()
	sc.ProbeSystemID(ctx)
	cluster := sc.Cluster()
	recordBackup(res, config.BackupRecord{Server: cluster.Key, SystemID: cluster.SystemID, ServerLabel: sc.Address(), User: sc.User(),
		Kind: config.BackupKindGlobals, Format: dump.FormatPlain.String(), Contents: history, Path: o.Path,
		Client: client.String(), Started: now, Finished: finished, Bytes: r.Bytes})
	res.Fields = append(res.Fields, output.Field{Key: "sizeBytes", Value: strconv.FormatInt(r.Bytes, 10)},
		output.Field{Key: "start", Value: now.Format(time.RFC3339)},
		output.Field{Key: "finish", Value: finished.Format(time.RFC3339)})
	return res, nil
}

// recordBackup adds r to the backup history; a failure is a warning, the
// backup being made.
func recordBackup(res *output.Result, r config.BackupRecord) {
	h := config.Backups()
	err := h.Record(r)
	if err == nil {
		err = h.Save()
	}
	if err != nil {
		res.Warnings = append(res.Warnings, "The backup succeeded, but was not added to the backup history: "+err.Error())
	}
}
