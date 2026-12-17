package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"codesight/pkg/keyword"
	"github.com/spf13/cobra"
)

// executeClear runs `cs clear <args>` through the root command, so flag and
// argument validation is exercised as on the command line.
func executeClear(t *testing.T, args ...string) (stdout string, err error) {
	t.Helper()
	reset := func() {
		for _, name := range []string{"orphans", "dry-run"} {
			if f := clearCmd.Flags().Lookup(name); f != nil {
				_ = f.Value.Set(f.DefValue)
				f.Changed = false
			}
		}
	}
	reset()
	t.Cleanup(func() {
		reset()
		rootCmd.SetArgs(nil)
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
		for _, c := range []*cobra.Command{rootCmd, clearCmd} {
			c.SilenceErrors, c.SilenceUsage = false, false
		}
	})
	var out, errOut bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&errOut)
	rootCmd.SetArgs(append([]string{"clear"}, args...))
	_, err = rootCmd.ExecuteC()
	return out.String(), err
}

// indexWorktree builds the index of a new worktree and returns its canonical root.
func indexWorktree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := canonical(t, t.TempDir())
	for rel, content := range files {
		writeTestFile(t, filepath.Join(dir, rel), content)
	}
	ix, err := keyword.Open(keyword.Options{Root: dir})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := ix.Refresh(t.Context(), keyword.RefreshOptions{}); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	_ = ix.Close()
	return dir
}

func indexInfoFor(t *testing.T, root string) (keyword.IndexInfo, bool) {
	t.Helper()
	for _, info := range indexDirs(t, os.Getenv("CODESIGHT_STATE_DIR")) {
		if info.Root == root {
			return info, true
		}
	}
	return keyword.IndexInfo{}, false
}

func TestClearOrphansRemovesOnlyOrphansAndPrintsRootDirSizeAndTotal(t *testing.T) {
	root, _ := setupKeywordWorkspace(t, searchFixture)
	if _, err := runCommand(t, indexCmd, runIndex); err != nil {
		t.Fatalf("runIndex: %v", err)
	}
	live := indexWorktree(t, map[string]string{"a.go": "package a\n"})
	orphanA := indexWorktree(t, map[string]string{"b.go": "package b\n"})
	orphanB := indexWorktree(t, map[string]string{"c.go": strings.Repeat("package c\n", 500)})
	infoA, _ := indexInfoFor(t, orphanA)
	infoB, _ := indexInfoFor(t, orphanB)
	for _, dir := range []string{orphanA, orphanB} {
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
	}

	out, err := executeClear(t, "--orphans")
	if err != nil {
		t.Fatalf("clear --orphans: %v", err)
	}
	for _, want := range []string{
		"Removed index for " + orphanA, "index directory: " + infoA.Dir, "size: " + formatBytes(infoA.SizeBytes),
		"Removed index for " + orphanB, "index directory: " + infoB.Dir, "size: " + formatBytes(infoB.SizeBytes),
		"Removed 2 orphaned indexes, " + formatBytes(infoA.SizeBytes+infoB.SizeBytes),
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if _, ok := indexInfoFor(t, orphanA); ok {
		t.Error("orphan A still listed")
	}
	if _, ok := indexInfoFor(t, orphanB); ok {
		t.Error("orphan B still listed")
	}
	if _, ok := indexInfoFor(t, live); !ok {
		t.Error("the index of a live worktree was removed")
	}
	if st, _ := keyword.ReadStatus(keyword.Options{Root: root}); !st.Exists || st.Files != 3 {
		t.Errorf("the current worktree's index was touched: %+v", st)
	}

	out, err = executeClear(t, "--orphans")
	if err != nil || !strings.Contains(out, "No orphaned indexes found") {
		t.Errorf("second run (err %v): %q", err, out)
	}
}

func TestClearOrphansDryRunListsAndDeletesNothing(t *testing.T) {
	setupKeywordWorkspace(t, searchFixture)
	orphan := indexWorktree(t, map[string]string{"b.go": "package b\n"})
	info, _ := indexInfoFor(t, orphan)
	if err := os.RemoveAll(orphan); err != nil {
		t.Fatal(err)
	}

	out, err := executeClear(t, "--orphans", "--dry-run")
	if err != nil {
		t.Fatalf("clear --orphans --dry-run: %v", err)
	}
	for _, want := range []string{
		"Would remove index for " + orphan + " (if not busy or unreadable at removal)",
		"index directory: " + info.Dir, "size: " + formatBytes(info.SizeBytes),
		"Candidates for removal: 1 orphaned index, " + formatBytes(info.SizeBytes),
		"dry run: nothing was deleted; lock and database checks happen at removal",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Removed ") {
		t.Errorf("dry run claims to have removed something:\n%s", out)
	}
	if _, ok := indexInfoFor(t, orphan); !ok {
		t.Error("dry run deleted the index")
	}
}

func TestClearOrphansWithNothingToRemoveSaysSoAndSucceeds(t *testing.T) {
	setupKeywordWorkspace(t, searchFixture)
	for _, args := range [][]string{{"--orphans"}, {"--orphans", "--dry-run"}} {
		out, err := executeClear(t, args...)
		if err != nil || !strings.Contains(out, "No orphaned indexes found") {
			t.Errorf("%v: err %v, output %q", args, err, out)
		}
	}
}

func TestClearOrphansReportsSkippedDirectoriesAndKeepsThem(t *testing.T) {
	_, stateDir := setupKeywordWorkspace(t, searchFixture)
	dir := filepath.Join(stateDir, "index", strings.Repeat("a", 32))
	writeTestFile(t, filepath.Join(dir, "index.db"), "not a database")
	writeTestFile(t, filepath.Join(dir, "root"), "relative/path")

	out, err := executeClear(t, "--orphans")
	if err != nil {
		t.Fatalf("clear --orphans: %v", err)
	}
	for _, want := range []string{"Skipped " + dir, "not an absolute path", "No orphaned indexes removed", "Skipped 1 index directory"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "index.db")); err != nil {
		t.Errorf("skipped index was deleted: %v", err)
	}
}

func TestClearOrphansReportsADirectoryKeptForUnknownFiles(t *testing.T) {
	setupKeywordWorkspace(t, searchFixture)
	orphan := indexWorktree(t, map[string]string{"b.go": "package b\n"})
	info, _ := indexInfoFor(t, orphan)
	writeTestFile(t, filepath.Join(info.Dir, "notes.txt"), "mine")
	if err := os.RemoveAll(orphan); err != nil {
		t.Fatal(err)
	}

	out, err := executeClear(t, "--orphans")
	if err != nil {
		t.Fatalf("clear --orphans: %v", err)
	}
	if !strings.Contains(out, "kept the directory: it holds other files (notes.txt)") {
		t.Errorf("output:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(info.Dir, "notes.txt")); err != nil {
		t.Errorf("unknown file was deleted: %v", err)
	}
}

func TestClearUsageErrors(t *testing.T) {
	root, _ := setupKeywordWorkspace(t, searchFixture)
	if _, err := runCommand(t, indexCmd, runIndex); err != nil {
		t.Fatalf("runIndex: %v", err)
	}
	orphan := indexWorktree(t, map[string]string{"b.go": "package b\n"})
	if err := os.RemoveAll(orphan); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		args []string
		want string
	}{
		{"path with --orphans", []string{"--orphans", t.TempDir()}, "--orphans does not take a path argument"},
		{"--dry-run alone", []string{"--dry-run"}, "--dry-run can only be used with --orphans"},
		{"--dry-run with a path", []string{"--dry-run", t.TempDir()}, "--dry-run can only be used with --orphans"},
		{"unknown flag", []string{"--orphan"}, "unknown flag"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := executeClear(t, tc.args...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q (output %q)", err, tc.want, out)
			}
		})
	}
	// None of the rejected calls cleared anything.
	if st, _ := keyword.ReadStatus(keyword.Options{Root: root}); !st.Exists {
		t.Error("a rejected call cleared the current worktree's index")
	}
	if _, ok := indexInfoFor(t, orphan); !ok {
		t.Error("a rejected call removed an orphan")
	}
}

func TestClearWithoutOrphansStillClearsOnlyThisWorktree(t *testing.T) {
	root, _ := setupKeywordWorkspace(t, searchFixture)
	if _, err := runCommand(t, indexCmd, runIndex); err != nil {
		t.Fatalf("runIndex: %v", err)
	}
	orphan := indexWorktree(t, map[string]string{"b.go": "package b\n"})
	if err := os.RemoveAll(orphan); err != nil {
		t.Fatal(err)
	}

	out, err := executeClear(t)
	if err != nil || !strings.Contains(out, "Cleared the index for "+root) {
		t.Fatalf("clear (err %v): %q", err, out)
	}
	if _, ok := indexInfoFor(t, orphan); !ok {
		t.Error("a plain clear removed an orphan")
	}
}

func TestSearchIndexAndStatusNeverSweepOrphans(t *testing.T) {
	setupKeywordWorkspace(t, searchFixture)
	orphan := indexWorktree(t, map[string]string{"b.go": "package b\n"})
	if err := os.RemoveAll(orphan); err != nil {
		t.Fatal(err)
	}

	if _, err := runCommand(t, indexCmd, runIndex); err != nil {
		t.Fatalf("runIndex: %v", err)
	}
	if _, err := runCommand(t, searchCmd, runSearch, "needle"); err != nil {
		t.Fatalf("runSearch: %v", err)
	}
	if _, err := runCommand(t, statusCmd, runStatus); err != nil {
		t.Fatalf("runStatus: %v", err)
	}
	if _, ok := indexInfoFor(t, orphan); !ok {
		t.Error("an orphan was removed without `cs clear --orphans`")
	}
}
