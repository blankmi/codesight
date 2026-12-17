package keyword

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// maxQueryTerms caps the number of distinct terms taken from one query, so a
// pasted block of text cannot build an unbounded MATCH expression.
const maxQueryTerms = 64

// minWordRunes is the shortest split word that is indexed or searched. One
// character parts such as the "x" of getX or the "o" of OAuth match too much
// to help ranking; the unsplit identifier still carries them.
const minWordRunes = 2

// foldKey lower-cases s and removes diacritics, the way the index tokenizer
// folds text, so a line is recognized as a match for the same terms the index
// matched: "Café" and "cafe" have one key.
func foldKey(s string) string {
	lower := strings.ToLower(s)
	ascii := true
	for i := 0; i < len(lower); i++ {
		if lower[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return lower
	}
	var b strings.Builder
	for _, r := range norm.NFD.String(lower) {
		if !unicode.Is(unicode.Mn, r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isTokenRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
}

func isIdentRune(r rune) bool {
	return r == '_' || isTokenRune(r)
}

const (
	classLower = iota
	classUpper
	classDigit
)

func runeClass(r rune) int {
	switch {
	case unicode.IsUpper(r):
		return classUpper
	case unicode.IsDigit(r):
		return classDigit
	default:
		return classLower
	}
}

// SplitWords splits s into lower-cased words on camelCase, PascalCase,
// acronym, snake_case and letter/digit boundaries; every other character is a
// separator:
//
//	startDueDiligenceProcess -> start due diligence process
//	HTTPServer               -> http server
//	sha256Hash               -> sha 256 hash
//
// The same rules apply to indexed text and to queries.
func SplitWords(s string) []string {
	var words []string
	runes := []rune(s)
	for i := 0; i < len(runes); {
		if !isTokenRune(runes[i]) {
			i++
			continue
		}
		end := i
		for end < len(runes) && isTokenRune(runes[end]) {
			end++
		}
		words = appendCamelParts(words, runes[i:end])
		i = end
	}
	return words
}

// appendCamelParts splits one run of letters and digits at case and digit
// boundaries.
func appendCamelParts(words []string, run []rune) []string {
	start := 0
	for i := 1; i < len(run); i++ {
		prev, cur := runeClass(run[i-1]), runeClass(run[i])
		boundary := false
		switch {
		case prev == classLower && cur == classUpper:
			boundary = true
		case prev == classUpper && cur == classUpper:
			// An acronym ends before the last capital that starts a word.
			boundary = i+1 < len(run) && runeClass(run[i+1]) == classLower
		case (prev == classDigit) != (cur == classDigit):
			boundary = true
		}
		if boundary {
			words = append(words, strings.ToLower(string(run[start:i])))
			start = i
		}
	}
	return append(words, strings.ToLower(string(run[start:])))
}

// needsSplit is a cheap pre-check: a token made only of lower-case letters, or
// of one capital followed by lower-case letters, has a single word.
func needsSplit(token string) bool {
	for i, r := range token {
		switch {
		case r == '_' || unicode.IsDigit(r):
			return true
		case i > 0 && unicode.IsUpper(r):
			return true
		}
	}
	return false
}

// eachToken calls fn for every run of letters, digits and underscores in text.
func eachToken(text string, fn func(token string)) {
	start := -1
	for i, r := range text {
		if isIdentRune(r) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			fn(text[start:i])
			start = -1
		}
	}
	if start >= 0 {
		fn(text[start:])
	}
}

func filterWords(words []string) []string {
	kept := words[:0:0]
	for _, w := range words {
		if len([]rune(w)) >= minWordRunes {
			kept = append(kept, w)
		}
	}
	return kept
}

// IdentifierText returns the words of every compound identifier in body, for
// the `identifiers` column. Each distinct compound identifier contributes its
// words once. Single-word tokens are left out: the body column already holds
// them, and repeating them here would count the body twice.
func IdentifierText(body string) string {
	var out []string
	seen := make(map[string]struct{})
	eachToken(body, func(token string) {
		if !needsSplit(token) {
			return
		}
		if _, dup := seen[token]; dup {
			return
		}
		seen[token] = struct{}{}
		parts := SplitWords(token)
		if len(parts) < 2 {
			return
		}
		out = append(out, filterWords(parts)...)
	})
	return strings.Join(out, " ")
}

// PathText returns the `path` column value: the relative path followed by the
// words of its segments, so that DueDiligenceService.java matches "due".
func PathText(rel string) string {
	words := filterWords(SplitWords(rel))
	if len(words) == 0 {
		return rel
	}
	return rel + " " + strings.Join(words, " ")
}

// parsedQuery is a search query broken into the terms that are matched.
type parsedQuery struct {
	// literals are the whitespace-separated terms as typed, without the ones
	// that hold no token character.
	literals []string
	// words are the split words of the literals, minus those a literal
	// already covers.
	words []string
	// prefixes are stems matched as word prefixes.
	prefixes []prefixTerm

	plain map[string]int // lower-cased single-token terms -> bit index
	infix []infixTerm    // literals that contain punctuation
}

type infixTerm struct {
	lower string
	bit   int
}

type prefixTerm struct {
	stem string
	bit  int
}

// addPrefixes adds stems that are matched as word prefixes, as far as the term
// limit allows.
func (q *parsedQuery) addPrefixes(stems []string) {
	bit := len(q.literals) + len(q.words)
	for _, stem := range stems {
		if bit >= maxQueryTerms {
			return
		}
		q.prefixes = append(q.prefixes, prefixTerm{stem: stem, bit: bit})
		bit++
	}
}

func hasTokenRune(s string) bool {
	for _, r := range s {
		if isTokenRune(r) {
			return true
		}
	}
	return false
}

func isPlainTerm(s string) bool {
	for _, r := range s {
		if !isIdentRune(r) {
			return false
		}
	}
	return s != ""
}

// parseQuery splits query with the identifier rules and keeps the original
// terms next to the split words.
func parseQuery(query string) parsedQuery {
	q := parsedQuery{plain: make(map[string]int)}
	seenLiteral := make(map[string]struct{})
	bit := 0

	for _, field := range strings.Fields(query) {
		if !hasTokenRune(field) || bit >= maxQueryTerms {
			continue
		}
		if _, dup := seenLiteral[field]; dup {
			continue
		}
		seenLiteral[field] = struct{}{}
		q.literals = append(q.literals, field)
		lower := foldKey(field)
		if isPlainTerm(field) {
			if _, exists := q.plain[lower]; !exists {
				q.plain[lower] = bit
			}
		} else {
			q.infix = append(q.infix, infixTerm{lower: lower, bit: bit})
		}
		bit++
	}

	for _, literal := range q.literals {
		for _, word := range filterWords(SplitWords(literal)) {
			if bit >= maxQueryTerms {
				break
			}
			key := foldKey(word)
			if _, exists := q.plain[key]; exists {
				continue
			}
			q.plain[key] = bit
			q.words = append(q.words, word)
			bit++
		}
	}
	return q
}

func (q parsedQuery) empty() bool {
	return len(q.literals) == 0
}

// terms returns every term as the text shown to the MATCH expression.
func (q parsedQuery) terms() []string {
	out := make([]string, 0, len(q.literals)+len(q.words))
	out = append(out, q.literals...)
	return append(out, q.words...)
}

// matchExpression builds an FTS5 MATCH expression that ORs every term, each
// quoted as a phrase so punctuation and operator words (AND, NEAR, *) are
// plain text.
func (q parsedQuery) matchExpression() string {
	terms := q.terms()
	parts := make([]string, 0, len(terms)+len(q.prefixes))
	for _, term := range terms {
		parts = append(parts, quoteTerm(term))
	}
	for _, p := range q.prefixes {
		parts = append(parts, quoteTerm(p.stem)+"*")
	}
	return strings.Join(parts, " OR ")
}

// quoteTerm quotes term as an FTS5 phrase.
func quoteTerm(term string) string {
	return `"` + strings.ReplaceAll(term, `"`, `""`) + `"`
}

// lineMatches returns how many distinct query terms occur in line. Plain terms
// match whole tokens or words of compound identifiers, stems match the start of
// such a token or word; terms with punctuation match as case-insensitive
// substrings.
func (q parsedQuery) lineMatches(line string) int {
	var hit uint64
	word := func(lower string) {
		if bit, ok := q.plain[lower]; ok {
			hit |= 1 << uint(bit)
		}
		for _, p := range q.prefixes {
			if strings.HasPrefix(lower, p.stem) {
				hit |= 1 << uint(p.bit)
			}
		}
	}
	eachToken(line, func(token string) {
		word(foldKey(token))
		if needsSplit(token) {
			for _, part := range SplitWords(token) {
				word(foldKey(part))
			}
		}
	})
	if len(q.infix) > 0 {
		lower := foldKey(line)
		for _, term := range q.infix {
			if strings.Contains(lower, term.lower) {
				hit |= 1 << uint(term.bit)
			}
		}
	}

	count := 0
	for ; hit != 0; hit &= hit - 1 {
		count++
	}
	return count
}
