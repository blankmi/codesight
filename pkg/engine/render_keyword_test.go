package engine

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"codesight/pkg/keyword"
)

func keywordRefs() []SymReference {
	return []SymReference{
		{File: "svc/server.go", Line: 6, Snippet: "needle := 1", Symbol: "Handle", SymbolKind: "method", Score: 4.2},
		{File: "svc/server.go", Line: 7, Snippet: "_ = needle", Symbol: "Handle", SymbolKind: "method", Score: 4.2},
		{File: "svc/server.go", Line: 13, Snippet: "// another needle here", Symbol: "Later", SymbolKind: "function", SymbolStart: 12, Score: 4.2},
		{File: "docs/needle_guide.md", PathOnly: true, PathMatch: true, Score: 3.1},
	}
}

func keywordHitResult(t *testing.T, refs []SymReference) *SymbolIntelligence {
	t.Helper()
	eng := &Engine{
		WorkspaceRoot: "/workspace",
		Refs:          &mockRefsProvider{source: "grep"},
		Search:        &mockSearchProvider{refs: refs},
	}
	result, err := eng.Query(context.Background(), QueryOptions{Query: "needle", Mode: "text", Depth: 1})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	return result
}

func TestKeywordResultsRenderPerFileWithRangesSymbolsAndLines(t *testing.T) {
	result := keywordHitResult(t, keywordRefs())

	if result.Status != "ok" || result.Meta.RefsSource != "keyword" {
		t.Fatalf("Status = %q, RefsSource = %q", result.Status, result.Meta.RefsSource)
	}
	if result.Meta.RefsTotal != 2 || result.Meta.RefsShown != 2 {
		t.Errorf("RefsTotal/Shown = %d/%d, want the 2 files", result.Meta.RefsTotal, result.Meta.RefsShown)
	}
	if result.Meta.KeywordSearch != "2 files" {
		t.Errorf("KeywordSearch = %q", result.Meta.KeywordSearch)
	}

	out := RenderMarkdown(result, false)
	for _, want := range []string{
		"# Matches: `needle`",
		"2 keyword matches.",
		"## Matches (2 shown of 2, source: keyword (ranked files))",
		"svc/server.go  (lines 6-7, 13)  Handle (method)\n",
		"  :6  needle := 1\n",
		"  :7  _ = needle\n",
		"  :13  // another needle here  [in Later (function)]\n",
		"docs/needle_guide.md  (path match)\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	for _, banned := range []string{"score", "semantic", ":0 "} {
		if strings.Contains(out, banned) {
			t.Errorf("output contains %q:\n%s", banned, out)
		}
	}
	// A path-only hit carries no snippet line.
	after := out[strings.Index(out, "docs/needle_guide.md"):]
	if strings.Contains(after, "  :") {
		t.Errorf("path-only hit rendered a line:\n%s", after)
	}
}

func TestKeywordResultsShowScoreOnlyInVerboseMode(t *testing.T) {
	result := keywordHitResult(t, keywordRefs())
	if out := RenderMarkdown(result, true); !strings.Contains(out, "[score 4.20]") || !strings.Contains(out, "[score 3.10]") {
		t.Errorf("verbose output lacks scores:\n%s", out)
	}
}

func TestKeywordResultsUnderNoDefinitionNameTheSource(t *testing.T) {
	eng := &Engine{
		WorkspaceRoot: "/workspace",
		Extractor:     &mockExtractor{},
		Refs:          &mockRefsProvider{source: "grep"},
		Search:        &mockSearchProvider{refs: keywordRefs()},
	}
	result, err := eng.Query(context.Background(), QueryOptions{Query: "Needle", Depth: 1})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if result.Status != "no_definition" || result.Missed() {
		t.Fatalf("Status = %q, Missed = %v", result.Status, result.Missed())
	}
	out := RenderMarkdown(result, false)
	for _, want := range []string{
		"# No Definition: `Needle`",
		"2 keyword matches only.",
		"source: keyword (ranked files)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestKeywordSearchFailuresAreReportedAsUnavailable(t *testing.T) {
	for _, cause := range []error{keyword.ErrBusy, keyword.ErrIncompleteScan, keyword.ErrChangedDuringSearch} {
		wrapped := fmt.Errorf("%w: detail", cause)
		eng := &Engine{
			WorkspaceRoot: "/workspace",
			Refs:          &mockRefsProvider{source: "grep"},
			Search:        &mockSearchProvider{err: wrapped},
		}
		result, _ := eng.Query(context.Background(), QueryOptions{Query: "needle", Mode: "text", Depth: 1})
		if !result.Missed() {
			t.Errorf("%v: nothing else matched, want a miss", cause)
		}
		if want := "unavailable: " + wrapped.Error(); result.Meta.KeywordSearch != want {
			t.Errorf("KeywordSearch = %q, want %q", result.Meta.KeywordSearch, want)
		}
		if out := RenderMarkdown(result, false); !strings.Contains(out, "- keyword search: unavailable: "+wrapped.Error()) {
			t.Errorf("output lacks the cause:\n%s", out)
		}
	}
}

func TestKeywordSearchWithoutSearchableTermsIsNotAttempted(t *testing.T) {
	eng := &Engine{
		WorkspaceRoot: "/workspace",
		Refs:          &mockRefsProvider{source: "grep"},
		Search:        &mockSearchProvider{err: fmt.Errorf("search: %w", keyword.ErrNoSearchableTerms)},
	}
	result, _ := eng.Query(context.Background(), QueryOptions{Query: "* ?", Mode: "text", Depth: 1})
	if want := "not attempted: query has no searchable terms"; result.Meta.KeywordSearch != want {
		t.Fatalf("KeywordSearch = %q, want %q", result.Meta.KeywordSearch, want)
	}
	if !result.Missed() {
		t.Error("want a miss")
	}
}

func TestRenderKeywordMatchesStandsAloneForCSSearch(t *testing.T) {
	out := RenderKeywordMatches("needle", keywordRefs(), false)
	for _, want := range []string{
		"## Matches (2 files, source: keyword (ranked files))\n",
		"svc/server.go  (lines 6-7, 13)  Handle (method)\n",
		"docs/needle_guide.md  (path match)\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestKeywordLineThatIsTheDeclarationOfItsSymbolHasNoSuffix(t *testing.T) {
	refs := []SymReference{
		{File: "svc/server.go", Line: 6, Snippet: "needle := 1", Symbol: "Handle", SymbolKind: "method", SymbolStart: 5},
		{File: "svc/server.go", Line: 12, Snippet: "func Later(needle int) {", Symbol: "Later", SymbolKind: "function", SymbolStart: 12},
		{File: "svc/server.go", Line: 13, Snippet: "return needle", Symbol: "Later", SymbolKind: "function", SymbolStart: 12},
	}
	out := RenderKeywordMatches("needle", refs, false)

	if !strings.Contains(out, "  :12  func Later(needle int) {\n") {
		t.Errorf("the declaration line should carry no suffix:\n%s", out)
	}
	if !strings.Contains(out, "  :13  return needle  [in Later (function)]\n") {
		t.Errorf("a line inside the symbol should still name it:\n%s", out)
	}
}

func TestRenderKeywordMatchesDoesNotClaimAPathMatchWithoutOne(t *testing.T) {
	refs := []SymReference{
		{File: "docs/needle_guide.md", PathOnly: true, PathMatch: true},
		{File: "notes/plain.txt", PathOnly: true},
	}
	out := RenderKeywordMatches("needle", refs, false)
	for _, want := range []string{
		"docs/needle_guide.md  (path match)\n",
		"notes/plain.txt  (matched in index; no line located)\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "plain.txt  (path match)") {
		t.Errorf("a file without a path match is reported as one:\n%s", out)
	}
}
