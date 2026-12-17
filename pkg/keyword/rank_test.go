package keyword

import (
	"reflect"
	"strings"
	"testing"
)

func rankCorpus(t *testing.T) *Index {
	t.Helper()
	testEnv(t)
	root := newRoot(t, map[string]string{
		"pkg/pool/pool.go":       "package pool\n\n// Reuse hands out a connection that is already open.\nfunc Reuse() {}\n",
		"pkg/pool/pool_test.go":  strings.Repeat("reuse connection reuse connection reuse connection\n", 6),
		"docs/plan.md":           strings.Repeat("reuse connection pool\n", 8),
		"pkg/pool/connection.go": "package pool\n\nfunc connectionCount() int { return 0 }\n",
		"pkg/other/other.go":     "package other\n\n// reuse only\n",
	})
	return openIndex(t, root)
}

func TestZeroRankOptionsKeepTheDefaultOrder(t *testing.T) {
	ix := rankCorpus(t)
	explicit := DefaultColumnWeights()
	for _, query := range []string{
		"reuse connection",
		"how does the pool reuse a connection",
		"connectionCount",
		"pool_test",
	} {
		base := search(t, ix, query)
		for _, rank := range []RankOptions{{}, {Weights: &explicit}} {
			got := search(t, ix, query, func(o *SearchOptions) { o.Rank = rank })
			if !reflect.DeepEqual(got.Files, base.Files) {
				t.Errorf("Search(%q) with %+v = %v, want %v", query, rank, paths(got), paths(base))
			}
		}
	}
}

func TestSourceDemotionPutsSourceBeforeTestsAndDocs(t *testing.T) {
	ix := rankCorpus(t)
	query := "reuse connection"

	base := paths(search(t, ix, query))
	if base[0] == "pkg/pool/pool.go" {
		t.Fatalf("corpus does not rank a test or doc file first by default: %v", base)
	}
	got := paths(search(t, ix, query, func(o *SearchOptions) { o.Rank.SourceDemotion = 0.1 }))
	if got[0] != "pkg/pool/pool.go" {
		t.Fatalf("demoted ranking = %v, want pkg/pool/pool.go first", got)
	}
}

func TestCoverageFirstPrefersFilesWithMoreDistinctTerms(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{
		"many.txt": strings.Repeat("alpha alpha alpha alpha alpha alpha\n", 3),
		"both.txt": "alpha beta\n",
	})
	ix := openIndex(t, root)

	if got := paths(search(t, ix, "alpha beta")); got[0] != "both.txt" {
		t.Logf("default order already puts both.txt first: %v", got)
	}
	got := paths(search(t, ix, "alpha beta gamma", func(o *SearchOptions) { o.Rank.CoverageFirst = true }))
	if !reflect.DeepEqual(got, []string{"both.txt", "many.txt"}) {
		t.Fatalf("coverage-first order = %v", got)
	}
}

func TestColumnWeightsChangeTheOrder(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{
		"widget.txt": "nothing here\n",
		"other.txt":  strings.Repeat("widget widget widget\n", 4),
	})
	ix := openIndex(t, root)

	if got := paths(search(t, ix, "widget")); got[0] != "widget.txt" {
		t.Fatalf("default order = %v, want the path match first", got)
	}
	body := ColumnWeights{Path: 0.01, Body: 10, Identifiers: 1}
	got := paths(search(t, ix, "widget", func(o *SearchOptions) { o.Rank.Weights = &body }))
	if got[0] != "other.txt" {
		t.Fatalf("body-weighted order = %v, want other.txt first", got)
	}
}

func TestStemPrefixesMatchWordForms(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{"pool.txt": "the client reused it\n"})
	ix := openIndex(t, root)

	query := "how do clients reuse connections"
	if res := search(t, ix, query); hasPath(res, "pool.txt") {
		t.Fatalf("default search unexpectedly matches the word form: %v", paths(res))
	}
	res := search(t, ix, query, func(o *SearchOptions) { o.Rank.StemPrefixes = true })
	if !hasPath(res, "pool.txt") {
		t.Fatalf("stem search = %v, want pool.txt", paths(res))
	}
	if res := search(t, ix, "reuse", func(o *SearchOptions) { o.Rank.StemPrefixes = true }); hasPath(res, "pool.txt") {
		t.Fatalf("a single word query was stemmed: %v", paths(res))
	}
}

func TestRewriteQuery(t *testing.T) {
	tests := []struct {
		query string
		mode  QueryRewrite
		want  string
	}{
		{"how does the lsp daemon reuse connections", RewriteStripLead, "lsp daemon reuse connections"},
		{"How do clients share a server", RewriteStripLead, "clients share a server"},
		{"what happens when a file is deleted", RewriteStripLead, "file is deleted"},
		{"where is the ignore rule applied", RewriteStripLead, "ignore rule applied"},
		{"which directory is the index keyed on", RewriteStripLead, "directory is the index keyed on"},
		{"ignore rules applied", RewriteStripLead, "ignore rules applied"},
		{"how does the", RewriteStripLead, "how does the"},
		{"how does the lsp daemon reuse connections", RewriteStopWords, "lsp daemon reuse connections"},
		{"what is the", RewriteStopWords, "what is the"},
		{"wie wird die Rechnung erstellt", RewriteStopWords, "wie wird die Rechnung erstellt"},
		{"wie wird die Rechnung erstellt", RewriteStopWordsDE, "Rechnung erstellt"},
		// Not natural language: untouched.
		{"NormalizeRefKind", RewriteStopWords, "NormalizeRefKind"},
		{"how does", RewriteStopWords, "how does"},
		{"how does the fooBar work", RewriteStopWords, "how does the fooBar work"},
		{"how does foo.bar work", RewriteStopWords, "how does foo.bar work"},
		{`how does "the thing" work`, RewriteStopWords, `how does "the thing" work`},
		{"how_does the thing work", RewriteStripLead, "how_does the thing work"},
		{"Foo Bar Baz of the", RewriteStopWords, "Foo Bar Baz of the"},
	}
	for _, tt := range tests {
		if got := rewriteQuery(tt.query, tt.mode); got != tt.want {
			t.Errorf("rewriteQuery(%q, %d) = %q, want %q", tt.query, tt.mode, got, tt.want)
		}
	}
}

func TestStemPrefixes(t *testing.T) {
	got := stemPrefixes(strings.Fields("how do clients reuse connections and applied rules daemon"))
	want := []string{"client", "reus", "connection", "appli"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("stemPrefixes = %v, want %v", got, want)
	}
}

func TestIsDemotedSource(t *testing.T) {
	demoted := []string{
		"pkg/a/a_test.go", "src/test/java/x/Foo.java", "src/main/java/FooTest.java",
		"src/main/java/TestFoo.java", "README.md", "docs/plan.txt", "vendor/x/y.go",
		"api/api.pb.go", "src/generated/Foo.java", "pkg/tests/data.json",
	}
	kept := []string{
		"pkg/a/a.go", "src/main/java/Foo.java", "src/main/java/Contest.java",
		"cmd/cs/main.go", "latest.go", "src/main/java/Testimonial.txt", "pkg/builder/b.go",
	}
	for _, p := range demoted {
		if !isDemotedSource(p) {
			t.Errorf("isDemotedSource(%q) = false", p)
		}
	}
	for _, p := range kept {
		if isDemotedSource(p) {
			t.Errorf("isDemotedSource(%q) = true", p)
		}
	}
}
