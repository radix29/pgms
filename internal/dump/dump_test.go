package dump

import (
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/pgmo"
)

func TestParseVersion(t *testing.T) {
	for _, tc := range []struct {
		in           string
		major, minor int
		str          string
	}{
		{"pg_dump (PostgreSQL) 18.7 (Ubuntu 18.7-0ubuntu0.26.04.1)\n", 18, 7, "pg_dump 18.7"},
		{"pg_dump (PostgreSQL) 15.20", 15, 20, "pg_dump 15.20"},
		{"pg_dump (PostgreSQL) 19devel", 19, 0, "pg_dump 19devel"},
		{"pg_dump (PostgreSQL) 19beta1", 19, 0, "pg_dump 19beta1"},
	} {
		c, err := parseVersion(tc.in)
		if err != nil {
			t.Fatalf("%q: %v", tc.in, err)
		}
		if c.Major != tc.major || c.Minor != tc.minor || c.String() != tc.str {
			t.Errorf("%q: got %d.%d %q, want %d.%d %q", tc.in, c.Major, c.Minor, c.String(), tc.major, tc.minor, tc.str)
		}
	}
	if _, err := parseVersion("pg_dump 18"); err == nil {
		t.Error("a line without (PostgreSQL) parsed")
	}
}

// A client dumps its own major and older; a newer server is refused, naming
// the version to install.
func TestCheckServer(t *testing.T) {
	c := &Client{Major: 17, Minor: 2, Version: "17.2"}
	for _, v := range []pgmo.ServerVersion{150004, 170000, 170009} {
		if err := c.CheckServer(v); err != nil {
			t.Errorf("%d: %v", v, err)
		}
	}
	err := c.CheckServer(180001)
	if err == nil || !strings.Contains(err.Error(), "install pg_dump 18") {
		t.Errorf("18.1 on a 17 client: %v", err)
	}
}

// The password never reaches the command line; the database is the one
// asked for, the runtime parameters (which libpq would refuse as keywords)
// are left out.
func TestSchemaOnlyArgs(t *testing.T) {
	co := pgmo.ConnectionOptions{Host: "h1", Port: 5418, Database: "radu", User: "u", Password: "s3cret pw",
		Service: "pg18", ApplicationName: "pgMS", Params: map[string]string{"search_path": "app"}}
	args, err := schemaOnlyArgs(co, "other db", SchemaOptions{NoPrivileges: true})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	if strings.Contains(joined, "s3cret") || strings.Contains(joined, "password") {
		t.Fatalf("password on the command line: %s", joined)
	}
	for _, want := range []string{"--schema-only", "--encoding=UTF8", "--no-privileges"} {
		if !slices.Contains(args, want) {
			t.Errorf("missing %s: %s", want, joined)
		}
	}
	for _, want := range []string{"host=h1", "port=5418", "dbname='other db'", "user=u", "service=pg18", "application_name='pgMS - pg_dump'"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %s: %s", want, joined)
		}
	}
	if strings.Contains(joined, "search_path") {
		t.Errorf("runtime parameter passed as a keyword: %s", joined)
	}
	args, err = schemaOnlyArgs(pgmo.ConnectionOptions{Service: "pg18"}, "radu", SchemaOptions{})
	if err != nil || slices.Contains(args, "--no-privileges") {
		t.Errorf("args %q, %v", args, err)
	}
}

// The password file matches everything, escapes what libpq unescapes, and
// only its owner reads it.
func TestPassFile(t *testing.T) {
	if got := passFileLine(`a:b\c`); got != `*:*:*:*:a\:b\\c`+"\n" {
		t.Errorf("line = %q", got)
	}
	path, err := writePassFile("pw")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "*:*:*:*:pw\n" {
		t.Errorf("file = %q, %v", b, err)
	}
	if fi, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600) {
		t.Errorf("mode = %v, %v", fi.Mode(), err)
	}
}

func TestStripRestrict(t *testing.T) {
	in := "--\n-- PostgreSQL database dump\n--\n\n\\restrict AbC123\n\nSET x = 1;\n\\unrestrict AbC123\n\n"
	want := "--\n-- PostgreSQL database dump\n--\n\n\nSET x = 1;\n\n"
	if got := StripRestrict(in); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	// A line merely mentioning it inside a function body is not at a line
	// start and stays.
	body := "SELECT '\\restrict x';\n"
	if got := StripRestrict(body); got != body {
		t.Errorf("got %q", got)
	}
}
