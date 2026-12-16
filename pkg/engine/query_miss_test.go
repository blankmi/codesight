package engine

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestQueryTextMissIsExplicit(t *testing.T) {
	tests := []struct {
		name         string
		refs         *mockRefsProvider
		search       SearchProvider
		wantText     string
		wantSemantic string
	}{
		{
			name:         "semantic unavailable",
			refs:         &mockRefsProvider{source: "grep"},
			search:       &mockSearchProvider{err: errors.New("connect to vector store: connection refused")},
			wantText:     "no matches",
			wantSemantic: "unavailable: connect to vector store: connection refused",
		},
		{
			name:         "semantic ran and found nothing",
			refs:         &mockRefsProvider{source: "grep"},
			search:       &mockSearchProvider{},
			wantText:     "no matches",
			wantSemantic: "no results",
		},
		{
			name:         "semantic not configured",
			refs:         &mockRefsProvider{source: "grep"},
			search:       nil,
			wantText:     "no matches",
			wantSemantic: "not attempted: no semantic search provider configured",
		},
		{
			name:         "text search failed",
			refs:         &mockRefsProvider{err: errors.New("walk failed")},
			search:       &mockSearchProvider{},
			wantText:     "unavailable: walk failed",
			wantSemantic: "no results",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eng := &Engine{WorkspaceRoot: "/workspace", Refs: tt.refs}
			if tt.search != nil {
				eng.Search = tt.search
			}

			result, err := eng.Query(context.Background(), QueryOptions{Query: "how does the daemon reuse connections", Depth: 1})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result.Status != "not_found" || !result.Missed() {
				t.Fatalf("Status = %q, Missed = %v; want not_found and missed", result.Status, result.Missed())
			}
			if result.Meta.TextSearch != tt.wantText {
				t.Errorf("TextSearch = %q, want %q", result.Meta.TextSearch, tt.wantText)
			}
			if result.Meta.SemanticSearch != tt.wantSemantic {
				t.Errorf("SemanticSearch = %q, want %q", result.Meta.SemanticSearch, tt.wantSemantic)
			}

			out := RenderMarkdown(result, false)
			for _, want := range []string{
				"# No Matches: `how does the daemon reuse connections`",
				"- text search: " + tt.wantText,
				"- semantic search: " + tt.wantSemantic,
			} {
				if !strings.Contains(out, want) {
					t.Errorf("output missing %q:\n%s", want, out)
				}
			}
			if strings.Contains(out, "# Symbol") {
				t.Errorf("miss rendered as a symbol result:\n%s", out)
			}
		})
	}
}

func TestQueryTextHitDoesNotAttemptSemantic(t *testing.T) {
	search := &mockSearchProvider{}
	eng := &Engine{
		WorkspaceRoot: "/workspace",
		Refs:          &mockRefsProvider{refs: []SymReference{{File: "a.go", Line: 1, Snippet: "reuse connections"}}, source: "grep"},
		Search:        search,
	}

	result, _ := eng.Query(context.Background(), QueryOptions{Query: "reuse connections", Mode: "text", Depth: 1})
	if result.Status != "ok" || result.Missed() {
		t.Fatalf("Status = %q, Missed = %v; want ok", result.Status, result.Missed())
	}
	if search.called {
		t.Error("semantic search must not run after a text hit")
	}
	if !strings.HasPrefix(result.Meta.SemanticSearch, "not attempted") {
		t.Errorf("SemanticSearch = %q, want not attempted", result.Meta.SemanticSearch)
	}
}

func TestQuerySymbolMissReportsSearchSteps(t *testing.T) {
	eng := &Engine{
		WorkspaceRoot: "/workspace",
		Extractor:     &mockExtractor{},
		Refs:          &mockRefsProvider{source: "grep"},
		Search:        &mockSearchProvider{err: errors.New("milvus unreachable")},
	}

	result, _ := eng.Query(context.Background(), QueryOptions{Query: "Authenticate", Depth: 1})
	if result.Status != "not_found_exact" || !result.Missed() {
		t.Fatalf("Status = %q, want not_found_exact", result.Status)
	}
	out := RenderMarkdown(result, false)
	for _, want := range []string{"# No Exact Symbol: `Authenticate`", "- semantic search: unavailable: milvus unreachable"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestQueryMissedStatuses(t *testing.T) {
	tests := map[string]bool{
		"ok":                  false,
		"ambiguous":           false,
		"not_found":           true,
		"not_found_exact":     true,
		"outline_unavailable": true,
	}
	for status, want := range tests {
		if got := (&SymbolIntelligence{Status: status}).Missed(); got != want {
			t.Errorf("Missed(%q) = %v, want %v", status, got, want)
		}
	}
}

func TestQueryMissedPathAndAST(t *testing.T) {
	eng := &Engine{}

	pathResult, _ := eng.Query(context.Background(), QueryOptions{Query: "no/such/file.go"})
	if !pathResult.Missed() || !strings.Contains(RenderMarkdown(pathResult, false), "# Path Not Found: `no/such/file.go`") {
		t.Errorf("missing path not reported as a miss:\n%s", RenderMarkdown(pathResult, false))
	}

	astResult, _ := eng.Query(context.Background(), QueryOptions{Query: "func $A()", Mode: "ast"})
	if !astResult.Missed() {
		t.Errorf("unimplemented AST mode must be reported as a miss")
	}
}
