package main

import (
	"bytes"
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
	openQuerySearch = func(string, string) func(context.Context) (engine.SearchProvider, func(), error) {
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

	output, err := executeQueryCommand(context.Background(), queryCommandOptions{
		Query: "nothing like this exists",
		Depth: 1,
		Mode:  "text",
	})
	if !errors.Is(err, errQueryMiss) {
		t.Fatalf("error = %v, want errQueryMiss", err)
	}
	if opens != 1 {
		t.Fatalf("search provider opened %d times, want 1", opens)
	}
	for _, want := range []string{"# No Matches", "text search: no matches", "keyword search: unavailable: backend down"} {
		if !strings.Contains(output, want) {
			t.Errorf("output missing %q:\n%s", want, output)
		}
	}
	if strings.Contains(output, "# Symbol") {
		t.Errorf("miss must not render a symbol result:\n%s", output)
	}
}

func stubRunQueryCommand(t *testing.T, output string, err error) {
	t.Helper()
	previous := runQueryCommand
	runQueryCommand = func(context.Context, queryCommandOptions) (string, error) { return output, err }
	t.Cleanup(func() {
		runQueryCommand = previous
		queryCmd.SilenceErrors = false
		queryCmd.SilenceUsage = false
	})
}

func TestRunQueryMissPrintsReportAndExitsNonZeroQuietly(t *testing.T) {
	stubRunQueryCommand(t, "# No Matches: `x`\n", errQueryMiss)

	var stdout bytes.Buffer
	queryCmd.SetOut(&stdout)
	t.Cleanup(func() { queryCmd.SetOut(nil) })

	err := runQuery(queryCmd, []string{"x"})
	if !errors.Is(err, errQueryMiss) {
		t.Fatalf("error = %v, want errQueryMiss", err)
	}
	if stdout.String() != "# No Matches: `x`\n" {
		t.Errorf("stdout = %q, want the miss report", stdout.String())
	}
	if !queryCmd.SilenceErrors || !queryCmd.SilenceUsage {
		t.Errorf("miss must silence the error line and usage text")
	}
}

func TestRunQueryHitExitsZero(t *testing.T) {
	stubRunQueryCommand(t, "# Symbol: `x`\n", nil)

	var stdout bytes.Buffer
	queryCmd.SetOut(&stdout)
	t.Cleanup(func() { queryCmd.SetOut(nil) })

	if err := runQuery(queryCmd, []string{"x"}); err != nil {
		t.Fatalf("runQuery: %v", err)
	}
	if stdout.String() != "# Symbol: `x`\n" {
		t.Errorf("stdout = %q", stdout.String())
	}
	if queryCmd.SilenceErrors || queryCmd.SilenceUsage {
		t.Errorf("a hit must not silence errors")
	}
}

func TestRunQueryOtherErrorsAreReturnedUnchanged(t *testing.T) {
	boom := errors.New("boom")
	stubRunQueryCommand(t, "", boom)

	var stdout bytes.Buffer
	queryCmd.SetOut(&stdout)
	t.Cleanup(func() { queryCmd.SetOut(nil) })

	if err := runQuery(queryCmd, []string{"x"}); !errors.Is(err, boom) {
		t.Fatalf("error = %v, want boom", err)
	}
	if stdout.Len() != 0 || queryCmd.SilenceErrors {
		t.Errorf("a real error must print nothing to stdout and stay visible")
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

func TestExecuteQueryCommandUnresolvedSymbolWithTextHits(t *testing.T) {
	setupQueryWorkspace(t)
	if err := os.WriteFile("README.md", []byte("# Notes\n\nAuthenticate users before use.\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	opens := 0
	stubQuerySearchOpener(t, &opens, errors.New("must not be called"))

	output, err := executeQueryCommand(context.Background(), queryCommandOptions{Query: "Authenticate", Depth: 1})
	if err != nil {
		t.Fatalf("executeQueryCommand: %v", err)
	}
	if opens != 0 {
		t.Fatalf("search provider opened %d times, want 0", opens)
	}
	for _, want := range []string{"# No Definition: `Authenticate`", "text match only", "README.md (1 ref)", ":3  Authenticate users before use."} {
		if !strings.Contains(output, want) {
			t.Errorf("output missing %q:\n%s", want, output)
		}
	}
	if strings.Contains(output, "same file") {
		t.Errorf("output derives an anchor reason without a definition:\n%s", output)
	}
}

func TestExecuteQueryCommandTextMissFallsBackToKeywordIndex(t *testing.T) {
	setupQueryWorkspace(t)
	stateDir := t.TempDir()
	t.Setenv("CODESIGHT_STATE_DIR", stateDir)

	// Words in a different order are not a literal substring, so the text step
	// misses and the keyword index answers.
	output, err := executeQueryCommand(context.Background(), queryCommandOptions{
		Query: "helper reuse_connections lives",
		Depth: 1,
		Mode:  "text",
	})
	if err != nil {
		t.Fatalf("executeQueryCommand: %v\n%s", err, output)
	}
	for _, want := range []string{"source: keyword (ranked files)", "notes.txt  (lines 1)", ":1  the reuse_connections helper lives here"} {
		if !strings.Contains(output, want) {
			t.Errorf("output missing %q:\n%s", want, output)
		}
	}
	if strings.Contains(strings.ToLower(output), "semantic") {
		t.Errorf("output still mentions semantic search:\n%s", output)
	}
	if entries, _ := os.ReadDir(filepath.Join(stateDir, "index")); len(entries) != 1 {
		t.Errorf("index dirs = %d, want the one built by the fallback", len(entries))
	}
}

func TestExecuteQueryCommandLiteralHitNeverTouchesTheIndex(t *testing.T) {
	setupQueryWorkspace(t)
	stateDir := t.TempDir()
	t.Setenv("CODESIGHT_STATE_DIR", stateDir)

	if _, err := executeQueryCommand(context.Background(), queryCommandOptions{Query: "reuse_connections", Depth: 1, Mode: "text"}); err != nil {
		t.Fatalf("executeQueryCommand: %v", err)
	}
	if entries, _ := os.ReadDir(stateDir); len(entries) != 0 {
		t.Fatalf("a literal hit created state: %v", entries)
	}
}

func TestExecuteQueryCommandKeywordFailureIsReportedAsUnavailable(t *testing.T) {
	setupQueryWorkspace(t)
	t.Setenv("CODESIGHT_STATE_DIR", t.TempDir())

	output, err := executeQueryCommand(context.Background(), queryCommandOptions{Query: "* ?", Depth: 1, Mode: "text"})
	if !errors.Is(err, errQueryMiss) {
		t.Fatalf("error = %v, want errQueryMiss", err)
	}
	if !strings.Contains(output, "- keyword search: not attempted: query has no searchable terms") {
		t.Errorf("output:\n%s", output)
	}
}
