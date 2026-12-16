package keyword

import (
	"reflect"
	"strings"
	"testing"
)

func TestSplitWords(t *testing.T) {
	tests := []struct {
		in   string
		want []string
	}{
		{"startDueDiligenceProcess", []string{"start", "due", "diligence", "process"}},
		{"PascalCaseName", []string{"pascal", "case", "name"}},
		{"HTTPServer", []string{"http", "server"}},
		{"parseHTTPResponse", []string{"parse", "http", "response"}},
		{"XMLHttpRequest", []string{"xml", "http", "request"}},
		{"snake_case_word", []string{"snake", "case", "word"}},
		{"SCREAMING_SNAKE", []string{"screaming", "snake"}},
		{"__leading_and_trailing__", []string{"leading", "and", "trailing"}},
		{"sha256Hash", []string{"sha", "256", "hash"}},
		{"utf8", []string{"utf", "8"}},
		{"getX", []string{"get", "x"}},
		{"plain", []string{"plain"}},
		{"ALLCAPS", []string{"allcaps"}},
		{"kebab-case.name/path", []string{"kebab", "case", "name", "path"}},
		{"ÜberCool", []string{"über", "cool"}},
		{"", nil},
		{"___", nil},
	}
	for _, tt := range tests {
		if got := SplitWords(tt.in); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("SplitWords(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestIdentifierTextKeepsOnlySplitCompounds(t *testing.T) {
	body := "func startDueDiligenceProcess() { HTTPServer(); plain; startDueDiligenceProcess(); snake_case }"
	got := IdentifierText(body)
	want := "start due diligence process http server snake case"
	if got != want {
		t.Fatalf("IdentifierText = %q, want %q (single-word tokens are already in the body, repeats collapse)", got, want)
	}
}

func TestIdentifierTextDropsSingleCharacterParts(t *testing.T) {
	if got := IdentifierText("getX OAuth2Token"); got != "get auth token" {
		t.Fatalf("IdentifierText = %q, want %q", got, "get auth token")
	}
}

func TestPathTextAddsSplitSegments(t *testing.T) {
	got := PathText("internal/service/DueDiligenceService.java")
	for _, want := range []string{"internal/service/DueDiligenceService.java", "due", "diligence", "service", "java"} {
		if !strings.Contains(got, want) {
			t.Errorf("PathText = %q, missing %q", got, want)
		}
	}
}

func TestParseQueryKeepsOriginalTermsAndSplitWords(t *testing.T) {
	q := parseQuery("startDueDiligenceProcess  HTTPServer")
	wantLiterals := []string{"startDueDiligenceProcess", "HTTPServer"}
	if !reflect.DeepEqual(q.literals, wantLiterals) {
		t.Errorf("literals = %v, want %v", q.literals, wantLiterals)
	}
	wantWords := []string{"start", "due", "diligence", "process", "http", "server"}
	if !reflect.DeepEqual(q.words, wantWords) {
		t.Errorf("words = %v, want %v", q.words, wantWords)
	}
}

func TestParseQueryDropsTermsWithoutTokenCharacters(t *testing.T) {
	q := parseQuery(`* - ( ) "" foo`)
	if !reflect.DeepEqual(q.literals, []string{"foo"}) || len(q.words) != 0 {
		t.Fatalf("parseQuery = %+v, want only foo", q)
	}
	if !parseQuery("* ?").empty() {
		t.Fatal("a query of punctuation only should be empty")
	}
}

func TestMatchExpressionQuotesEveryTerm(t *testing.T) {
	q := parseQuery(`foo.bar( "quoted" NEAR AND a-b`)
	got := q.matchExpression()
	for _, want := range []string{`"foo.bar("`, `"""quoted"""`, `"NEAR"`, `"AND"`, `"a-b"`} {
		if !strings.Contains(got, want) {
			t.Errorf("expression %s is missing %s", got, want)
		}
	}
	if strings.Contains(got, " NEAR ") || strings.Contains(strings.ReplaceAll(got, ` OR `, ""), ` AND `) {
		t.Errorf("operators must stay quoted: %s", got)
	}
}

func TestLineMatchCountsDistinctTerms(t *testing.T) {
	words := parseQuery("due diligence")
	tests := []struct {
		line string
		want int
	}{
		{"unrelated line", 0},
		{"startDueDiligenceProcess()", 2},
		{"due_diligence = 1", 2},
		{"only the Due part", 1},
		{"residue of the process", 0},
	}
	for _, tt := range tests {
		if got := words.lineMatches(tt.line); got != tt.want {
			t.Errorf("lineMatches(%q) = %d, want %d", tt.line, got, tt.want)
		}
	}

	// A literal with punctuation matches as a case-insensitive substring and
	// its split words count as terms of their own.
	call := parseQuery("foo.bar(")
	if got := call.lineMatches("x := Foo.Bar(1)"); got != 3 {
		t.Errorf("literal and both words should match, got %d", got)
	}
	if got := call.lineMatches("foo and bar"); got != 2 {
		t.Errorf("words alone should match, got %d", got)
	}
}
