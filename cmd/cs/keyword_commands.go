package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	configpkg "codesight/pkg/config"
	"codesight/pkg/engine"
	"codesight/pkg/keyword"
	"github.com/spf13/cobra"
)

// errSearchMiss is returned after "No keyword matches" has been printed, so the
// command exits non-zero without a second error line or the usage text.
var errSearchMiss = errors.New("no keyword matches")

// keywordRoot is the worktree whose index a command works on. It is the
// project root from the .codesight config when one is found; otherwise the
// nearest ancestor of the target directory that holds a .git entry (a directory
// or, for a linked worktree, a file); otherwise the target directory itself.
// Result filters such as --path never change it. LSP, refs and the grep step
// keep their own root selection.
func keywordRoot() string {
	return keywordRootFor(currentConfig(), currentTargetDir())
}

// queryKeywordRoot is keywordRoot for the unified query. Its --path flag
// selects the target directory of LSP, refs and grep, but for the keyword index
// it is a result filter only, so the root comes from the working directory and
// the configuration found there, exactly as for `cs search`.
func queryKeywordRoot() string {
	workingDir, err := resolveCommandTargetDir("")
	if err != nil {
		return keywordRoot()
	}
	cfg := currentConfig()
	if workingDir != currentTargetDir() {
		if loaded, err := runtimeConfigForTarget(workingDir); err == nil {
			cfg = loaded
		}
	}
	return keywordRootFor(cfg, workingDir)
}

func keywordRootFor(cfg *configpkg.Config, target string) string {
	if cfg.ConfigDir != "" {
		if root, err := cfg.ResolvedProjectRoot(cfg.ConfigDir); err == nil {
			return root
		}
	}
	if root := findGitRoot(target); root != "" {
		return root
	}
	return target
}

// findGitRoot returns the nearest directory at or above dir that contains a
// .git entry, or "" when there is none. It walks the filesystem and does not
// run git.
func findGitRoot(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	for current := filepath.Clean(abs); ; {
		if _, err := os.Lstat(filepath.Join(current, ".git")); err == nil {
			return current
		}
		parent := filepath.Dir(current)
		if parent == current {
			return ""
		}
		current = parent
	}
}

func commandContext(cmd *cobra.Command) context.Context {
	if ctx := cmd.Context(); ctx != nil {
		return ctx
	}
	return context.Background()
}

func runSearch(cmd *cobra.Command, args []string) error {
	query := strings.Join(args, " ")

	ix, err := keyword.Open(keyword.Options{Root: keywordRoot()})
	if err != nil {
		cmd.SilenceUsage = true
		return fmt.Errorf("keyword search failed: %w", err)
	}
	defer func() { _ = ix.Close() }()

	opts := keyword.SearchOptions{
		Query:      query,
		Limit:      flagLimit,
		Extensions: splitExtensions(flagExt),
	}
	if scope := engine.ScopeRelativeToRoot(ix.Root(), flagSearchPath); scope != "" {
		opts.PathPrefixes = []string{scope}
	}

	result, err := ix.Search(commandContext(cmd), opts)
	if err != nil {
		cmd.SilenceUsage = true
		return fmt.Errorf("keyword search failed: %w", err)
	}
	if len(result.Files) == 0 {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "No keyword matches for `%s`.\n", query); err != nil {
			return err
		}
		cmd.SilenceErrors = true
		cmd.SilenceUsage = true
		return errSearchMiss
	}

	_, err = fmt.Fprint(cmd.OutOrStdout(), engine.RenderKeywordMatches(query, engine.KeywordReferences(result.Files), flagVerbose))
	return err
}

func splitExtensions(value string) []string {
	var extensions []string
	for _, ext := range strings.Split(value, ",") {
		if ext = strings.TrimSpace(ext); ext != "" {
			extensions = append(extensions, ext)
		}
	}
	return extensions
}

func runIndex(cmd *cobra.Command, args []string) error {
	root := keywordRoot()
	startIndexWarmupInBackground(currentConfig(), root, newLogger())

	ix, err := keyword.Open(keyword.Options{Root: root})
	if err != nil {
		cmd.SilenceUsage = true
		return fmt.Errorf("keyword index failed: %w", err)
	}
	defer func() { _ = ix.Close() }()

	start := time.Now()
	stats, err := ix.Refresh(commandContext(cmd), keyword.RefreshOptions{Force: flagForce})
	if err != nil {
		cmd.SilenceUsage = true
		return fmt.Errorf("keyword index failed: %w", err)
	}

	out := cmd.OutOrStdout()
	mode := "refreshed"
	if flagForce {
		mode = "refreshed (full rescan, every file hashed)"
	}
	if stats.Rebuilt {
		mode = "built"
	}
	fmt.Fprintf(out, "Indexed %s\n", ix.Root())
	fmt.Fprintf(out, "Index file:  %s\n", ix.Path())
	fmt.Fprintf(out, "Index:       %s in %s\n", mode, time.Since(start).Round(time.Millisecond))
	fmt.Fprintf(out, "Refresh:     scanned %d, unchanged %d, hashed %d, added %d, updated %d, removed %d, skipped %d\n",
		stats.Scanned, stats.Unchanged, stats.Hashed, stats.Added, stats.Updated, stats.Removed, stats.Skipped)
	return nil
}

func runStatus(cmd *cobra.Command, args []string) error {
	out := cmd.OutOrStdout()
	opts := keyword.Options{Root: keywordRoot()}

	st, err := keyword.ReadStatus(opts)
	if err != nil {
		cmd.SilenceUsage = true
		return fmt.Errorf("reading index status: %w", err)
	}

	fmt.Fprintf(out, "Worktree:     %s\n", st.Root)
	fmt.Fprintf(out, "Index file:   %s\n", st.IndexPath)
	if !st.Exists || st.FormatVersion == "" {
		fmt.Fprintln(out, "Status:       not indexed (run `cs index`, or any `cs search`, to build it)")
	} else {
		fmt.Fprintln(out, "Status:       indexed")
		fmt.Fprintf(out, "Files:        %d\n", st.Files)
		fmt.Fprintf(out, "Skipped:      %d (binary or over %s)\n", st.Skipped, formatBytes(keyword.DefaultMaxFileBytes))
		fmt.Fprintf(out, "Size:         %s\n", formatBytes(st.SizeBytes))
		fmt.Fprintf(out, "Reusable pages: %s (%.1f%% of database)\n", formatBytes(st.ReusableBytes()), st.ReusablePercent())
		if !st.LastRefresh.IsZero() {
			fmt.Fprintf(out, "Last refresh: %s (%s ago)\n",
				st.LastRefresh.UTC().Format("2006-01-02 15:04:05 UTC"), time.Since(st.LastRefresh).Round(time.Second))
		}
	}

	return printOtherIndexes(out, st.IndexPath)
}

// printOtherIndexes lists the index directories under the state directory that
// belong to other worktrees, flagging those whose worktree no longer exists.
func printOtherIndexes(out io.Writer, ownIndexPath string) error {
	infos, err := keyword.ListIndexes("")
	if err != nil {
		return fmt.Errorf("listing other indexes: %w", err)
	}
	var others []keyword.IndexInfo
	for _, info := range infos {
		if info.DBPath != ownIndexPath {
			others = append(others, info)
		}
	}
	if len(others) == 0 {
		return nil
	}

	fmt.Fprintf(out, "\nOther indexes (%d):\n", len(others))
	orphans := 0
	var orphanBytes int64
	for _, info := range others {
		root := info.Root
		if root == "" {
			root = info.Dir + " (worktree unknown)"
		}
		note := ""
		if info.Orphan {
			orphans++
			orphanBytes += info.SizeBytes
			note = "  (orphan: worktree no longer exists)"
		}
		fmt.Fprintf(out, "  %s%s  %s\n", root, note, formatBytes(info.SizeBytes))
		if info.Orphan {
			fmt.Fprintf(out, "    index directory: %s\n", info.Dir)
		}
	}
	if orphans > 0 {
		noun := "indexes"
		if orphans == 1 {
			noun = "index"
		}
		fmt.Fprintf(out, "Orphaned: %d %s, %s\n", orphans, noun, formatBytes(orphanBytes))
		fmt.Fprintln(out, "Remove them with `cs clear --orphans` (add --dry-run to preview).")
	}
	return nil
}

func runClear(cmd *cobra.Command, args []string) error {
	if flagOrphans {
		return runClearOrphans(cmd, args)
	}
	if flagDryRun {
		return errors.New("--dry-run can only be used with --orphans")
	}
	out := cmd.OutOrStdout()
	opts := keyword.Options{Root: keywordRoot()}

	removed, err := keyword.Clear(opts)
	if err != nil {
		cmd.SilenceUsage = true
		return fmt.Errorf("clearing index: %w", err)
	}
	st, err := keyword.ReadStatus(opts)
	if err != nil {
		return fmt.Errorf("resolving worktree: %w", err)
	}
	if !removed {
		_, err = fmt.Fprintf(out, "No index found for %s\n", st.Root)
		return err
	}
	_, err = fmt.Fprintf(out, "Cleared the index for %s\n", st.Root)
	return err
}

func formatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	value, suffix := float64(n), "B"
	for _, s := range []string{"KiB", "MiB", "GiB"} {
		value /= unit
		suffix = s
		if value < unit {
			break
		}
	}
	if value == float64(int64(value)) {
		return fmt.Sprintf("%d %s", int64(value), suffix)
	}
	return fmt.Sprintf("%.1f %s", value, suffix)
}
