// Package rankeval measures how well the keyword index ranks the files that
// answer a query. A case holds a query and the files that count as a correct
// answer; the first of them to appear in the results gives the rank.
package rankeval

import "unicode"

// Depth is the number of results fetched per query. A first expected file
// below this rank counts as not found.
const Depth = 10

// Metrics summarize the ranks of the first expected file over a set of cases.
type Metrics struct {
	N     int     `json:"n"`
	Hit5  float64 `json:"hit5"`  // share of cases with an expected file in the top 5
	Hit10 float64 `json:"hit10"` // share of cases with an expected file in the top 10
	MRR   float64 `json:"mrr"`   // mean of 1/rank of the first expected file, 0 when not in the top 10
}

// FirstRank returns the 1-based position of the first path in ranked that is
// in expected, or 0 when none is.
func FirstRank(ranked, expected []string) int {
	want := make(map[string]struct{}, len(expected))
	for _, e := range expected {
		want[e] = struct{}{}
	}
	for i, p := range ranked {
		if _, ok := want[p]; ok {
			return i + 1
		}
	}
	return 0
}

// Summarize computes Metrics from first-expected-file ranks, where 0 means the
// file was not found.
func Summarize(ranks []int) Metrics {
	m := Metrics{N: len(ranks)}
	if len(ranks) == 0 {
		return m
	}
	for _, r := range ranks {
		if r < 1 || r > Depth {
			continue
		}
		m.Hit10++
		if r <= 5 {
			m.Hit5++
		}
		m.MRR += 1 / float64(r)
	}
	n := float64(len(ranks))
	m.Hit5 /= n
	m.Hit10 /= n
	m.MRR /= n
	return m
}

// HasIdentifier reports whether query contains a word that is an identifier
// rather than prose: a lower-case letter or digit followed by a capital
// (camelCase, PascalCase), an acronym followed by a capitalized word
// (HTTPServer), or an underscore inside a word.
func HasIdentifier(query string) bool {
	runes := []rune(query)
	for i, r := range runes {
		if i == 0 {
			continue
		}
		prev := runes[i-1]
		switch {
		case r == '_' && unicode.IsLetter(prev):
			return true
		case unicode.IsUpper(r) && (unicode.IsLower(prev) || unicode.IsDigit(prev)):
			return true
		case unicode.IsUpper(r) && unicode.IsUpper(prev) && i+1 < len(runes) && unicode.IsLower(runes[i+1]):
			return true
		}
	}
	return false
}
