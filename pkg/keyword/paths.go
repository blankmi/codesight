package keyword

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// rootHash names the index directory of a canonical worktree root.
func rootHash(canonicalRoot string) string {
	sum := sha256.Sum256([]byte(canonicalRoot))
	return hex.EncodeToString(sum[:16])
}

// writeRootMarker records which worktree an index directory belongs to, so
// indexes of deleted worktrees can be recognized; the directory name is a hash.
func writeRootMarker(loc location) error {
	marker := filepath.Join(loc.dir, rootMarker)
	if current, err := os.ReadFile(marker); err == nil && string(current) == loc.root {
		return nil
	}
	// A private temporary name lets concurrent first opens each write and
	// rename their own file; rename replaces the marker atomically.
	tmp, err := os.CreateTemp(loc.dir, rootMarker+".tmp-*")
	if err != nil {
		return fmt.Errorf("write index root marker: %w", err)
	}
	tmpName := tmp.Name()
	_, writeErr := tmp.WriteString(loc.root)
	closeErr := tmp.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("write index root marker: %w", err)
	}
	if err := os.Rename(tmpName, marker); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("write index root marker: %w", err)
	}
	return nil
}

// Clear deletes the index of the worktree at opts.Root and nothing else. It
// reports whether anything was removed.
func Clear(opts Options) (bool, error) {
	loc, err := locate(opts)
	if err != nil {
		return false, err
	}
	removed := false
	names := []string{dbFileName, dbFileName + "-wal", dbFileName + "-shm", rootMarker}
	// Temporary marker files are left behind only by a process that died
	// between writing and renaming them.
	if stale, err := filepath.Glob(filepath.Join(loc.dir, rootMarker+".tmp-*")); err == nil {
		for _, path := range stale {
			names = append(names, filepath.Base(path))
		}
	}
	for _, name := range names {
		err := os.Remove(filepath.Join(loc.dir, name))
		switch {
		case err == nil:
			removed = true
		case errors.Is(err, fs.ErrNotExist):
		default:
			return removed, fmt.Errorf("remove index file: %w", err)
		}
	}
	if err := os.Remove(loc.dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return removed, fmt.Errorf("remove index directory: %w", err)
	}
	return removed, nil
}

// IndexInfo describes one index directory under the state directory.
type IndexInfo struct {
	Dir       string
	DBPath    string
	Root      string // worktree root recorded at creation; empty if unknown
	SizeBytes int64
	ModTime   time.Time
	// Orphan is set when the recorded worktree root no longer exists.
	Orphan bool
}

// ListIndexes lists every index directory under stateDir (the default state
// directory when empty), sorted by directory name.
func ListIndexes(stateDir string) ([]IndexInfo, error) {
	if stateDir == "" {
		var err error
		if stateDir, err = ResolveStateDir(); err != nil {
			return nil, err
		}
	}
	base := filepath.Join(stateDir, indexSubdir)
	entries, err := os.ReadDir(base)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list indexes: %w", err)
	}

	var infos []IndexInfo
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(base, entry.Name())
		dbPath := filepath.Join(dir, dbFileName)
		stat, err := os.Stat(dbPath)
		if err != nil {
			continue
		}
		info := IndexInfo{Dir: dir, DBPath: dbPath, SizeBytes: stat.Size(), ModTime: stat.ModTime()}
		if wal, err := os.Stat(dbPath + "-wal"); err == nil {
			info.SizeBytes += wal.Size()
		}
		if data, err := os.ReadFile(filepath.Join(dir, rootMarker)); err == nil {
			info.Root = strings.TrimSpace(string(data))
		}
		if info.Root != "" {
			if _, err := os.Stat(info.Root); errors.Is(err, fs.ErrNotExist) {
				info.Orphan = true
			}
		}
		infos = append(infos, info)
	}
	sort.Slice(infos, func(i, j int) bool { return infos[i].Dir < infos[j].Dir })
	return infos, nil
}
