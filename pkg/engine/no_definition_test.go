package engine

import (
	"context"
	"strings"
	"testing"
)

func TestQuerySymbolWithoutDefinitionReportsTextMatchesOnly(t *testing.T) {
	search := &mockSearchProvider{}
	eng := &Engine{
		WorkspaceRoot: "/workspace",
		Extractor:     &mockExtractor{},
		Refs: &mockRefsProvider{
			refs: []SymReference{
				{File: "README.md", Line: 12, Snippet: "  Authenticate users with a token"},
				{File: "CHANGELOG.md", Line: 3, Snippet: "Authenticate flow documented"},
				{File: "docs/auth.md", Line: 8, Snippet: "call Authenticate first"},
			},
			source: "grep",
		},
		Search: search,
	}

	result, err := eng.Query(context.Background(), QueryOptions{Query: "Authenticate", Depth: 1})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.Status != "no_definition" {
		t.Fatalf("Status = %q, want no_definition", result.Status)
	}
	if result.Missed() {
		t.Error("text matches exist, so the query is not a miss")
	}
	if result.Definition != nil {
		t.Errorf("Definition = %+v, want nil", result.Definition)
	}
	if search.called {
		t.Error("semantic search must not run when text matches exist")
	}

	// No reason may be derived relative to an anchor: there is no definition.
	for _, ref := range result.References {
		for _, banned := range []string{"same file", "same package"} {
			if strings.Contains(ref.Reason, banned) {
				t.Errorf("%s:%d has reason %q derived without a definition", ref.File, ref.Line, ref.Reason)
			}
		}
	}

	out := RenderMarkdown(result, true)
	for _, want := range []string{
		"# No Definition: `Authenticate`",
		"No definition of `Authenticate` was found; 3 text matches only.",
		"README.md (1 ref)\n  :12  Authenticate users with a token",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	for _, banned := range []string{"# Symbol", "same file", "same package", "- kind:"} {
		if strings.Contains(out, banned) {
			t.Errorf("output contains %q:\n%s", banned, out)
		}
	}
}

func TestQuerySymbolWithDefinitionStillScoresRelativeToIt(t *testing.T) {
	eng := &Engine{
		WorkspaceRoot: "/workspace",
		Extractor: &mockExtractor{defs: []*SymDefinition{{
			File: "pkg/auth/auth.go", Line: 1, EndLine: 3, Type: "function", Language: "go", Body: "func Authenticate() {}",
		}}},
		Refs: &mockRefsProvider{
			refs:   []SymReference{{File: "pkg/auth/auth.go", Line: 9, Snippet: "Authenticate()"}},
			source: "lsp",
		},
	}

	result, _ := eng.Query(context.Background(), QueryOptions{Query: "Authenticate", Depth: 1})
	if result.Status != "ok" || len(result.References) != 1 {
		t.Fatalf("Status = %q, refs = %d", result.Status, len(result.References))
	}
	if !strings.Contains(result.References[0].Reason, "same file") {
		t.Errorf("Reason = %q, want definition-relative reason", result.References[0].Reason)
	}
}

func TestQueryTextHitsHaveNoAnchorReasons(t *testing.T) {
	eng := &Engine{
		WorkspaceRoot: "/workspace",
		Refs: &mockRefsProvider{
			refs: []SymReference{
				{File: "README.md", Line: 1, Snippet: "reuse connections"},
				{File: "NOTES.md", Line: 2, Snippet: "reuse connections"},
			},
			source: "grep",
		},
	}

	result, _ := eng.Query(context.Background(), QueryOptions{Query: "reuse connections", Mode: "text", Depth: 1})
	for _, ref := range result.References {
		if ref.Reason != "" {
			t.Errorf("%s:%d reason = %q, want none for unanchored text matches", ref.File, ref.Line, ref.Reason)
		}
	}
	out := RenderMarkdown(result, false)
	if !strings.Contains(out, "# Matches: `reuse connections`") || strings.Contains(out, "# Symbol") {
		t.Errorf("text hits rendered as a symbol result:\n%s", out)
	}
}

func TestScoreReferencesWithoutDefinitionFileSkipsDefinitionRelativeScoring(t *testing.T) {
	refs := []SymReference{
		{File: "README.md", Line: 1, Snippet: "Authenticate"},
		{File: "docs/a.md", Line: 1, Snippet: "Authenticate"},
		{File: "pkg/auth_test.go", Line: 1, Snippet: "Authenticate"},
	}

	scored := ScoreReferences(refs, "", 10)
	for _, ref := range scored {
		if ref.Score != 0 || ref.Reason != "" {
			t.Errorf("%s: score %v reason %q, want unscored", ref.File, ref.Score, ref.Reason)
		}
	}
}
