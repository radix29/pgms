package version

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestIsPackageRoot: only a folder holding an AppxManifest.xml file reads as
// an MSIX install; a plain folder, or a directory by that name, does not.
func TestIsPackageRoot(t *testing.T) {
	plain := t.TempDir()
	if isPackageRoot(plain) {
		t.Error("a folder without AppxManifest.xml read as a package root")
	}

	pkg := t.TempDir()
	if err := os.WriteFile(filepath.Join(pkg, "AppxManifest.xml"), []byte("<Package/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !isPackageRoot(pkg) {
		t.Error("a folder with AppxManifest.xml did not read as a package root")
	}

	dirOnly := t.TempDir()
	if err := os.Mkdir(filepath.Join(dirOnly, "AppxManifest.xml"), 0o755); err != nil {
		t.Fatal(err)
	}
	if isPackageRoot(dirOnly) {
		t.Error("a directory named AppxManifest.xml read as a package root")
	}
}

// TestFamilyName: the family name is the full name's first and last parts;
// a folder name that is not a package full name yields "".
func TestFamilyName(t *testing.T) {
	for in, want := range map[string]string{
		"radix29.pgMS_1.0.0.0_x64__8wekyb3d8bbwe":   "radix29.pgMS_8wekyb3d8bbwe",
		"radix29.pgMS_1.0.0.0_neutral_~_8wekyb3d8b": "radix29.pgMS_8wekyb3d8b",
		"pgms":                       "",
		"radix29.pgMS_1.0.0.0_x64":   "",
		"radix29.pgMS_1.0.0.0_x64__": "",
	} {
		if got := familyName(in); got != want {
			t.Errorf("familyName(%q) = %q, want %q", in, got, want)
		}
	}
}

// Fields lists what `pgms --version` prints, pgmo's version among them;
// Dependency reads a module this binary was built with, "(devel)" for one
// go.mod replaces with a directory (pgmo during development), "" for one it
// was not built with.
func TestFieldsAndDependency(t *testing.T) {
	keys := map[string]string{}
	for _, f := range Fields() {
		if f.Label == "" || f.Value == "" {
			t.Errorf("field %+v has no label or value", f)
		}
		keys[f.Key] = f.Value
	}
	for _, k := range []string{"version", "commit", "built", "platform", "license", "pgmo"} {
		if _, ok := keys[k]; !ok {
			t.Errorf("Fields has no %q", k)
		}
	}
	if keys["platform"] != runtime.GOOS+"/"+runtime.GOARCH || Runtime() != keys["platform"] {
		t.Errorf("platform = %q, Runtime() = %q", keys["platform"], Runtime())
	}
	if got := Dependency("github.com/radix29/pgmo"); got == "" {
		t.Error(`Dependency("github.com/radix29/pgmo") = "", want its version — the test binary links it`)
	}
	if got := Dependency("example.com/not/a/dependency"); got != "" {
		t.Errorf("Dependency of a module not linked = %q, want \"\"", got)
	}
}
