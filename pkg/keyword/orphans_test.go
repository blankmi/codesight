package keyword

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// makeOrphan indexes a new worktree and then deletes the worktree. It returns
// the canonical root that was recorded and the index directory.
func makeOrphan(t *testing.T, stateDir string, files map[string]string) (root, dir string) {
	t.Helper()
	worktree := newRoot(t, files)
	canonical, err := CanonicalRoot(worktree)
	if err != nil {
		t.Fatalf("CanonicalRoot: %v", err)
	}
	ix := openIndex(t, worktree)
	refresh(t, ix, false)
	if err := ix.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := os.RemoveAll(worktree); err != nil {
		t.Fatalf("RemoveAll: %v", err)
	}
	return canonical, filepath.Join(stateDir, indexSubdir, rootHash(canonical))
}

// makeLive indexes a worktree that stays in place.
func makeLive(t *testing.T, files map[string]string) (root, dir string) {
	t.Helper()
	worktree := newRoot(t, files)
	ix := openIndex(t, worktree)
	refresh(t, ix, false)
	if err := ix.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	return ix.Root(), filepath.Dir(ix.Path())
}

// makeIndexDir writes a hand-made index directory with a database file of
// 16 bytes and, when marker is not nil, a root marker holding exactly *marker.
func makeIndexDir(t *testing.T, stateDir, name string, marker *string) string {
	t.Helper()
	dir := filepath.Join(stateDir, indexSubdir, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, dbFileName), []byte("0123456789abcdef"), 0o600); err != nil {
		t.Fatal(err)
	}
	if marker != nil {
		if err := os.WriteFile(filepath.Join(dir, rootMarker), []byte(*marker), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func skippedFor(report OrphanReport, dir string) (OrphanSkip, bool) {
	for _, s := range report.Skipped {
		if s.Dir == dir {
			return s, true
		}
	}
	return OrphanSkip{}, false
}

func TestClearOrphansRemovesTheIndexOfADeletedWorktree(t *testing.T) {
	stateDir := testEnv(t)
	root, dir := makeOrphan(t, stateDir, map[string]string{"a.go": "package a\n"})
	// A stale temporary marker is left behind only by an interrupted write.
	if err := os.WriteFile(filepath.Join(dir, rootMarker+".tmp-123"), []byte(root), 0o600); err != nil {
		t.Fatal(err)
	}
	size := fileSize(filepath.Join(dir, dbFileName)) + fileSize(filepath.Join(dir, dbFileName+"-wal"))

	report, err := ClearOrphans(OrphanOptions{})
	if err != nil {
		t.Fatalf("ClearOrphans: %v", err)
	}
	if len(report.Orphans) != 1 || len(report.Skipped) != 0 {
		t.Fatalf("report = %+v", report)
	}
	got := report.Orphans[0]
	if got.Root != root || got.Dir != dir || got.SizeBytes != size || got.DirKept {
		t.Errorf("orphan = %+v, want root %s dir %s size %d", got, root, dir, size)
	}
	if exists(dir) {
		t.Errorf("index directory %s still exists", dir)
	}
}

func TestClearOrphansNeverRemovesALiveWorktree(t *testing.T) {
	testEnv(t)
	root, dir := makeLive(t, map[string]string{"a.go": "package a\n"})

	report, err := ClearOrphans(OrphanOptions{})
	if err != nil {
		t.Fatalf("ClearOrphans: %v", err)
	}
	if len(report.Orphans) != 0 {
		t.Errorf("orphans = %+v", report.Orphans)
	}
	if !exists(filepath.Join(dir, dbFileName)) || !exists(filepath.Join(dir, rootMarker)) {
		t.Error("the index of a live worktree was touched")
	}
	if !exists(root) {
		t.Error("the worktree is gone")
	}
}

func TestClearOrphansKeepsTheCurrentWorktreeAndRemovesOnlyOrphans(t *testing.T) {
	stateDir := testEnv(t)
	_, liveDir := makeLive(t, map[string]string{"a.go": "package a\n"})
	_, orphanDir := makeOrphan(t, stateDir, map[string]string{"b.go": "package b\n"})
	liveBefore := fileSize(filepath.Join(liveDir, dbFileName))

	report, err := ClearOrphans(OrphanOptions{})
	if err != nil {
		t.Fatalf("ClearOrphans: %v", err)
	}
	if len(report.Orphans) != 1 || report.Orphans[0].Dir != orphanDir {
		t.Fatalf("orphans = %+v", report.Orphans)
	}
	if got := fileSize(filepath.Join(liveDir, dbFileName)); got != liveBefore || got == 0 {
		t.Errorf("live index size = %d, want %d", got, liveBefore)
	}
	// The live index is still usable.
	st, err := ReadStatus(Options{Root: mustRootOf(t, liveDir)})
	if err != nil || !st.Exists || st.Files != 1 {
		t.Errorf("live status = %+v, %v", st, err)
	}
}

func mustRootOf(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, rootMarker))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestClearOrphansKeepsAWorktreeRecreatedAfterTheListing(t *testing.T) {
	stateDir := testEnv(t)
	root, dir := makeOrphan(t, stateDir, map[string]string{"a.go": "package a\n"})

	report, err := ClearOrphans(OrphanOptions{afterScan: func() {
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
	}})
	if err != nil {
		t.Fatalf("ClearOrphans: %v", err)
	}
	if len(report.Orphans) != 0 {
		t.Errorf("orphans = %+v", report.Orphans)
	}
	if _, ok := skippedFor(report, dir); !ok {
		t.Errorf("skipped = %+v, want %s", report.Skipped, dir)
	}
	if !exists(filepath.Join(dir, dbFileName)) || !exists(filepath.Join(dir, rootMarker)) {
		t.Error("the index was removed although the worktree exists again")
	}
}

func TestClearOrphansKeepsAWorktreeRecreatedWhileWaitingForTheLock(t *testing.T) {
	stateDir := testEnv(t)
	root, dir := makeOrphan(t, stateDir, map[string]string{"a.go": "package a\n"})

	report, err := ClearOrphans(OrphanOptions{afterLock: func() {
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
	}})
	if err != nil {
		t.Fatalf("ClearOrphans: %v", err)
	}
	if len(report.Orphans) != 0 {
		t.Errorf("orphans = %+v", report.Orphans)
	}
	if s, ok := skippedFor(report, dir); !ok || !strings.Contains(s.Reason, "exists again") {
		t.Errorf("skipped = %+v", report.Skipped)
	}
	if !exists(filepath.Join(dir, dbFileName)) {
		t.Error("the index was removed although the worktree exists again")
	}
}

func TestClearOrphansDryRunDeletesNothing(t *testing.T) {
	stateDir := testEnv(t)
	root, dir := makeOrphan(t, stateDir, map[string]string{"a.go": "package a\n"})
	before := fileSize(filepath.Join(dir, dbFileName))

	report, err := ClearOrphans(OrphanOptions{DryRun: true})
	if err != nil {
		t.Fatalf("ClearOrphans: %v", err)
	}
	if len(report.Orphans) != 1 || report.Orphans[0].Root != root || report.Orphans[0].Dir != dir {
		t.Fatalf("orphans = %+v", report.Orphans)
	}
	if report.TotalBytes() != report.Orphans[0].SizeBytes || report.TotalBytes() < before {
		t.Errorf("total = %d", report.TotalBytes())
	}
	for _, name := range []string{dbFileName, rootMarker} {
		if !exists(filepath.Join(dir, name)) {
			t.Errorf("dry run removed %s", name)
		}
	}
	if got := fileSize(filepath.Join(dir, dbFileName)); got != before {
		t.Errorf("dry run changed the database: %d -> %d", before, got)
	}
}

func TestClearOrphansSkipsAndReportsUnverifiableMarkers(t *testing.T) {
	stateDir := testEnv(t)
	missingRoot := filepath.Join(t.TempDir(), "gone")

	str := func(s string) *string { return &s }
	cases := []struct {
		name    string
		dirName string
		marker  *string
		reason  string
	}{
		{"missing marker", rootHash(missingRoot + "-a"), nil, "root marker"},
		{"empty marker", rootHash(missingRoot + "-b"), str(""), "empty"},
		{"relative marker", rootHash("relative/path"), str("relative/path"), "not an absolute path"},
		{"mismatching marker", strings.Repeat("0", 32), str(missingRoot), "does not match"},
		// The directory is named after the hash of the path without the newline.
		{"trailing newline", rootHash(missingRoot), str(missingRoot + "\n"), "does not match"},
	}
	dirs := map[string]string{}
	for _, tc := range cases {
		dirs[tc.name] = makeIndexDir(t, stateDir, tc.dirName, tc.marker)
	}

	report, err := ClearOrphans(OrphanOptions{})
	if err != nil {
		t.Fatalf("ClearOrphans: %v", err)
	}
	if len(report.Orphans) != 0 {
		t.Errorf("orphans = %+v", report.Orphans)
	}
	for _, tc := range cases {
		dir := dirs[tc.name]
		s, ok := skippedFor(report, dir)
		if !ok {
			t.Errorf("%s: not reported as skipped: %+v", tc.name, report.Skipped)
			continue
		}
		if !strings.Contains(s.Reason, tc.reason) {
			t.Errorf("%s: reason %q does not contain %q", tc.name, s.Reason, tc.reason)
		}
		if !exists(filepath.Join(dir, dbFileName)) {
			t.Errorf("%s: database was deleted", tc.name)
		}
	}
}

func TestClearOrphansSkipsAnUnreadableMarker(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("file permissions do not apply to root")
	}
	stateDir := testEnv(t)
	root := filepath.Join(t.TempDir(), "gone")
	dir := makeIndexDir(t, stateDir, rootHash(root), &root)
	marker := filepath.Join(dir, rootMarker)
	if err := os.Chmod(marker, 0); err != nil {
		t.Fatal(err)
	}

	report, err := ClearOrphans(OrphanOptions{})
	if err != nil {
		t.Fatalf("ClearOrphans: %v", err)
	}
	if s, ok := skippedFor(report, dir); !ok || !strings.Contains(s.Reason, "unreadable") {
		t.Errorf("skipped = %+v", report.Skipped)
	}
	if !exists(filepath.Join(dir, dbFileName)) {
		t.Error("database was deleted")
	}
}

func TestClearOrphansSkipsARootThatCannotBeStatted(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("file permissions do not apply to root")
	}
	testEnv(t)
	parent := filepath.Join(t.TempDir(), "parent")
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	worktree := filepath.Join(parent, "wt")
	if err := os.Mkdir(worktree, 0o755); err != nil {
		t.Fatal(err)
	}
	ix := openIndex(t, worktree)
	refresh(t, ix, false)
	_ = ix.Close()
	dir := filepath.Dir(ix.Path())

	// Lstat of the worktree now fails with a permission error, not ENOENT.
	t.Cleanup(func() { _ = os.Chmod(parent, 0o755) })
	if err := os.Chmod(parent, 0); err != nil {
		t.Fatal(err)
	}

	for _, dry := range []bool{false, true} {
		report, err := ClearOrphans(OrphanOptions{DryRun: dry})
		if err != nil {
			t.Fatalf("ClearOrphans(dry=%v): %v", dry, err)
		}
		if len(report.Orphans) != 0 {
			t.Errorf("dry=%v: orphans = %+v", dry, report.Orphans)
		}
		if s, ok := skippedFor(report, dir); !ok || !strings.Contains(s.Reason, "cannot check") {
			t.Errorf("dry=%v: skipped = %+v", dry, report.Skipped)
		}
	}
	if !exists(filepath.Join(dir, dbFileName)) || !exists(filepath.Join(dir, rootMarker)) {
		t.Error("the index was removed although the worktree could not be checked")
	}
}

func TestClearOrphansKeepsTheDirectoryWhenUnknownFilesRemain(t *testing.T) {
	stateDir := testEnv(t)
	_, dir := makeOrphan(t, stateDir, map[string]string{"a.go": "package a\n"})
	extra := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(extra, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A directory with a known name is not a cache file either.
	nested := filepath.Join(dir, rootMarker+".tmp-dir")
	if err := os.MkdirAll(filepath.Join(nested, "inner"), 0o755); err != nil {
		t.Fatal(err)
	}

	report, err := ClearOrphans(OrphanOptions{})
	if err != nil {
		t.Fatalf("ClearOrphans: %v", err)
	}
	if len(report.Orphans) != 1 || !report.Orphans[0].DirKept {
		t.Fatalf("report = %+v", report)
	}
	if got := strings.Join(report.Orphans[0].Leftover, ","); got != "notes.txt,root.tmp-dir" {
		t.Errorf("leftover = %q", got)
	}
	if !exists(extra) || !exists(filepath.Join(nested, "inner")) {
		t.Error("an unknown file was deleted")
	}
	for _, name := range []string{dbFileName, rootMarker} {
		if exists(filepath.Join(dir, name)) {
			t.Errorf("%s was not removed", name)
		}
	}
}

func TestClearOrphansTotalsTheSizeOfEveryRemovedIndex(t *testing.T) {
	stateDir := testEnv(t)
	_, dirA := makeOrphan(t, stateDir, map[string]string{"a.go": "package a\n"})
	_, dirB := makeOrphan(t, stateDir, map[string]string{"b.go": strings.Repeat("package b\n", 2000)})
	want := fileSize(filepath.Join(dirA, dbFileName)) + fileSize(filepath.Join(dirA, dbFileName+"-wal")) +
		fileSize(filepath.Join(dirB, dbFileName)) + fileSize(filepath.Join(dirB, dbFileName+"-wal"))

	report, err := ClearOrphans(OrphanOptions{})
	if err != nil {
		t.Fatalf("ClearOrphans: %v", err)
	}
	if len(report.Orphans) != 2 {
		t.Fatalf("orphans = %+v", report.Orphans)
	}
	if got := report.TotalBytes(); got != want || got == 0 {
		t.Errorf("TotalBytes = %d, want %d", got, want)
	}
	if report.Orphans[0].Dir >= report.Orphans[1].Dir {
		t.Errorf("orphans are not sorted by directory: %+v", report.Orphans)
	}
}

func TestClearOrphansSkipsAnIndexThatAnotherProcessHolds(t *testing.T) {
	stateDir := testEnv(t)
	_, dir := makeOrphan(t, stateDir, map[string]string{"a.go": "package a\n"})

	holder, err := sql.Open("sqlite", dsn(filepath.Join(dir, dbFileName), time.Second, false))
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	tx, err := holder.BeginTx(t.Context(), nil) // takes the write lock, as a refresh does
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}

	report, err := ClearOrphans(OrphanOptions{LockTimeout: 100 * time.Millisecond})
	if err != nil {
		t.Fatalf("ClearOrphans: %v", err)
	}
	if len(report.Orphans) != 0 {
		t.Errorf("orphans = %+v", report.Orphans)
	}
	if s, ok := skippedFor(report, dir); !ok || !strings.Contains(s.Reason, "busy") {
		t.Errorf("skipped = %+v", report.Skipped)
	}
	if !exists(filepath.Join(dir, dbFileName)) {
		t.Error("a locked index was removed")
	}

	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	_ = holder.Close()
	report, err = ClearOrphans(OrphanOptions{LockTimeout: time.Second})
	if err != nil || len(report.Orphans) != 1 {
		t.Fatalf("after release: %+v, %v", report, err)
	}
	if exists(dir) {
		t.Error("the index was not removed once the lock was free")
	}
}

func TestClearOrphansWithoutAStateDirectoryFindsNothing(t *testing.T) {
	testEnv(t)
	report, err := ClearOrphans(OrphanOptions{})
	if err != nil || len(report.Orphans) != 0 || len(report.Skipped) != 0 {
		t.Fatalf("report = %+v, %v", report, err)
	}
}

func TestClearRemovesTheStaleTemporaryMarker(t *testing.T) {
	testEnv(t)
	worktree := newRoot(t, map[string]string{"a.go": "package a\n"})
	ix := openIndex(t, worktree)
	refresh(t, ix, false)
	_ = ix.Close()
	dir := filepath.Dir(ix.Path())
	if err := os.WriteFile(filepath.Join(dir, rootMarker+".tmp-9"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	if removed, err := Clear(Options{Root: worktree}); err != nil || !removed {
		t.Fatalf("Clear = %v, %v", removed, err)
	}
	if exists(dir) {
		t.Error("index directory still exists")
	}
}

// makeUnrelatedDB creates a SQLite database in rollback-journal (DELETE) mode
// that does not belong to any index.
func makeUnrelatedDB(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(DELETE)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE t(x)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if mode := journalMode(t, path); mode != "delete" {
		t.Fatalf("setup: journal mode = %s", mode)
	}
}

// journalMode reads the journal mode recorded in the database header (the
// file format version bytes: 1 is rollback journal, 2 is WAL) without opening it.
func journalMode(t *testing.T, path string) string {
	t.Helper()
	header := make([]byte, 20)
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Read(header); err != nil {
		t.Fatal(err)
	}
	if header[18] == 2 {
		return "wal"
	}
	return "delete"
}

func isSymlink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

func TestClearOrphansSkipsSymlinkedIndexEntriesAndTouchesNothing(t *testing.T) {
	cases := []struct {
		name   string
		reason string
		// setup returns the index directory (as listed) and the symlink target.
		setup func(t *testing.T, stateDir, root string) (dir, link, target string)
	}{
		{"index.db", "index.db is not a regular file", func(t *testing.T, stateDir, root string) (string, string, string) {
			dir := makeIndexDir(t, stateDir, rootHash(root), &root)
			target := filepath.Join(t.TempDir(), "unrelated.db")
			makeUnrelatedDB(t, target)
			link := filepath.Join(dir, dbFileName)
			replaceWithSymlink(t, link, target)
			return dir, link, target
		}},
		{"index.db-wal", "index.db-wal is not a regular file", func(t *testing.T, stateDir, root string) (string, string, string) {
			dir := makeIndexDir(t, stateDir, rootHash(root), &root)
			target := filepath.Join(t.TempDir(), "unrelated-wal")
			if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(dir, dbFileName+"-wal")
			replaceWithSymlink(t, link, target)
			return dir, link, target
		}},
		{"index.db-shm", "index.db-shm is not a regular file", func(t *testing.T, stateDir, root string) (string, string, string) {
			dir := makeIndexDir(t, stateDir, rootHash(root), &root)
			target := filepath.Join(t.TempDir(), "unrelated-shm")
			if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(dir, dbFileName+"-shm")
			replaceWithSymlink(t, link, target)
			return dir, link, target
		}},
		{"root marker", "root marker is not a regular file", func(t *testing.T, stateDir, root string) (string, string, string) {
			dir := makeIndexDir(t, stateDir, rootHash(root), &root)
			target := filepath.Join(t.TempDir(), "marker-copy")
			if err := os.WriteFile(target, []byte(root), 0o600); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(dir, rootMarker)
			replaceWithSymlink(t, link, target)
			return dir, link, target
		}},
		{"index directory", "index directory is a symlink", func(t *testing.T, stateDir, root string) (string, string, string) {
			// The real directory lives elsewhere and holds an unrelated
			// database next to a valid marker.
			realDir := filepath.Join(t.TempDir(), "real")
			if err := os.Mkdir(realDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(realDir, rootMarker), []byte(root), 0o600); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(realDir, dbFileName)
			makeUnrelatedDB(t, target)
			base := filepath.Join(stateDir, indexSubdir)
			if err := os.MkdirAll(base, 0o700); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(base, rootHash(root))
			if err := os.Symlink(realDir, link); err != nil {
				t.Fatal(err)
			}
			return link, link, target
		}},
	}

	for _, tc := range cases {
		for _, dry := range []bool{false, true} {
			name := tc.name + "/real"
			if dry {
				name = tc.name + "/dry-run"
			}
			t.Run(name, func(t *testing.T) {
				stateDir := testEnv(t)
				root := filepath.Join(t.TempDir(), "gone")
				dir, link, target := tc.setup(t, stateDir, root)
				var targetBefore []byte
				if _, err := os.Stat(target); err == nil {
					targetBefore, _ = os.ReadFile(target)
				}

				report, err := ClearOrphans(OrphanOptions{DryRun: dry})
				if err != nil {
					t.Fatalf("ClearOrphans: %v", err)
				}
				if len(report.Orphans) != 0 {
					t.Errorf("orphans = %+v", report.Orphans)
				}
				s, ok := skippedFor(report, dir)
				if !ok || !strings.Contains(s.Reason, tc.reason) {
					t.Errorf("skipped = %+v, want %s with %q", report.Skipped, dir, tc.reason)
				}
				if !isSymlink(link) {
					t.Errorf("the symlink %s is gone", link)
				}
				got, err := os.ReadFile(target)
				if err != nil {
					t.Fatalf("the symlink target is gone: %v", err)
				}
				if string(got) != string(targetBefore) {
					t.Error("the symlink target was modified")
				}
				if filepath.Base(target) == "unrelated.db" || filepath.Base(target) == dbFileName {
					if mode := journalMode(t, target); mode != "delete" {
						t.Errorf("journal mode of the unrelated database = %s, want delete", mode)
					}
				}
			})
		}
	}
}

func replaceWithSymlink(t *testing.T, link, target string) {
	t.Helper()
	if err := os.Remove(link); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func TestClearOrphansDryRunNeverOpensTheDatabase(t *testing.T) {
	stateDir := testEnv(t)
	root := filepath.Join(t.TempDir(), "gone")
	dir := makeIndexDir(t, stateDir, rootHash(root), &root) // index.db holds no database
	db := filepath.Join(dir, dbFileName)
	before, _ := os.ReadFile(db)

	// The preview lists the candidate: it cannot know that the database is unusable.
	report, err := ClearOrphans(OrphanOptions{DryRun: true})
	if err != nil || len(report.Orphans) != 1 {
		t.Fatalf("dry run = %+v, %v", report, err)
	}
	after, _ := os.ReadFile(db)
	if string(after) != string(before) {
		t.Error("the dry run changed the database file")
	}
	for _, name := range []string{dbFileName + "-wal", dbFileName + "-shm"} {
		if exists(filepath.Join(dir, name)) {
			t.Errorf("the dry run created %s", name)
		}
	}

	// The real run refuses it.
	report, err = ClearOrphans(OrphanOptions{})
	if err != nil || len(report.Orphans) != 0 {
		t.Fatalf("real run = %+v, %v", report, err)
	}
	if s, ok := skippedFor(report, dir); !ok || !strings.Contains(s.Reason, "cannot lock the index") {
		t.Errorf("skipped = %+v", report.Skipped)
	}
}
