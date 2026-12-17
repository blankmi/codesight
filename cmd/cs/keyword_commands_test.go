package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"codesight/pkg/keyword"
	"github.com/spf13/cobra"
)

// setupKeywordWorkspace makes a temporary worktree the working directory with
// a state directory of its own, and returns both.
func setupKeywordWorkspace(t *testing.T, files map[string]string) (root, stateDir string) {
	t.Helper()
	setupQueryWorkspace(t)
	stateDir = t.TempDir()
	t.Setenv("CODESIGHT_STATE_DIR", stateDir)
	// An unreachable vector store must not matter to any of these commands.
	t.Setenv("CODESIGHT_DB_ADDRESS", "127.0.0.1:1")

	root, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	root, _ = filepath.EvalSymlinks(root)
	// Start from exactly the given files, with modification times old enough
	// that the racy-edit guard does not hash them again on the next refresh.
	if err := os.Remove(filepath.Join(root, "notes.txt")); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	for rel, content := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		writeTestFile(t, path, content)
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatalf("Chtimes: %v", err)
		}
	}

	previousLimit, previousExt, previousPath, previousForce := flagLimit, flagExt, flagSearchPath, flagForce
	flagLimit, flagExt, flagSearchPath, flagForce = 10, "", "", false
	t.Cleanup(func() {
		flagLimit, flagExt, flagSearchPath, flagForce = previousLimit, previousExt, previousPath, previousForce
		for _, c := range []*cobra.Command{searchCmd, indexCmd, statusCmd, clearCmd} {
			c.SilenceErrors, c.SilenceUsage = false, false
			c.SetOut(nil)
		}
	})
	return root, stateDir
}

func runCommand(t *testing.T, cmd *cobra.Command, fn func(*cobra.Command, []string) error, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	cmd.SetOut(&out)
	err := fn(cmd, args)
	return out.String(), err
}

var searchFixture = map[string]string{
	"svc/server.go":        "package svc\n\nfunc (s *Server) Handle() {\n\tneedle := 1\n\t_ = needle\n}\n",
	"svc/helper.py":        "needle = 1\n",
	"docs/needle_guide.md": "nothing relevant\n",
}

func indexedFileCount(t *testing.T, root string) int {
	t.Helper()
	st, err := keyword.ReadStatus(keyword.Options{Root: root})
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	return st.Files
}

func TestSearchCommandPrintsRankedFilesWithLinesSymbolsAndSource(t *testing.T) {
	setupKeywordWorkspace(t, searchFixture)

	out, err := runCommand(t, searchCmd, runSearch, "needle")
	if err != nil {
		t.Fatalf("runSearch: %v\n%s", err, out)
	}
	for _, want := range []string{
		"source: keyword (ranked files)",
		"svc/server.go  (lines 4-5)  Handle (method)\n",
		"  :4  needle := 1\n",
		"svc/helper.py  (lines 1)\n",
		"docs/needle_guide.md  (path match)\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestSearchCommandFiltersApplyToResultsAndNeverToTheScan(t *testing.T) {
	root, _ := setupKeywordWorkspace(t, searchFixture)

	flagExt = "go, .py"
	out, err := runCommand(t, searchCmd, runSearch, "needle")
	if err != nil {
		t.Fatalf("runSearch: %v", err)
	}
	if strings.Contains(out, "needle_guide.md") || !strings.Contains(out, "svc/server.go") || !strings.Contains(out, "svc/helper.py") {
		t.Errorf("--ext filter output:\n%s", out)
	}

	flagExt, flagSearchPath = "", "docs"
	out, err = runCommand(t, searchCmd, runSearch, "needle")
	if err != nil {
		t.Fatalf("runSearch: %v", err)
	}
	if !strings.Contains(out, "docs/needle_guide.md") || strings.Contains(out, "svc/") {
		t.Errorf("--path filter output:\n%s", out)
	}

	flagSearchPath = filepath.Join(root, "svc")
	flagLimit = 1
	out, err = runCommand(t, searchCmd, runSearch, "needle")
	if err != nil || strings.Contains(out, "docs/") || strings.Count(out, "(lines") != 1 {
		t.Errorf("absolute --path with --limit 1 (err %v):\n%s", err, out)
	}

	if got := indexedFileCount(t, root); got != 3 {
		t.Fatalf("indexed files = %d after filtered searches, want all 3", got)
	}
}

func TestSearchCommandNoResultsExitsOneWithAMessage(t *testing.T) {
	setupKeywordWorkspace(t, searchFixture)

	out, err := runCommand(t, searchCmd, runSearch, "zebra")
	if !errors.Is(err, errSearchMiss) {
		t.Fatalf("error = %v, want errSearchMiss", err)
	}
	if !strings.Contains(out, "No keyword matches for `zebra`.") {
		t.Errorf("output = %q", out)
	}
	if !searchCmd.SilenceErrors || !searchCmd.SilenceUsage {
		t.Error("a miss must not print a second error line or the usage text")
	}
}

func TestSearchCommandRefreshFailureIsAClearErrorNotOldResults(t *testing.T) {
	skipIfRoot(t)
	root, _ := setupKeywordWorkspace(t, searchFixture)
	if _, err := runCommand(t, searchCmd, runSearch, "needle"); err != nil {
		t.Fatalf("first search: %v", err)
	}

	locked := filepath.Join(root, "svc")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	out, err := runCommand(t, searchCmd, runSearch, "needle")
	if err == nil || errors.Is(err, errSearchMiss) {
		t.Fatalf("error = %v, want a refresh failure", err)
	}
	for _, want := range []string{"keyword search failed", "incomplete scan", "svc"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
	if out != "" {
		t.Errorf("results printed despite the failed refresh:\n%s", out)
	}
	if !searchCmd.SilenceUsage {
		t.Error("a runtime failure must not print the usage text")
	}
}

func TestSearchCommandQueryWithoutSearchableTermsIsAnError(t *testing.T) {
	setupKeywordWorkspace(t, searchFixture)

	_, err := runCommand(t, searchCmd, runSearch, "* ?")
	if err == nil || !strings.Contains(err.Error(), "query has no searchable terms") {
		t.Fatalf("error = %v", err)
	}
}

func TestSearchPathFlagIsAFilterNotTheProjectRoot(t *testing.T) {
	if err := searchCmd.Flags().Set("path", "svc"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	t.Cleanup(func() { _ = searchCmd.Flags().Set("path", "") })

	got, err := commandTargetPath(searchCmd, nil)
	if err != nil || got != "" {
		t.Fatalf("commandTargetPath(search) = %q, %v; --path must not pick the index root", got, err)
	}
}

func TestIndexCommandBuildsAndPrintsRefreshCounters(t *testing.T) {
	root, _ := setupKeywordWorkspace(t, searchFixture)

	out, err := runCommand(t, indexCmd, runIndex)
	if err != nil {
		t.Fatalf("runIndex: %v", err)
	}
	for _, want := range []string{"Indexed " + root, "Index file:", "scanned 3, unchanged 0, hashed 3, added 3, updated 0, removed 0, skipped 0"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}

	out, err = runCommand(t, indexCmd, runIndex)
	if err != nil || !strings.Contains(out, "scanned 3, unchanged 3, hashed 0, added 0, updated 0, removed 0, skipped 0") {
		t.Errorf("warm refresh (err %v):\n%s", err, out)
	}

	flagForce = true
	out, err = runCommand(t, indexCmd, runIndex)
	if err != nil || !strings.Contains(out, "scanned 3, unchanged 0, hashed 3, added 0, updated 0, removed 0, skipped 0") {
		t.Errorf("forced refresh (err %v):\n%s", err, out)
	}
}

func TestIndexCommandRejectsTheRemovedBranchAndCommitFlags(t *testing.T) {
	for _, flag := range []string{"--branch", "--commit"} {
		err := indexCmd.ParseFlags([]string{flag, "x"})
		if err == nil || !strings.Contains(err.Error(), "unknown flag: "+flag) {
			t.Errorf("%s: error = %v, want cobra's unknown-flag error", flag, err)
		}
	}
	if indexCmd.Flags().Lookup("force") == nil {
		t.Error("--force must remain")
	}
}

func TestStatusCommandDoesNotCreateAnIndex(t *testing.T) {
	root, stateDir := setupKeywordWorkspace(t, searchFixture)

	out, err := runCommand(t, statusCmd, runStatus)
	if err != nil {
		t.Fatalf("runStatus: %v", err)
	}
	for _, want := range []string{"Worktree:", root, "Status:", "not indexed", "Index file:", stateDir} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if entries, _ := os.ReadDir(stateDir); len(entries) != 0 {
		t.Fatalf("status created state: %v", entries)
	}
}

func TestStatusCommandReportsTheIndexAndOtherIndexesWithOrphans(t *testing.T) {
	root, _ := setupKeywordWorkspace(t, searchFixture)
	if _, err := runCommand(t, indexCmd, runIndex); err != nil {
		t.Fatalf("runIndex: %v", err)
	}

	otherLive := t.TempDir()
	writeTestFile(t, filepath.Join(otherLive, "a.go"), "package a\n")
	orphan := t.TempDir()
	writeTestFile(t, filepath.Join(orphan, "b.go"), "package b\n")
	for _, dir := range []string{otherLive, orphan} {
		ix, err := keyword.Open(keyword.Options{Root: dir})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if _, err := ix.Refresh(t.Context(), keyword.RefreshOptions{}); err != nil {
			t.Fatalf("Refresh: %v", err)
		}
		_ = ix.Close()
	}
	orphanCanonical, _ := filepath.EvalSymlinks(orphan)
	if err := os.RemoveAll(orphan); err != nil {
		t.Fatalf("RemoveAll: %v", err)
	}

	out, err := runCommand(t, statusCmd, runStatus)
	if err != nil {
		t.Fatalf("runStatus: %v", err)
	}
	var orphanDir string
	var orphanSize int64
	otherCanonical, _ := filepath.EvalSymlinks(otherLive)
	var liveDir string
	for _, info := range indexDirs(t, os.Getenv("CODESIGHT_STATE_DIR")) {
		switch info.Root {
		case orphanCanonical:
			orphanDir, orphanSize = info.Dir, info.SizeBytes
		case otherCanonical:
			liveDir = info.Dir
		}
	}
	for _, want := range []string{
		"indexed", "Files:", "3", "Skipped:", "Size:",
		"Reusable pages: 0 B (0.0% of database)",
		"Last refresh:", "Other indexes",
		orphanCanonical + "  (orphan: worktree no longer exists)",
		"index directory: " + orphanDir,
		"Orphaned: 1 index, " + formatBytes(orphanSize),
		"cs clear --orphans` (add --dry-run to preview)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	// Only orphans get a directory line, and no line tells the reader to
	// delete directories that include live worktrees.
	if strings.Contains(out, liveDir) || strings.Contains(out, "Delete a directory") {
		t.Errorf("live index directory shown or ambiguous deletion advice present:\n%s", out)
	}
	if !strings.Contains(out, otherCanonical) || strings.Contains(out, otherCanonical+"  (orphan") {
		t.Errorf("live index not listed as live:\n%s", out)
	}
	if strings.Count(out, root) < 1 {
		t.Errorf("own worktree missing:\n%s", out)
	}
}

func TestClearCommandRemovesOnlyThisWorktreesIndexWithoutContactingAStore(t *testing.T) {
	root, stateDir := setupKeywordWorkspace(t, searchFixture)
	other := t.TempDir()
	writeTestFile(t, filepath.Join(other, "a.go"), "package a\n")
	ix, err := keyword.Open(keyword.Options{Root: other})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := ix.Refresh(t.Context(), keyword.RefreshOptions{}); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	_ = ix.Close()
	if _, err := runCommand(t, indexCmd, runIndex); err != nil {
		t.Fatalf("runIndex: %v", err)
	}

	out, err := runCommand(t, clearCmd, runClear)
	if err != nil {
		t.Fatalf("runClear: %v", err)
	}
	if !strings.Contains(out, "Cleared the index for "+root) {
		t.Errorf("output = %q", out)
	}
	if st, _ := keyword.ReadStatus(keyword.Options{Root: root}); st.Exists {
		t.Error("this worktree's index still exists")
	}
	if st, _ := keyword.ReadStatus(keyword.Options{Root: other}); !st.Exists {
		t.Error("another worktree's index was removed")
	}
	if entries, _ := os.ReadDir(filepath.Join(stateDir, "index")); len(entries) != 1 {
		t.Errorf("index dirs = %d, want 1", len(entries))
	}

	out, err = runCommand(t, clearCmd, runClear)
	if err != nil || !strings.Contains(out, "No index found for "+root) {
		t.Errorf("clear without an index (err %v): %q", err, out)
	}
}

func TestSymbolQueryNeverCreatesTheIndex(t *testing.T) {
	_, stateDir := setupKeywordWorkspace(t, map[string]string{"sample.go": "package sample\n\nfunc NormalizeRefKind() {}\n"})

	if _, err := executeQueryCommand(t.Context(), queryCommandOptions{Query: "NormalizeRefKind", Depth: 1}); err != nil {
		t.Fatalf("executeQueryCommand: %v", err)
	}
	if entries, _ := os.ReadDir(stateDir); len(entries) != 0 {
		t.Fatalf("a symbol query created state: %v", entries)
	}
}
