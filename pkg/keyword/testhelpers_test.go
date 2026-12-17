package keyword

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// oldTime is the modification time given to test files. It is far enough in
// the past that no file falls into the racy window of the stat check, so tests
// observe the plain size+mtime behavior unless they ask for the racy case.
var oldTime = time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)

// testEnv points the state directory at a fresh temporary directory.
func testEnv(t *testing.T) (stateDir string) {
	t.Helper()
	stateDir = t.TempDir()
	t.Setenv("CODESIGHT_STATE_DIR", stateDir)
	return stateDir
}

// newRoot creates a worktree directory holding files (relative path -> content).
func newRoot(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		writeAt(t, root, rel, content, oldTime)
	}
	return root
}

func writeAt(t *testing.T, root, rel, content string, mtime time.Time) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile %s: %v", rel, err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatalf("Chtimes %s: %v", rel, err)
	}
}

// write creates or replaces a file; the new modification time differs from any
// earlier one, as for an ordinary edit.
func write(t *testing.T, root, rel, content string) {
	t.Helper()
	writeAt(t, root, rel, content, time.Now())
}

func remove(t *testing.T, root, rel string) {
	t.Helper()
	if err := os.Remove(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
		t.Fatalf("Remove %s: %v", rel, err)
	}
}

func openIndex(t *testing.T, root string, mutate ...func(*Options)) *Index {
	t.Helper()
	opts := Options{Root: root, LockTimeout: 5 * time.Second}
	for _, fn := range mutate {
		fn(&opts)
	}
	ix, err := Open(opts)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = ix.Close() })
	return ix
}

func search(t *testing.T, ix *Index, query string, mutate ...func(*SearchOptions)) *SearchResult {
	t.Helper()
	opts := SearchOptions{Query: query}
	for _, fn := range mutate {
		fn(&opts)
	}
	res, err := ix.Search(context.Background(), opts)
	if err != nil {
		t.Fatalf("Search(%q): %v", query, err)
	}
	return res
}

func paths(res *SearchResult) []string {
	out := make([]string, 0, len(res.Files))
	for _, f := range res.Files {
		out = append(out, f.Path)
	}
	return out
}

func hasPath(res *SearchResult, rel string) bool {
	for _, f := range res.Files {
		if f.Path == rel {
			return true
		}
	}
	return false
}

func refresh(t *testing.T, ix *Index, force bool) RefreshStats {
	t.Helper()
	stats, err := ix.Refresh(context.Background(), RefreshOptions{Force: force})
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	return stats
}

func status(t *testing.T, ix *Index) Status {
	t.Helper()
	st, err := ix.Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	return st
}

// rowCounts returns the number of rows in files (indexed only) and in the FTS
// table, read straight from the database.
func rowCounts(t *testing.T, ix *Index) (files, fts int) {
	t.Helper()
	if err := ix.db.QueryRow(`SELECT count(*) FROM files WHERE content_hash IS NOT NULL`).Scan(&files); err != nil {
		t.Fatalf("count files: %v", err)
	}
	if err := ix.db.QueryRow(`SELECT count(*) FROM fts_docsize`).Scan(&fts); err != nil {
		t.Fatalf("count fts: %v", err)
	}
	return files, fts
}

func skipIfRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("permission checks do not apply to root")
	}
}

func joinPaths(res *SearchResult) string {
	return strings.Join(paths(res), ",")
}

// sortedPaths joins result paths in alphabetical order, for assertions about
// which files matched rather than how they ranked.
func sortedPaths(res *SearchResult) string {
	p := paths(res)
	sort.Strings(p)
	return strings.Join(p, ",")
}

// letters encodes i as two lower-case letters. Unique tokens built with it
// contain no digits, which the identifier rules would split off.
func letters(i int) string {
	return string([]byte{byte('a' + i/26%26), byte('a' + i%26)})
}
