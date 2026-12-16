package keyword

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

// TestFTS5CompiledIn fails with "no such module: fts5" when the SQLite driver
// is built without full-text search. It uses only the driver and no build
// tags, so it guards the plain `go test ./...` and `go install` workflows.
func TestFTS5CompiledIn(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "fts.db"))
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer db.Close()

	if _, err := db.Exec(`CREATE VIRTUAL TABLE docs USING fts5(path, body, identifiers,
		content='', contentless_delete=1, tokenize='unicode61 remove_diacritics 2')`); err != nil {
		t.Fatalf("create fts5 table (contentless_delete needs SQLite >= 3.43): %v", err)
	}
	for i, body := range []string{"alpha beta", "beta gamma", "gamma"} {
		if _, err := db.Exec(`INSERT INTO docs(rowid, path, body, identifiers) VALUES (?, '', ?, '')`, i+1, body); err != nil {
			t.Fatalf("insert: %v", err)
		}
	}

	rows, err := db.Query(`SELECT rowid FROM docs WHERE docs MATCH '"beta"' ORDER BY bm25(docs, 1.0, 1.0, 1.0), rowid`)
	if err != nil {
		t.Fatalf("match query: %v", err)
	}
	var got []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan: %v", err)
		}
		got = append(got, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	rows.Close()
	if len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Fatalf("rowids matching beta = %v, want [1 2]", got)
	}

	if _, err := db.Exec(`DELETE FROM docs WHERE rowid = 1`); err != nil {
		t.Fatalf("contentless delete by rowid: %v", err)
	}
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM docs WHERE docs MATCH '"beta"'`).Scan(&count); err != nil {
		t.Fatalf("count after delete: %v", err)
	}
	if count != 1 {
		t.Fatalf("matches after delete = %d, want 1", count)
	}
}
