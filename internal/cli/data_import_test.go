package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every refusal of data import is made before it connects.
func TestDataImportRefusedBeforeConnecting(t *testing.T) {
	dir := t.TempDir()
	file := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	csv := file("t.csv", "id\n1\n")
	load := []string{"data", "import", "app.t", "-p", "dev", "--in-file", csv}
	for _, c := range []struct {
		argv []string
		exit int
		part string
	}{
		{[]string{"data", "import", "app.t", "-p", "dev"}, 2, "needs --in-file"},
		{[]string{"data", "import", "app.t", "-p", "dev", "--in-file", "-"}, 2, "--in-format"},
		{[]string{"data", "import", "app.t", "-p", "dev", "--in-file", file("t.json", "[]")}, 2, ".json is not imported"},
		{load, 7, "--allow"},
		{append(load[:len(load):len(load)], "--confirm", "app.t", "--allow", "write"), 2, "--truncate-first"},
		{append(load[:len(load):len(load)], "--truncate-first", "--allow", "ddl"), 7, "--confirm app.t"},
		{append(load[:len(load):len(load)], "--truncate-first", "--confirm", "app.t", "--allow", "ddl"), 7, "write"},
		{[]string{"data", "import", "app.t", "-p", "dev", "--in-file", file("e.csv", ""), "--allow", "write"}, 2, "empty"},
		{append(load[:len(load):len(load)], "--columns", "id", "--allow", "write"), 2, "--no-header"},
		{append(load[:len(load):len(load)], "--delimiter", ";;", "--allow", "write"), 2, "not a delimiter"},
		{append(load[:len(load):len(load)], "--encoding", "latin", "--allow", "write"), 2, "windows-1252"},
		{[]string{"data", "import", "app.t", "-p", "dev", "--in-file", file("t.jsonl", ""), "--no-header", "--allow", "write"}, 2, "describes a .csv"},
		{[]string{"data", "import", "app.t", "-p", "dev", "--in-file", file("l.csv", "\xe9\n"), "--allow", "write"}, 2, "--encoding"},
	} {
		h := newQueryHarness(t)
		r, _ := runData(t, h, c.argv...)
		if r.exit != c.exit || !strings.Contains(r.stdout, c.part) || h.dialled != 0 {
			t.Errorf("%v: exit %d, dialled %d\n%s", c.argv, r.exit, h.dialled, r.stdout)
		}
	}
}

// A .jsonl that is not UTF-8 is refused by line, without the hint naming
// --encoding, which a .jsonl refuses.
func TestDataImportJSONLNotUTF8(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	text := `{"_resultSet":{"columns":[{"name":"caf` + "\xe9" + `","key":"id"}]}}` + "\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newQueryHarness(t)
	r, _ := runData(t, h, "data", "import", "app.t", "-p", "dev", "--in-file", path, "--allow", "write")
	if r.exit != 2 || !strings.Contains(r.stdout, "line 1: text that is not valid utf-8") ||
		strings.Contains(r.stdout, "--encoding") || h.dialled != 0 {
		t.Errorf("exit %d, dialled %d\n%s", r.exit, h.dialled, r.stdout)
	}
}
