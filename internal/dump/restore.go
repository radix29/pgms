package dump

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/radix29/pgmo"
)

// restore.go is the Restore dialog's run (P13.4): an archive read with
// `pg_restore --list`, and pg_restore of one into a database, its --verbose
// lines handed on as they come.

// ArchivePath is path as pg_restore reads it: a directory-format dump's
// toc.dat stands for its folder (the file dialog picks files, and the folder
// is what pg_restore takes).
func ArchivePath(path string) string {
	path = strings.TrimSpace(path)
	if filepath.Base(path) == "toc.dat" {
		return filepath.Dir(path)
	}
	return path
}

// ErrPlainScript is DetectFormat's error for a plain SQL dump, which
// pg_restore cannot read: psql replays it, or a query window.
var ErrPlainScript = errors.New("a plain SQL script")

// DetectFormat tells an archive's format from its first bytes, as pg_restore
// does, without running anything: a folder holding toc.dat is the directory
// format, "PGDMP" opens a custom archive, and a tar archive has "ustar" at
// byte 257. A plain SQL script is ErrPlainScript.
func DetectFormat(path string) (Format, error) {
	path = ArchivePath(path)
	if path == "" {
		return 0, errors.New("a backup file is required")
	}
	st, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	if st.IsDir() {
		if _, err := os.Stat(filepath.Join(path, "toc.dat")); err != nil {
			return 0, fmt.Errorf("the folder %s holds no directory-format dump (no toc.dat)", path)
		}
		return FormatDirectory, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	head := make([]byte, 512)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return 0, err
	}
	head = head[:n]
	switch {
	case bytes.HasPrefix(head, []byte("PGDMP")):
		return FormatCustom, nil
	case len(head) >= 262 && string(head[257:262]) == "ustar":
		return FormatTar, nil
	case looksLikeText(head):
		return FormatPlain, fmt.Errorf("%s is %w: pg_restore reads archives only — run it with psql, "+
			"or open it in a query window", path, ErrPlainScript)
	}
	return 0, fmt.Errorf("%s is not a pg_dump archive (custom, directory or tar)", path)
}

// looksLikeText reports whether head reads as text: no NUL and nothing but
// tabs and line ends below a space.
func looksLikeText(head []byte) bool {
	if len(head) == 0 {
		return false
	}
	for _, b := range head {
		if b < ' ' && b != '\t' && b != '\n' && b != '\r' {
			return false
		}
	}
	return true
}

// Archive is what `pg_restore --list` reads of an archive.
type Archive struct {
	// Path is the archive as pg_restore reads it (ArchivePath).
	Path   string
	Format Format
	// Database is the database it was dumped from, the one --create
	// creates.
	Database string
	// Created is when it was written, as pg_restore prints it
	// ("2026-12-13 21:51:47 CET").
	Created string
	// Compression is its compression ("gzip", "none", "zstd").
	Compression string
	// ServerVersion is the server's version it was dumped from, and
	// ServerMajor that version's major; DumpedBy is pg_dump's version.
	ServerVersion string
	ServerMajor   int
	DumpedBy      string
	// Entries are its table of contents, in restore order.
	Entries []TOCEntry
}

// TOCEntry is one item of an archive's table of contents.
type TOCEntry struct {
	ID int
	// Kind is the entry's type as pg_dump names it: "TABLE", "TABLE DATA",
	// "FK CONSTRAINT".
	Kind string
	// Rest is what the line names after the type: schema ("-" for none),
	// name and owner, space-separated as pg_restore lists them (a name may
	// itself hold spaces, so they are not split).
	Rest string
}

// KindCount is how many of an archive's entries are of one kind.
type KindCount struct {
	Kind  string
	Count int
}

// Kinds counts the entries by kind, the most numerous first, then by name.
func (a *Archive) Kinds() []KindCount {
	n := map[string]int{}
	for _, e := range a.Entries {
		n[e.Kind]++
	}
	out := make([]KindCount, 0, len(n))
	for k, c := range n {
		out = append(out, KindCount{k, c})
	}
	slices.SortFunc(out, func(a, b KindCount) int {
		return cmp.Or(b.Count-a.Count, strings.Compare(a.Kind, b.Kind))
	})
	return out
}

// List reads the archive at path with `pg_restore --list`. Nothing connects:
// the archive is read where it lies, on this machine.
func (c *Client) List(ctx context.Context, path string) (*Archive, error) {
	cl := *c
	cl.Tool = PgRestore
	path = ArchivePath(path)
	if _, err := DetectFormat(path); err != nil {
		return nil, err
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, cl.Path, "--list", path)
	cmd.Env = messagesInC(os.Environ())
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var warnings []string
		if msg := readVerbose(&stderr, PgRestore, nil, &warnings).failure(); msg != "" {
			return nil, fmt.Errorf("%s: %s", &cl, msg)
		}
		return nil, fmt.Errorf("%s: %w", &cl, err)
	}
	a, err := parseList(stdout.String())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", &cl, err)
	}
	a.Path = path
	return a, nil
}

// parseList reads `pg_restore --list` output: the header's ";     key: value"
// lines, then one line per entry, "ID; TABLEOID OID KIND REST".
func parseList(out string) (*Archive, error) {
	a := &Archive{}
	format := ""
	for line := range strings.Lines(out) {
		line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if h, ok := strings.CutPrefix(line, ";"); ok {
			h = strings.TrimSpace(h)
			if t, ok := strings.CutPrefix(h, "Archive created at "); ok {
				a.Created = t
				continue
			}
			key, val, ok := strings.Cut(h, ": ")
			if !ok {
				continue
			}
			val = strings.TrimSpace(val)
			switch key {
			case "dbname":
				a.Database = val
			case "Compression":
				a.Compression = val
			case "Format":
				format = val
			case "Dumped from database version":
				a.ServerVersion = val
				if v, err := parseVersion("(PostgreSQL) " + val); err == nil {
					a.ServerMajor = v.Major
				}
			case "Dumped by pg_dump version":
				a.DumpedBy = val
			}
			continue
		}
		if e, ok := parseTOCLine(line); ok {
			a.Entries = append(a.Entries, e)
		}
	}
	switch format {
	case "CUSTOM":
		a.Format = FormatCustom
	case "DIRECTORY":
		a.Format = FormatDirectory
	case "TAR":
		a.Format = FormatTar
	default:
		return nil, fmt.Errorf("unrecognised archive listing (format %q)", format)
	}
	return a, nil
}

// multiWordKinds are the entry kinds of more than one word, the longest
// first so "MATERIALIZED VIEW DATA" is not read as "MATERIALIZED VIEW":
// pg_restore separates the kind from the rest with a space alone.
var multiWordKinds = func() []string {
	k := []string{
		"ACCESS METHOD", "BLOB METADATA", "CHECK CONSTRAINT", "DATABASE PROPERTIES",
		"DEFAULT ACL", "EVENT TRIGGER", "FK CONSTRAINT", "FOREIGN DATA WRAPPER", "FOREIGN SERVER",
		"FOREIGN TABLE", "INDEX ATTACH", "LARGE OBJECT", "LARGE OBJECTS", "MATERIALIZED VIEW",
		"MATERIALIZED VIEW DATA", "OPERATOR CLASS", "OPERATOR FAMILY", "PROCEDURAL LANGUAGE",
		"PUBLICATION TABLE", "PUBLICATION TABLES IN SCHEMA", "ROW SECURITY", "SEQUENCE OWNED BY",
		"SEQUENCE SET", "SHELL TYPE", "STATISTICS DATA", "SUBSCRIPTION TABLE", "TABLE ATTACH",
		"TABLE DATA", "TEXT SEARCH CONFIGURATION", "TEXT SEARCH DICTIONARY", "TEXT SEARCH PARSER",
		"TEXT SEARCH TEMPLATE", "USER MAPPING",
	}
	slices.SortFunc(k, func(a, b string) int { return len(b) - len(a) })
	return k
}()

// parseTOCLine reads one entry line, "3738; 0 0 COMMENT - EXTENSION pg_cron "
// — ok false for anything else (a comment, a blank line).
func parseTOCLine(line string) (TOCEntry, bool) {
	idText, rest, ok := strings.Cut(line, "; ")
	if !ok {
		return TOCEntry{}, false
	}
	id, err := strconv.Atoi(strings.TrimSpace(idText))
	if err != nil {
		return TOCEntry{}, false
	}
	// The catalog ids: table oid, object oid.
	f := strings.SplitN(rest, " ", 3)
	if len(f) < 3 {
		return TOCEntry{}, false
	}
	body := f[2]
	e := TOCEntry{ID: id}
	for _, k := range multiWordKinds {
		if body == k || strings.HasPrefix(body, k+" ") {
			e.Kind, e.Rest = k, strings.TrimSpace(body[len(k):])
			return e, true
		}
	}
	e.Kind, e.Rest, _ = strings.Cut(body, " ")
	e.Rest = strings.TrimSpace(e.Rest)
	return e, true
}

// RestoreOptions are what Restore passes pg_restore.
type RestoreOptions struct {
	// Path is the archive: a custom or tar file, or a directory-format
	// folder (ArchivePath reads its toc.dat as the folder).
	Path string
	// Create is --create: pg_restore creates the archive's own database,
	// named and set up as dumped, and restores into it; the database Restore
	// is given is only where it connects first.
	Create bool
	// Clean drops each object before creating it (--clean): with Create,
	// the database itself. IfExists drops with IF EXISTS (--if-exists), so
	// an object the target lacks is no error; it needs Clean.
	Clean, IfExists bool
	// SingleTransaction restores in one transaction (--single-transaction),
	// all or nothing; neither Create nor Jobs takes it.
	SingleTransaction bool
	// Jobs is the number of entries restored at once (--jobs), custom and
	// directory formats only; 0 and 1 are one.
	Jobs int
	// NoOwner leaves out ownership (--no-owner): the objects belong to the
	// connected role. NoPrivileges leaves out GRANT and REVOKE
	// (--no-privileges).
	NoOwner, NoPrivileges bool
	// Contents is what of the archive is restored; one that NeedsTables
	// restores into a database that has them.
	Contents Contents
	// NoComments leaves out COMMENT ON (--no-comments), NoTablespaces the
	// tablespaces, everything going to the database's default one
	// (--no-tablespaces).
	NoComments, NoTablespaces bool
	// DisableTriggers disables the tables' triggers while their data loads
	// (--disable-triggers), foreign keys' included: ContentsData only, which
	// alone loads into tables that have them. It needs a superuser.
	DisableTriggers bool
	// Role is the role restored as (--role: SET ROLE once connected), its
	// exact name; "" is the connected one.
	Role string
	// Progress, when set, receives each --verbose line without its
	// "pg_restore: " prefix, on the run's own goroutine.
	Progress func(line string)
}

// RestoreResult is what a finished Restore reports.
type RestoreResult struct {
	// Warnings are pg_restore's warning lines, without "pg_restore:
	// warning: ".
	Warnings []string
}

// restoreArgs is Restore's pg_restore arguments but the connection, or why
// the options do not go together — pg_restore's own refusals, said before
// it runs.
func restoreArgs(o RestoreOptions) ([]string, error) {
	path := ArchivePath(o.Path)
	switch {
	case path == "":
		return nil, errors.New("a backup file is required")
	case o.IfExists && !o.Clean:
		return nil, errors.New("--if-exists needs --clean")
	case o.SingleTransaction && o.Create:
		return nil, errors.New("a single transaction cannot create the database (--create)")
	case o.SingleTransaction && o.Jobs > 1:
		return nil, errors.New("a single transaction cannot run parallel jobs")
	case o.Clean && o.Contents == ContentsData:
		return nil, errCleanDataOnly
	case o.Create && o.Contents.NeedsTables():
		return nil, errors.New("--create makes an empty database, without the tables these contents need")
	case o.DisableTriggers && o.Contents != ContentsData:
		return nil, errors.New("--disable-triggers is for a data-only restore")
	}
	contents, err := o.Contents.args()
	if err != nil {
		return nil, err
	}
	args := appendFlags(nil, []flagArg{
		{o.Create, "--create"}, {o.Clean, "--clean"}, {o.IfExists, "--if-exists"},
		{o.SingleTransaction, "--single-transaction"},
	})
	args = appendFlags(append(args, contents...), []flagArg{
		{o.DisableTriggers, "--disable-triggers"},
		{o.NoOwner, "--no-owner"}, {o.NoPrivileges, "--no-privileges"},
		{o.NoComments, "--no-comments"}, {o.NoTablespaces, "--no-tablespaces"},
		{o.Role != "", "--role=" + o.Role},
	})
	if o.Jobs > 1 {
		args = append(args, "--jobs="+strconv.Itoa(o.Jobs))
	}
	return append(args, "--verbose", path), nil
}

// Check is why o cannot be run, whatever the archive and the server; nil when
// it can.
func (o RestoreOptions) Check() error {
	_, err := restoreArgs(o)
	return err
}

// SingleTransactionError is why this pg_restore cannot restore into a
// server of version server in one transaction, nil when it can: pg_restore
// 17 and later opens its session with SET transaction_timeout = 0, which a
// server before 17 refuses — an error a single transaction stops at, before
// anything is restored (benignError, which a restore otherwise goes past).
func (c *Client) SingleTransactionError(server pgmo.ServerVersion) error {
	if c.Major >= 17 && server < 170000 {
		return fmt.Errorf("%s cannot restore into a PostgreSQL %d server in a single transaction: its "+
			"SET transaction_timeout fails there (use pg_restore %d for one)", c, int(server)/10000, int(server)/10000)
	}
	return nil
}

// RestoreCommandLine is the pg_restore command Restore runs for o into
// dbName (with Create, the database it connects to first), for the user to
// read: the connection without its password.
func (c *Client) RestoreCommandLine(co pgmo.ConnectionOptions, dbName string, o RestoreOptions) (string, error) {
	cl := *c
	cl.Tool = PgRestore
	args, err := restoreArgs(o)
	if err != nil {
		return "", err
	}
	return cl.commandLine(co, dbName, args)
}

// RestoreStep reports whether a --verbose line of pg_restore's is one entry
// restored — created, its data loaded, a sequence set — what a progress
// count over the archive's entries counts. Not "executing SELECT
// pg_catalog.set_config(…)": every connection's setup, once per job.
// Approximate: a few entries (an ACL, the encoding) print no such line.
func RestoreStep(line string) bool {
	return strings.HasPrefix(line, "creating ") || strings.HasPrefix(line, "processing data for table ") ||
		strings.HasPrefix(line, "executing SEQUENCE SET ")
}

// Restore runs pg_restore of o.Path into dbName of the cluster co connects
// to — with o.Create, dbName is where it connects first, and the archive's
// own database is created (Script's connection handling, version recheck
// and cancellation). Cancelling stops pg_restore wherever it is: what it
// restored stays, unless o.SingleTransaction rolls it back.
//
// pg_restore goes on past a failed statement; it then exits with an error
// counting them ("errors ignored on restore: 3"), which Restore returns with
// the first one — unless all were benignError's, which a success lists as
// a warning.
func (c *Client) Restore(ctx context.Context, co pgmo.ConnectionOptions, server pgmo.ServerVersion,
	dbName string, o RestoreOptions) (*RestoreResult, error) {
	cur := *c
	c = &cur
	c.Tool = PgRestore
	if err := c.Recheck(ctx, server); err != nil {
		return nil, err
	}
	args, err := restoreArgs(o)
	if err != nil {
		return nil, err
	}
	if o.SingleTransaction {
		if err := c.SingleTransactionError(server); err != nil {
			return nil, err
		}
	}
	format, err := DetectFormat(o.Path)
	if err != nil {
		return nil, err
	}
	if o.Jobs > 1 && format == FormatTar {
		return nil, errors.New("parallel jobs need the custom or directory format; this is a tar archive")
	}
	co.Database = dbName
	cmd, files, err := c.command(ctx, co, args)
	if err != nil {
		return nil, err
	}
	defer files.remove()
	res := &RestoreResult{}
	msgs, err := c.runVerbose(cmd, files, o.Progress, &res.Warnings)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 && msgs.onlyBenign() {
			// Its closing "errors ignored" warning counted only benign ones.
			res.Warnings = append(slices.DeleteFunc(res.Warnings, func(w string) bool {
				return strings.HasPrefix(w, ignoredPrefix)
			}), "this server predates transaction_timeout (PostgreSQL 17), which pg_restore sets: ignored")
			return res, nil
		}
		if msg := msgs.failure(); msg != "" {
			return nil, fmt.Errorf("%s: %s", c, msg)
		}
		return nil, fmt.Errorf("%s: %w", c, err)
	}
	return res, nil
}
