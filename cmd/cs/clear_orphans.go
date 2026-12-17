package main

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"codesight/pkg/keyword"
	"github.com/spf13/cobra"
)

var (
	flagOrphans bool
	flagDryRun  bool
)

func init() {
	clearCmd.Flags().BoolVar(&flagOrphans, "orphans", false,
		"remove the indexes of worktrees that no longer exist, and nothing else (takes no path)")
	clearCmd.Flags().BoolVar(&flagDryRun, "dry-run", false, "with --orphans: list what would be removed without deleting anything")
}

// runClearOrphans removes the indexes of deleted worktrees. The index of the
// current worktree is never selected: its root exists, and it is not cleared in
// the same call.
func runClearOrphans(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return errors.New("--orphans does not take a path argument; it removes orphaned indexes only and never the index of a worktree")
	}

	report, err := keyword.ClearOrphans(keyword.OrphanOptions{DryRun: flagDryRun})
	if err != nil {
		cmd.SilenceUsage = true
		return fmt.Errorf("clearing orphaned indexes: %w", err)
	}
	return printOrphanReport(cmd.OutOrStdout(), report, flagDryRun)
}

func printOrphanReport(out io.Writer, report keyword.OrphanReport, dryRun bool) error {
	var b strings.Builder
	// The preview never opens a database, so it cannot know that an index is
	// busy or unreadable; the removal skips those.
	verb, qualifier, summaryVerb := "Removed", "", "Removed"
	if dryRun {
		verb, qualifier, summaryVerb = "Would remove", " (if not busy or unreadable at removal)", "Candidates for removal:"
	}

	for _, o := range report.Orphans {
		fmt.Fprintf(&b, "%s index for %s%s\n", verb, o.Root, qualifier)
		fmt.Fprintf(&b, "  index directory: %s\n", o.Dir)
		fmt.Fprintf(&b, "  size: %s\n", formatBytes(o.SizeBytes))
		if o.DirKept {
			fmt.Fprintf(&b, "  kept the directory: it holds other files (%s)\n", strings.Join(o.Leftover, ", "))
		}
	}
	for _, s := range report.Skipped {
		if s.Root != "" {
			fmt.Fprintf(&b, "Skipped %s (worktree %s): %s\n", s.Dir, s.Root, s.Reason)
		} else {
			fmt.Fprintf(&b, "Skipped %s: %s\n", s.Dir, s.Reason)
		}
	}

	switch n := len(report.Orphans); {
	case n > 0:
		noun := "indexes"
		if n == 1 {
			noun = "index"
		}
		suffix := ""
		if dryRun {
			suffix = " (dry run: nothing was deleted; lock and database checks happen at removal)"
		}
		fmt.Fprintf(&b, "%s %d orphaned %s, %s%s\n", summaryVerb, n, noun, formatBytes(report.TotalBytes()), suffix)
	case len(report.Skipped) == 0:
		b.WriteString("No orphaned indexes found\n")
	case dryRun:
		b.WriteString("No orphaned indexes to remove\n")
	default:
		b.WriteString("No orphaned indexes removed\n")
	}
	if n := len(report.Skipped); n > 0 {
		noun := "directories"
		if n == 1 {
			noun = "directory"
		}
		fmt.Fprintf(&b, "Skipped %d index %s (left untouched)\n", n, noun)
	}

	_, err := io.WriteString(out, b.String())
	return err
}
