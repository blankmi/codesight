package keyword

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// orphanLockTimeout bounds the wait for the write lock of one orphaned index.
// A competing process is a refresh of a worktree that has just been recreated,
// so a short wait is enough: the index is skipped and reported if it is busy.
const orphanLockTimeout = 5 * time.Second

// OrphanOptions configures ClearOrphans.
type OrphanOptions struct {
	// StateDir overrides ${CODESIGHT_STATE_DIR:-~/.codesight}.
	StateDir string
	// LockTimeout bounds the wait for the write lock of each index (default 5s).
	LockTimeout time.Duration
	// DryRun lists the candidates and deletes nothing. It never opens the
	// database, so it cannot tell which indexes are busy or unreadable; the
	// real run skips those.
	DryRun bool

	// afterScan runs once the orphans have been listed, before the first
	// removal; afterLock runs once the write lock of an index is held. Tests
	// use them to change the worktree at those points.
	afterScan func()
	afterLock func()
}

// OrphanIndex is an index directory whose worktree no longer exists.
type OrphanIndex struct {
	Dir  string
	Root string
	// SizeBytes is the database file plus its write-ahead log, measured before
	// removal.
	SizeBytes int64
	// DirKept is set when files other than the index's own remain in Dir, which
	// is then left in place; Leftover names them.
	DirKept  bool
	Leftover []string
}

// OrphanSkip is an index directory that was left alone, with the reason.
type OrphanSkip struct {
	Dir    string
	Root   string // empty when the marker could not be used
	Reason string
}

// OrphanReport is the outcome of ClearOrphans. With DryRun, Orphans lists the
// candidates for removal; the lock and database checks happen only at removal.
type OrphanReport struct {
	Orphans []OrphanIndex
	Skipped []OrphanSkip
}

// TotalBytes is the size of all listed orphans.
func (r OrphanReport) TotalBytes() int64 {
	var total int64
	for _, o := range r.Orphans {
		total += o.SizeBytes
	}
	return total
}

type orphanCandidate struct {
	dir  string
	root string
	size int64
}

// ClearOrphans removes the indexes whose worktree no longer exists. It never
// touches an index it cannot attribute to a missing worktree with certainty:
//
//   - the root marker must be an absolute path, read without trimming, whose
//     hash is the directory name (the writer hashes the canonical root and
//     stores that same string, so no canonicalization of a missing path is
//     needed);
//   - the index directory, the root marker, and the database files must be
//     real directories and regular files, never symlinks;
//   - the root must be missing according to Lstat (ENOENT); any other error
//     leaves the index alone;
//   - the absence is checked again with the write lock of the index held, the
//     lock a refresh takes, and again after the database is closed;
//   - only the index's own files are deleted, and the directory only if it is
//     then empty.
func ClearOrphans(opts OrphanOptions) (OrphanReport, error) {
	stateDir := opts.StateDir
	var err error
	if stateDir == "" {
		if stateDir, err = ResolveStateDir(); err != nil {
			return OrphanReport{}, err
		}
	} else if stateDir, err = filepath.Abs(stateDir); err != nil {
		return OrphanReport{}, fmt.Errorf("resolve state dir: %w", err)
	}
	base := filepath.Join(stateDir, indexSubdir)
	entries, err := os.ReadDir(base)
	if errors.Is(err, fs.ErrNotExist) {
		return OrphanReport{}, nil
	}
	if err != nil {
		return OrphanReport{}, fmt.Errorf("list indexes: %w", err)
	}

	var (
		report     OrphanReport
		candidates []orphanCandidate
	)
	for _, entry := range entries {
		dir := filepath.Join(base, entry.Name())
		if entry.Type()&fs.ModeSymlink != 0 {
			// Whatever it points to is not an index directory of this tool.
			report.Skipped = append(report.Skipped, OrphanSkip{Dir: dir, Reason: "index directory is a symlink"})
			continue
		}
		if !entry.IsDir() {
			continue
		}
		root, reason := readVerifiedRoot(dir, entry.Name())
		if reason != "" {
			report.Skipped = append(report.Skipped, OrphanSkip{Dir: dir, Root: root, Reason: reason})
			continue
		}
		missing, err := rootIsMissing(root)
		switch {
		case err != nil:
			report.Skipped = append(report.Skipped, OrphanSkip{Dir: dir, Root: root, Reason: cannotCheckReason(err)})
		case missing:
			if reason := layoutProblem(dir); reason != "" {
				report.Skipped = append(report.Skipped, OrphanSkip{Dir: dir, Root: root, Reason: reason})
				continue
			}
			dbPath := filepath.Join(dir, dbFileName)
			candidates = append(candidates, orphanCandidate{
				dir: dir, root: root, size: fileSize(dbPath) + fileSize(dbPath+"-wal"),
			})
		}
	}
	if opts.afterScan != nil {
		opts.afterScan()
	}

	timeout := opts.LockTimeout
	if timeout <= 0 {
		timeout = orphanLockTimeout
	}
	for _, c := range candidates {
		orphan, reason := removeOrphan(c, opts, timeout)
		if reason != "" {
			report.Skipped = append(report.Skipped, OrphanSkip{Dir: c.dir, Root: c.root, Reason: reason})
			continue
		}
		report.Orphans = append(report.Orphans, orphan)
	}
	sort.Slice(report.Orphans, func(i, j int) bool { return report.Orphans[i].Dir < report.Orphans[j].Dir })
	sort.Slice(report.Skipped, func(i, j int) bool { return report.Skipped[i].Dir < report.Skipped[j].Dir })
	return report, nil
}

// readVerifiedRoot returns the worktree root recorded in dir when the marker
// proves that dir belongs to it. Otherwise it returns a reason to skip dir;
// the root is then returned only if the marker was readable.
func readVerifiedRoot(dir, name string) (root, reason string) {
	markerPath := filepath.Join(dir, rootMarker)
	info, err := os.Lstat(markerPath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", "no root marker"
	case err != nil:
		return "", fmt.Sprintf("unreadable root marker: %v", err)
	case !info.Mode().IsRegular():
		return "", "root marker is not a regular file"
	}
	data, err := os.ReadFile(markerPath)
	if err != nil {
		return "", fmt.Sprintf("unreadable root marker: %v", err)
	}
	root = string(data)
	switch {
	case root == "":
		return "", "root marker is empty"
	case !filepath.IsAbs(root):
		return root, "root marker is not an absolute path"
	case rootHash(root) != name:
		return root, "root marker does not match the directory name"
	}
	return root, ""
}

// rootIsMissing reports whether root is certainly gone: Lstat answered that it
// does not exist. Any other failure is returned as an error, because a
// permission error or an unreachable volume says nothing about the worktree.
func rootIsMissing(root string) (bool, error) {
	_, err := os.Lstat(root)
	switch {
	case err == nil:
		return false, nil
	case errors.Is(err, fs.ErrNotExist):
		return true, nil
	}
	return false, err
}

// layoutProblem returns a reason to leave dir alone when it, or one of the
// database files in it, is not what the index writer creates: the directory
// must be a real directory, and the database, its write-ahead log and its
// shared-memory file must be regular files when they exist. A symlink could
// lead to a database that belongs to something else, which must be neither
// opened nor removed.
func layoutProblem(dir string) string {
	info, err := os.Lstat(dir)
	switch {
	case err != nil:
		return fmt.Sprintf("cannot stat the index directory: %v", err)
	case info.Mode()&fs.ModeSymlink != 0:
		return "index directory is a symlink"
	case !info.IsDir():
		return "index directory is not a directory"
	}
	for _, name := range []string{dbFileName, dbFileName + "-wal", dbFileName + "-shm"} {
		info, err := os.Lstat(filepath.Join(dir, name))
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return fmt.Sprintf("cannot stat %s: %v", name, err)
		case !info.Mode().IsRegular():
			return name + " is not a regular file"
		}
	}
	return ""
}

func cannotCheckReason(err error) string {
	return fmt.Sprintf("cannot check whether the worktree exists: %v", err)
}

// stillMissing re-checks c.root and returns a reason to skip when it is not
// certainly missing any more.
func stillMissing(c orphanCandidate) string {
	missing, err := rootIsMissing(c.root)
	switch {
	case err != nil:
		return cannotCheckReason(err)
	case !missing:
		return "worktree exists again"
	}
	return ""
}

// removeOrphan deletes the index of c, or returns the reason it was left alone.
func removeOrphan(c orphanCandidate, opts OrphanOptions, timeout time.Duration) (OrphanIndex, string) {
	orphan := OrphanIndex{Dir: c.dir, Root: c.root, SizeBytes: c.size}
	if reason := stillMissing(c); reason != "" {
		return orphan, reason
	}
	if reason := layoutProblem(c.dir); reason != "" {
		return orphan, reason
	}
	if opts.DryRun {
		return orphan, ""
	}

	dbPath := filepath.Join(c.dir, dbFileName)
	if _, err := os.Lstat(dbPath); err == nil {
		if reason := lockAndClose(c, dbPath, opts, timeout); reason != "" {
			return orphan, reason
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return orphan, fmt.Sprintf("cannot stat the index file: %v", err)
	}
	// The database is closed and unlocked now. A refresh that starts in this
	// instant needs the worktree, so it is checked one last time.
	if reason := stillMissing(c); reason != "" {
		return orphan, reason
	}

	if _, err := removeIndexFiles(c.dir); err != nil {
		return orphan, err.Error()
	}
	left, err := os.ReadDir(c.dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return orphan, fmt.Sprintf("read index directory: %v", err)
	}
	for _, entry := range left {
		orphan.Leftover = append(orphan.Leftover, entry.Name())
	}
	if len(orphan.Leftover) > 0 {
		orphan.DirKept = true
		return orphan, ""
	}
	if err := os.Remove(c.dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return orphan, fmt.Sprintf("remove index directory: %v", err)
	}
	return orphan, ""
}

// lockAndClose takes the write lock a refresh takes, re-checks the worktree
// while holding it, then releases the lock and closes the database so that the
// files can be unlinked. It returns a reason to skip the index, or "".
func lockAndClose(c orphanCandidate, dbPath string, opts OrphanOptions, timeout time.Duration) string {
	// mode=rw: the database is never created here.
	db, err := sql.Open("sqlite", dsn(dbPath, timeout, false))
	if err != nil {
		return fmt.Sprintf("cannot open the index: %v", err)
	}
	ix := &Index{db: db, dbPath: dbPath, lockTimeout: timeout}
	tx, err := ix.beginTx(context.Background())
	if err != nil {
		_ = db.Close()
		if isBusy(err) {
			return fmt.Sprintf("index is busy: another process held its write lock for %s", timeout)
		}
		return fmt.Sprintf("cannot lock the index: %v", err)
	}
	if opts.afterLock != nil {
		opts.afterLock()
	}
	reason := stillMissing(c)
	_ = tx.Rollback()
	if err := db.Close(); err != nil && reason == "" {
		reason = fmt.Sprintf("cannot close the index: %v", err)
	}
	return reason
}
