package keyword

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"strings"
	"time"

	pkg "codesight/pkg"
	csignore "codesight/pkg/ignore"
)

// RefreshOptions configures Refresh.
type RefreshOptions struct {
	// Force hashes every file whatever its size and modification time.
	Force bool
}

// RefreshStats counts what one refresh did.
type RefreshStats struct {
	Scanned   int  // eligible regular files found
	Unchanged int  // size and mtime matched; not read
	Hashed    int  // files read and hashed
	Added     int  // new files indexed
	Updated   int  // known files whose indexed state changed
	Reindexed int  // documents written to the full-text table (Added + re-indexed Updated)
	Removed   int  // rows removed for vanished or newly ignored files
	Skipped   int  // files seen but not indexed (binary or too large)
	Rebuilt   bool // tables were created or recreated
}

func (s *RefreshStats) add(o RefreshStats) {
	s.Scanned += o.Scanned
	s.Unchanged += o.Unchanged
	s.Hashed += o.Hashed
	s.Added += o.Added
	s.Updated += o.Updated
	s.Reindexed += o.Reindexed
	s.Removed += o.Removed
	s.Skipped += o.Skipped
	s.Rebuilt = s.Rebuilt || o.Rebuilt
}

type fileRow struct {
	id      int64
	size    int64
	mtimeNs int64
	hash    []byte
}

// Refresh reconciles the index with the working tree in one transaction.
//
// Rows are only deleted after the scan of regular files completed. If the walk
// or any file read fails, the transaction is rolled back and the error wraps
// ErrIncompleteScan; the index is left as it was.
func (ix *Index) Refresh(ctx context.Context, opts RefreshOptions) (RefreshStats, error) {
	tx, err := ix.beginTx(ctx)
	if err != nil {
		return RefreshStats{}, ix.wrapDB("begin refresh", err)
	}
	defer func() { _ = tx.Rollback() }()

	stats, err := ix.refreshTx(ctx, tx, opts)
	if err != nil {
		return RefreshStats{}, err
	}
	if err := tx.Commit(); err != nil {
		return RefreshStats{}, ix.wrapDB("commit refresh", err)
	}
	return stats, nil
}

// beginTx starts a write transaction. While a new database is still being
// switched to WAL mode, SQLite can answer SQLITE_BUSY at once, without running
// the busy handler, to avoid a lock deadlock between two connections that both
// want to write. Such an answer is transient, so the attempt is repeated until
// the lock timeout has passed; a wait that already used the whole timeout is
// not repeated.
func (ix *Index) beginTx(ctx context.Context) (*sql.Tx, error) {
	deadline := time.Now().Add(ix.lockTimeout)
	for delay := time.Millisecond; ; delay = min(delay*2, 50*time.Millisecond) {
		tx, err := ix.db.BeginTx(ctx, nil)
		if err == nil || !isBusy(err) || !time.Now().Add(delay).Before(deadline) {
			return tx, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}
}

func (ix *Index) refreshTx(ctx context.Context, tx *sql.Tx, opts RefreshOptions) (RefreshStats, error) {
	var stats RefreshStats
	scanStart := time.Now()

	rebuilt, lastScanNs, err := ensureSchema(ctx, tx)
	if err != nil {
		return stats, ix.wrapDB("prepare index", err)
	}
	stats.Rebuilt = rebuilt

	matcher, err := csignore.NewMatcher(ix.root, nil)
	if err != nil {
		return stats, fmt.Errorf("load ignore rules: %w", err)
	}
	scanned, err := pkg.ScanFiles(ix.root, matcher)
	if err != nil {
		return stats, fmt.Errorf("%w: %w", ErrIncompleteScan, err)
	}

	existing, err := loadRows(ctx, tx)
	if err != nil {
		return stats, ix.wrapDB("load file table", err)
	}

	st, err := prepareStatements(ctx, tx)
	if err != nil {
		return stats, ix.wrapDB("prepare statements", err)
	}
	defer st.close()

	// Files whose modification time is not older than the previous scan by
	// more than racyWindow may have been edited after that scan read them
	// without any change visible to stat.
	racyFloor := int64(math.MaxInt64)
	if lastScanNs > 0 {
		racyFloor = lastScanNs - racyWindow.Nanoseconds()
	}

	seen := make(map[int64]struct{}, len(scanned))
	for i, file := range scanned {
		if i%256 == 0 {
			if err := ctx.Err(); err != nil {
				return stats, err
			}
		}
		stats.Scanned++

		row, known := existing[file.Rel]
		if known {
			seen[row.id] = struct{}{}
			if !opts.Force && row.size == file.Size && row.mtimeNs == file.ModTimeNs && row.mtimeNs < racyFloor {
				stats.Unchanged++
				if row.hash == nil {
					stats.Skipped++
				}
				continue
			}
		}

		content, hash, err := ix.readForIndex(file, &stats)
		if errors.Is(err, fs.ErrNotExist) {
			// Removed after the walk: absent now, like a file the walk
			// would not have listed.
			stats.Scanned--
			if known {
				delete(seen, row.id)
			}
			continue
		}
		if err != nil {
			return stats, fmt.Errorf("%w: read %s: %w", ErrIncompleteScan, file.Rel, err)
		}

		if err := ix.applyFile(ctx, st, &stats, file, row, known, content, hash); err != nil {
			return stats, ix.wrapDB("index "+file.Rel, err)
		}
	}

	for rel, row := range existing {
		if _, ok := seen[row.id]; ok {
			continue
		}
		if err := st.removeRow(ctx, row); err != nil {
			return stats, ix.wrapDB("remove "+rel, err)
		}
		stats.Removed++
	}

	if err := writeMeta(ctx, tx, metaLastScan, fmt.Sprint(scanStart.UnixNano())); err != nil {
		return stats, ix.wrapDB("record refresh", err)
	}
	if err := writeMeta(ctx, tx, metaLastRefresh, fmt.Sprint(time.Now().UnixNano())); err != nil {
		return stats, ix.wrapDB("record refresh", err)
	}
	return stats, nil
}

// readForIndex returns the content and hash of file, or a nil hash when the
// file is not to be indexed: larger than the size cap (not read at all), or
// binary (a NUL byte in the first binarySniffBytes).
func (ix *Index) readForIndex(file pkg.ScannedFile, stats *RefreshStats) (content []byte, hash []byte, err error) {
	if file.Size > ix.maxFileBytes {
		return nil, nil, nil
	}
	data, err := os.ReadFile(file.Path)
	if err != nil {
		return nil, nil, err
	}
	stats.Hashed++
	head := data
	if len(head) > binarySniffBytes {
		head = head[:binarySniffBytes]
	}
	if bytes.IndexByte(head, 0) >= 0 {
		return nil, nil, nil
	}
	sum := sha256.Sum256(data)
	return data, sum[:], nil
}

func (ix *Index) applyFile(ctx context.Context, st *statements, stats *RefreshStats, file pkg.ScannedFile,
	row fileRow, known bool, content, hash []byte) error {

	indexed := hash != nil
	if known && row.hash == nil && !indexed {
		stats.Skipped++
		return st.updateStat(ctx, row.id, file)
	}
	if known && indexed && bytes.Equal(row.hash, hash) {
		return st.updateStat(ctx, row.id, file)
	}

	id := row.id
	switch {
	case known:
		if err := st.updateFile(ctx, row.id, file, hash); err != nil {
			return err
		}
		if row.hash != nil {
			if err := st.deleteDoc(ctx, row.id); err != nil {
				return err
			}
		}
		stats.Updated++
	default:
		var err error
		if id, err = st.insertFile(ctx, file, hash); err != nil {
			return err
		}
		if indexed {
			stats.Added++
		}
	}

	if !indexed {
		stats.Skipped++
		return nil
	}
	body := strings.ToValidUTF8(string(content), "�")
	if err := st.insertDoc(ctx, id, PathText(file.Rel), body, IdentifierText(body)); err != nil {
		return err
	}
	stats.Reindexed++
	return nil
}

func loadRows(ctx context.Context, tx *sql.Tx) (map[string]fileRow, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, path, size, mtime_ns, content_hash FROM files`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	existing := make(map[string]fileRow)
	for rows.Next() {
		var (
			row  fileRow
			path string
		)
		if err := rows.Scan(&row.id, &path, &row.size, &row.mtimeNs, &row.hash); err != nil {
			return nil, err
		}
		existing[path] = row
	}
	return existing, rows.Err()
}

type statements struct {
	insertFileStmt *sql.Stmt
	updateFileStmt *sql.Stmt
	updateStatStmt *sql.Stmt
	deleteFileStmt *sql.Stmt
	insertDocStmt  *sql.Stmt
	deleteDocStmt  *sql.Stmt
}

func prepareStatements(ctx context.Context, tx *sql.Tx) (*statements, error) {
	s := &statements{}
	var err error
	prepare := func(dst **sql.Stmt, query string) {
		if err != nil {
			return
		}
		*dst, err = tx.PrepareContext(ctx, query)
	}
	prepare(&s.insertFileStmt, `INSERT INTO files(path, size, mtime_ns, content_hash) VALUES (?, ?, ?, ?)`)
	prepare(&s.updateFileStmt, `UPDATE files SET size = ?, mtime_ns = ?, content_hash = ? WHERE id = ?`)
	prepare(&s.updateStatStmt, `UPDATE files SET size = ?, mtime_ns = ? WHERE id = ?`)
	prepare(&s.deleteFileStmt, `DELETE FROM files WHERE id = ?`)
	prepare(&s.insertDocStmt, `INSERT INTO fts(rowid, path, body, identifiers) VALUES (?, ?, ?, ?)`)
	prepare(&s.deleteDocStmt, `DELETE FROM fts WHERE rowid = ?`)
	if err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

func (s *statements) close() {
	for _, stmt := range []*sql.Stmt{s.insertFileStmt, s.updateFileStmt, s.updateStatStmt,
		s.deleteFileStmt, s.insertDocStmt, s.deleteDocStmt} {
		if stmt != nil {
			_ = stmt.Close()
		}
	}
}

// hashArg binds a missing hash as SQL NULL rather than an empty blob.
func hashArg(hash []byte) any {
	if hash == nil {
		return nil
	}
	return hash
}

func (s *statements) insertFile(ctx context.Context, f pkg.ScannedFile, hash []byte) (int64, error) {
	res, err := s.insertFileStmt.ExecContext(ctx, f.Rel, f.Size, f.ModTimeNs, hashArg(hash))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *statements) updateFile(ctx context.Context, id int64, f pkg.ScannedFile, hash []byte) error {
	_, err := s.updateFileStmt.ExecContext(ctx, f.Size, f.ModTimeNs, hashArg(hash), id)
	return err
}

func (s *statements) updateStat(ctx context.Context, id int64, f pkg.ScannedFile) error {
	_, err := s.updateStatStmt.ExecContext(ctx, f.Size, f.ModTimeNs, id)
	return err
}

func (s *statements) insertDoc(ctx context.Context, id int64, path, body, identifiers string) error {
	_, err := s.insertDocStmt.ExecContext(ctx, id, path, body, identifiers)
	return err
}

func (s *statements) deleteDoc(ctx context.Context, id int64) error {
	_, err := s.deleteDocStmt.ExecContext(ctx, id)
	return err
}

func (s *statements) removeRow(ctx context.Context, row fileRow) error {
	if row.hash != nil {
		if err := s.deleteDoc(ctx, row.id); err != nil {
			return err
		}
	}
	_, err := s.deleteFileStmt.ExecContext(ctx, row.id)
	return err
}
