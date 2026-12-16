package engine

import (
	"strings"
	"testing"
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
