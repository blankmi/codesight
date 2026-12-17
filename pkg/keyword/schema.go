package keyword

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	sqlite "modernc.org/sqlite"
	sqlitelib "modernc.org/sqlite/lib"
)

// files holds one row per eligible file. content_hash is NULL for a file that
// was seen but is not indexed (binary or too large); such rows keep the scan
// from reading the file again until its size or modification time changes.
//
// fts shares files.id as rowid. It is contentless: text is only needed for
// matching and ranking, and result lines come from the current file.
const schemaSQL = `
CREATE TABLE meta (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
) WITHOUT ROWID;
CREATE TABLE files (
	id           INTEGER PRIMARY KEY,
	path         TEXT NOT NULL UNIQUE,
	size         INTEGER NOT NULL,
	mtime_ns     INTEGER NOT NULL,
	content_hash BLOB
);
CREATE VIRTUAL TABLE fts USING fts5(
	path, body, identifiers,
	content = '', contentless_delete = 1,
	tokenize = 'unicode61 remove_diacritics 2'
);`

const (
	metaFormat      = "format_version"
	metaTokenizer   = "tokenizer_version"
	metaLastScan    = "last_scan_start_ns"
	metaLastRefresh = "last_refresh_ns"
)

// ensureSchema creates the tables, or drops and recreates them when the stored
// format or tokenizer version differs. It reports whether it (re)built them
// and returns the start time of the previous successful scan.
func ensureSchema(ctx context.Context, tx *sql.Tx) (rebuilt bool, lastScanNs int64, err error) {
	var name string
	err = tx.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'meta'`).Scan(&name)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return true, 0, createSchema(ctx, tx)
	case err != nil:
		return false, 0, fmt.Errorf("read schema: %w", err)
	}

	format, err := readMeta(ctx, tx, metaFormat)
	if err != nil {
		return false, 0, err
	}
	tokenizer, err := readMeta(ctx, tx, metaTokenizer)
	if err != nil {
		return false, 0, err
	}
	if format != FormatVersion || tokenizer != TokenizerVersion {
		for _, table := range []string{"fts", "files", "meta"} {
			if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS `+table); err != nil {
				return false, 0, fmt.Errorf("drop %s for rebuild: %w", table, err)
			}
		}
		return true, 0, createSchema(ctx, tx)
	}

	last, err := readMeta(ctx, tx, metaLastScan)
	if err != nil {
		return false, 0, err
	}
	if last != "" {
		lastScanNs, _ = strconv.ParseInt(last, 10, 64)
	}
	return false, lastScanNs, nil
}

func createSchema(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, schemaSQL); err != nil {
		return fmt.Errorf("create schema: %w", err)
	}
	if err := writeMeta(ctx, tx, metaFormat, FormatVersion); err != nil {
		return err
	}
	return writeMeta(ctx, tx, metaTokenizer, TokenizerVersion)
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func readMeta(ctx context.Context, q queryer, key string) (string, error) {
	var value string
	err := q.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read meta %s: %w", key, err)
	}
	return value, nil
}

func writeMeta(ctx context.Context, tx *sql.Tx, key, value string) error {
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO meta(key, value) VALUES (?, ?)`, key, value); err != nil {
		return fmt.Errorf("write meta %s: %w", key, err)
	}
	return nil
}

// isBusy reports whether err is SQLITE_BUSY or SQLITE_LOCKED, which is what a
// wait that outlasted busy_timeout returns.
func isBusy(err error) bool {
	var sqliteErr *sqlite.Error
	if !errors.As(err, &sqliteErr) {
		return false
	}
	switch sqliteErr.Code() & 0xff {
	case sqlitelib.SQLITE_BUSY, sqlitelib.SQLITE_LOCKED:
		return true
	}
	return false
}

// wrapDB adds context to a database error and maps a lock wait that expired to
// ErrBusy.
func (ix *Index) wrapDB(action string, err error) error {
	if isBusy(err) {
		return fmt.Errorf("%w: waited %s for another process using %s (%s): %v",
			ErrBusy, ix.lockTimeout, ix.dbPath, action, err)
	}
	return fmt.Errorf("%s: %w", action, err)
}
