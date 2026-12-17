package engine

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"codesight/pkg/keyword"
)

// KeywordSearchAdapter implements SearchProvider on the local keyword index of
// the workspace. The index is opened, refreshed and queried inside Search, so
// constructing the adapter touches nothing on disk.
type KeywordSearchAdapter struct {
	// StateDir overrides the default state directory; empty uses
	// ${CODESIGHT_STATE_DIR:-~/.codesight}.
	StateDir string
	// Root is the worktree whose index is searched. When empty, the workspace
	// root passed to Search is used.
	Root string
	// Scope restricts results to a path inside the workspace, given absolute,
	// relative to the working directory, or relative to the workspace root. It
	// filters ranked results and never narrows the refresh.
	Scope string
}

// Search refreshes the index and returns the best limit files as references:
// one per matched line, or a single PathOnly reference for a file that matched
// on its path alone. Errors from the index (busy, incomplete scan, file changed
// during the search, no searchable terms) are returned unchanged for the caller
// to report.
func (a *KeywordSearchAdapter) Search(ctx context.Context, workspaceRoot, query string, limit int) ([]SymReference, error) {
	if a.Root != "" {
		workspaceRoot = a.Root
	}
	ix, err := keyword.Open(keyword.Options{Root: workspaceRoot, StateDir: a.StateDir})
	if err != nil {
		return nil, fmt.Errorf("open keyword index: %w", err)
	}
	defer func() { _ = ix.Close() }()

	opts := keyword.SearchOptions{Query: query, Limit: limit}
	if scope := ScopeRelativeToRoot(ix.Root(), a.Scope); scope != "" {
		opts.PathPrefixes = []string{scope}
	}
	result, err := ix.Search(ctx, opts)
	if err != nil {
		return nil, err
	}
	return KeywordReferences(result.Files), nil
}

// KeywordReferences converts ranked files into references.
func KeywordReferences(files []keyword.FileResult) []SymReference {
	var refs []SymReference
	for _, f := range files {
		if f.PathOnly || len(f.Lines) == 0 {
			refs = append(refs, SymReference{File: f.Path, PathOnly: true, PathMatch: f.PathMatch, Score: f.Score, Reason: "keyword"})
			continue
		}
		for _, line := range f.Lines {
			ref := SymReference{File: f.Path, Line: line.Line, Snippet: line.Text, Score: f.Score, Reason: "keyword"}
			if line.Symbol != nil {
				ref.Symbol, ref.SymbolKind, ref.SymbolStart = line.Symbol.Name, line.Symbol.Kind, line.Symbol.StartLine
			}
			refs = append(refs, ref)
		}
	}
	return refs
}

// ScopeRelativeToRoot turns a user-supplied path into a slash-separated path
// relative to root. An absolute path, or one relative to the working directory,
// that lies inside root is made relative; any other value is taken as already
// relative to root. The root itself yields "".
func ScopeRelativeToRoot(root, path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if abs, err := filepath.Abs(path); err == nil {
		if resolved, err := filepath.EvalSymlinks(abs); err == nil {
			abs = resolved
		}
		if rel, err := filepath.Rel(root, abs); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			if rel == "." {
				return ""
			}
			return filepath.ToSlash(rel)
		}
	}
	path = strings.TrimPrefix(filepath.ToSlash(path), "./")
	if path == "." {
		return ""
	}
	return strings.Trim(path, "/")
}
