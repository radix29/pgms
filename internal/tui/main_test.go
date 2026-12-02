package tui

import (
	"go/build"
	"os"
	"testing"
)

// configHomeEnv names the variable os.UserConfigDir reads on each OS; TestMain
// and scratchConfigHome set them all.
var configHomeEnv = []string{"XDG_CONFIG_HOME", "HOME", "AppData"}

// TestMain points os.UserConfigDir at a temp dir before any test runs.
// Otherwise every saveConfig (Options OK) writes the config.json of whoever
// ran the tests: in gossms, TestOptionsApplySwitchesColorTheme left the
// developer's theme Light, because its Dark save is queued behind a finish no
// event loop ever delivers.
//
// Each variable is the one os.UserConfigDir reads on some OS (XDG_CONFIG_HOME
// on Linux/BSD, HOME on macOS, AppData on Windows); setting all three keeps the
// one build free of runtime.GOOS.
//
// GOPATH is pinned to its real value first (go/build resolved it from the
// real HOME at init): a test that runs `go list` would otherwise fill a fresh
// module cache under dir, whose read-only files RemoveAll cannot delete.
func TestMain(m *testing.M) {
	if os.Getenv("GOPATH") == "" {
		os.Setenv("GOPATH", build.Default.GOPATH)
	}
	dir, err := os.MkdirTemp("", "pgms-test-config")
	if err != nil {
		panic(err)
	}
	for _, env := range configHomeEnv {
		os.Setenv(env, dir)
	}
	code := m.Run()
	savesInFlight.Wait() // a save may still be writing there
	os.RemoveAll(dir)
	os.Exit(code)
}
