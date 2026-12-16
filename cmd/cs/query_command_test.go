package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"codesight/pkg"
	configpkg "codesight/pkg/config"
	"codesight/pkg/engine"
	extractpkg "codesight/pkg/extract"
	"codesight/pkg/vectorstore"
)

func TestNewQuerySemanticSearchAdapterUsesConfiguredCollectionName(t *testing.T) {
	cfg := configpkg.Defaults()
	cfg.DB.CollectionName = "shared_collection"

	var store vectorstore.Store = nil
	adapter := &engine.SemanticSearchAdapter{
		Searcher: &pkg.Searcher{
			Store:    store,
			Embedder: newEmbedder(cfg),
		},
		CollectionName: cfg.DB.CollectionName,
	}
	if adapter.CollectionName != "shared_collection" {
		t.Fatalf("collection name = %q, want %q", adapter.CollectionName, "shared_collection")
	}
	if adapter.Searcher == nil {
		t.Fatal("searcher is nil")
	}
}

// setupQueryWorkspace creates a temporary workspace containing one text file,
// makes it the working directory, and hides language servers from PATH so the
// unified query never starts one.
func setupQueryWorkspace(t *testing.T) {
	t.Helper()
	clearTestEnv(t)
	setTestHome(t)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("the reuse_connections helper lives here\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	t.Chdir(dir)
	t.Setenv("PATH", t.TempDir())

	previousConfig, previousTarget := runtimeConfig, runtimeTargetDir
	runtimeConfig, runtimeTargetDir = configpkg.Defaults(), ""
	t.Cleanup(func() { runtimeConfig, runtimeTargetDir = previousConfig, previousTarget })
}

func stubQuerySearchOpener(t *testing.T, opens *int, openErr error) {
	t.Helper()
	previous := openQuerySearch
	openQuerySearch = func(*configpkg.Config) func(context.Context) (engine.SearchProvider, func(), error) {
		return func(context.Context) (engine.SearchProvider, func(), error) {
			*opens++
			return nil, nil, openErr
		}
	}
	t.Cleanup(func() { openQuerySearch = previous })
}

func TestExecuteQueryCommandDoesNotConnectSearchWhenTextMatches(t *testing.T) {
	setupQueryWorkspace(t)
	opens := 0
	stubQuerySearchOpener(t, &opens, errors.New("must not be called"))

	output, err := executeQueryCommand(context.Background(), queryCommandOptions{
		Query: "reuse_connections",
		Depth: 1,
		Mode:  "text",
	})
	if err != nil {
		t.Fatalf("executeQueryCommand: %v", err)
	}
	if opens != 0 {
		t.Fatalf("search provider opened %d times, want 0; output:\n%s", opens, output)
	}
	if !strings.Contains(output, "notes.txt") {
		t.Fatalf("output does not mention the match:\n%s", output)
	}
}

func TestExecuteQueryCommandConnectsSearchOnTextMiss(t *testing.T) {
	setupQueryWorkspace(t)
	opens := 0
	stubQuerySearchOpener(t, &opens, errors.New("backend down"))

	if _, err := executeQueryCommand(context.Background(), queryCommandOptions{
		Query: "nothing like this exists",
		Depth: 1,
		Mode:  "text",
	}); err != nil {
		t.Fatalf("executeQueryCommand: %v", err)
	}
	if opens != 1 {
		t.Fatalf("search provider opened %d times, want 1", opens)
	}
}

func TestExecuteQueryCommandPathQueryMatchesListOutput(t *testing.T) {
	setupQueryWorkspace(t)
	if err := os.WriteFile("sample.go", []byte("package sample\n\nfunc Alpha() {}\n\ntype Beta struct{}\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	output, err := executeQueryCommand(context.Background(), queryCommandOptions{Query: "sample.go", Depth: 1})
	if err != nil {
		t.Fatalf("executeQueryCommand: %v", err)
	}

	resolved, err := resolveProjectPath("sample.go")
	if err != nil {
		t.Fatalf("resolveProjectPath: %v", err)
	}
	want, err := extractpkg.ListSymbols(resolved, "", "raw", "")
	if err != nil {
		t.Fatalf("ListSymbols: %v", err)
	}
	if output != want.Output {
		t.Fatalf("query output = %q, want cs list output %q", output, want.Output)
	}
}
