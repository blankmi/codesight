package engine

import (
	"path/filepath"

	extractpkg "codesight/pkg/extract"
)

// TreeSitterListAdapter wraps the extract package's list implementation, the
// same one behind `cs list`, to implement ListProvider.
type TreeSitterListAdapter struct{}

// List returns the symbol outline of a file, or the per-file symbol summary of
// a directory.
func (a *TreeSitterListAdapter) List(path string, directory bool) (string, []string, error) {
	target := resolveListPath(path)

	var (
		result extractpkg.ListResult
		err    error
	)
	if directory {
		result, err = extractpkg.ListSymbolsSummary(target, "", "raw", "")
	} else {
		result, err = extractpkg.ListSymbols(target, "", "raw", "")
	}
	if err != nil {
		return "", nil, err
	}
	return result.Output, result.Warnings, nil
}

// resolveListPath makes the path absolute and symlink-resolved, matching how
// `cs list -f` resolves its target.
func resolveListPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return abs
	}
	return resolved
}
