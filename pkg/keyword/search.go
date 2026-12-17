package keyword

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// SearchOptions configures Search.
type SearchOptions struct {
	Query string
	// Limit is the number of files returned (default DefaultLimit).
	Limit int
	// PathPrefixes keeps only files at or below one of these worktree-relative
	// paths. Extensions keeps only files with one of these extensions
	// (".go" or "go", case-insensitive). Both filter the ranked hits before
	// Limit is applied; neither narrows the refresh.
	PathPrefixes []string
	Extensions   []string
	// MaxLinesPerFile bounds the matched lines returned per file
	// (default DefaultMaxLinesPerFile).
	MaxLinesPerFile int
	// Force hashes every file during the refresh that precedes the search.
	Force bool
	// Rank selects the ranking; nil selects DefaultRank.
	Rank *RankOptions
}

// SearchResult is the outcome of Search.
type SearchResult struct {
	Files []FileResult
	// Refresh sums the work of every refresh the search ran.
	Refresh RefreshStats
	// Retried is set when a result file differed from the index and the
	// search was run a second time.
	Retried bool
}

type candidate struct {
	id      int64
	path    string
	hash    []byte
	score   float64
	content []byte
}

// Search refreshes the index, ranks files by BM25 (see DefaultRank) and
// returns the top files with their matched lines read from the current content.
//
// Returned files are hashed again before display. A file that no longer
// matches its indexed hash has its row invalidated, and the refresh and the
// query run once more; if a file still differs after that, the search fails
// with ErrChangedDuringSearch.
func (ix *Index) Search(ctx context.Context, opts SearchOptions) (*SearchResult, error) {
	rank := DefaultRank()
	if opts.Rank != nil {
		rank = *opts.Rank
	}
	q := parseRankedQuery(opts.Query, rank)
	if q.empty() {
		return nil, ErrNoSearchableTerms
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	filter := newFilter(opts)

	result := &SearchResult{}
	for attempt := 0; ; attempt++ {
		stats, err := ix.Refresh(ctx, RefreshOptions{Force: opts.Force && attempt == 0})
		if err != nil {
			return nil, err
		}
		result.Refresh.add(stats)

		cands, err := ix.rankFiles(ctx, q, filter, limit, rank)
		if err != nil {
			return nil, err
		}
		if ix.beforeVerify != nil {
			ix.beforeVerify()
		}
		stale, err := ix.verify(cands)
		if err != nil {
			return nil, err
		}
		if len(stale) == 0 {
			result.Files = ix.render(cands, q, opts.MaxLinesPerFile)
			return result, nil
		}
		if attempt > 0 {
			names := make([]string, len(stale))
			for i, c := range stale {
				names[i] = c.path
			}
			return nil, fmt.Errorf("%w: %s", ErrChangedDuringSearch, strings.Join(names, ", "))
		}
		if err := ix.invalidate(ctx, stale); err != nil {
			return nil, err
		}
		result.Retried = true
	}
}

// verify reads each candidate and compares its hash with the indexed one. It
// returns the candidates that differ, including files that disappeared, and
// keeps the verified content of the others for display.
func (ix *Index) verify(cands []candidate) ([]candidate, error) {
	var stale []candidate
	for i := range cands {
		data, err := os.ReadFile(filepath.Join(ix.root, filepath.FromSlash(cands[i].path)))
		if errors.Is(err, fs.ErrNotExist) {
			stale = append(stale, cands[i])
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read %s for display: %w", cands[i].path, err)
		}
		sum := sha256.Sum256(data)
		if !bytes.Equal(sum[:], cands[i].hash) {
			stale = append(stale, cands[i])
			continue
		}
		cands[i].content = data
	}
	return stale, nil
}

// invalidate makes the next refresh re-read the given files regardless of
// their stat data: a negative size never equals a real one. Rows already
// re-indexed by another process are left alone.
func (ix *Index) invalidate(ctx context.Context, stale []candidate) error {
	tx, err := ix.beginTx(ctx)
	if err != nil {
		return ix.wrapDB("begin invalidation", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, c := range stale {
		if _, err := tx.ExecContext(ctx, `UPDATE files SET size = -1 WHERE id = ? AND content_hash = ?`, c.id, c.hash); err != nil {
			return ix.wrapDB("invalidate "+c.path, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return ix.wrapDB("commit invalidation", err)
	}
	return nil
}

type fileFilter struct {
	prefixes   []string
	extensions map[string]struct{}
}

func newFilter(opts SearchOptions) fileFilter {
	var f fileFilter
	for _, p := range opts.PathPrefixes {
		p = strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(p)), "./")
		p = strings.Trim(p, "/")
		if p == "" || p == "." {
			f.prefixes = nil
			break
		}
		f.prefixes = append(f.prefixes, p)
	}
	if len(opts.Extensions) > 0 {
		f.extensions = make(map[string]struct{}, len(opts.Extensions))
		for _, e := range opts.Extensions {
			e = strings.ToLower(strings.TrimSpace(e))
			if e == "" {
				continue
			}
			if !strings.HasPrefix(e, ".") {
				e = "." + e
			}
			f.extensions[e] = struct{}{}
		}
	}
	return f
}

func (f fileFilter) allows(rel string) bool {
	if len(f.prefixes) > 0 {
		ok := false
		for _, p := range f.prefixes {
			if rel == p || strings.HasPrefix(rel, p+"/") {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if f.extensions != nil {
		if _, ok := f.extensions[strings.ToLower(path.Ext(rel))]; !ok {
			return false
		}
	}
	return true
}
