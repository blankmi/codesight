// Command cs-rankeval measures the ranking of the keyword index against a file
// of queries and expected answers, offline.
//
//	go run ./cmd/cs-rankeval --cases cases.json --root <tree> --variant v0,v2 --split tune
//
// Evaluate a tree that does not contain the case file: its queries would
// otherwise be indexed and match themselves.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"codesight/pkg/keyword/rankeval"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "cs-rankeval:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("cs-rankeval", flag.ContinueOnError)
	fs.SetOutput(stderr)
	casesFile := fs.String("cases", "", "JSON file with the cases (required)")
	root := fs.String("root", "", "tree to index and search (required)")
	variants := fs.String("variant", "v0", "comma-separated variants; join components with '+', e.g. v2+v4; known: "+strings.Join(rankeval.ComponentNames(), ", "))
	split := fs.String("split", rankeval.SplitTune, "tune, heldout or all")
	asJSON := fs.Bool("json", false, "print JSON instead of a table")
	verbose := fs.Bool("verbose", false, "print the rank of the first expected file of each case (tune split only)")
	stateDir := fs.String("state-dir", "", "directory for the index (default: a temporary directory that is removed afterwards)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *casesFile == "" || *root == "" {
		return fmt.Errorf("--cases and --root are required")
	}
	if *verbose && *split != rankeval.SplitTune {
		return fmt.Errorf("--verbose lists per-case ranks and is only allowed with --split tune")
	}

	cases, err := rankeval.LoadCases(*casesFile)
	if err != nil {
		return err
	}
	selected, err := rankeval.Select(cases, *split)
	if err != nil {
		return err
	}
	if len(selected) == 0 {
		return fmt.Errorf("no cases in split %q", *split)
	}

	dir := *stateDir
	if dir == "" {
		if dir, err = os.MkdirTemp("", "cs-rankeval-"); err != nil {
			return fmt.Errorf("create state dir: %w", err)
		}
		defer func() { _ = os.RemoveAll(dir) }()
	}

	var names []string
	for _, n := range strings.Split(*variants, ",") {
		if n = strings.TrimSpace(n); n != "" {
			names = append(names, n)
		}
	}
	ranks, err := rankeval.Run(context.Background(), rankeval.Config{
		Root:     *root,
		StateDir: dir,
		Cases:    selected,
		Variants: names,
	})
	if err != nil {
		return err
	}

	var rows []rankeval.Row
	for _, v := range ranks {
		rows = append(rows, v.Rows(*split)...)
	}
	if *asJSON {
		out := struct {
			Depth int             `json:"depth"`
			Rows  []rankeval.Row  `json:"rows"`
			Cases []caseRanksJSON `json:"cases,omitempty"`
		}{Depth: rankeval.Depth, Rows: rows}
		if *verbose {
			for _, v := range ranks {
				out.Cases = append(out.Cases, caseRanksJSON{Variant: v.Variant, Ranks: v.Ranks})
			}
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(out)
	}
	printTable(stdout, rows)
	if *verbose {
		printCaseRanks(stdout, ranks)
	}
	return nil
}

type caseRanksJSON struct {
	Variant string              `json:"variant"`
	Ranks   []rankeval.CaseRank `json:"ranks"`
}

func printTable(w io.Writer, rows []rankeval.Row) {
	fmt.Fprintf(w, "MRR counts the first expected file within the top %d; 0 beyond it.\n", rankeval.Depth)
	fmt.Fprintf(w, "%-16s %-8s %4s %7s %7s %7s   %4s %7s %7s %7s\n",
		"variant", "split", "n", "hit@5", "hit@10", "MRR", "n", "hit@5", "hit@10", "MRR")
	fmt.Fprintf(w, "%-16s %-8s %-28s   %s\n", "", "", "all queries", "without identifier queries")
	for _, r := range rows {
		a, p := r.All, r.WithoutIdentifiers
		fmt.Fprintf(w, "%-16s %-8s %4d %7.3f %7.3f %7.3f   %4d %7.3f %7.3f %7.3f\n",
			r.Variant, r.Split, a.N, a.Hit5, a.Hit10, a.MRR, p.N, p.Hit5, p.Hit10, p.MRR)
	}
}

func printCaseRanks(w io.Writer, ranks []rankeval.VariantRanks) {
	for _, v := range ranks {
		fmt.Fprintf(w, "\nranks of the first expected file, variant %s (- = not in the top %d)\n", v.Variant, rankeval.Depth)
		for _, c := range v.Ranks {
			rank := "-"
			if c.Rank > 0 {
				rank = fmt.Sprint(c.Rank)
			}
			fmt.Fprintf(w, "  %-14s %-12s %s\n", c.ID, c.Kind, rank)
		}
	}
}
