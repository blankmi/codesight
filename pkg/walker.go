package pkg

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	csignore "codesight/pkg/ignore"
)

// ScannedFile is a regular file found by ScanFiles together with the stat data
// used to detect changes.
type ScannedFile struct {
	Path      string // absolute path
	Rel       string // slash-separated path relative to the scanned root
	Size      int64
	ModTimeNs int64
}

// ScanFiles lists every regular file under root that matcher does not ignore,
// whatever its extension, sorted by relative path.
//
// The scan is all-or-nothing: any path that cannot be read is returned as an
// error instead of being skipped, so a caller that treats unseen paths as
// deleted never acts on a partial listing. Symlinks, whether to files or
// directories, and other non-regular entries are neither followed nor listed.
// A file that disappears while the scan runs is not an error; it is simply
// absent from the listing.
func ScanFiles(root string, matcher *csignore.Matcher) ([]ScannedFile, error) {
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, fmt.Errorf("resolve scan root: %w", err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, fmt.Errorf("stat scan root: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("scan root is not a directory: %s", resolved)
	}

	var files []ScannedFile
	err = filepath.WalkDir(resolved, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, fs.ErrNotExist) && path != resolved {
				return nil
			}
			return walkErr
		}
		if path == resolved {
			return nil
		}

		rel, relErr := filepath.Rel(resolved, path)
		if relErr != nil {
			return relErr
		}
		rel = filepath.ToSlash(rel)

		if entry.IsDir() {
			if matcher.MatchesRelative(rel) {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || matcher.MatchesRelative(rel) {
			return nil
		}

		fileInfo, infoErr := entry.Info()
		if infoErr != nil {
			if errors.Is(infoErr, fs.ErrNotExist) {
				return nil
			}
			return infoErr
		}
		files = append(files, ScannedFile{
			Path:      path,
			Rel:       rel,
			Size:      fileInfo.Size(),
			ModTimeNs: fileInfo.ModTime().UnixNano(),
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan %s: %w", resolved, err)
	}

	sort.Slice(files, func(i, j int) bool { return files[i].Rel < files[j].Rel })
	return files, nil
}
