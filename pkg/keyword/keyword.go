// Package keyword is a local full-text index of a worktree, kept in one SQLite
// file per worktree outside the repository.
//
// Every file is one document with three FTS5 columns (path, body, identifiers)
// ranked by BM25. Search first reconciles the index with the working tree, so
// branch switches, other worktrees and uncommitted edits need no manual step.
// Freshness is defined by file content alone: no commit or branch is stored.
package keyword

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"codesight/pkg/lsp"
	_ "modernc.org/sqlite" // pure-Go SQLite driver with FTS5
)

const (
	// FormatVersion identifies the table layout. A change rebuilds the index.
	FormatVersion = "1"
	// TokenizerVersion identifies how text is tokenized for indexing and
	// querying: the FTS5 tokenizer configuration plus the identifier rules.
	// A change rebuilds the index.
	TokenizerVersion = "unicode61-rd2+ident1"

	// DefaultLockTimeout bounds the wait for another process that is
	// refreshing the same index.
	DefaultLockTimeout = 30 * time.Second
	// DefaultMaxFileBytes is the size above which a file is seen but not indexed.
	DefaultMaxFileBytes = 1 << 20
	// DefaultLimit is the number of files returned by Search.
	DefaultLimit = 10
	// DefaultMaxLinesPerFile bounds the matched lines returned per file.
	DefaultMaxLinesPerFile = 5

	// binarySniffBytes is how much of a file is checked for NUL bytes.
	binarySniffBytes = 8000
	// racyWindow is how close to the previous scan start a modification time
	// must be for the file to be hashed again even though its stat matches: an
	// edit within the timestamp granularity of the earlier read is invisible
	// to a size+mtime comparison.
	racyWindow = 2 * time.Second

	// Column weights for bm25(path, body, identifiers).
	weightPath        = 10.0
	weightBody        = 1.0
	weightIdentifiers = 5.0

	indexSubdir = "index"
	dbFileName  = "index.db"
	rootMarker  = "root"
)

var (
	// ErrBusy is returned when another process holds the index for longer than
	// the lock timeout.
	ErrBusy = errors.New("keyword index is busy")
	// ErrIncompleteScan is returned when the working tree could not be read
	// completely. The index is left unchanged.
	ErrIncompleteScan = errors.New("incomplete scan of the working tree")
	// ErrNoSearchableTerms is returned for a query without any letter or digit.
	ErrNoSearchableTerms = errors.New("query has no searchable terms")
	// ErrChangedDuringSearch is returned when a result file still differs from
	// the index after the retry.
	ErrChangedDuringSearch = errors.New("files changed while searching")
)

// Options locates and configures the index of one worktree.
type Options struct {
	// Root is the worktree root. It is made absolute and symlink-resolved.
	Root string
	// StateDir overrides ${CODESIGHT_STATE_DIR:-~/.codesight}.
	StateDir string
	// LockTimeout bounds the wait for a competing refresh (default 30s).
	LockTimeout time.Duration
	// MaxFileBytes is the size above which files are not indexed (default 1 MiB).
	MaxFileBytes int64
}

// Index is an open index of one worktree. It is safe for concurrent use.
type Index struct {
	db           *sql.DB
	root         string
	dir          string
	dbPath       string
	lockTimeout  time.Duration
	maxFileBytes int64

	// beforeVerify runs before result files are re-hashed; tests use it to
	// change files at that point.
	beforeVerify func()
}

type location struct {
	root   string
	dir    string
	dbPath string
}

// ResolveStateDir returns the state root, shared with the language-server
// lifecycle state.
func ResolveStateDir() (string, error) {
	return lsp.ResolveStateDir()
}

// CanonicalRoot returns the absolute, symlink-resolved form of root.
func CanonicalRoot(root string) (string, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("resolve worktree root: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("resolve worktree root: %w", err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("stat worktree root: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("worktree root is not a directory: %s", resolved)
	}
	return resolved, nil
}

func locate(opts Options) (location, error) {
	root, err := CanonicalRoot(opts.Root)
	if err != nil {
		return location{}, err
	}
	stateDir := opts.StateDir
	if stateDir == "" {
		if stateDir, err = ResolveStateDir(); err != nil {
			return location{}, err
		}
	} else if stateDir, err = filepath.Abs(stateDir); err != nil {
		return location{}, fmt.Errorf("resolve state dir: %w", err)
	}
	dir := filepath.Join(stateDir, indexSubdir, rootHash(root))
	return location{root: root, dir: dir, dbPath: filepath.Join(dir, dbFileName)}, nil
}

// Open prepares the index of the worktree at opts.Root. The database itself is
// created by the first Refresh or Search.
func Open(opts Options) (*Index, error) {
	loc, err := locate(opts)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(loc.dir, 0o700); err != nil {
		return nil, fmt.Errorf("create index directory: %w", err)
	}
	if err := writeRootMarker(loc); err != nil {
		return nil, err
	}

	timeout := opts.LockTimeout
	if timeout <= 0 {
		timeout = DefaultLockTimeout
	}
	maxBytes := opts.MaxFileBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxFileBytes
	}
	db, err := sql.Open("sqlite", dsn(loc.dbPath, timeout, true))
	if err != nil {
		return nil, fmt.Errorf("open index: %w", err)
	}
	return &Index{
		db:           db,
		root:         loc.root,
		dir:          loc.dir,
		dbPath:       loc.dbPath,
		lockTimeout:  timeout,
		maxFileBytes: maxBytes,
	}, nil
}

// Close releases the database handle.
func (ix *Index) Close() error {
	return ix.db.Close()
}

// Path returns the index file.
func (ix *Index) Path() string { return ix.dbPath }

// Root returns the canonical worktree root.
func (ix *Index) Root() string { return ix.root }

// dsn builds the connection string. Every connection waits up to timeout for a
// competing writer, uses WAL so readers never block on a refresh, and begins
// transactions with the write lock already taken, so a second refresh waits
// before it scans instead of after.
func dsn(path string, timeout time.Duration, create bool) string {
	u := url.URL{Scheme: "file", Path: path}
	q := url.Values{}
	q.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", timeout.Milliseconds()))
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Set("_txlock", "immediate")
	if !create {
		q.Set("mode", "rw")
	}
	return u.String() + "?" + q.Encode()
}
