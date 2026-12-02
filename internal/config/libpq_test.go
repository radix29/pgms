package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestServiceFileHonoursPGSERVICEFILE(t *testing.T) {
	t.Setenv("PGSERVICEFILE", "/some/where/services.conf")
	if got := ServiceFile(); got != "/some/where/services.conf" {
		t.Errorf("ServiceFile() = %q", got)
	}
	t.Setenv("PGSERVICEFILE", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("APPDATA", "")
	if got, want := ServiceFile(), filepath.Join(home, ".pg_service.conf"); got != want {
		t.Errorf("ServiceFile() = %q, want %q", got, want)
	}
}

func TestServiceNames(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "svc.conf")
	if err := os.WriteFile(path, []byte("# lab\n[pg18]\nhost=a\n\n[pg15]\nhost=b\nport=5433\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PGSERVICEFILE", path)
	got, err := ServiceNames()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"pg15", "pg18"}; !slices.Equal(got, want) {
		t.Errorf("ServiceNames() = %q, want %q", got, want)
	}

	// A missing file lists nothing and is no error.
	t.Setenv("PGSERVICEFILE", filepath.Join(dir, "absent.conf"))
	if got, err := ServiceNames(); err != nil || got != nil {
		t.Errorf("missing file: %q, %v", got, err)
	}

	// A malformed one is the error.
	bad := filepath.Join(dir, "bad.conf")
	if err := os.WriteFile(bad, []byte("host=a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PGSERVICEFILE", bad)
	if _, err := ServiceNames(); err == nil {
		t.Error("malformed file: no error")
	}
}
