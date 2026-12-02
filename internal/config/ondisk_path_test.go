package config

import (
	"path/filepath"
	"testing"
)

// TestOnDiskPath: in a Store install a path under the roaming config folder
// maps to the package's LocalCache\Roaming copy; outside one, or for a path
// elsewhere, it is returned unchanged.
func TestOnDiskPath(t *testing.T) {
	roaming := filepath.Join("home", "AppData", "Roaming")
	local := filepath.Join("home", "AppData", "Local")
	family := "radix29.pgMS_abc123"
	log := filepath.Join(roaming, "pgms", "pgms.log")

	if got := onDiskPath(log, "", roaming, local); got != log {
		t.Errorf("not packaged: got %q, want %q unchanged", got, log)
	}
	want := filepath.Join(local, "Packages", family, "LocalCache", "Roaming", "pgms", "pgms.log")
	if got := onDiskPath(log, family, roaming, local); got != want {
		t.Errorf("packaged: got %q, want %q", got, want)
	}
	for _, p := range []string{
		filepath.Join(local, "pgms", "x.sql"),
		filepath.Join("home", "AppData", "RoamingX", "pgms"),
	} {
		if got := onDiskPath(p, family, roaming, local); got != p {
			t.Errorf("outside the roaming folder: got %q, want %q unchanged", got, p)
		}
	}
}
