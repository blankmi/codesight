// Package snippet bounds the width of a matched source line before display.
package snippet

import (
	"strings"
	"unicode/utf8"
)

// MaxRunes bounds the matched line shown per hit, so a single hit in minified
// or generated code cannot flood the output.
const MaxRunes = 180

// Ellipsis marks a side of a line that was cut.
const Ellipsis = "…"

// Bound trims the line and, when it exceeds MaxRunes, returns a window of that
// width around the first literal occurrence of query, marking each cut side
// with an ellipsis. If query does not occur in the line, the head of the line
// is returned with a trailing ellipsis. Cuts fall on rune boundaries, so the
// result stays valid UTF-8.
func Bound(snippet, query string) string {
	line := strings.TrimSpace(snippet)
	runes := []rune(line)
	if len(runes) <= MaxRunes {
		return line
	}

	start := 0
	if query = strings.TrimSpace(query); query != "" {
		if byteIdx := strings.Index(line, query); byteIdx >= 0 {
			matchStart := utf8.RuneCountInString(line[:byteIdx])
			matchLen := utf8.RuneCountInString(query)
			start = matchStart
			if matchLen < MaxRunes {
				start -= (MaxRunes - matchLen) / 2
			}
		}
	}

	// Keep the full window inside the line, whichever side the match is near.
	if limit := len(runes) - MaxRunes; start > limit {
		start = limit
	}
	if start < 0 {
		start = 0
	}
	end := start + MaxRunes

	out := string(runes[start:end])
	if start > 0 {
		out = Ellipsis + out
	}
	if end < len(runes) {
		out += Ellipsis
	}
	return out
}
