package dump

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo"
)

// listing is `pg_restore --list` of a pg18 custom archive, trimmed.
const listing = `;
; Archive created at 2026-12-13 21:51:47 CET
;     dbname: radu
;     TOC Entries: 86
;     Compression: gzip
;     Dump Version: 1.16-0
;     Format: CUSTOM
;     Integer: 4 bytes
;     Offset: 8 bytes
;     Dumped from database version: 18.7 (Ubuntu 18.7-1.pgdg24.04+5)
;     Dumped by pg_dump version: 18.7 (Ubuntu 18.7-0ubuntu0.26.04.1)
;
;
; Selected TOC Entries:
;
1; 3079 16434 EXTENSION - pg_cron 
3738; 0 0 COMMENT - EXTENSION pg_cron 
139; 2615 461912 SCHEMA - dbo radu
410; 1255 462111 PROCEDURE dbo usp_AddMedicalRecord(integer, character varying, text) radu
372; 1259 461954 TABLE dbo Appointments radu
368; 1259 461922 TABLE dbo Doctors radu
3720; 0 461954 TABLE DATA dbo Appointments radu
3721; 0 461922 TABLE DATA dbo Doctors radu
3740; 0 0 SEQUENCE SET dbo Doctors_DoctorID_seq radu
3500; 2606 462050 FK CONSTRAINT dbo Appointments FK_Appointments_Doctors radu
3501; 0 462060 MATERIALIZED VIEW DATA public mv radu
`

func TestParseList(t *testing.T) {
	a, err := parseList(listing)
	if err != nil {
		t.Fatal(err)
	}
	if a.Format != FormatCustom || a.Database != "radu" || a.Compression != "gzip" ||
		a.Created != "2026-12-13 21:51:47 CET" || a.ServerMajor != 18 ||
		!strings.HasPrefix(a.ServerVersion, "18.7 (Ubuntu") || !strings.HasPrefix(a.DumpedBy, "18.7") {
		t.Errorf("header %+v", a)
	}
	if len(a.Entries) != 11 {
		t.Fatalf("%d entries", len(a.Entries))
	}
	for i, want := range []TOCEntry{
		{1, "EXTENSION", "- pg_cron"},
		{3738, "COMMENT", "- EXTENSION pg_cron"},
		{410, "PROCEDURE", "dbo usp_AddMedicalRecord(integer, character varying, text) radu"},
		{3720, "TABLE DATA", "dbo Appointments radu"},
	} {
		idx := []int{0, 1, 3, 6}[i]
		if a.Entries[idx] != want {
			t.Errorf("entry %d: %+v, want %+v", idx, a.Entries[idx], want)
		}
	}
	if e := a.Entries[9]; e.Kind != "FK CONSTRAINT" {
		t.Errorf("FK: %+v", e)
	}
	if e := a.Entries[10]; e.Kind != "MATERIALIZED VIEW DATA" || e.Rest != "public mv radu" {
		t.Errorf("longest kind first: %+v", e)
	}
	k := a.Kinds()
	if k[0] != (KindCount{"TABLE", 2}) || k[1] != (KindCount{"TABLE DATA", 2}) || len(k) != 9 {
		t.Errorf("kinds %v", k)
	}
	// No entry is lost after a long line, nor to Windows line endings.
	long := strings.Repeat("x", 2<<20)
	a, err = parseList(strings.ReplaceAll(listing+"4000; 1259 1 TABLE public "+long+" radu\n4001; 1259 2 TABLE public t radu\n", "\n", "\r\n"))
	if err != nil || len(a.Entries) != 13 || a.Entries[12].Rest != "public t radu" {
		t.Errorf("after a long line: %d entries, %v", len(a.Entries), err)
	}
	if _, err := parseList("pg_restore: nothing\n"); err == nil {
		t.Error("no format: no error")
	}
}

func TestDetectFormat(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	tarHead := make([]byte, 512)
	copy(tarHead[257:], "ustar")
	dumpDir := filepath.Join(dir, "d")
	os.Mkdir(dumpDir, 0o700)
	toc := write("d/toc.dat", []byte("PGDMP..."))
	empty := filepath.Join(dir, "e")
	os.Mkdir(empty, 0o700)
	for _, tc := range []struct {
		path string
		want Format
		err  string
	}{
		{write("a.dump", []byte("PGDMP\x01\x10")), FormatCustom, ""},
		{write("a.tar", tarHead), FormatTar, ""},
		{dumpDir, FormatDirectory, ""},
		{toc, FormatDirectory, ""},
		{write("a.sql", []byte("--\n-- PostgreSQL database dump\n--\n\tSET x = 1;\r\n")), FormatPlain, "plain SQL"},
		{write("a.gz", []byte{0x1f, 0x8b, 8, 0}), 0, "not a pg_dump archive"},
		{empty, 0, "no toc.dat"},
		{" ", 0, "required"},
	} {
		got, err := DetectFormat(tc.path)
		if got != tc.want || (tc.err == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tc.err)) {
			t.Errorf("%s: %v, %v", tc.path, got, err)
		}
		if tc.want == FormatPlain && !errors.Is(err, ErrPlainScript) {
			t.Errorf("plain: %v is not ErrPlainScript", err)
		}
	}
	if _, err := DetectFormat(filepath.Join(dir, "nosuch")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("nosuch: %v, want not-exist", err)
	}
	if ArchivePath(toc) != dumpDir || ArchivePath(" x.dump ") != "x.dump" {
		t.Errorf("ArchivePath %q", ArchivePath(toc))
	}
}

func TestRestoreArgs(t *testing.T) {
	got, err := restoreArgs(RestoreOptions{Path: "/b/d/toc.dat", Create: true, Clean: true, IfExists: true,
		NoOwner: true, NoPrivileges: true, Jobs: 4})
	want := []string{"--create", "--clean", "--if-exists", "--no-owner", "--no-privileges", "--jobs=4",
		"--verbose", filepath.FromSlash("/b/d")}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("args %q, %v", got, err)
	}
	got, _ = restoreArgs(RestoreOptions{Path: "a.dump", SingleTransaction: true, Jobs: 1})
	if !slices.Equal(got, []string{"--single-transaction", "--verbose", "a.dump"}) {
		t.Errorf("args %q", got)
	}
	got, err = restoreArgs(RestoreOptions{Path: "a.dump", Contents: ContentsData, DisableTriggers: true, NoComments: true,
		NoTablespaces: true, Role: "App Owner"})
	if err != nil || !slices.Equal(got, []string{"--data-only", "--disable-triggers", "--no-comments", "--no-tablespaces",
		"--role=App Owner", "--verbose", "a.dump"}) {
		t.Errorf("args %q, %v", got, err)
	}
	for _, tc := range []struct {
		o   RestoreOptions
		err string
	}{
		{RestoreOptions{Path: "a", Clean: true, Contents: ContentsData}, "data-only"},
		{RestoreOptions{Path: "a", Create: true, Contents: ContentsPostData}, "empty database"},
		{RestoreOptions{Path: "a", Create: true, Contents: ContentsDataPostData}, "empty database"},
		{RestoreOptions{Path: "a", DisableTriggers: true}, "data-only"},
		{RestoreOptions{}, "required"},
		{RestoreOptions{Path: "a", IfExists: true}, "needs --clean"},
		{RestoreOptions{Path: "a", SingleTransaction: true, Create: true}, "--create"},
		{RestoreOptions{Path: "a", SingleTransaction: true, Jobs: 2}, "parallel"},
	} {
		if _, err := restoreArgs(tc.o); err == nil || !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%+v: %v", tc.o, err)
		}
	}
}

// pg_restore's errors: the entry it names leads each, the server's DETAIL
// and HINT join it, its CONTEXT and command text do not, and a run that went
// on past them says how many there were and the first.
func TestReadVerboseRestore(t *testing.T) {
	in := "pg_restore: creating EXTENSION \"pg_cron\"\n" +
		"pg_restore: while PROCESSING TOC:\n" +
		"pg_restore: from TOC entry 1; 3079 16434 EXTENSION pg_cron (no owner)\n" +
		"pg_restore: error: could not execute query: ERROR:  can only create extension in database radu\n" +
		"DETAIL:  Jobs must be scheduled from the database configured in cron.database_name.\n" +
		"HINT:  Add cron.database_name.\n" +
		"CONTEXT:  PL/pgSQL function inline_code_block line 4 at RAISE\n" +
		"SQL statement \"DO $$\n" +
		"BEGIN\n" +
		"Command was: CREATE EXTENSION IF NOT EXISTS pg_cron WITH SCHEMA pg_catalog;\n" +
		"\n" +
		"pg_restore: creating COMMENT \"EXTENSION pg_cron\"\n" +
		"pg_restore: from TOC entry 3738; 0 0 COMMENT EXTENSION pg_cron \n" +
		"pg_restore: error: could not execute query: ERROR:  extension \"pg_cron\" does not exist\n" +
		"Command was: COMMENT ON EXTENSION pg_cron IS 'Job scheduler';\n" +
		"pg_restore: creating TABLE \"public.t\"\n" +
		"pg_restore: warning: errors ignored on restore: 2\n"
	var lines, warnings []string
	m := readVerbose(strings.NewReader(in), PgRestore, func(l string) { lines = append(lines, l) }, &warnings)
	if len(m.errs) != 2 || m.ignored != 2 {
		t.Fatalf("errs %q, ignored %d", m.errs, m.ignored)
	}
	want := "EXTENSION pg_cron (no owner): could not execute query: ERROR:  can only create extension in database radu " +
		"DETAIL:  Jobs must be scheduled from the database configured in cron.database_name. HINT:  Add cron.database_name."
	if m.errs[0] != want {
		t.Errorf("first\n got %q\nwant %q", m.errs[0], want)
	}
	if got := m.failure(); got != "2 error(s) ignored on restore, the rest restored; the first: "+want {
		t.Errorf("failure %q", got)
	}
	if len(warnings) != 1 || slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, "Command was") }) {
		t.Errorf("warnings %q, lines %q", warnings, lines)
	}
	steps := 0
	lines = append(lines, "executing SELECT pg_catalog.set_config('search_path', '', false);",
		`executing SEQUENCE SET t_id_seq`)
	for _, l := range lines {
		if RestoreStep(l) {
			steps++
		}
	}
	if steps != 4 {
		t.Errorf("%d steps", steps)
	}
}

// fakeRestore writes a pg_restore that reports 18.7, records its
// arguments in args.txt beside it, prints two verbose lines and, with fail,
// an ignored error and exit 1.
func fakeRestore(t *testing.T, fail bool) (*Client, string) {
	t.Helper()
	dir := t.TempDir()
	path := fakeTool(t, dir, PgRestore, "18.7")
	argsFile := filepath.Join(dir, "args.txt")
	script := `#!/bin/sh
case "$1" in --version) echo 'pg_restore (PostgreSQL) 18.7'; exit 0;; esac
printf '%s\n' "$@" > '` + argsFile + `'
echo 'pg_restore: creating TABLE "public.t"' >&2
echo 'pg_restore: processing data for table "public.t"' >&2
`
	if fail {
		script += `echo 'pg_restore: from TOC entry 5; 1259 1 TABLE public t radu' >&2
echo 'pg_restore: error: could not execute query: ERROR:  relation "t" already exists' >&2
echo 'Command was: CREATE TABLE public.t ();' >&2
echo 'pg_restore: warning: errors ignored on restore: 1' >&2
exit 1
`
	}
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return &Client{Tool: PgRestore, Path: path, Major: 18, Minor: 7}, argsFile
}

func TestRestore(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "a.dump")
	os.WriteFile(archive, []byte("PGDMP"), 0o600)
	c, argsFile := fakeRestore(t, false)
	var lines []string
	_, err := c.Restore(context.Background(), pgmo.ConnectionOptions{Service: "x"}, 150000, "target",
		RestoreOptions{Path: archive, Clean: true, Jobs: 2, Progress: func(l string) { lines = append(lines, l) }})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(argsFile)
	args := strings.Split(strings.TrimSpace(string(b)), "\n")
	if !strings.Contains(args[0], "dbname=target") || !slices.Equal(args[1:],
		[]string{"--no-password", "--clean", "--jobs=2", "--verbose", archive}) {
		t.Errorf("args %q", args)
	}
	if len(lines) != 2 {
		t.Errorf("progress %q", lines)
	}

	c, _ = fakeRestore(t, true)
	_, err = c.Restore(context.Background(), pgmo.ConnectionOptions{Service: "x"}, 150000, "target",
		RestoreOptions{Path: archive})
	if err == nil || err.Error() != `pg_restore 18.7: 1 error(s) ignored on restore, the rest restored; the first: `+
		`TABLE public t radu: could not execute query: ERROR:  relation "t" already exists` {
		t.Errorf("err %v", err)
	}
	// Refused before it runs: a newer server, a tar archive in parallel, a
	// plain script.
	tarHead := make([]byte, 512)
	copy(tarHead[257:], "ustar")
	tar := filepath.Join(t.TempDir(), "a.tar")
	os.WriteFile(tar, tarHead, 0o600)
	plain := filepath.Join(t.TempDir(), "a.sql")
	os.WriteFile(plain, []byte("SET x = 1;\n"), 0o600)
	for _, tc := range []struct {
		server pgmo.ServerVersion
		o      RestoreOptions
		err    string
	}{
		{190000, RestoreOptions{Path: archive}, "cannot restore into"},
		{160004, RestoreOptions{Path: archive, SingleTransaction: true}, "in a single transaction"},
		{150000, RestoreOptions{Path: tar, Jobs: 2}, "tar archive"},
		{150000, RestoreOptions{Path: plain}, "plain SQL"},
	} {
		if _, err := c.Restore(context.Background(), pgmo.ConnectionOptions{}, tc.server, "t", tc.o); err == nil ||
			!strings.Contains(err.Error(), tc.err) {
			t.Errorf("%+v: %v", tc.o, err)
		}
	}
}

// A stderr line longer than any buffer (a failed statement printed whole)
// is read past: the run ends, and says what failed before and after it.
func TestRestoreLongLine(t *testing.T) {
	dir := t.TempDir()
	path := fakeTool(t, dir, PgRestore, "18.7")
	script := `#!/bin/sh
case "$1" in --version) echo 'pg_restore (PostgreSQL) 18.7'; exit 0;; esac
exec >&2
echo 'pg_restore: error: could not execute query: ERROR:  relation "t" already exists'
printf 'Command was: '
head -c 2097152 /dev/zero | tr '\0' x
echo
echo 'pg_restore: creating TABLE "public.u"'
echo 'pg_restore: error: could not execute query: ERROR:  relation "u" already exists'
echo 'pg_restore: warning: errors ignored on restore: 2'
exit 1
`
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(dir, "a.dump")
	os.WriteFile(archive, []byte("PGDMP"), 0o600)
	c := &Client{Tool: PgRestore, Path: path, Major: 18, Minor: 7}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var lines []string
	_, err := c.Restore(ctx, pgmo.ConnectionOptions{Service: "x"}, 180000, "t",
		RestoreOptions{Path: archive, Progress: func(l string) { lines = append(lines, l) }})
	if err == nil || err.Error() != `pg_restore 18.7: 2 error(s) ignored on restore, the rest restored; the first: `+
		`could not execute query: ERROR:  relation "t" already exists` {
		t.Errorf("err %v", err)
	}
	if !slices.Contains(lines, `creating TABLE "public.u"`) {
		t.Errorf("progress %.200q", lines)
	}
}

// The command line names the database connected to and pg_restore's
// arguments, never the password.
func TestRestoreCommandLine(t *testing.T) {
	c := &Client{Tool: PgRestore, Path: "/usr/bin/pg_restore", Major: 18}
	cl, err := c.RestoreCommandLine(pgmo.ConnectionOptions{Host: "h", User: "u", Password: "s3cret"}, "postgres",
		RestoreOptions{Path: "/b/my db.dump", Create: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(cl, "s3cret") || !strings.Contains(cl, "dbname=postgres") ||
		!strings.HasSuffix(cl, "--no-password --create --verbose "+shellLine([]string{"/b/my db.dump"})) {
		t.Errorf("command line %s", cl)
	}
}

// pg_restore 17+'s SET transaction_timeout fails on an older server, once
// per connection: not an error of the restore's, nor counted as one.
func TestRestoreBenignErrors(t *testing.T) {
	// Two of the three as pg_restore -j's workers interleave them, and
	// counted short, as pg_restore -j does.
	in := "pg_restore: error: could not execute query: ERROR:  unrecognized configuration parameter \"transaction_timeout\"\n" +
		"Command was: SET transaction_timeout = 0;\n" +
		"pg_restore:pg_restore:  from TOC entry 3423; 0 0 COMMENT SCHEMA public pg_database_owner\n" +
		"from TOC entry 3423; 0 0 COMMENT SCHEMA public pg_database_owner\n" +
		"pg_restore: error: pg_restore:could not execute query: ERROR:  unrecognized configuration parameter \"transaction_timeout\"\n" +
		"Command was: SET transaction_timeout = 0;\n" +
		" error: could not execute query: ERROR:  unrecognized configuration parameter \"transaction_timeout\"\n" +
		"pg_restore: error: pg_restore: from TOC entry 217; 1259 277170 VIEW v radu\n" +
		"could not execute query: ERROR:  unrecognized configuration parameter \"transaction_timeout\"\n" +
		"pg_restore: warning: errors ignored on restore: 2\n"
	var warnings []string
	m := readVerbose(strings.NewReader(in), PgRestore, nil, &warnings)
	if !m.onlyBenign() || len(m.errs) != 0 {
		t.Errorf("benign %d of %d, errs %q", m.benign, m.ignored, m.errs)
	}
	in = strings.Replace(in, "errors ignored on restore: 2", "errors ignored on restore: 3", 1) +
		"pg_restore: error: could not execute query: ERROR:  relation \"t\" already exists\n"
	m = readVerbose(strings.NewReader(in), PgRestore, nil, &warnings)
	if m.onlyBenign() || m.failure() != `1 error(s) ignored on restore, the rest restored; the first: `+
		`could not execute query: ERROR:  relation "t" already exists` {
		t.Errorf("failure %q", m.failure())
	}
	// pg_dump's own: an error, whatever it says.
	m = readVerbose(strings.NewReader(strings.ReplaceAll(in, "pg_restore:", "pg_dump:")), PgDump, nil, &warnings)
	if len(m.errs) != 3 {
		t.Errorf("pg_dump errs %q", m.errs)
	}
}

// The server's messages come in its own language (lc_messages): the benign
// error is told by the statement that failed, a real one by its form.
func TestRestoreErrorsInServerLanguage(t *testing.T) {
	benign := "pg_restore: while INITIALIZING:\n" +
		"pg_restore: error: could not execute query: FEHLER:  unbekannter Konfigurationsparameter »transaction_timeout«\n" +
		"Command was: SET transaction_timeout = 0;\n"
	notice := "pg_restore: HINWEIS:  Tabelle »t« existiert nicht, wird übersprungen\n"
	for _, tc := range []struct{ name, in, failure string }{
		{"benign", "", ""},
		{"query", "pg_restore: from TOC entry 214; 1259 63075 TABLE t postgres\n" +
			"pg_restore: error: could not execute query: FEHLER:  Relation »t« existiert bereits\n" +
			"Command was: CREATE TABLE public.t (a integer);\n",
			"TABLE t postgres: could not execute query: FEHLER:  Relation »t« existiert bereits"},
		{"copy", "pg_restore: error: COPY failed for table \"t\": FEHLER:  doppelter Schlüsselwert\n" +
			"DETAIL:  Schlüssel »(a)=(1)« existiert bereits.\n",
			"COPY failed for table \"t\": FEHLER:  doppelter Schlüsselwert DETAIL:  Schlüssel »(a)=(1)« existiert bereits."},
		{"named so", "pg_restore: error: could not execute query: FEHLER:  Relation »transaction_timeout« existiert bereits\n" +
			"Command was: CREATE TABLE public.transaction_timeout (a integer);\n",
			"could not execute query: FEHLER:  Relation »transaction_timeout« existiert bereits"},
	} {
		var warnings []string
		n := 1
		if tc.in != "" {
			n = 2
		}
		m := readVerbose(strings.NewReader(benign+notice+tc.in+
			fmt.Sprintf("pg_restore: warning: errors ignored on restore: %d\n", n)), PgRestore, nil, &warnings)
		if m.onlyBenign() != (tc.failure == "") {
			t.Errorf("%s: only benign %v, %d server errors", tc.name, m.onlyBenign(), m.serverErrs)
		}
		if tc.failure != "" && m.failure() != "1 error(s) ignored on restore, the rest restored; the first: "+tc.failure {
			t.Errorf("%s: failure %q", tc.name, m.failure())
		}
	}
	// A worker of --jobs whose prefix went to another line.
	var warnings []string
	m := readVerbose(strings.NewReader(benign+"could not execute query: FEHLER:  Relation »t« existiert bereits\n"+
		"pg_restore: warning: errors ignored on restore: 1\n"), PgRestore, nil, &warnings)
	if m.onlyBenign() {
		t.Error("only benign errors, beside one without its prefix")
	}
}

func TestSingleTransactionError(t *testing.T) {
	for _, tc := range []struct {
		client int
		server pgmo.ServerVersion
		ok     bool
	}{{18, 160004, false}, {17, 150000, false}, {18, 170000, true}, {16, 150000, true}} {
		c := &Client{Tool: PgRestore, Major: tc.client}
		if err := c.SingleTransactionError(tc.server); (err == nil) != tc.ok {
			t.Errorf("%d into %d: %v", tc.client, tc.server, err)
		}
	}
}

// Cancelling a run interrupts the tool (SIGINT, on which pg_restore and
// pg_dump cancel their server sessions) rather than killing it.
func TestCancelInterrupts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGINT")
	}
	dir := t.TempDir()
	path := fakeTool(t, dir, PgRestore, "18.7")
	mark := filepath.Join(dir, "interrupted")
	script := `#!/bin/sh
case "$1" in --version) echo 'pg_restore (PostgreSQL) 18.7'; exit 0;; esac
trap 'echo yes > '"'` + mark + `'"'; exit 1' INT
echo 'pg_restore: dropping TABLE public.t' >&2
while :; do sleep 0.05; done
`
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(dir, "a.dump")
	os.WriteFile(archive, []byte("PGDMP"), 0o600)
	c := &Client{Tool: PgRestore, Path: path, Major: 18}
	ctx, cancel := context.WithCancel(context.Background())
	_, err := c.Restore(ctx, pgmo.ConnectionOptions{Service: "x"}, 180000, "t", RestoreOptions{Path: archive,
		Progress: func(string) { cancel() }})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err %v", err)
	}
	if b, _ := os.ReadFile(mark); string(b) != "yes\n" {
		t.Error("the tool was not interrupted")
	}
}
