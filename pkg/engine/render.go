package engine

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// RenderMarkdown converts a SymbolIntelligence result into LLM-facing Markdown.
func RenderMarkdown(result *SymbolIntelligence, verbose bool) string {
	if result == nil {
		return ""
	}

	switch result.Status {
	case "not_found_exact", "not_found":
		return renderNotFound(result, verbose)
	case "outline_unavailable":
		return renderOutlineUnavailable(result, verbose)
	case "no_definition":
		return renderMatchesOnly(result, verbose)
	default:
		if result.Mode == string(IntentPath) {
			return renderPathOutline(result, verbose)
		}
		if result.Mode == string(IntentText) {
			return renderMatchesOnly(result, verbose)
		}
		return renderOK(result, verbose)
	}
}

func renderOK(r *SymbolIntelligence, verbose bool) string {
	var b strings.Builder

	title := r.Symbol
	if title == "" {
		title = r.Query
	}
	fmt.Fprintf(&b, "# Symbol: `%s`\n\n", title)

	// Summary.
	b.WriteString("## Summary\n")
	if r.Definition != nil {
		fmt.Fprintf(&b, "- kind: `%s`\n", r.Definition.Type)
		fmt.Fprintf(&b, "- file: `%s`\n", r.Definition.File)
		if verbose {
			fmt.Fprintf(&b, "- view: `%s`\n", r.Definition.ViewStrategy)
		}
	}
	if verbose {
		fmt.Fprintf(&b, "- confidence: `%.2f`\n", r.Meta.Confidence)
		fmt.Fprintf(&b, "- budget: `%d lines total / %d used`\n",
			r.Meta.Budget.TotalLines,
			estimateUsedLines(r))
	}
	b.WriteByte('\n')

	// Definition.
	if r.Definition != nil {
		renderDefinition(&b, r.Definition)
	}

	if len(r.OtherDefinitions) > 0 {
		fmt.Fprintf(&b, "## Other Definitions (%d)\n", len(r.OtherDefinitions))
		for _, other := range r.OtherDefinitions {
			fmt.Fprintf(&b, "- `%s` (`%s`, lines %d-%d)\n", other.File, other.Type, other.Line, other.EndLine)
		}
		b.WriteByte('\n')
	}

	// References.
	if len(r.References) > 0 {
		renderReferences(&b, "References", r, verbose)
	}

	// Callers.
	if len(r.Callers) > 0 {
		fmt.Fprintf(&b, "## Callers (%d shown, ranked)\n", len(r.Callers))
		for _, caller := range r.Callers {
			fmt.Fprintf(&b, "- `%s` (`%s:%d`)", caller.Symbol, caller.File, caller.Line)
			if verbose {
				fmt.Fprintf(&b, " score `%.0f`", caller.Score)
				if caller.Reason != "" {
					fmt.Fprintf(&b, " reason `%s`", caller.Reason)
				}
			}
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
	}

	// Implementations.
	if len(r.Implementations) > 0 {
		fmt.Fprintf(&b, "## Implementations (%d)\n", len(r.Implementations))
		for _, impl := range r.Implementations {
			fmt.Fprintf(&b, "- `%s` (`%s:%d`)\n", impl.Name, impl.File, impl.Line)
		}
		b.WriteByte('\n')
	}

	// Meta.
	renderMeta(&b, &r.Meta, verbose)

	return b.String()
}

func renderDefinition(b *strings.Builder, def *SymDefinition) {
	lang := def.Language
	if lang == "" {
		lang = ""
	}

	fmt.Fprintf(b, "## Definition (lines %d-%d)\n", def.Line, def.EndLine)

	if def.Signature != "" && def.ViewStrategy != "full_body" {
		fmt.Fprintf(b, "```%s\n%s\n```\n\n", lang, def.Signature)
	}

	switch def.ViewStrategy {
	case "full_body":
		if def.Body != "" {
			fmt.Fprintf(b, "```%s\n%s\n```\n\n", lang, def.Body)
		}
	case "signature_plus_outline":
		renderOutline(b, def, lang)
	default: // signature_plus_slices
		for _, s := range def.Slices {
			fmt.Fprintf(b, "### %s (lines %d-%d)\n", s.Label, s.StartLine, s.EndLine)
			fmt.Fprintf(b, "```%s\n%s\n```\n", lang, s.Code)
			omitted := s.EndLine - s.StartLine
			if omitted > 0 {
				fmt.Fprintf(b, "... %d lines shown ...\n\n", omitted)
			}
		}
	}
}

func renderOutline(b *strings.Builder, def *SymDefinition, lang string) {
	if len(def.Outline) > 0 {
		fmt.Fprintf(b, "### Member Outline (%d members)\n", len(def.Outline))
		b.WriteString("| Line | Kind | Visibility | Name |\n")
		b.WriteString("|------|------|------------|------|\n")
		for _, e := range def.Outline {
			vis := e.Visibility
			if vis == "" {
				vis = "-"
			}
			sig := e.Signature
			if len(sig) > 80 {
				sig = sig[:80] + "..."
			}
			fmt.Fprintf(b, "| %d | %s | %s | `%s` |\n", e.Line, e.Kind, vis, sig)
		}
		b.WriteByte('\n')
	}

	// Expanded top method bodies.
	if len(def.Slices) > 0 {
		for _, s := range def.Slices {
			fmt.Fprintf(b, "### %s (lines %d-%d)\n", s.Label, s.StartLine, s.EndLine)
			fmt.Fprintf(b, "```%s\n%s\n```\n\n", lang, s.Code)
		}

		// Continuation hint: list remaining methods not expanded.
		var remaining []string
		expandedNames := make(map[string]bool)
		for _, s := range def.Slices {
			name := strings.TrimPrefix(s.Label, "Method: ")
			expandedNames[name] = true
		}
		for _, e := range def.Outline {
			if (e.Kind == "method" || e.Kind == "constructor") && !expandedNames[e.Name] {
				remaining = append(remaining, e.Name)
			}
		}
		if len(remaining) > 0 {
			if len(remaining) > 6 {
				remaining = remaining[:6]
			}
			fmt.Fprintf(b, "> Next most relevant methods: `%s`\n\n", strings.Join(remaining, "`, `"))
		}
	}
}

func renderNotFound(r *SymbolIntelligence, verbose bool) string {
	var b strings.Builder

	switch r.Mode {
	case string(IntentText):
		fmt.Fprintf(&b, "# No Matches: `%s`\n", r.Query)
		fmt.Fprintf(&b, "No matches for `%s` were found.\n\n", r.Query)
	case string(IntentPath):
		fmt.Fprintf(&b, "# Path Not Found: `%s`\n", r.Query)
		fmt.Fprintf(&b, "No file or directory named `%s` exists.\n\n", r.Query)
	case string(IntentAST):
		fmt.Fprintf(&b, "# No Result: `%s`\n\n", r.Query)
	default:
		fmt.Fprintf(&b, "# No Exact Symbol: `%s`\n", r.Query)
		fmt.Fprintf(&b, "No exact symbol named `%s` was found.\n\n", r.Query)
	}

	if len(r.Ambiguous) > 0 {
		b.WriteString("## Closest candidates\n")
		for _, c := range r.Ambiguous {
			fmt.Fprintf(&b, "- `%s` (`%s`, `%s`) reason `%s`\n",
				c.Name, c.Type, c.File, c.Reason)
		}
		b.WriteByte('\n')
	}

	if len(r.References) > 0 {
		fmt.Fprintf(&b, "## Text matches (%d)\n", len(r.References))
		for _, ref := range r.References {
			fmt.Fprintf(&b, "- `%s:%d` `%s`\n", ref.File, ref.Line, strings.TrimSpace(ref.Snippet))
		}
		b.WriteByte('\n')
	}

	renderSearchSteps(&b, &r.Meta)
	renderMeta(&b, &r.Meta, verbose)

	return b.String()
}

// renderSearchSteps states what each search step did, so a miss is not
// mistaken for an exhaustive search: a step may have found nothing, been
// unavailable, or never run.
func renderSearchSteps(b *strings.Builder, meta *SymMeta) {
	if meta.TextSearch == "" && meta.SemanticSearch == "" {
		return
	}

	b.WriteString("## Search\n")
	if meta.TextSearch != "" {
		fmt.Fprintf(b, "- text search: %s\n", meta.TextSearch)
	}
	if meta.SemanticSearch != "" {
		fmt.Fprintf(b, "- semantic search: %s\n", meta.SemanticSearch)
	}
	b.WriteByte('\n')
}

// renderMatchesOnly renders results that have no definition behind them: a
// text query, or a symbol query whose definition could not be resolved. The
// header names what the matches are so they are not read as references.
func renderMatchesOnly(r *SymbolIntelligence, verbose bool) string {
	var b strings.Builder

	noun := matchNoun(r.Meta.RefsSource, r.Meta.RefsTotal)
	if r.Status == "no_definition" {
		fmt.Fprintf(&b, "# No Definition: `%s`\n", r.Query)
		fmt.Fprintf(&b, "No definition of `%s` was found; %d %s only.\n\n", r.Query, r.Meta.RefsTotal, noun)
	} else {
		fmt.Fprintf(&b, "# Matches: `%s`\n", r.Query)
		fmt.Fprintf(&b, "%d %s.\n\n", r.Meta.RefsTotal, noun)
	}

	if len(r.References) > 0 {
		renderReferences(&b, "Matches", r, verbose)
	}

	renderMeta(&b, &r.Meta, verbose)
	return b.String()
}

// renderReferences lists references grouped by file in the layout `cs refs`
// prints: the file, then one line per match with its trimmed source line. The
// heading names the step that produced them. Ranking scores and the reasons
// derived from them are printed only in verbose mode.
func renderReferences(b *strings.Builder, title string, r *SymbolIntelligence, verbose bool) {
	fmt.Fprintf(b, "## %s (%d shown of %d, source: %s)\n",
		title, r.Meta.RefsShown, r.Meta.RefsTotal, describeSource(r.Meta.RefsSource))

	type group struct {
		file string
		refs []SymReference
	}
	var groups []group
	index := make(map[string]int)
	for _, ref := range r.References {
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
		label := "refs"
		if len(g.refs) == 1 {
			label = "ref"
		}
		fmt.Fprintf(b, "%s (%d %s)\n", g.file, len(g.refs), label)
		for _, ref := range g.refs {
			fmt.Fprintf(b, "  :%d  %s", ref.Line, boundSnippet(ref.Snippet, r.Query))
			if verbose && (ref.Score != 0 || ref.Reason != "") {
				fmt.Fprintf(b, "  [score %.2f", ref.Score)
				if ref.Reason != "" {
					fmt.Fprintf(b, ", reason: %s", ref.Reason)
				}
				b.WriteByte(']')
			}
			b.WriteByte('\n')
		}
	}
	b.WriteByte('\n')
}

// maxSnippetRunes bounds the matched line shown per reference, so a single hit
// in minified or generated code cannot flood the output.
const maxSnippetRunes = 180

const snippetEllipsis = "…"

// boundSnippet trims the line and, when it exceeds maxSnippetRunes, returns a
// window of that width around the first literal occurrence of query, marking
// each cut side with an ellipsis. If query does not occur in the line, the head
// of the line is returned with a trailing ellipsis. Cuts fall on rune
// boundaries, so the result stays valid UTF-8.
func boundSnippet(snippet, query string) string {
	line := strings.TrimSpace(snippet)
	runes := []rune(line)
	if len(runes) <= maxSnippetRunes {
		return line
	}

	start := 0
	if query = strings.TrimSpace(query); query != "" {
		if byteIdx := strings.Index(line, query); byteIdx >= 0 {
			matchStart := utf8.RuneCountInString(line[:byteIdx])
			matchLen := utf8.RuneCountInString(query)
			start = matchStart
			if matchLen < maxSnippetRunes {
				start -= (maxSnippetRunes - matchLen) / 2
			}
		}
	}

	// Keep the full window inside the line, whichever side the match is near.
	if limit := len(runes) - maxSnippetRunes; start > limit {
		start = limit
	}
	if start < 0 {
		start = 0
	}
	end := start + maxSnippetRunes

	out := string(runes[start:end])
	if start > 0 {
		out = snippetEllipsis + out
	}
	if end < len(runes) {
		out += snippetEllipsis
	}
	return out
}

// describeSource labels where a result set came from and what it guarantees.
func describeSource(source string) string {
	switch source {
	case "lsp":
		return "lsp"
	case "grep":
		return "grep (text matches, not semantic)"
	case "semantic":
		return "semantic search"
	default:
		return source
	}
}

// matchNoun describes what a result set is, by the step that produced it.
func matchNoun(source string, count int) string {
	noun := "reference"
	switch source {
	case "grep":
		noun = "text match"
	case "semantic":
		noun = "semantic match"
	}
	if count != 1 {
		if noun == "reference" {
			return "references"
		}
		return noun + "es"
	}
	return noun
}

// renderPathOutline prints the outline exactly as `cs list` does. Warnings and
// hints, when present, follow after a blank line.
func renderPathOutline(r *SymbolIntelligence, verbose bool) string {
	var b strings.Builder

	if r.PathOutline == "" {
		fmt.Fprintf(&b, "No symbols found in `%s`.", r.Query)
	} else {
		b.WriteString(r.PathOutline)
	}

	if len(r.Meta.Errors) > 0 || r.Meta.NextHint != "" || verbose {
		if !strings.HasSuffix(b.String(), "\n") {
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
		renderMeta(&b, &r.Meta, verbose)
	}
	return b.String()
}

func renderOutlineUnavailable(r *SymbolIntelligence, verbose bool) string {
	var b strings.Builder

	fmt.Fprintf(&b, "# No Outline: `%s`\n", r.Query)
	fmt.Fprintf(&b, "No symbol outline could be produced for `%s`.\n\n", r.Query)
	renderMeta(&b, &r.Meta, verbose)

	return b.String()
}

func renderMeta(b *strings.Builder, meta *SymMeta, verbose bool) {
	if meta == nil {
		return
	}

	hasContent := verbose || meta.NextHint != "" || len(meta.Errors) > 0
	if !hasContent {
		return
	}

	b.WriteString("## Meta\n")
	if verbose {
		fmt.Fprintf(b, "- `search_chain`: `%s`\n", strings.Join(meta.SearchChain, " -> "))
	}
	if meta.NextHint != "" {
		fmt.Fprintf(b, "- `next_hint`: `%s`\n", meta.NextHint)
	}
	if len(meta.Errors) > 0 {
		b.WriteString("- `errors`:\n")
		for _, e := range meta.Errors {
			fmt.Fprintf(b, "  - `%s`\n", e)
		}
	}
}

func estimateUsedLines(r *SymbolIntelligence) int {
	used := 0

	// Summary block ~5 lines.
	used += 5

	if r.Definition != nil {
		if r.Definition.Body != "" {
			used += strings.Count(r.Definition.Body, "\n") + 1
		}
		for _, s := range r.Definition.Slices {
			used += strings.Count(s.Code, "\n") + 3 // slice header + code + spacing
		}
		if len(r.Definition.Outline) > 0 {
			used += len(r.Definition.Outline) + 3 // table header + entries
		}
	}

	// ~2 lines per reference/caller entry.
	used += len(r.References) * 2
	used += len(r.Callers) * 2
	used += len(r.Implementations)

	// Meta ~4 lines.
	used += 4

	return used
}
