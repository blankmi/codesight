package keyword

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"
)

// DefaultSourceDemotion is the score factor of test, doc and generated files in
// the default ranking.
const DefaultSourceDemotion = 0.5

// RankOptions selects how Search orders files. The zero value is the plain
// ranking: every query term ORed, ordered by bm25 with the column weights of
// this package, ties broken by path. The other fields are alternatives that
// can be measured against it; DefaultRank is the combination Search uses.
type RankOptions struct {
	// Weights replaces the default bm25 column weights when set.
	Weights *ColumnWeights
	// Rewrite drops question boilerplate or stop words from natural-language
	// queries before they are parsed.
	Rewrite QueryRewrite
	// StemPrefixes also matches, for each word of a natural-language query,
	// the files holding words that start with its stem ("reuse" finds
	// "reused" and "reusing").
	StemPrefixes bool
	// CoverageFirst orders files by the number of distinct query terms they
	// contain before bm25 is consulted.
	CoverageFirst bool
	// SourceDemotion, when in (0, 1), multiplies the score of test, doc and
	// generated files by this factor.
	SourceDemotion float64
}

// DefaultRank is the ranking Search uses when SearchOptions.Rank is nil: the
// plain ranking with test, doc and generated files ranked below source files
// with a similar match. On the evaluation cases (see package rankeval) this is
// the component that carries the measured gain on held-out queries. The
// stop-word rewrites, stem prefixes, coverage ordering and column weights stay
// available as options for the evaluation but are not used by default.
func DefaultRank() RankOptions {
	return RankOptions{SourceDemotion: DefaultSourceDemotion}
}

// ColumnWeights are the bm25 weights of the path, body and identifiers columns.
type ColumnWeights struct {
	Path, Body, Identifiers float64
}

// DefaultColumnWeights are the weights used when RankOptions.Weights is nil.
func DefaultColumnWeights() ColumnWeights {
	return ColumnWeights{Path: weightPath, Body: weightBody, Identifiers: weightIdentifiers}
}

// QueryRewrite is a rewrite applied to natural-language queries.
type QueryRewrite int

const (
	// RewriteNone leaves the query as typed.
	RewriteNone QueryRewrite = iota
	// RewriteStripLead removes a leading question phrase such as "how does the".
	RewriteStripLead
	// RewriteStopWords removes English stop words.
	RewriteStopWords
	// RewriteStopWordsDE removes English and German stop words.
	RewriteStopWordsDE
)

func (o RankOptions) weights() ColumnWeights {
	if o.Weights != nil {
		return *o.Weights
	}
	return DefaultColumnWeights()
}

// reordersAll reports whether the final order cannot be taken from the SQL
// order, so that every matching file has to be read before the limit applies.
func (o RankOptions) reordersAll() bool {
	return o.CoverageFirst || (o.SourceDemotion > 0 && o.SourceDemotion < 1)
}

// parseRankedQuery parses query after the rewrite of rank has been applied. A
// rewrite that would leave no term keeps the query as typed.
func parseRankedQuery(query string, rank RankOptions) parsedQuery {
	rewritten := rewriteQuery(query, rank.Rewrite)
	q := parseQuery(rewritten)
	if q.empty() {
		q = parseQuery(query)
	}
	if rank.StemPrefixes && isNaturalLanguage(query) {
		q.addPrefixes(stemPrefixes(strings.Fields(rewritten)))
	}
	return q
}

// rankFiles returns the best files for q that pass filter, best first.
func (ix *Index) rankFiles(ctx context.Context, q parsedQuery, filter fileFilter, limit int, rank RankOptions) ([]candidate, error) {
	w := rank.weights()
	rows, err := ix.db.QueryContext(ctx, `
		SELECT files.id, files.path, files.content_hash, bm25(fts, ?, ?, ?) AS score
		FROM fts JOIN files ON files.id = fts.rowid
		WHERE fts MATCH ?
		ORDER BY score, files.path`,
		w.Path, w.Body, w.Identifiers, q.matchExpression())
	if err != nil {
		return nil, ix.wrapDB("query index", err)
	}
	defer rows.Close()

	all := rank.reordersAll()
	var cands []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.id, &c.path, &c.hash, &c.score); err != nil {
			return nil, fmt.Errorf("read query result: %w", err)
		}
		if !filter.allows(c.path) {
			continue
		}
		c.score = -c.score // bm25() is lower for better matches
		cands = append(cands, c)
		if !all && len(cands) == limit {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, ix.wrapDB("query index", err)
	}
	if !all {
		return cands, nil
	}

	if f := rank.SourceDemotion; f > 0 && f < 1 {
		for i := range cands {
			if isDemotedSource(cands[i].path) {
				cands[i].score *= f
			}
		}
	}
	var coverage map[int64]int
	if rank.CoverageFirst {
		if coverage, err = ix.termCoverage(ctx, q); err != nil {
			return nil, err
		}
	}
	sort.SliceStable(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if coverage != nil && coverage[a.id] != coverage[b.id] {
			return coverage[a.id] > coverage[b.id]
		}
		if a.score != b.score {
			return a.score > b.score
		}
		return a.path < b.path
	})
	if len(cands) > limit {
		cands = cands[:limit]
	}
	return cands, nil
}

// termCoverage counts, per file id, how many distinct query terms the file
// contains in any column.
func (ix *Index) termCoverage(ctx context.Context, q parsedQuery) (map[int64]int, error) {
	coverage := make(map[int64]int)
	for _, term := range q.terms() {
		rows, err := ix.db.QueryContext(ctx, `SELECT rowid FROM fts WHERE fts MATCH ?`, quoteTerm(term))
		if err != nil {
			return nil, ix.wrapDB("query term coverage", err)
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("read term coverage: %w", err)
			}
			coverage[id]++
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return nil, ix.wrapDB("query term coverage", err)
		}
	}
	return coverage, nil
}

// generatedDirs are directory names whose files are build output or
// third-party code.
var generatedDirs = map[string]struct{}{
	"vendor": {}, "node_modules": {}, "generated": {}, "gen": {},
	"target": {}, "build": {}, "dist": {}, "third_party": {},
}

// isDemotedSource reports whether rel names a test, documentation or generated
// file.
func isDemotedSource(rel string) bool {
	base := path.Base(rel)
	switch {
	case strings.HasSuffix(base, "_test.go"),
		strings.HasPrefix(base, "Test") && strings.HasSuffix(base, ".java"),
		strings.HasSuffix(base, "Test.java"),
		strings.HasSuffix(strings.ToLower(base), ".md"),
		strings.HasSuffix(base, ".pb.go"),
		strings.HasSuffix(base, "_generated.go"):
		return true
	}
	dir := path.Dir(rel)
	if dir == "." {
		return false
	}
	for _, seg := range strings.Split(strings.ToLower(dir), "/") {
		switch seg {
		case "test", "tests", "docs":
			return true
		}
		if _, ok := generatedDirs[seg]; ok {
			return true
		}
	}
	return false
}
