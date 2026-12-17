package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"codesight/pkg/keyword"
)

func keywordWorkspace(t *testing.T) (root, stateDir string) {
	t.Helper()
	stateDir = t.TempDir()
	t.Setenv("CODESIGHT_STATE_DIR", stateDir)
	root = t.TempDir()
	files := map[string]string{
		"svc/server.go":           "package svc\n\nfunc (s *Server) Handle() {\n\tneedle := 1\n}\n",
		"docs/needle_guide.md":    "unrelated words\n",
		"other/unrelated_file.go": "package other\n",
	}
	for rel, content := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root, stateDir
}

func TestKeywordSearchAdapterReturnsLinesSymbolsAndPathOnlyHits(t *testing.T) {
	root, _ := keywordWorkspace(t)

	refs, err := (&KeywordSearchAdapter{}).Search(context.Background(), root, "needle", 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}

	var line, pathOnly *SymReference
	for i := range refs {
		switch refs[i].File {
		case "svc/server.go":
			line = &refs[i]
		case "docs/needle_guide.md":
			pathOnly = &refs[i]
		}
	}
	if line == nil || line.Line != 4 || line.Snippet != "needle := 1" || line.Symbol != "Handle" || line.SymbolKind != "method" || line.SymbolStart != 3 || line.PathOnly {
		t.Errorf("line hit = %+v", line)
	}
	if pathOnly == nil || !pathOnly.PathOnly || !pathOnly.PathMatch || pathOnly.Line != 0 || pathOnly.Snippet != "" {
		t.Errorf("path-only hit = %+v", pathOnly)
	}
}

func TestKeywordSearchAdapterLimitCountsFilesNotLines(t *testing.T) {
	root, _ := keywordWorkspace(t)
	refs, err := (&KeywordSearchAdapter{}).Search(context.Background(), root, "needle", 1)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	files := map[string]bool{}
	for _, r := range refs {
		files[r.File] = true
	}
	if len(files) != 1 {
		t.Fatalf("files = %v, want exactly one", files)
	}
}

func TestKeywordSearchAdapterScopeFiltersResultsNotTheScan(t *testing.T) {
	root, _ := keywordWorkspace(t)

	refs, err := (&KeywordSearchAdapter{Scope: "docs"}).Search(context.Background(), root, "needle", 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(refs) != 1 || refs[0].File != "docs/needle_guide.md" {
		t.Fatalf("scoped refs = %+v", refs)
	}

	abs := filepath.Join(root, "svc")
	refs, err = (&KeywordSearchAdapter{Scope: abs}).Search(context.Background(), root, "needle", 10)
	if err != nil || len(refs) != 1 || refs[0].File != "svc/server.go" {
		t.Fatalf("absolute scope refs = %+v, err = %v", refs, err)
	}

	st, err := keyword.ReadStatus(keyword.Options{Root: root})
	if err != nil || st.Files != 3 {
		t.Fatalf("indexed files after scoped searches = %d (%v), want the whole tree", st.Files, err)
	}
}

func TestKeywordSearchAdapterCreatesNothingUntilSearched(t *testing.T) {
	root, stateDir := keywordWorkspace(t)
	adapter := &KeywordSearchAdapter{}
	if entries, _ := os.ReadDir(stateDir); len(entries) != 0 {
		t.Fatalf("state dir not empty after construction: %v", entries)
	}
	if _, err := adapter.Search(context.Background(), root, "needle", 5); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if entries, _ := os.ReadDir(stateDir); len(entries) == 0 {
		t.Fatal("search did not build the index")
	}
}

func TestKeywordSearchAdapterSurfacesKeywordErrors(t *testing.T) {
	root, _ := keywordWorkspace(t)
	_, err := (&KeywordSearchAdapter{}).Search(context.Background(), root, "* ?", 5)
	if !errors.Is(err, keyword.ErrNoSearchableTerms) {
		t.Fatalf("err = %v, want ErrNoSearchableTerms", err)
	}
}

func TestKeywordSearchAdapterRootOverridesTheWorkspaceRoot(t *testing.T) {
	root, _ := keywordWorkspace(t)
	elsewhere := t.TempDir()

	refs, err := (&KeywordSearchAdapter{Root: root}).Search(context.Background(), elsewhere, "needle", 10)
	if err != nil || len(refs) == 0 {
		t.Fatalf("refs = %+v, err = %v; want results from the adapter's root", refs, err)
	}
	if st, err := keyword.ReadStatus(keyword.Options{Root: elsewhere}); err != nil || st.Exists {
		t.Fatalf("an index was created for the workspace root: %+v (%v)", st, err)
	}
}
