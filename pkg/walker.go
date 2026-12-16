package pkg

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	csignore "codesight/pkg/ignore"
)

// defaultExtensions are file extensions to include by default.
var defaultExtensions = map[string]bool{
	".go": true, ".ts": true, ".tsx": true, ".js": true, ".jsx": true,
	".py": true, ".java": true, ".rs": true, ".c": true, ".h": true,
	".cpp": true, ".cc": true, ".cxx": true, ".hpp": true, ".hxx": true,
	".rb": true, ".php": true, ".cs": true, ".swift": true, ".kt": true,
	".scala": true, ".sh": true, ".bash": true, ".sql": true,
}

// WalkOptions configures the file walker.
type WalkOptions struct {
	Extensions    map[string]bool // file extensions to include (nil = defaults)
	ExtraIgnore   []string        // additional patterns to ignore
	MaxFileSizeKB int             // skip files larger than this (0 = no limit)
}

// WalkFiles traverses a directory tree, respecting .gitignore/.csignore and
// returning paths of source code files suitable for indexing.
func WalkFiles(root string, opts *WalkOptions) ([]string, error) {
	matcher, err := matcherForWalk(root, opts)
	if err != nil {
		return nil, err
	}

	return walkFiles(root, opts, matcher)
}

func matcherForWalk(root string, opts *WalkOptions) (*csignore.Matcher, error) {
	return csignore.NewMatcher(root, extraIgnorePatterns(opts))
}

func walkFiles(root string, opts *WalkOptions, matcher *csignore.Matcher) ([]string, error) {
	extensions := extensionsForWalk(opts)
	maxSize := maxFileSizeBytes(opts)

	var files []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil // skip inaccessible paths
		}

		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)

		if info.IsDir() {
			if matcher.MatchesRelative(rel) {
				return filepath.SkipDir
			}
			return nil
		}

		if matcher.MatchesRelative(rel) {
			return nil
		}

		ext := strings.ToLower(filepath.Ext(path))
		if !extensions[ext] {
			return nil
		}

		if maxSize > 0 && info.Size() > maxSize {
			return nil
		}

		files = append(files, path)
		return nil
	})

	return files, err
}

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
// Unlike WalkFiles, the scan is all-or-nothing: any path that cannot be read
// is returned as an error instead of being skipped, so a caller that treats
// unseen paths as deleted never acts on a partial listing. Symlinks, whether
// to files or directories, and other non-regular entries are neither followed
// nor listed. A file that disappears while the scan runs is not an error; it
// is simply absent from the listing.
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

func extensionsForWalk(opts *WalkOptions) map[string]bool {
	if opts == nil || opts.Extensions == nil {
		return defaultExtensions
	}
	return opts.Extensions
}

func extraIgnorePatterns(opts *WalkOptions) []string {
	if opts == nil || len(opts.ExtraIgnore) == 0 {
		return nil
	}
	return append([]string(nil), opts.ExtraIgnore...)
}

func maxFileSizeBytes(opts *WalkOptions) int64 {
	if opts == nil || opts.MaxFileSizeKB <= 0 {
		return 0
	}
	return int64(opts.MaxFileSizeKB) * 1024
}
