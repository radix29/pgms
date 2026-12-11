package explain

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// figures are the numbers, which differ between two runs of a statement:
// the corpus's text twins were explained separately from their JSON, some
// after the tables were analyzed again.
var figures = regexp.MustCompile(`-?[0-9]+(\.[0-9]+)?`)

// The re-rendered text matches FORMAT TEXT of the same statement, line for
// line, but for the figures.
func TestTextMatchesFormatText(t *testing.T) {
	for _, path := range corpus(t) {
		twin := strings.TrimSuffix(path, ".json") + ".txt"
		want, err := os.ReadFile(twin)
		if err != nil {
			continue
		}
		got := mustParseFile(t, path).Text()
		gl, wl := strings.Split(figures.ReplaceAllString(got, "#"), "\n"), strings.Split(figures.ReplaceAllString(string(want), "#"), "\n")
		for i := range max(len(gl), len(wl)) {
			var g, w string
			if i < len(gl) {
				g = gl[i]
			}
			if i < len(wl) {
				w = wl[i]
			}
			if g != w {
				t.Errorf("%s line %d:\n got  %q\n want %q", twin, i+1, g, w)
				break
			}
		}
	}
}

// A Hash whose batches grew while its buckets did not still names both
// originals (show_hash_info's test is either count).
func TestTextHashOriginals(t *testing.T) {
	doc := `[{"Plan": {"Node Type": "Hash", "Startup Cost": 1.00, "Total Cost": 1.00, "Plan Rows": 10, "Plan Width": 4,
	  "Actual Startup Time": 0.100, "Actual Total Time": 0.100, "Actual Rows": 10, "Actual Loops": 1,
	  "Hash Buckets": 1024, "Original Hash Buckets": 1024, "Hash Batches": 4, "Original Hash Batches": 1, "Peak Memory Usage": 9}}]`
	plan, err := Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	want := "  Buckets: 1024 (originally 1024)  Batches: 4 (originally 1)  Memory Usage: 9kB\n"
	if got := plan.Text(); !strings.HasSuffix(got, want) {
		t.Errorf("text:\n%s\nwant it to end %q", got, want)
	}
	if w := plan.Statements[0].Root.Warnings; len(w) != 1 || w[0] != "Hash spilled to disk: 4 batches" {
		t.Errorf("warnings %q", w)
	}
}
