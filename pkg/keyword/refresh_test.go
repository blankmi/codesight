package keyword

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestEditedFileNewContentFoundOldContentGone(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{
		"svc/billing.go": "package svc\n\nfunc chargeInvoice() {}\n",
		"svc/other.go":   "package svc\n\nfunc unrelated() {}\n",
	})
	ix := openIndex(t, root)

	if res := search(t, ix, "chargeInvoice"); !hasPath(res, "svc/billing.go") {
		t.Fatalf("initial search = %v, want svc/billing.go", paths(res))
	}

	write(t, root, "svc/billing.go", "package svc\n\nfunc refundPayment() {}\n")

	if res := search(t, ix, "refundPayment"); !hasPath(res, "svc/billing.go") {
		t.Fatalf("new content not found: %v", paths(res))
	}
	if res := search(t, ix, "chargeInvoice"); len(res.Files) != 0 {
		t.Fatalf("old content still found: %v", paths(res))
	}
}

func TestDeletedFileDisappears(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{
		"a.go": "package a\n// zebra\n",
		"b.go": "package b\n// zebra\n",
	})
	ix := openIndex(t, root)
	if res := search(t, ix, "zebra"); len(res.Files) != 2 {
		t.Fatalf("initial = %v", paths(res))
	}

	remove(t, root, "a.go")

	res := search(t, ix, "zebra")
	if joinPaths(res) != "b.go" {
		t.Fatalf("after delete = %v, want only b.go", paths(res))
	}
	files, fts := rowCounts(t, ix)
	if files != 1 || fts != 1 {
		t.Fatalf("rows after delete: files=%d fts=%d, want 1 and 1", files, fts)
	}
}

func TestRenamedFileFoundUnderNewPathOnly(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{"old_name.go": "package a\n// quokka\n"})
	ix := openIndex(t, root)
	search(t, ix, "quokka")

	if err := os.Rename(filepath.Join(root, "old_name.go"), filepath.Join(root, "new_name.go")); err != nil {
		t.Fatalf("Rename: %v", err)
	}

	res := search(t, ix, "quokka")
	if joinPaths(res) != "new_name.go" {
		t.Fatalf("after rename = %v, want only new_name.go", paths(res))
	}
	if files, _ := rowCounts(t, ix); files != 1 {
		t.Fatalf("files rows = %d, want 1", files)
	}
}

func TestBranchSwitchChangesManyFilesAtOnce(t *testing.T) {
	testEnv(t)
	initial := map[string]string{}
	for i := 0; i < 60; i++ {
		initial[fmt.Sprintf("pkg%02d/file.go", i)] = fmt.Sprintf("package p\n// branchone%s marker\n", letters(i))
	}
	root := newRoot(t, initial)
	ix := openIndex(t, root)
	first := refresh(t, ix, false)
	if first.Added != 60 || first.Reindexed != 60 {
		t.Fatalf("cold build stats = %+v, want 60 added", first)
	}

	// Simulate checking out another branch: 20 files deleted, 20 rewritten,
	// 20 untouched, 20 new.
	for i := 0; i < 20; i++ {
		remove(t, root, fmt.Sprintf("pkg%02d/file.go", i))
	}
	for i := 20; i < 40; i++ {
		write(t, root, fmt.Sprintf("pkg%02d/file.go", i), fmt.Sprintf("package p\n// branchtwo%s marker\n", letters(i)))
	}
	for i := 60; i < 80; i++ {
		write(t, root, fmt.Sprintf("pkg%02d/file.go", i), fmt.Sprintf("package p\n// branchtwo%s marker\n", letters(i)))
	}

	stats := refresh(t, ix, false)
	if stats.Removed != 20 || stats.Added != 20 || stats.Updated != 20 || stats.Unchanged != 20 {
		t.Fatalf("branch switch stats = %+v, want removed=20 added=20 updated=20 unchanged=20", stats)
	}

	if res := search(t, ix, "branchone"+letters(5), func(o *SearchOptions) { o.Limit = 100 }); len(res.Files) != 0 {
		t.Errorf("deleted file still found: %v", paths(res))
	}
	if res := search(t, ix, "branchone"+letters(25), func(o *SearchOptions) { o.Limit = 100 }); len(res.Files) != 0 {
		t.Errorf("rewritten file still matches old content: %v", paths(res))
	}
	if res := search(t, ix, "branchone"+letters(45), func(o *SearchOptions) { o.Limit = 100 }); joinPaths(res) != "pkg45/file.go" {
		t.Errorf("untouched file = %v", paths(res))
	}
	if res := search(t, ix, "branchtwo"+letters(70)); joinPaths(res) != "pkg70/file.go" {
		t.Errorf("new file = %v", paths(res))
	}
	if res := search(t, ix, "branchtwo"+letters(30)); joinPaths(res) != "pkg30/file.go" {
		t.Errorf("rewritten file = %v", paths(res))
	}
	files, fts := rowCounts(t, ix)
	if files != 60 || fts != 60 {
		t.Fatalf("rows = %d/%d, want 60/60", files, fts)
	}
}

func TestTwoWorktreesUsedAlternately(t *testing.T) {
	stateDir := testEnv(t)
	same := map[string]string{"main.go": "package main\n// shared lighthouse\n"}
	rootA := newRoot(t, same)
	rootB := newRoot(t, same)
	ixA := openIndex(t, rootA)
	ixB := openIndex(t, rootB)

	if ixA.Path() == ixB.Path() {
		t.Fatalf("both worktrees use index file %s", ixA.Path())
	}
	for _, ix := range []*Index{ixA, ixB} {
		if !strings.HasPrefix(ix.Path(), stateDir) {
			t.Fatalf("index file %s is outside the state dir %s", ix.Path(), stateDir)
		}
	}

	for round := 0; round < 3; round++ {
		if res := search(t, ixA, "lighthouse"); joinPaths(res) != "main.go" {
			t.Fatalf("round %d: A = %v", round, paths(res))
		}
		if res := search(t, ixB, "lighthouse"); joinPaths(res) != "main.go" {
			t.Fatalf("round %d: B = %v", round, paths(res))
		}
	}

	write(t, rootA, "only_a.go", "package main\n// aaaonly\n")
	write(t, rootB, "only_b.go", "package main\n// bbbonly\n")

	if res := search(t, ixA, "bbbonly"); len(res.Files) != 0 {
		t.Errorf("worktree A sees B's file: %v", paths(res))
	}
	if res := search(t, ixB, "aaaonly"); len(res.Files) != 0 {
		t.Errorf("worktree B sees A's file: %v", paths(res))
	}
	if res := search(t, ixA, "aaaonly"); joinPaths(res) != "only_a.go" {
		t.Errorf("A = %v", paths(res))
	}
	if res := search(t, ixB, "bbbonly"); joinPaths(res) != "only_b.go" {
		t.Errorf("B = %v", paths(res))
	}

	// A second handle on A reuses A's index and does no work.
	again := openIndex(t, rootA)
	if again.Path() != ixA.Path() {
		t.Fatalf("same worktree resolved to two index files")
	}
	if stats := refresh(t, again, false); stats.Reindexed != 0 || stats.Removed != 0 {
		t.Fatalf("reopened index did work: %+v", stats)
	}
}

func TestUncommittedEditAndUntrackedFileAreFound(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	testEnv(t)
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	write(t, root, "tracked.go", "package main\n// committedword\n")
	write(t, root, ".gitignore", "ignored.go\n")
	git("add", ".")
	git("commit", "-q", "-m", "initial")

	ix := openIndex(t, root)
	if res := search(t, ix, "committedword"); joinPaths(res) != "tracked.go" {
		t.Fatalf("committed = %v", paths(res))
	}

	write(t, root, "tracked.go", "package main\n// dirtyword\n")
	write(t, root, "untracked.go", "package main\n// untrackedword\n")
	write(t, root, "ignored.go", "package main\n// ignoredword\n")

	if res := search(t, ix, "dirtyword"); joinPaths(res) != "tracked.go" {
		t.Errorf("uncommitted edit = %v", paths(res))
	}
	if res := search(t, ix, "untrackedword"); joinPaths(res) != "untracked.go" {
		t.Errorf("untracked file = %v", paths(res))
	}
	if res := search(t, ix, "ignoredword"); len(res.Files) != 0 {
		t.Errorf("git-ignored file indexed: %v", paths(res))
	}
	if res := search(t, ix, "committedword"); len(res.Files) != 0 {
		t.Errorf("committed text of the edited file still found: %v", paths(res))
	}
}

func TestPreservedStatEditIsCaughtOnDisplayAndRetried(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{"notes.txt": "shared alpha\n"})
	ix := openIndex(t, root)
	if res := search(t, ix, "shared"); joinPaths(res) != "notes.txt" {
		t.Fatalf("initial = %v", paths(res))
	}

	// Same size, same modification time: the stat pass cannot see the edit.
	writeAt(t, root, "notes.txt", "shared bravo\n", oldTime)
	if stats := refresh(t, ix, false); stats.Hashed != 0 || stats.Reindexed != 0 {
		t.Fatalf("stat pass should not notice the edit: %+v", stats)
	}

	res := search(t, ix, "shared")
	if !res.Retried {
		t.Fatalf("selected stale file should trigger one retry")
	}
	if res.Refresh.Reindexed != 1 {
		t.Fatalf("retry should re-index the invalidated row once: %+v", res.Refresh)
	}
	if joinPaths(res) != "notes.txt" || len(res.Files[0].Lines) != 1 || res.Files[0].Lines[0].Text != "shared bravo" {
		t.Fatalf("result = %+v, want the new content", res.Files)
	}
	if res := search(t, ix, "bravo"); joinPaths(res) != "notes.txt" {
		t.Errorf("new term after the retry = %v", paths(res))
	}
	if res := search(t, ix, "alpha"); len(res.Files) != 0 {
		t.Errorf("old term after the retry = %v", paths(res))
	}
}

func TestPreservedStatEditWithNewTermIsMissedUntilForce(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{"notes.txt": "shared alpha\n"})
	ix := openIndex(t, root)
	search(t, ix, "shared")

	writeAt(t, root, "notes.txt", "shared bravo\n", oldTime)

	// Known limit: the stale row is never a candidate for a term only the new
	// content has, so the edit stays invisible.
	if res := search(t, ix, "bravo"); len(res.Files) != 0 {
		t.Fatalf("limit changed: new term found without force: %v", paths(res))
	}

	res := search(t, ix, "bravo", func(o *SearchOptions) { o.Force = true })
	if joinPaths(res) != "notes.txt" {
		t.Fatalf("force did not recover the edit: %v", paths(res))
	}
	if res.Refresh.Hashed != 1 || res.Refresh.Reindexed != 1 {
		t.Fatalf("force stats = %+v, want 1 hashed and 1 re-indexed", res.Refresh)
	}
}

func TestRecentlyModifiedFilesAreRehashedOnTheNextRefresh(t *testing.T) {
	testEnv(t)
	root := t.TempDir()
	now := time.Now()
	writeAt(t, root, "fresh.txt", "alpha\n", now)
	ix := openIndex(t, root)
	refresh(t, ix, false)

	// A rewrite that keeps size and mtime right after the first read cannot be
	// told apart by stat, so recent files are hashed again.
	writeAt(t, root, "fresh.txt", "bravo\n", now)
	stats := refresh(t, ix, false)
	if stats.Hashed != 1 || stats.Reindexed != 1 {
		t.Fatalf("racy file stats = %+v, want hashed=1 reindexed=1", stats)
	}
	if res := search(t, ix, "bravo"); joinPaths(res) != "fresh.txt" {
		t.Fatalf("racy edit not found: %v", paths(res))
	}
}

func TestIgnoreRuleChangeAddsAndRemovesFiles(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{
		"keep.go":      "package a\n// ignoretoken\n",
		"gen/out.go":   "package gen\n// ignoretoken\n",
		"docs/note.go": "package docs\n// ignoretoken\n",
	})
	ix := openIndex(t, root)
	if res := search(t, ix, "ignoretoken"); len(res.Files) != 3 {
		t.Fatalf("initial = %v", paths(res))
	}

	write(t, root, ".gitignore", "gen/\n")
	res := search(t, ix, "ignoretoken")
	if hasPath(res, "gen/out.go") || len(res.Files) != 2 {
		t.Fatalf("newly ignored file still indexed: %v", paths(res))
	}

	write(t, root, ".csignore", "docs\n")
	res = search(t, ix, "ignoretoken")
	if joinPaths(res) != "keep.go" {
		t.Fatalf("after .csignore = %v", paths(res))
	}

	write(t, root, ".gitignore", "")
	write(t, root, ".csignore", "")
	res = search(t, ix, "ignoretoken")
	if len(res.Files) != 3 {
		t.Fatalf("files not re-added after the rules were removed: %v", paths(res))
	}
}

func TestFilteredSearchesDoNotShrinkTheIndex(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{
		"a/one.go":   "package a\n// filtertoken\n",
		"a/two.py":   "# filtertoken\n",
		"b/three.go": "package b\n// filtertoken\n",
		"b/four.go":  "package b\n// filtertoken\n",
	})
	ix := openIndex(t, root)
	refresh(t, ix, false)
	before := status(t, ix).Files

	byDir := search(t, ix, "filtertoken", func(o *SearchOptions) { o.PathPrefixes = []string{"a"} })
	if sortedPaths(byDir) != "a/one.go,a/two.py" {
		t.Errorf("path filter = %v", paths(byDir))
	}
	byExt := search(t, ix, "filtertoken", func(o *SearchOptions) { o.Extensions = []string{"py"} })
	if joinPaths(byExt) != "a/two.py" {
		t.Errorf("ext filter = %v", paths(byExt))
	}
	both := search(t, ix, "filtertoken", func(o *SearchOptions) {
		o.PathPrefixes = []string{"b/"}
		o.Extensions = []string{".GO"}
	})
	if sortedPaths(both) != "b/four.go,b/three.go" {
		t.Errorf("path+ext filter = %v", paths(both))
	}

	if after := status(t, ix).Files; after != before {
		t.Fatalf("indexed files %d -> %d after filtered searches", before, after)
	}
	if res := search(t, ix, "filtertoken"); len(res.Files) != 4 {
		t.Fatalf("unfiltered search after filtered ones = %v", paths(res))
	}
}

func TestFiltersApplyBeforeTheLimit(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{
		"top/best.go":   "package a\n// limitterm limitterm limitterm limitterm\n",
		"top/second.go": "package a\n// limitterm limitterm limitterm\n",
		"low/weak.go":   "package b\n// limitterm filler filler filler filler filler filler\n",
	})
	ix := openIndex(t, root)

	res := search(t, ix, "limitterm", func(o *SearchOptions) {
		o.Limit = 1
		o.PathPrefixes = []string{"low"}
	})
	if joinPaths(res) != "low/weak.go" {
		t.Fatalf("limit was applied before the filter: %v", paths(res))
	}
}

func TestCompetingFirstSearchesBuildOnce(t *testing.T) {
	testEnv(t)
	files := map[string]string{}
	for i := 0; i < 80; i++ {
		files[fmt.Sprintf("d%02d/f.go", i)] = fmt.Sprintf("package p\n// competing%02d token\n", i)
	}
	root := newRoot(t, files)

	handles := []*Index{openIndex(t, root), openIndex(t, root), openIndex(t, root)}
	results := make([]*SearchResult, len(handles))
	errs := make([]error, len(handles))
	var wg sync.WaitGroup
	for i, ix := range handles {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = ix.Search(context.Background(), SearchOptions{Query: "token", Limit: 100})
		}()
	}
	wg.Wait()

	reindexed := 0
	for i := range handles {
		if errs[i] != nil {
			t.Fatalf("search %d: %v", i, errs[i])
		}
		if len(results[i].Files) != 80 {
			t.Errorf("search %d found %d files, want 80", i, len(results[i].Files))
		}
		reindexed += results[i].Refresh.Reindexed
	}
	if reindexed != 80 {
		t.Errorf("total files indexed across competing searches = %d, want 80 (no duplicate work)", reindexed)
	}

	files80, fts80 := rowCounts(t, handles[0])
	if files80 != 80 || fts80 != 80 {
		t.Errorf("rows = %d/%d, want 80/80", files80, fts80)
	}
	var check string
	if err := handles[0].db.QueryRow(`PRAGMA integrity_check`).Scan(&check); err != nil || check != "ok" {
		t.Errorf("integrity_check = %q, %v", check, err)
	}
}

func TestCompetingSearchesInOneProcessShareAHandle(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{"a.go": "package a\n// sharedhandle\n"})
	ix := openIndex(t, root)

	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := ix.Search(context.Background(), SearchOptions{Query: "sharedhandle"})
			if err == nil && len(res.Files) != 1 {
				err = fmt.Errorf("found %d files", len(res.Files))
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestSearchFailsVisiblyWhenTheIndexStaysLocked(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{"a.go": "package a\n// lockedtoken\n"})
	holder := openIndex(t, root)
	refresh(t, holder, false)

	// Another process holds the write lock for longer than the wait bound.
	conn, err := holder.db.Conn(context.Background())
	if err != nil {
		t.Fatalf("Conn: %v", err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(context.Background(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatalf("BEGIN IMMEDIATE: %v", err)
	}
	defer func() { _, _ = conn.ExecContext(context.Background(), "ROLLBACK") }()

	waiter := openIndex(t, root, func(o *Options) { o.LockTimeout = 300 * time.Millisecond })
	start := time.Now()
	_, err = waiter.Search(context.Background(), SearchOptions{Query: "lockedtoken"})
	elapsed := time.Since(start)

	if !errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v, want ErrBusy", err)
	}
	if elapsed < 250*time.Millisecond || elapsed > 5*time.Second {
		t.Fatalf("waited %s, want about the 300ms bound", elapsed)
	}
}

func TestIncompleteScanFailsVisiblyAndKeepsTheIndex(t *testing.T) {
	skipIfRoot(t)
	testEnv(t)
	root := newRoot(t, map[string]string{
		"keep.go":        "package a\n// scantoken\n",
		"gone.go":        "package a\n// scantoken\n",
		"locked/deep.go": "package a\n// scantoken\n",
	})
	ix := openIndex(t, root)
	if res := search(t, ix, "scantoken"); len(res.Files) != 3 {
		t.Fatalf("initial = %v", paths(res))
	}

	remove(t, root, "gone.go")
	locked := filepath.Join(root, "locked")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	_, err := ix.Search(context.Background(), SearchOptions{Query: "scantoken"})
	if !errors.Is(err, ErrIncompleteScan) {
		t.Fatalf("err = %v, want ErrIncompleteScan (no fallback to old results)", err)
	}
	if !strings.Contains(err.Error(), "locked") {
		t.Errorf("error should name the unreadable path: %v", err)
	}

	files, fts := rowCounts(t, ix)
	if files != 3 || fts != 3 {
		t.Fatalf("index changed by a failed scan: files=%d fts=%d, want 3/3", files, fts)
	}

	if err := os.Chmod(locked, 0o755); err != nil {
		t.Fatalf("Chmod restore: %v", err)
	}
	res := search(t, ix, "scantoken")
	if sortedPaths(res) != "keep.go,locked/deep.go" {
		t.Fatalf("after the scan can complete = %v", paths(res))
	}
}

func TestUnreadableFileFailsVisiblyAndKeepsTheIndex(t *testing.T) {
	skipIfRoot(t)
	testEnv(t)
	root := newRoot(t, map[string]string{
		"a.go": "package a\n// readtoken\n",
		"b.go": "package b\n// readtoken\n",
	})
	ix := openIndex(t, root)
	search(t, ix, "readtoken")

	write(t, root, "a.go", "package a\n// changedtoken\n")
	secret := filepath.Join(root, "a.go")
	if err := os.Chmod(secret, 0); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(secret, 0o644) })

	_, err := ix.Search(context.Background(), SearchOptions{Query: "readtoken"})
	if !errors.Is(err, ErrIncompleteScan) || !strings.Contains(err.Error(), "a.go") {
		t.Fatalf("err = %v, want ErrIncompleteScan naming a.go", err)
	}
	if files, fts := rowCounts(t, ix); files != 2 || fts != 2 {
		t.Fatalf("rows = %d/%d, want 2/2", files, fts)
	}
}

func TestUnchangedTreeReindexesNothing(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{
		"a.go":     "package a\n",
		"sub/b.go": "package b\n",
		"c.txt":    "text\n",
	})
	ix := openIndex(t, root)

	cold := refresh(t, ix, false)
	if cold.Scanned != 3 || cold.Added != 3 || cold.Reindexed != 3 || cold.Hashed != 3 {
		t.Fatalf("cold stats = %+v", cold)
	}
	warm := refresh(t, ix, false)
	if warm.Scanned != 3 || warm.Unchanged != 3 || warm.Hashed != 0 || warm.Reindexed != 0 || warm.Removed != 0 {
		t.Fatalf("warm stats = %+v, want nothing hashed, nothing re-indexed", warm)
	}

	forced := refresh(t, ix, true)
	if forced.Hashed != 3 || forced.Reindexed != 0 {
		t.Fatalf("forced stats = %+v, want all hashed, none re-indexed", forced)
	}
}

func TestTouchWithoutContentChangeIsHashedButNotReindexed(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{"a.go": "package a\n// touchtoken\n"})
	ix := openIndex(t, root)
	refresh(t, ix, false)

	writeAt(t, root, "a.go", "package a\n// touchtoken\n", oldTime.Add(time.Hour))
	stats := refresh(t, ix, false)
	if stats.Hashed != 1 || stats.Reindexed != 0 {
		t.Fatalf("stats = %+v, want hashed=1 reindexed=0", stats)
	}
	if again := refresh(t, ix, false); again.Hashed != 0 {
		t.Fatalf("new mtime was not stored: %+v", again)
	}
}

func TestSymlinkedFilesAreNotIndexed(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{
		"real.go":       "package a\n// linktoken\n",
		"sub/inner.go":  "package a\n// linktoken\n",
		"other/deep.go": "package a\n// linktoken\n",
	})
	if err := os.Symlink(filepath.Join(root, "real.go"), filepath.Join(root, "alias.go")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join(root, "sub"), filepath.Join(root, "sublink")); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	outside := t.TempDir()
	writeAt(t, outside, "ext.go", "package x\n// linktoken\n", oldTime)
	if err := os.Symlink(filepath.Join(outside, "ext.go"), filepath.Join(root, "ext.go")); err != nil {
		t.Fatalf("Symlink: %v", err)
	}

	ix := openIndex(t, root)
	res := search(t, ix, "linktoken", func(o *SearchOptions) { o.Limit = 20 })
	if sortedPaths(res) != "other/deep.go,real.go,sub/inner.go" {
		t.Fatalf("indexed = %v, want regular files only", paths(res))
	}
}

func TestBinaryAndOversizedFilesAreSeenButNotIndexed(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{
		"text.go":  "package a\n// skiptoken\n",
		"big.txt":  "skiptoken " + strings.Repeat("filler ", 200),
		"blob.bin": "skiptoken\x00\x01\x02binary",
	})
	ix := openIndex(t, root, func(o *Options) { o.MaxFileBytes = 512 })

	cold := refresh(t, ix, false)
	if cold.Scanned != 3 || cold.Added != 1 || cold.Skipped != 2 {
		t.Fatalf("cold stats = %+v, want 1 indexed and 2 skipped", cold)
	}
	if res := search(t, ix, "skiptoken"); joinPaths(res) != "text.go" {
		t.Fatalf("search = %v, want only text.go", paths(res))
	}

	warm := refresh(t, ix, false)
	if warm.Hashed != 0 || warm.Skipped != 2 || warm.Removed != 0 {
		t.Fatalf("skipped files must be remembered, not re-read: %+v", warm)
	}
	if st := status(t, ix); st.Files != 1 || st.Skipped != 2 {
		t.Fatalf("status = %+v, want 1 indexed and 2 skipped", st)
	}

	// A skipped file that becomes indexable is picked up; an indexed file that
	// turns binary is dropped.
	write(t, root, "blob.bin", "skiptoken now text\n")
	write(t, root, "text.go", "package a\x00\n")
	stats := refresh(t, ix, false)
	if stats.Added != 0 || stats.Updated != 2 {
		t.Fatalf("transition stats = %+v", stats)
	}
	if res := search(t, ix, "skiptoken"); joinPaths(res) != "blob.bin" {
		t.Fatalf("after transition = %v, want only blob.bin", paths(res))
	}
	if files, fts := rowCounts(t, ix); files != 1 || fts != 1 {
		t.Fatalf("rows = %d/%d, want 1/1", files, fts)
	}
}

func TestVersionChangeRebuildsTheIndex(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{"a.go": "package a\n// versiontoken\n"})
	ix := openIndex(t, root)
	if first := refresh(t, ix, false); !first.Rebuilt {
		t.Fatalf("first refresh should create the schema: %+v", first)
	}
	if second := refresh(t, ix, false); second.Rebuilt {
		t.Fatalf("unchanged versions must not rebuild: %+v", second)
	}

	for _, key := range []string{"format_version", "tokenizer_version"} {
		if _, err := ix.db.Exec(`UPDATE meta SET value = 'older' WHERE key = ?`, key); err != nil {
			t.Fatalf("update meta: %v", err)
		}
		stats := refresh(t, ix, false)
		if !stats.Rebuilt || stats.Added != 1 || stats.Reindexed != 1 {
			t.Fatalf("%s change stats = %+v, want a full rebuild", key, stats)
		}
		if res := search(t, ix, "versiontoken"); joinPaths(res) != "a.go" {
			t.Fatalf("search after rebuild = %v", paths(res))
		}
	}
}

func TestIndexLivesOutsideTheWorktree(t *testing.T) {
	stateDir := testEnv(t)
	root := newRoot(t, map[string]string{"a.go": "package a\n"})
	ix := openIndex(t, root)
	refresh(t, ix, false)

	want := filepath.Join(stateDir, "index")
	if !strings.HasPrefix(ix.Path(), want+string(filepath.Separator)) || filepath.Base(ix.Path()) != "index.db" {
		t.Fatalf("index path = %s, want %s/<hash>/index.db", ix.Path(), want)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "a.go" {
		t.Fatalf("worktree was modified: %v", entries)
	}
}

func TestStateDirOptionOverridesTheEnvironment(t *testing.T) {
	testEnv(t)
	explicit := t.TempDir()
	root := newRoot(t, map[string]string{"a.go": "package a\n"})
	ix := openIndex(t, root, func(o *Options) { o.StateDir = explicit })
	if !strings.HasPrefix(ix.Path(), explicit) {
		t.Fatalf("index path = %s, want under %s", ix.Path(), explicit)
	}
}

// TestConcurrentColdOpensOnAFreshStateDir opens the index inside each
// competing goroutine, so the first Open of a state directory races with the
// others. Every Open and Search must succeed and the work is done once.
func TestConcurrentColdOpensOnAFreshStateDir(t *testing.T) {
	const iterations, workers = 30, 8
	files := map[string]string{}
	for i := 0; i < 20; i++ {
		files[fmt.Sprintf("d%02d/f.go", i)] = fmt.Sprintf("package p\n// coldopen%02d token\n", i)
	}
	root := newRoot(t, files)

	for iter := 0; iter < iterations; iter++ {
		stateDir := t.TempDir()
		errs := make([]error, workers)
		reindexed := make([]int, workers)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				ix, err := Open(Options{Root: root, StateDir: stateDir, LockTimeout: 30 * time.Second})
				if err != nil {
					errs[w] = fmt.Errorf("open: %w", err)
					return
				}
				defer func() { _ = ix.Close() }()
				res, err := ix.Search(context.Background(), SearchOptions{Query: "token", Limit: 100})
				if err != nil {
					errs[w] = fmt.Errorf("search: %w", err)
					return
				}
				reindexed[w] = res.Refresh.Reindexed
				if len(res.Files) != 20 {
					errs[w] = fmt.Errorf("found %d files, want 20", len(res.Files))
				}
			}()
		}
		close(start)
		wg.Wait()

		total := 0
		for w := 0; w < workers; w++ {
			if errs[w] != nil {
				t.Fatalf("iteration %d worker %d: %v", iter, w, errs[w])
			}
			total += reindexed[w]
		}
		if total != 20 {
			t.Fatalf("iteration %d: files indexed across workers = %d, want 20", iter, total)
		}
		leftovers, _ := filepath.Glob(filepath.Join(stateDir, indexSubdir, "*", "*.tmp*"))
		if len(leftovers) != 0 {
			t.Fatalf("iteration %d: temporary files left behind: %v", iter, leftovers)
		}
	}
}

const coldHelperEnv = "KEYWORD_COLD_OPEN_HELPER"

// TestColdOpenHelperProcess is the body of the processes started by
// TestConcurrentColdOpenProcesses; it does nothing in a normal run.
func TestColdOpenHelperProcess(t *testing.T) {
	root, stateDir := os.Getenv(coldHelperEnv), os.Getenv(coldHelperEnv+"_STATE")
	if root == "" {
		t.Skip("helper process only")
	}
	// Processes take a while to start; they all begin at the same moment.
	if ns, err := strconv.ParseInt(os.Getenv(coldHelperEnv+"_AT"), 10, 64); err == nil {
		time.Sleep(time.Until(time.Unix(0, ns)))
	}
	ix, err := Open(Options{Root: root, StateDir: stateDir, LockTimeout: 30 * time.Second})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = ix.Close() }()
	res, err := ix.Search(context.Background(), SearchOptions{Query: "token", Limit: 100})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(res.Files) != 40 {
		t.Fatalf("found %d files, want 40", len(res.Files))
	}
}

// TestConcurrentColdOpenProcesses starts several processes that open and
// search the same index of a fresh state directory at the same moment, each
// from a cold start as separate cs invocations are.
func TestConcurrentColdOpenProcesses(t *testing.T) {
	if testing.Short() {
		t.Skip("starts processes")
	}
	files := map[string]string{}
	for i := 0; i < 40; i++ {
		files[fmt.Sprintf("d%02d/f.go", i)] = fmt.Sprintf("package p\n// coldproc%02d token\n", i)
	}
	root := newRoot(t, files)

	const iterations, procs = 6, 8
	for iter := 0; iter < iterations; iter++ {
		stateDir := t.TempDir()
		cmds := make([]*exec.Cmd, procs)
		outs := make([]*strings.Builder, procs)
		for p := range cmds {
			cmds[p] = exec.Command(os.Args[0], "-test.run=^TestColdOpenHelperProcess$", "-test.count=1")
			cmds[p].Env = append(os.Environ(), coldHelperEnv+"="+root, coldHelperEnv+"_STATE="+stateDir)
			outs[p] = &strings.Builder{}
			cmds[p].Stdout, cmds[p].Stderr = outs[p], outs[p]
		}
		startAt := strconv.FormatInt(time.Now().Add(500*time.Millisecond).UnixNano(), 10)
		for _, c := range cmds {
			c.Env = append(c.Env, coldHelperEnv+"_AT="+startAt)
			if err := c.Start(); err != nil {
				t.Fatalf("start: %v", err)
			}
		}
		for p, c := range cmds {
			if err := c.Wait(); err != nil {
				t.Errorf("iteration %d process %d: %v\n%s", iter, p, err, outs[p].String())
			}
		}
		if t.Failed() {
			return
		}
	}
}
