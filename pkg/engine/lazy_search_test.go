package engine

import (
	"context"
	"errors"
	"testing"
)

func TestLazySearchProviderOpenedOnlyWhenTextMisses(t *testing.T) {
	tests := []struct {
		name       string
		grepRefs   []SymReference
		wantOpened int
		wantStatus string
	}{
		{
			name:       "text hit never opens the provider",
			grepRefs:   []SymReference{{File: "pkg/a.go", Line: 3, Snippet: "reuse connections"}},
			wantOpened: 0,
			wantStatus: "ok",
		},
		{
			name:       "text miss opens the provider once",
			grepRefs:   nil,
			wantOpened: 1,
			wantStatus: "ok",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opened := 0
			released := 0
			inner := &mockSearchProvider{refs: []SymReference{{File: "pkg/b.go", Line: 9, Snippet: "semantic hit"}}}
			lazy := &LazySearchProvider{
				Open: func(ctx context.Context) (SearchProvider, func(), error) {
					opened++
					return inner, func() { released++ }, nil
				},
			}

			eng := &Engine{
				WorkspaceRoot: "/workspace",
				Refs:          &mockRefsProvider{refs: tt.grepRefs, source: "grep"},
				Search:        lazy,
			}
			result, err := eng.Query(context.Background(), QueryOptions{Query: "reuse connections", Mode: "text", Depth: 1})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			lazy.Close()

			if opened != tt.wantOpened {
				t.Errorf("Open called %d times, want %d", opened, tt.wantOpened)
			}
			if released != tt.wantOpened {
				t.Errorf("release called %d times, want %d", released, tt.wantOpened)
			}
			if result.Status != tt.wantStatus {
				t.Errorf("Status = %q, want %q", result.Status, tt.wantStatus)
			}
		})
	}
}

func TestLazySearchProviderSymbolWithDefinitionNeverOpens(t *testing.T) {
	opened := 0
	lazy := &LazySearchProvider{
		Open: func(ctx context.Context) (SearchProvider, func(), error) {
			opened++
			return &mockSearchProvider{}, nil, nil
		},
	}
	eng := &Engine{
		WorkspaceRoot: "/workspace",
		Extractor: &mockExtractor{defs: []*SymDefinition{{
			File: "pkg/auth.go", Line: 1, EndLine: 2, Type: "function", Language: "go", Body: "func Authenticate() {}",
		}}},
		Refs:   &mockRefsProvider{source: "grep"},
		Search: lazy,
	}

	if _, err := eng.Query(context.Background(), QueryOptions{Query: "Authenticate", Depth: 1}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	lazy.Close()
	if opened != 0 {
		t.Errorf("Open called %d times, want 0", opened)
	}
}

func TestLazySearchProviderCachesOpenError(t *testing.T) {
	opened := 0
	openErr := errors.New("connect: refused")
	lazy := &LazySearchProvider{
		Open: func(ctx context.Context) (SearchProvider, func(), error) {
			opened++
			return nil, nil, openErr
		},
	}

	for i := 0; i < 2; i++ {
		if _, err := lazy.Search(context.Background(), "/workspace", "q", 3); !errors.Is(err, openErr) {
			t.Fatalf("Search error = %v, want %v", err, openErr)
		}
	}
	if opened != 1 {
		t.Errorf("Open called %d times, want 1", opened)
	}
	lazy.Close()
}
