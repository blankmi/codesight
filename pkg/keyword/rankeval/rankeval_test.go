package rankeval

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"codesight/pkg/keyword"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestFirstRank(t *testing.T) {
	ranked := []string{"a.go", "b.go", "c.go", "d.go"}
	tests := []struct {
		expected []string
		want     int
	}{
		{[]string{"a.go"}, 1},
		{[]string{"d.go", "c.go"}, 3},
		{[]string{"x.go"}, 0},
		{nil, 0},
	}
	for _, tt := range tests {
		if got := FirstRank(ranked, tt.expected); got != tt.want {
			t.Errorf("FirstRank(%v) = %d, want %d", tt.expected, got, tt.want)
		}
	}
	if got := FirstRank(nil, []string{"a.go"}); got != 0 {
		t.Errorf("FirstRank(no results) = %d, want 0", got)
	}
}

func TestSummarize(t *testing.T) {
	// ranks 1, 5, 6, 10, 11 (beyond the depth) and 0 (not found)
	m := Summarize([]int{1, 5, 6, 10, 11, 0})
	if m.N != 6 {
		t.Fatalf("N = %d", m.N)
	}
	if !near(m.Hit5, 2.0/6) {
		t.Errorf("Hit5 = %v, want 2/6", m.Hit5)
	}
	if !near(m.Hit10, 4.0/6) {
		t.Errorf("Hit10 = %v, want 4/6", m.Hit10)
	}
	if want := (1 + 1.0/5 + 1.0/6 + 1.0/10) / 6; !near(m.MRR, want) {
		t.Errorf("MRR = %v, want %v", m.MRR, want)
	}
	if got := Summarize(nil); got != (Metrics{}) {
		t.Errorf("Summarize(nil) = %+v, want zero", got)
	}
}

func TestHasIdentifier(t *testing.T) {
	yes := []string{"NormalizeRefKind", "find fooBar usages", "parse_config file", "sha256Hash", "see HTTPServer"}
	no := []string{"how does the daemon reuse connections", "Lombok javaagent", "AGENTS.md template", "LSP daemon", ""}
	for _, q := range yes {
		if !HasIdentifier(q) {
			t.Errorf("HasIdentifier(%q) = false", q)
		}
	}
	for _, q := range no {
		if HasIdentifier(q) {
			t.Errorf("HasIdentifier(%q) = true", q)
		}
	}
}

func TestParseVariant(t *testing.T) {
	got, err := ParseVariant("v2+v4")
	if err != nil {
		t.Fatal(err)
	}
	want := keyword.RankOptions{Rewrite: keyword.RewriteStopWords, SourceDemotion: keyword.DefaultSourceDemotion}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("v2+v4 = %+v, want %+v", got, want)
	}
	if zero, err := ParseVariant("v0"); err != nil || !reflect.DeepEqual(zero, keyword.RankOptions{}) {
		t.Errorf("v0 = %+v, %v; want the zero options", zero, err)
	}
	def, err := ParseVariant(DefaultVariant)
	if err != nil || !reflect.DeepEqual(def, keyword.DefaultRank()) {
		t.Errorf("default = %+v, %v; want keyword.DefaultRank()", def, err)
	}
	if def != (keyword.RankOptions{SourceDemotion: keyword.DefaultSourceDemotion}) {
		t.Errorf("default = %+v, want source demotion alone", def)
	}
	if v4, err := ParseVariant("v4"); err != nil || !reflect.DeepEqual(v4, def) {
		t.Errorf("v4 = %+v, %v; want the default", v4, err)
	}
	for _, bad := range []string{"v9", "v1+v2", "v5a+v5b", ""} {
		if _, err := ParseVariant(bad); err == nil {
			t.Errorf("ParseVariant(%q) succeeded", bad)
		}
	}
}

func TestLoadCasesAndSelect(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "cases.json")
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write(`{"cases":[
		{"id":"a","query":"q1","expected":["x.go"],"split":"tune"},
		{"id":"b","query":"q2","expected":["y.go"],"split":"heldout"}]}`)
	cases, err := LoadCases(file)
	if err != nil {
		t.Fatal(err)
	}
	for split, want := range map[string]int{SplitTune: 1, SplitHeldout: 1, SplitAll: 2} {
		got, err := Select(cases, split)
		if err != nil || len(got) != want {
			t.Errorf("Select(%q) = %d cases, %v; want %d", split, len(got), err, want)
		}
	}
	if _, err := Select(cases, "other"); err == nil {
		t.Error("Select accepted an unknown split")
	}

	for _, bad := range []string{
		`{"cases":[{"id":"a","query":"q","expected":[],"split":"tune"}]}`,
		`{"cases":[{"id":"a","query":"q","expected":["x"],"split":"dev"}]}`,
		`{"cases":[{"id":"a","query":"q","expected":["x"],"split":"tune"},{"id":"a","query":"q","expected":["x"],"split":"tune"}]}`,
	} {
		write(bad)
		if _, err := LoadCases(file); err == nil {
			t.Errorf("LoadCases accepted %s", bad)
		}
	}
}

func TestRunRanksCasesPerVariantAndSplit(t *testing.T) {
	root := t.TempDir()
	for rel, content := range map[string]string{
		"src/pool.go":      "package src\n\n// Reuse keeps a connection.\nfunc Reuse() {}\n",
		"src/pool_test.go": "reuse connection reuse connection reuse connection reuse connection\n",
		"src/other.go":     "package src\n\nfunc other() {}\n",
	} {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cases := []Case{
		{ID: "t1", Query: "reuse connection", Expected: []string{"src/pool.go"}, Split: SplitTune},
		{ID: "h1", Query: "nonexistentword", Expected: []string{"src/other.go"}, Split: SplitHeldout},
	}

	ranks, err := Run(context.Background(), Config{
		Root: root, StateDir: t.TempDir(), Cases: cases, Variants: []string{"v0", "v4"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(ranks) != 2 {
		t.Fatalf("got %d variants", len(ranks))
	}
	if got := ranks[0].Ranks[0].Rank; got != 2 {
		t.Errorf("v0 rank of t1 = %d, want 2 (the test file ranks first)", got)
	}
	if got := ranks[1].Ranks[0].Rank; got != 1 {
		t.Errorf("v4 rank of t1 = %d, want 1", got)
	}
	if got := ranks[0].Ranks[1].Rank; got != 0 {
		t.Errorf("rank of an unmatched case = %d, want 0", got)
	}
	rows := ranks[1].Rows(SplitAll)
	if len(rows) != 3 || rows[0].Split != SplitTune || rows[0].All.MRR != 1 || rows[1].All.MRR != 0 || !near(rows[2].All.MRR, 0.5) {
		t.Errorf("rows = %+v", rows)
	}

	if _, err := Run(context.Background(), Config{
		Root: root, StateDir: t.TempDir(), Variants: []string{"v0"},
		Cases: []Case{{ID: "x", Query: "q", Expected: []string{"missing.go"}, Split: SplitTune}},
	}); err == nil {
		t.Error("Run accepted an expected file that is not under the root")
	}
}
