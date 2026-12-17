package keyword

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"codesight/pkg/extract"
	"codesight/pkg/snippet"
)

// Symbol is the innermost named declaration around a matched line.
type Symbol struct {
	Name      string
	Kind      string
	StartLine int
	EndLine   int
}

// MatchedLine is one line of the current file content that matches the query.
type MatchedLine struct {
	Line   int    // 1-based
	Text   string // bounded to snippet.MaxRunes
	Symbol *Symbol
}

// LineRange is an inclusive range of line numbers.
type LineRange struct {
	Start, End int
}

// FileResult is one ranked file.
type FileResult struct {
	Path  string  // worktree-relative, slash-separated
	Score float64 // BM25, higher is better; for ordering, not for display
	// PathOnly is set when the file matched on its path or identifiers but no
	// line of its current content matches; it carries no snippet.
	PathOnly bool
	// PathMatch is set when a query term occurs in the file's path. A PathOnly
	// file without it was ranked by the index for reasons that no line of the
	// current content shows.
	PathMatch bool
	// Lines are the best matching lines, in file order, at most
	// MaxLinesPerFile of them; Ranges merge adjacent ones.
	Lines  []MatchedLine
	Ranges []LineRange
	// TotalMatchedLines counts every matching line, shown or not.
	TotalMatchedLines int
	// Symbol is the enclosing symbol of the best matching line, when the
	// language is supported.
	Symbol *Symbol
}

type scoredLine struct {
	line  int // 0-based index into lines
	terms int
}

func (ix *Index) render(cands []candidate, q parsedQuery, maxLines int) []FileResult {
	if maxLines <= 0 {
		maxLines = DefaultMaxLinesPerFile
	}
	results := make([]FileResult, 0, len(cands))
	for _, c := range cands {
		results = append(results, renderFile(c, q, maxLines))
	}
	return results
}

func renderFile(c candidate, q parsedQuery, maxLines int) FileResult {
	res := FileResult{Path: c.path, Score: c.score}

	text := strings.ToValidUTF8(string(c.content), "�")
	lines := strings.Split(text, "\n")

	var matched []scoredLine
	for i, line := range lines {
		if n := q.lineMatches(line); n > 0 {
			matched = append(matched, scoredLine{line: i, terms: n})
		}
	}
	res.TotalMatchedLines = len(matched)
	if len(matched) == 0 {
		res.PathOnly = true
		res.PathMatch = q.lineMatches(c.path) > 0
		return res
	}

	// Best lines first (most distinct terms, then earliest); the best one
	// names the file-level symbol. Shown lines are then put in file order.
	sort.SliceStable(matched, func(i, j int) bool { return matched[i].terms > matched[j].terms })
	if len(matched) > maxLines {
		matched = matched[:maxLines]
	}
	bestLine := matched[0].line
	sort.Slice(matched, func(i, j int) bool { return matched[i].line < matched[j].line })

	var symbols []extract.ListSymbol
	if extract.SupportsSymbols(c.path) {
		// Symbols are best effort; a file that does not parse has none.
		symbols, _ = extract.SymbolsInSource(c.path, c.content)
	}

	for _, m := range matched {
		raw := strings.TrimSuffix(lines[m.line], "\r")
		ml := MatchedLine{
			Line:   m.line + 1,
			Text:   snippet.Bound(raw, firstTermIn(raw, q)),
			Symbol: enclosingSymbol(symbols, m.line+1),
		}
		res.Lines = append(res.Lines, ml)
		if m.line == bestLine {
			res.Symbol = ml.Symbol
		}
	}
	res.Ranges = mergeRanges(res.Lines)
	return res
}

// firstTermIn returns the text of line that matches the first query term found
// in it, so the snippet window can be centered on it. The comparison is
// case-insensitive; lowering a rune can change its byte length (U+212A KELVIN
// SIGN is three bytes, its lowercase one), so offsets in the lowered text are
// mapped back to the original line rune by rune.
func firstTermIn(line string, q parsedQuery) string {
	lower := make([]byte, 0, len(line))
	origin := make([]int, 0, len(line)+1) // lowered byte offset -> start of its source rune
	for start, r := range line {
		n := len(lower)
		lower = utf8.AppendRune(lower, unicode.ToLower(r))
		for ; n < len(lower); n++ {
			origin = append(origin, start)
		}
	}
	origin = append(origin, len(line))

	text := string(lower)
	terms := q.terms()
	for _, p := range q.prefixes {
		terms = append(terms, p.stem)
	}
	for _, term := range terms {
		lowerTerm := strings.ToLower(term)
		if lowerTerm == "" {
			continue
		}
		if i := strings.Index(text, lowerTerm); i >= 0 {
			return line[origin[i]:origin[i+len(lowerTerm)]]
		}
	}
	return ""
}

func enclosingSymbol(symbols []extract.ListSymbol, line int) *Symbol {
	var best *extract.ListSymbol
	for i := range symbols {
		s := &symbols[i]
		if line < s.StartLine || line > s.EndLine {
			continue
		}
		if best == nil || s.EndLine-s.StartLine < best.EndLine-best.StartLine ||
			(s.EndLine-s.StartLine == best.EndLine-best.StartLine && s.StartLine > best.StartLine) {
			best = s
		}
	}
	if best == nil {
		return nil
	}
	return &Symbol{Name: best.Name, Kind: best.SymbolType, StartLine: best.StartLine, EndLine: best.EndLine}
}

func mergeRanges(lines []MatchedLine) []LineRange {
	var ranges []LineRange
	for _, l := range lines {
		if n := len(ranges); n > 0 && l.Line == ranges[n-1].End+1 {
			ranges[n-1].End = l.Line
			continue
		}
		ranges = append(ranges, LineRange{Start: l.Line, End: l.Line})
	}
	return ranges
}
