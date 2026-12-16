package snippet

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestBoundTrimsShortLine(t *testing.T) {
	if got := Bound("  \tuser := Authenticate(ctx)  ", "Authenticate"); got != "user := Authenticate(ctx)" {
		t.Fatalf("Bound = %q", got)
	}
}

func TestBoundCentersWindowOnMatch(t *testing.T) {
	line := strings.Repeat("a", 400) + "NeedleSymbol" + strings.Repeat("b", 400)
	got := Bound(line, "NeedleSymbol")

	if !strings.Contains(got, "NeedleSymbol") {
		t.Fatalf("window lost the match: %q", got)
	}
	if !strings.HasPrefix(got, Ellipsis) || !strings.HasSuffix(got, Ellipsis) {
		t.Fatalf("both cut sides should carry an ellipsis: %q", got)
	}
	if n := utf8.RuneCountInString(got); n != MaxRunes+2 {
		t.Fatalf("runes = %d, want %d", n, MaxRunes+2)
	}
}

func TestBoundWithoutMatchKeepsHead(t *testing.T) {
	got := Bound("head-of-line "+strings.Repeat("x", 500), "absent")
	if !strings.HasPrefix(got, "head-of-line ") || !strings.HasSuffix(got, Ellipsis) || strings.HasPrefix(got, Ellipsis) {
		t.Fatalf("Bound = %q", got)
	}
}

func TestBoundCutsOnRuneBoundaries(t *testing.T) {
	line := strings.Repeat("é", 500) + "Needle" + strings.Repeat("é", 500)
	got := Bound(line, "Needle")
	if !utf8.ValidString(got) {
		t.Fatalf("result is not valid UTF-8: %q", got)
	}
	if !strings.Contains(got, "Needle") {
		t.Fatalf("window lost the match")
	}
}
