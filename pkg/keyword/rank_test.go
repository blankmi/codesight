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

// ranked runs query with rank; the zero RankOptions is the plain ranking.
func ranked(rank RankOptions) func(*SearchOptions) {
	return func(o *SearchOptions) { o.Rank = &rank }
}

func TestZeroRankOptionsAreThePlainRanking(t *testing.T) {
	ix := rankCorpus(t)
	explicit := DefaultColumnWeights()
	for _, query := range []string{
		"reuse connection",
		"how does the pool reuse a connection",
		"connectionCount",
		"pool_test",
	} {
		base := search(t, ix, query, ranked(RankOptions{}))
		got := search(t, ix, query, ranked(RankOptions{Weights: &explicit}))
		if !reflect.DeepEqual(got.Files, base.Files) {
			t.Errorf("Search(%q) with explicit weights = %v, want %v", query, paths(got), paths(base))
		}
		def := search(t, ix, query)
		explicitDefault := search(t, ix, query, ranked(DefaultRank()))
		if !reflect.DeepEqual(def.Files, explicitDefault.Files) {
			t.Errorf("Search(%q) without Rank = %v, want DefaultRank %v", query, paths(def), paths(explicitDefault))
		}
	}
}

func TestSourceDemotionPutsSourceBeforeTestsAndDocs(t *testing.T) {
	ix := rankCorpus(t)
	query := "reuse connection"

	base := paths(search(t, ix, query, ranked(RankOptions{})))
	if base[0] == "pkg/pool/pool.go" {
		t.Fatalf("corpus does not rank a test or doc file first by default: %v", base)
	}
	got := paths(search(t, ix, query, ranked(RankOptions{SourceDemotion: 0.1})))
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

	got := paths(search(t, ix, "alpha beta gamma", ranked(RankOptions{CoverageFirst: true})))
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

	if got := paths(search(t, ix, "widget", ranked(RankOptions{}))); got[0] != "widget.txt" {
		t.Fatalf("default order = %v, want the path match first", got)
	}
	body := ColumnWeights{Path: 0.01, Body: 10, Identifiers: 1}
	got := paths(search(t, ix, "widget", ranked(RankOptions{Weights: &body})))
	if got[0] != "other.txt" {
		t.Fatalf("body-weighted order = %v, want other.txt first", got)
	}
}

func TestStemPrefixesMatchWordForms(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{"pool.txt": "the client reused it\n"})
	ix := openIndex(t, root)

	query := "how do clients reuse connections"
	if res := search(t, ix, query, ranked(RankOptions{})); hasPath(res, "pool.txt") {
		t.Fatalf("plain search unexpectedly matches the word form: %v", paths(res))
	}
	stem := RankOptions{StemPrefixes: true}
	res := search(t, ix, query, ranked(stem))
	if !hasPath(res, "pool.txt") {
		t.Fatalf("stem search = %v, want pool.txt", paths(res))
	}
	// The matched line is shown, not just the path.
	if f := res.Files[0]; f.PathOnly || len(f.Lines) != 1 || f.Lines[0].Line != 1 {
		t.Fatalf("stem hit = %+v, want its matching line", f)
	}
	if res := search(t, ix, "reuse", ranked(stem)); hasPath(res, "pool.txt") {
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

func TestDefaultRankIsSourceDemotionAlone(t *testing.T) {
	want := RankOptions{SourceDemotion: DefaultSourceDemotion}
	if got := DefaultRank(); got != want {
		t.Fatalf("DefaultRank() = %+v, want %+v", got, want)
	}
}

// TestDefaultRankingOrder locks the order of the default ranking on a small
// corpus: a source file ranks before the test and the doc that match it more
// often, and stop words of a natural-language query are searched as typed.
func TestDefaultRankingOrder(t *testing.T) {
	testEnv(t)
	files := map[string]string{
		"pkg/lsp/lifecycle.go":      "package lsp\n\n// Ensure reuses a running server through the daemon.\nfunc Ensure() {}\n",
		"pkg/lsp/lifecycle_test.go": "func TestEnsure() {\n// reuse a running server through the daemon\n// reuse a running server\n}\n",
		"docs/plan.md":              "the daemon will reuse a running server\n",
		"notes/the.txt":             "how does the and the of how does the of the and\n",
	}
	for i := 0; i < 30; i++ {
		files["pkg/filler/f"+letters(i)+".go"] = "package filler\n\n// does the work of the thing and how it is done\nfunc F() {}\n"
	}
	ix := openIndex(t, newRoot(t, files))

	query := "how does the daemon reuse a running server"
	plain := paths(search(t, ix, query, ranked(RankOptions{})))
	if plain[0] != "pkg/lsp/lifecycle_test.go" || !strings.Contains(strings.Join(plain, ","), "notes/the.txt") {
		t.Fatalf("plain ranking = %v, want the test first and the stop-word file among the hits", plain)
	}
	got := paths(search(t, ix, query))
	if len(got) < 3 || !reflect.DeepEqual(got[:3], []string{"pkg/lsp/lifecycle.go", "pkg/lsp/lifecycle_test.go", "docs/plan.md"}) {
		t.Fatalf("default ranking = %v, want the source file, then the test and the doc", got)
	}
	if !strings.Contains(strings.Join(got, ","), "notes/the.txt") {
		t.Errorf("default ranking = %v: stop words are not removed by default, so the file holding only them still matches", got)
	}
}
