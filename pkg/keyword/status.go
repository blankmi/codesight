package keyword

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"time"
)

// Status describes the index of one worktree.
type Status struct {
	Root      string
	IndexPath string
	// Exists is false when no index file has been created yet.
	Exists bool
	// Files counts indexed files; Skipped counts files seen but not indexed
	// (binary or too large).
	Files   int
	Skipped int
	// SizeBytes is the size of the database file plus its write-ahead log.
	SizeBytes        int64
	LastRefresh      time.Time
	FormatVersion    string
	TokenizerVersion string

	// Page figures of the database file alone (the WAL is not counted).
	// FreePages are pages SQLite keeps on its freelist and reuses before it
	// grows the file; they are not a promise that the file would shrink.
	PageSize  int64
	PageCount int64
	FreePages int64
}

// ReusableBytes is the space of the freelist pages: freelist_count x page_size.
func (s Status) ReusableBytes() int64 { return s.FreePages * s.PageSize }

// ReusablePercent is the share of the database's pages that are on the
// freelist: freelist_count / page_count, in percent.
func (s Status) ReusablePercent() float64 {
	if s.PageCount <= 0 {
		return 0
	}
	return float64(s.FreePages) / float64(s.PageCount) * 100
}

// ReadStatus reports on the index at opts.Root without creating it.
func ReadStatus(opts Options) (Status, error) {
	loc, err := locate(opts)
	if err != nil {
		return Status{}, err
	}
	st := Status{Root: loc.root, IndexPath: loc.dbPath}
	if _, err := os.Stat(loc.dbPath); errors.Is(err, fs.ErrNotExist) {
		return st, nil
	} else if err != nil {
		return st, fmt.Errorf("stat index: %w", err)
	}

	timeout := opts.LockTimeout
	if timeout <= 0 {
		timeout = DefaultLockTimeout
	}
	// query_only makes the connection refuse writes, so reading the status can
	// never change the index.
	db, err := sql.Open("sqlite", dsn(loc.dbPath, timeout, false)+"&_pragma=query_only(1)")
	if err != nil {
		return st, fmt.Errorf("open index: %w", err)
	}
	defer db.Close()
	return st, fillStatus(context.Background(), db, &st)
}

// Status reports on this index.
func (ix *Index) Status(ctx context.Context) (Status, error) {
	st := Status{Root: ix.root, IndexPath: ix.dbPath}
	if _, err := os.Stat(ix.dbPath); errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err := fillStatus(ctx, ix.db, &st); err != nil {
		return st, ix.wrapDB("read status", err)
	}
	return st, nil
}

func fillStatus(ctx context.Context, db *sql.DB, st *Status) error {
	st.Exists = true
	st.SizeBytes = fileSize(st.IndexPath) + fileSize(st.IndexPath+"-wal")

	for pragma, dst := range map[string]*int64{
		"page_size":      &st.PageSize,
		"page_count":     &st.PageCount,
		"freelist_count": &st.FreePages,
	} {
		if err := db.QueryRowContext(ctx, "PRAGMA "+pragma).Scan(dst); err != nil {
			return fmt.Errorf("read %s: %w", pragma, err)
		}
	}

	var name string
	err := db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'meta'`).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // file exists but holds no index yet
	}
	if err != nil {
		return fmt.Errorf("read schema: %w", err)
	}

	if err := db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(content_hash IS NOT NULL), 0), COALESCE(SUM(content_hash IS NULL), 0) FROM files`).
		Scan(&st.Files, &st.Skipped); err != nil {
		return fmt.Errorf("count files: %w", err)
	}
	if st.FormatVersion, err = readMeta(ctx, db, metaFormat); err != nil {
		return err
	}
	if st.TokenizerVersion, err = readMeta(ctx, db, metaTokenizer); err != nil {
		return err
	}
	last, err := readMeta(ctx, db, metaLastRefresh)
	if err != nil {
		return err
	}
	if ns, perr := strconv.ParseInt(last, 10, 64); perr == nil {
		st.LastRefresh = time.Unix(0, ns)
	}
	return nil
}

func fileSize(path string) int64 {
	if info, err := os.Stat(path); err == nil {
		return info.Size()
	}
	return 0
}
