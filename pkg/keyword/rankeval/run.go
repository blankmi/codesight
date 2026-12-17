package rankeval

import (
	"context"
	"errors"
	"fmt"

	"codesight/pkg/keyword"
)

// Config describes one evaluation.
type Config struct {
	// Root is the tree to index and search; StateDir holds the index.
	Root, StateDir string
	Cases          []Case
	// Variants are names accepted by ParseVariant.
	Variants []string
}

// CaseRank is the rank of the first expected file of one case; 0 means it was
// not in the top Depth.
type CaseRank struct {
	ID   string `json:"id"`
	Kind string `json:"kind,omitempty"`
	Rank int    `json:"rank"`
}

// VariantRanks are the per-case ranks of one variant.
type VariantRanks struct {
	Variant string
	Ranks   []CaseRank
	// Split of each entry in Ranks and whether its query holds an identifier.
	splits      []string
	identifiers []bool
}

// Row is the summary of one variant over one split.
type Row struct {
	Variant string  `json:"variant"`
	Split   string  `json:"split"`
	All     Metrics `json:"all"`
	// WithoutIdentifiers leaves out the queries for which HasIdentifier holds.
	WithoutIdentifiers Metrics `json:"without_identifiers"`
}

// Run indexes cfg.Root once and ranks every case with every variant.
func Run(ctx context.Context, cfg Config) ([]VariantRanks, error) {
	if err := CheckExpected(cfg.Root, cfg.Cases); err != nil {
		return nil, err
	}
	ix, err := keyword.Open(keyword.Options{Root: cfg.Root, StateDir: cfg.StateDir})
	if err != nil {
		return nil, fmt.Errorf("open index: %w", err)
	}
	defer func() { _ = ix.Close() }()
	if _, err := ix.Refresh(ctx, keyword.RefreshOptions{}); err != nil {
		return nil, fmt.Errorf("build index: %w", err)
	}

	var out []VariantRanks
	for _, name := range cfg.Variants {
		rank, err := ParseVariant(name)
		if err != nil {
			return nil, err
		}
		vr := VariantRanks{Variant: name}
		for _, c := range cfg.Cases {
			res, err := ix.Search(ctx, keyword.SearchOptions{
				Query:           c.Query,
				Limit:           Depth,
				MaxLinesPerFile: 1,
				Rank:            &rank,
			})
			var paths []string
			switch {
			case errors.Is(err, keyword.ErrNoSearchableTerms):
			case err != nil:
				return nil, fmt.Errorf("variant %s, case %s: %w", name, c.ID, err)
			default:
				for _, f := range res.Files {
					paths = append(paths, f.Path)
				}
			}
			vr.Ranks = append(vr.Ranks, CaseRank{ID: c.ID, Kind: c.Kind, Rank: FirstRank(paths, c.Expected)})
			vr.splits = append(vr.splits, c.Split)
			vr.identifiers = append(vr.identifiers, HasIdentifier(c.Query))
		}
		out = append(out, vr)
	}
	return out, nil
}

// Rows summarizes ranks per split: the splits present, in the order tune,
// heldout, and a combined row when split is SplitAll.
func (v VariantRanks) Rows(split string) []Row {
	var labels []string
	switch split {
	case SplitAll:
		labels = []string{SplitTune, SplitHeldout, SplitAll}
	default:
		labels = []string{split}
	}
	rows := make([]Row, 0, len(labels))
	for _, label := range labels {
		var all, plain []int
		for i, cr := range v.Ranks {
			if label != SplitAll && v.splits[i] != label {
				continue
			}
			all = append(all, cr.Rank)
			if !v.identifiers[i] {
				plain = append(plain, cr.Rank)
			}
		}
		rows = append(rows, Row{Variant: v.Variant, Split: label, All: Summarize(all), WithoutIdentifiers: Summarize(plain)})
	}
	return rows
}
