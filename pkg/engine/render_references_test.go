package engine

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func referencesResult(source string) *SymbolIntelligence {
	return &SymbolIntelligence{
		Query:  "Authenticate",
		Symbol: "Authenticate",
		Status: "ok",
		Mode:   "symbol",
		Definition: &SymDefinition{
			File: "pkg/auth.go", Line: 1, EndLine: 3, Type: "function",
			ViewStrategy: "full_body", Body: "func Authenticate() {}", Language: "go",
		},
		References: []SymReference{
			{File: "cmd/main.go", Line: 88, Snippet: "\t\tuser := Authenticate(ctx)  ", Score: 7, Reason: "same package + test anchor"},
			{File: "pkg/auth.go", Line: 40, Snippet: "return Authenticate(ctx)", Score: 9, Reason: "same file"},
			{File: "cmd/main.go", Line: 12, Snippet: "// Authenticate first", Score: 2},
		},
		Meta: SymMeta{
			Mode:        "symbol",
			SearchChain: []string{"symbol"},
			Budget:      ComputeBudget("auto", 1),
			RefsSource:  source,
			RefsShown:   3,
			RefsTotal:   10,
		},
	}
}

func TestRenderReferencesHidesScoresByDefault(t *testing.T) {
	out := RenderMarkdown(referencesResult("lsp"), false)

	for _, want := range []string{
		"## References (3 shown of 10, source: lsp)",
		"cmd/main.go (2 refs)\n  :12  // Authenticate first\n  :88  user := Authenticate(ctx)\n",
		"pkg/auth.go (1 ref)\n  :40  return Authenticate(ctx)\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	for _, banned := range []string{"score", "reason", "same file", "same package", "test anchor", "direct call", "ranked"} {
		if strings.Contains(out, banned) {
			t.Errorf("default output contains %q:\n%s", banned, out)
		}
	}
}

func TestRenderReferencesVerboseShowsScoresAndReasons(t *testing.T) {
	out := RenderMarkdown(referencesResult("lsp"), true)

	for _, want := range []string{
		":88  user := Authenticate(ctx)  [score 7.00, reason: same package + test anchor]",
		":40  return Authenticate(ctx)  [score 9.00, reason: same file]",
		":12  // Authenticate first  [score 2.00]",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("verbose output missing %q:\n%s", want, out)
		}
	}
}

func TestRenderReferencesNamesTheSource(t *testing.T) {
	tests := map[string]string{
		"lsp":      "source: lsp)",
		"grep":     "source: grep (text matches, not semantic))",
		"semantic": "source: semantic search)",
	}
	for source, want := range tests {
		out := RenderMarkdown(referencesResult(source), false)
		if !strings.Contains(out, want) {
			t.Errorf("source %q: output missing %q:\n%s", source, want, out)
		}
	}
}

func TestRenderCallersOmitEmptyReason(t *testing.T) {
	r := referencesResult("lsp")
	r.Callers = []SymCaller{{Symbol: "HandleLogin", File: "cmd/main.go", Line: 85, Score: 8}}

	out := RenderMarkdown(r, false)
	if !strings.Contains(out, "- `HandleLogin` (`cmd/main.go:85`)\n") {
		t.Errorf("caller line not rendered plainly:\n%s", out)
	}
}

func renderedSnippet(snippet, query string) string {
	r := referencesResult("grep")
	r.Query = query
	r.References = []SymReference{{File: "gen/app.js", Line: 1, Snippet: snippet}}
	r.Meta.RefsShown, r.Meta.RefsTotal = 1, 1
	return RenderMarkdown(r, false)
}

func TestBoundSnippetShortLineUnchanged(t *testing.T) {
	if got := boundSnippet("  \tuser := Authenticate(ctx)  ", "Authenticate"); got != "user := Authenticate(ctx)" {
		t.Errorf("got %q", got)
	}
}

func TestBoundSnippetMatchNearEnd(t *testing.T) {
	line := strings.Repeat("x", 5000) + "NeedleSymbol" + strings.Repeat("y", 30)
	got := boundSnippet(line, "NeedleSymbol")

	if !strings.HasPrefix(got, snippetEllipsis) || strings.HasSuffix(got, snippetEllipsis) {
		t.Errorf("match near the end needs only a leading ellipsis: %q", got)
	}
	if !strings.Contains(got, "NeedleSymbol") {
		t.Errorf("window lost the match: %q", got)
	}
	if n := utf8.RuneCountInString(got); n > maxSnippetRunes+1 {
		t.Errorf("snippet has %d runes, want at most %d", n, maxSnippetRunes+1)
	}
}

func TestBoundSnippetMatchInMiddleHasBothEllipses(t *testing.T) {
	line := strings.Repeat("a", 3000) + "NeedleSymbol" + strings.Repeat("b", 3000)
	got := boundSnippet(line, "NeedleSymbol")

	if !strings.HasPrefix(got, snippetEllipsis) || !strings.HasSuffix(got, snippetEllipsis) {
		t.Errorf("both sides cut, want both ellipses: %q", got)
	}
	if !strings.Contains(got, "NeedleSymbol") {
		t.Errorf("window lost the match: %q", got)
	}
	if n := utf8.RuneCountInString(got); n != maxSnippetRunes+2 {
		t.Errorf("snippet has %d runes, want %d", n, maxSnippetRunes+2)
	}
}

func TestBoundSnippetMatchAtStart(t *testing.T) {
	line := "NeedleSymbol" + strings.Repeat("z", 5000)
	got := boundSnippet(line, "NeedleSymbol")

	if strings.HasPrefix(got, snippetEllipsis) || !strings.HasSuffix(got, snippetEllipsis) {
		t.Errorf("match at start needs only a trailing ellipsis: %q", got)
	}
	if !strings.HasPrefix(got, "NeedleSymbol") || utf8.RuneCountInString(got) != maxSnippetRunes+1 {
		t.Errorf("unexpected window (%d runes): %q", utf8.RuneCountInString(got), got)
	}
}

func TestBoundSnippetKeepsUTF8Valid(t *testing.T) {
	// Multi-byte runes on both sides of the match, so any byte-based cut would split one.
	line := strings.Repeat("日本語é", 400) + "Needle" + strings.Repeat("ü😀", 400)
	got := boundSnippet(line, "Needle")

	if !utf8.ValidString(got) {
		t.Fatalf("snippet is not valid UTF-8: %q", got)
	}
	if !strings.Contains(got, "Needle") {
		t.Errorf("window lost the match: %q", got)
	}
	if n := utf8.RuneCountInString(got); n != maxSnippetRunes+2 {
		t.Errorf("snippet has %d runes, want %d", n, maxSnippetRunes+2)
	}
}

func TestBoundSnippetWithoutMatchTakesHead(t *testing.T) {
	line := "head-of-line " + strings.Repeat("q", 5000)
	got := boundSnippet(line, "absent")

	if !strings.HasPrefix(got, "head-of-line ") || !strings.HasSuffix(got, snippetEllipsis) || strings.HasPrefix(got, snippetEllipsis) {
		t.Errorf("no match: want head with trailing ellipsis, got %q", got)
	}
	if n := utf8.RuneCountInString(got); n != maxSnippetRunes+1 {
		t.Errorf("snippet has %d runes, want %d", n, maxSnippetRunes+1)
	}
}

func TestRenderReferencesBoundsGeneratedLine(t *testing.T) {
	out := renderedSnippet(`var Demo = "`+strings.Repeat(" ", 100000)+`"`, "Demo")

	if len(out) > 2000 {
		t.Errorf("one hit rendered %d bytes, want it bounded", len(out))
	}
	if !strings.Contains(out, "gen/app.js (1 ref)\n  :1  var Demo = ") {
		t.Errorf("path/line/snippet head missing:\n%s", out)
	}
}

func TestBoundSnippetLongMatchAtColumnOneIsFullyVisible(t *testing.T) {
	query := strings.Repeat("m", 150)
	got := boundSnippet(query+strings.Repeat("z", 5000), query)

	if strings.HasPrefix(got, snippetEllipsis) || !strings.HasSuffix(got, snippetEllipsis) {
		t.Errorf("match at column 1 needs only a trailing ellipsis")
	}
	if !strings.HasPrefix(got, query) {
		t.Errorf("match cut short: %d leading m's of 150", len(got)-len(strings.TrimLeft(got, "m")))
	}
	if n := utf8.RuneCountInString(got); n != maxSnippetRunes+1 {
		t.Errorf("snippet has %d runes, want %d", n, maxSnippetRunes+1)
	}
}

func TestBoundSnippetMatchAtVeryEndHasNoTrailingEllipsis(t *testing.T) {
	line := strings.Repeat("a", 5000) + "NeedleSymbol"
	got := boundSnippet(line, "NeedleSymbol")

	if !strings.HasPrefix(got, snippetEllipsis) || strings.HasSuffix(got, snippetEllipsis) {
		t.Errorf("match at the end needs only a leading ellipsis: %q", got)
	}
	if !strings.HasSuffix(got, "NeedleSymbol") || utf8.RuneCountInString(got) != maxSnippetRunes+1 {
		t.Errorf("unexpected window (%d runes): %q", utf8.RuneCountInString(got), got)
	}
}
