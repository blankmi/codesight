package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	configpkg "codesight/pkg/config"
	"codesight/pkg/keyword"
	"github.com/spf13/cobra"
)

// canonical resolves symlinks so paths compare equal on platforms whose temp
// directory is a symlink.
func canonical(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("EvalSymlinks(%s): %v", path, err)
	}
	return resolved
}

func makeOldFile(t *testing.T, path, content string) {
	t.Helper()
	writeTestFile(t, path, content)
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}
}

func indexDirs(t *testing.T, stateDir string) []keyword.IndexInfo {
	t.Helper()
	infos, err := keyword.ListIndexes(stateDir)
	if err != nil {
		t.Fatalf("ListIndexes: %v", err)
	}
	return infos
}

func TestKeywordRootFromRepoSubdirectoryIsTheRepoRoot(t *testing.T) {
	_, stateDir := setupKeywordWorkspace(t, nil)
	repo := canonical(t, t.TempDir())
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	makeOldFile(t, filepath.Join(repo, "top.txt"), "top level file\n")
	makeOldFile(t, filepath.Join(repo, "pkg", "deep", "inner.txt"), "inner file\n")
	t.Chdir(filepath.Join(repo, "pkg", "deep"))

	if got := canonical(t, keywordRoot()); got != repo {
		t.Fatalf("keywordRoot() = %s, want the repo root %s", got, repo)
	}
	if _, err := runCommand(t, indexCmd, runIndex); err != nil {
		t.Fatalf("runIndex: %v", err)
	}
	infos := indexDirs(t, stateDir)
	if len(infos) != 1 || infos[0].Root != repo {
		t.Fatalf("indexes = %+v, want one index of %s", infos, repo)
	}
	if st, _ := keyword.ReadStatus(keyword.Options{Root: repo}); st.Files != 2 {
		t.Fatalf("indexed files = %d, want the whole repo (2)", st.Files)
	}

	// The same worktree from its top level uses the same index.
	t.Chdir(repo)
	if _, err := runCommand(t, indexCmd, runIndex); err != nil {
		t.Fatalf("runIndex: %v", err)
	}
	if infos := indexDirs(t, stateDir); len(infos) != 1 {
		t.Fatalf("indexes = %d after indexing from the root, want 1", len(infos))
	}
}

func TestKeywordRootOfALinkedWorktreeIsItsOwn(t *testing.T) {
	_, stateDir := setupKeywordWorkspace(t, nil)
	main := canonical(t, t.TempDir())
	linked := canonical(t, t.TempDir())
	if err := os.Mkdir(filepath.Join(main, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A linked worktree has a .git file, not a directory.
	writeTestFile(t, filepath.Join(linked, ".git"), "gitdir: "+filepath.Join(main, ".git", "worktrees", "linked")+"\n")
	makeOldFile(t, filepath.Join(main, "a.txt"), "main tree\n")
	makeOldFile(t, filepath.Join(linked, "sub", "b.txt"), "linked tree\n")

	t.Chdir(filepath.Join(linked, "sub"))
	if got := canonical(t, keywordRoot()); got != linked {
		t.Fatalf("keywordRoot() = %s, want the linked worktree %s", got, linked)
	}
	if _, err := runCommand(t, indexCmd, runIndex); err != nil {
		t.Fatalf("runIndex (linked): %v", err)
	}
	t.Chdir(main)
	if _, err := runCommand(t, indexCmd, runIndex); err != nil {
		t.Fatalf("runIndex (main): %v", err)
	}

	roots := map[string]bool{}
	for _, info := range indexDirs(t, stateDir) {
		roots[info.Root] = true
	}
	if len(roots) != 2 || !roots[main] || !roots[linked] {
		t.Fatalf("index roots = %v, want the main tree and the linked worktree", roots)
	}
}

func TestKeywordRootWithoutGitOrConfigKeepsTheTargetDirectory(t *testing.T) {
	setupKeywordWorkspace(t, nil)
	dir := canonical(t, t.TempDir())
	makeOldFile(t, filepath.Join(dir, "sub", "a.txt"), "plain tree\n")

	t.Chdir(filepath.Join(dir, "sub"))
	if got := canonical(t, keywordRoot()); got != filepath.Join(dir, "sub") {
		t.Fatalf("keywordRoot() = %s, want the working directory", got)
	}

	// A path argument still selects the directory, as before.
	runtimeTargetDir = dir
	if got := canonical(t, keywordRoot()); got != dir {
		t.Fatalf("keywordRoot() with a path argument = %s, want %s", got, dir)
	}
}

func TestKeywordRootPrefersTheCodesightProjectRootOverGit(t *testing.T) {
	setupKeywordWorkspace(t, nil)
	repo := canonical(t, t.TempDir())
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(repo, "services", "api")
	if err := os.MkdirAll(filepath.Join(project, ".codesight"), 0o755); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(project, "internal")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)

	cfg := configpkg.Defaults()
	cfg.ConfigDir = filepath.Join(project, ".codesight")
	runtimeConfig = cfg

	if got := canonical(t, keywordRoot()); got != project {
		t.Fatalf("keywordRoot() = %s, want the .codesight project root %s", got, project)
	}
}

func TestQueryPathFlagFiltersKeywordResultsWithoutAnIndexOfItsOwn(t *testing.T) {
	_, stateDir := setupKeywordWorkspace(t, nil)
	repo := canonical(t, t.TempDir())
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	makeOldFile(t, filepath.Join(repo, "sub", "inside.txt"), "alpha bravo charlie\n")
	makeOldFile(t, filepath.Join(repo, "other", "outside.txt"), "alpha bravo charlie\n")
	t.Chdir(repo)

	// `cs <query> --path sub` loads the target directory from --path.
	runtimeTargetDir = filepath.Join(repo, "sub")

	// Words in another order are no literal substring, so the keyword step answers.
	output, err := executeQueryCommand(context.Background(), queryCommandOptions{
		Query: "charlie alpha bravo",
		Path:  "sub",
		Depth: 1,
		Mode:  "text",
	})
	if err != nil {
		t.Fatalf("executeQueryCommand: %v\n%s", err, output)
	}
	if !strings.Contains(output, "sub/inside.txt") || strings.Contains(output, "other/outside.txt") {
		t.Errorf("--path must filter the keyword results:\n%s", output)
	}

	infos := indexDirs(t, stateDir)
	if len(infos) != 1 || infos[0].Root != repo {
		t.Fatalf("indexes = %+v, want one index of the repo root, none for sub", infos)
	}
	if st, _ := keyword.ReadStatus(keyword.Options{Root: repo}); st.Files != 2 {
		t.Fatalf("indexed files = %d, want the whole repo (2): the filter must not narrow the scan", st.Files)
	}
}

// executeQueryThroughCLI runs `cs <args>` through the root command, so the
// target directory and configuration are resolved from the real flags.
func executeQueryThroughCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	resetFlags := func() {
		for _, cmd := range []*cobra.Command{rootCmd, queryCmd} {
			for _, name := range []string{"path", "depth", "budget", "mode"} {
				if f := cmd.Flags().Lookup(name); f != nil {
					_ = f.Value.Set(f.DefValue)
					f.Changed = false
				}
			}
		}
	}
	resetFlags()
	t.Cleanup(func() {
		resetFlags()
		rootCmd.SetArgs(nil)
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
		queryCmd.SilenceErrors, queryCmd.SilenceUsage = false, false
		rootCmd.SilenceErrors, rootCmd.SilenceUsage = false, false
	})

	var stdout, stderr bytes.Buffer
	rootCmd.SetOut(&stdout)
	rootCmd.SetErr(&stderr)
	rootCmd.SetArgs(args)
	_, err := rootCmd.ExecuteC()
	return stdout.String(), err
}

func TestQueryPathFlagNeverMovesTheKeywordRootOrBypassesIgnores(t *testing.T) {
	// `cs <query>` is run as `cs query <query>` by main.
	args := []string{"query", "specialtoken absentzz", "--mode", "text", "--path", "sub"}
	for _, layout := range []string{"plain directory", "nested git root"} {
		t.Run(layout, func(t *testing.T) {
			_, stateDir := setupKeywordWorkspace(t, nil)
			top := canonical(t, t.TempDir())
			makeOldFile(t, filepath.Join(top, ".csignore"), "sub/\n")
			makeOldFile(t, filepath.Join(top, "sub", "demo.txt"), "specialtoken\n")
			makeOldFile(t, filepath.Join(top, "kept.txt"), "nothing to find\n")
			if layout == "nested git root" {
				if err := os.Mkdir(filepath.Join(top, ".git"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(filepath.Join(top, "sub", ".git"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			t.Chdir(top)

			// The same query through `cs search` is the reference: sub/ is ignored.
			searchOut, searchErr := runCommand(t, searchCmd, runSearch, "specialtoken absentzz")
			if !errors.Is(searchErr, errSearchMiss) || strings.Contains(searchOut, "demo.txt") {
				t.Fatalf("reference `cs search` = %q, %v; want a miss", searchOut, searchErr)
			}

			output, _ := executeQueryThroughCLI(t, args...)
			if strings.Contains(output, "demo.txt") {
				t.Errorf("--path reached an ignored file:\n%s", output)
			}
			infos := indexDirs(t, stateDir)
			if len(infos) != 1 || infos[0].Root != top {
				t.Fatalf("indexes = %+v, want exactly one, of %s", infos, top)
			}
		})
	}
}

func TestQueryKeywordRootUsesTheWorkingDirectoryConfigNotThePathTarget(t *testing.T) {
	setupKeywordWorkspace(t, nil)
	top := canonical(t, t.TempDir())
	nested := filepath.Join(top, "sub", "nested")
	makeOldFile(t, filepath.Join(top, ".codesight", "config.toml"), "")
	makeOldFile(t, filepath.Join(nested, ".codesight", "config.toml"), "")
	t.Chdir(top)

	// --path points into a directory with a project of its own, so the
	// runtime configuration is that one; the keyword root still comes from
	// where the command runs.
	cfg, err := runtimeConfigForTarget(nested)
	if err != nil {
		t.Fatalf("runtimeConfigForTarget: %v", err)
	}
	runtimeConfig, runtimeTargetDir = cfg, nested
	if got := canonical(t, resolvedProjectRootForTarget(nested)); got != nested {
		t.Fatalf("test setup: project root of the target = %s, want %s", got, nested)
	}

	if got := canonical(t, queryKeywordRoot()); got != top {
		t.Fatalf("queryKeywordRoot() = %s, want the project of the working directory %s", got, top)
	}
}
