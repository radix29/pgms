package explain

import (
	"fmt"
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
		gl, wl := strings.Split(figures.ReplaceAllString(got, "#"), "\n"), strings.Split(figures.ReplaceAllString(strings.ReplaceAll(string(want), "\r\n", "\n"), "#"), "\n")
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

// A Sample Scan's method, arguments and seed are one line (show_tablesample).
func TestTextTablesample(t *testing.T) {
	const scan = `[{"Plan": {"Node Type": "Sample Scan", "Relation Name": "t", "Alias": "t", "Startup Cost": 0.00, "Total Cost": 1.00, "Plan Rows": 10, "Plan Width": 4,
	  "Sampling Method": "system", "Sampling Parameters": ["'10'::real"]%s, "Filter": "(id > 5)"}}]`
	for seed, want := range map[string]string{
		"": "  Sampling: system ('10'::real)\n  Filter: (id > 5)\n",
		`, "Repeatable Seed": "'0'::double precision"`: "  Sampling: system ('10'::real) REPEATABLE ('0'::double precision)\n  Filter: (id > 5)\n",
	} {
		plan, err := Parse(fmt.Appendf(nil, scan, seed))
		if err != nil {
			t.Fatal(err)
		}
		if _, got, _ := strings.Cut(plan.Text(), "\n"); got != want {
			t.Errorf("text:\n%s\nwant\n%s", got, want)
		}
	}
}

// 19's estimates of a Memoize are one line, and its bytes of full-page images
// stand among the WAL counts.
func TestText19(t *testing.T) {
	doc := `[{"Plan": {"Node Type": "Memoize", "Startup Cost": 1.00, "Total Cost": 1.00, "Plan Rows": 10, "Plan Width": 4,
	  "Cache Key": "c.region", "Cache Mode": "binary", "Estimated Capacity": 7, "Estimated Distinct Lookup Keys": 7,
	  "Estimated Lookups": 2000, "Estimated Hit Percent": 99.65,
	  "WAL Records": 106, "WAL FPI": 9, "WAL Bytes": 79215, "WAL FPI Bytes": 72252, "WAL Buffers Full": 0}}]`
	plan, err := Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	want := "  Cache Mode: binary\n  Estimates: capacity=7 distinct keys=7 lookups=2000 hit percent=99.65%\n" +
		"  WAL: records=106 fpi=9 bytes=79215 fpi bytes=72252\n"
	if got := plan.Text(); !strings.HasSuffix(got, want) {
		t.Errorf("text:\n%s\nwant it to end %q", got, want)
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

// 19's IO figures are two lines, each left out of the text when the scan
// prefetched nothing or read nothing from disk.
func TestTextIO(t *testing.T) {
	for _, tc := range []struct{ max, count, want string }{
		{"15", "813", "  Prefetch: avg=7.99 max=15 capacity=23\n  I/O: count=813 waits=5 size=14.93 in-progress=1.00\n"},
		{"1", "0", "  Prefetch: avg=7.99 max=1 capacity=23\n"},
		{"0", "0", ""},
	} {
		doc := `[{"Plan": {"Node Type": "Seq Scan", "Relation Name": "t", "Alias": "t", "Startup Cost": 0.00, "Total Cost": 1.00, "Plan Rows": 1, "Plan Width": 4,
		  "Average Prefetch Distance": 7.990, "Max Prefetch Distance": ` + tc.max + `, "Prefetch Capacity": 23,
		  "I/O Count": ` + tc.count + `, "I/O Waits": 5, "Average I/O Size": 14.930, "Average I/Os In Progress": 1.000}}]`
		plan, err := Parse([]byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		if _, got, _ := strings.Cut(plan.Text(), "\n"); got != tc.want {
			t.Errorf("text %q, want %q", got, tc.want)
		}
	}
}
