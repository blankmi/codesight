package engine

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// RenderKeywordMatches renders keyword results on their own, in the layout
// the unified query uses for them, for commands that run the keyword search
// directly.
func RenderKeywordMatches(query string, refs []SymReference, verbose bool) string {
	files := make(map[string]struct{})
	for _, ref := range refs {
		files[ref.File] = struct{}{}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "## Matches (%d %s, source: %s)\n", len(files), pluralize("file", len(files)), describeSource("keyword"))
	writeKeywordGroups(&b, refs, verbose)
	return b.String()
}

func pluralize(noun string, n int) string {
	if n == 1 {
		return noun
	}
	return noun + "s"
}

// writeKeywordGroups prints keyword references per file, in the order the
// files were ranked: the path with its matched line ranges and the enclosing
// symbol, then the matched lines. A file that matched only on its path is
// shown as such, without a snippet. Snippets arrive already bounded by the
// keyword search and are printed as they are.
func writeKeywordGroups(b *strings.Builder, refs []SymReference, verbose bool) {
	type group struct {
		file string
		refs []SymReference
	}
	var groups []group
	index := make(map[string]int)
	for _, ref := range refs {
		i, ok := index[ref.File]
		if !ok {
			i = len(groups)
			index[ref.File] = i
			groups = append(groups, group{file: ref.File})
		}
		groups[i].refs = append(groups[i].refs, ref)
	}

	for _, g := range groups {
		sort.SliceStable(g.refs, func(i, j int) bool { return g.refs[i].Line < g.refs[j].Line })

		var lines []SymReference
		for _, ref := range g.refs {
			if !ref.PathOnly {
				lines = append(lines, ref)
			}
		}

		score := ""
		if verbose && len(g.refs) > 0 && g.refs[0].Score != 0 {
			score = fmt.Sprintf("  [score %.2f]", g.refs[0].Score)
		}
		if len(lines) == 0 {
			// Only a query term in the path justifies calling it a path match;
			// otherwise the index ranked the file for a reason no current line shows.
			label := "matched in index; no line located"
			if g.refs[0].PathMatch {
				label = "path match"
			}
			fmt.Fprintf(b, "%s  (%s)%s\n", g.file, label, score)
			continue
		}

		headerSymbol := ""
		for _, ref := range lines {
			if ref.Symbol != "" {
				headerSymbol = symbolLabel(ref)
				break
			}
		}
		fmt.Fprintf(b, "%s  (lines %s)", g.file, lineRanges(lines))
		if headerSymbol != "" {
			fmt.Fprintf(b, "  %s", headerSymbol)
		}
		b.WriteString(score + "\n")

		for _, ref := range lines {
			fmt.Fprintf(b, "  :%d  %s", ref.Line, strings.TrimSpace(ref.Snippet))
			// A line that is the declaration of its symbol already names it.
			if label := symbolLabel(ref); label != "" && label != headerSymbol && ref.Line != ref.SymbolStart {
				fmt.Fprintf(b, "  [in %s]", label)
			}
			b.WriteByte('\n')
		}
	}
}

func symbolLabel(ref SymReference) string {
	switch {
	case ref.Symbol == "":
		return ""
	case ref.SymbolKind == "":
		return ref.Symbol
	default:
		return fmt.Sprintf("%s (%s)", ref.Symbol, ref.SymbolKind)
	}
}

// lineRanges joins the line numbers of refs, which are in ascending order,
// into "6-7, 13": adjacent lines merge into one range.
func lineRanges(refs []SymReference) string {
	var parts []string
	start, end := refs[0].Line, refs[0].Line
	flush := func() {
		if start == end {
			parts = append(parts, strconv.Itoa(start))
		} else {
			parts = append(parts, fmt.Sprintf("%d-%d", start, end))
		}
	}
	for _, ref := range refs[1:] {
		if ref.Line <= end+1 {
			if ref.Line > end {
				end = ref.Line
			}
			continue
		}
		flush()
		start, end = ref.Line, ref.Line
	}
	flush()
	return strings.Join(parts, ", ")
}
