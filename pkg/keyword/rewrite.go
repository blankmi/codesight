package keyword

import (
	"strings"
	"unicode"
)

// minNaturalWords is the fewest words of a query that is read as a sentence.
const minNaturalWords = 3

// codePunctuation marks a query as code or a literal search. Hyphens,
// apostrophes, commas and question marks are ordinary prose.
const codePunctuation = "()[]{}<>=;:/\\_.\"'`$#@*&|+!~^%"

// isNaturalLanguage reports whether query reads as a sentence: at least three
// words, no code punctuation, no word with a capital inside it (camelCase
// identifiers), and at most half of the words starting with a capital.
func isNaturalLanguage(query string) bool {
	fields := strings.Fields(query)
	if len(fields) < minNaturalWords {
		return false
	}
	capitalized := 0
	for _, f := range fields {
		if strings.ContainsAny(f, codePunctuation) {
			return false
		}
		var prev rune
		for i, r := range f {
			if i > 0 && unicode.IsUpper(r) && (unicode.IsLower(prev) || unicode.IsDigit(prev)) {
				return false
			}
			prev = r
		}
		if r := []rune(f)[0]; unicode.IsUpper(r) {
			capitalized++
		}
	}
	return capitalized*2 <= len(fields)
}

// rewriteQuery applies mode to query when it reads as natural language and
// returns the query unchanged otherwise.
func rewriteQuery(query string, mode QueryRewrite) string {
	if mode == RewriteNone || !isNaturalLanguage(query) {
		return query
	}
	words := strings.Fields(query)
	switch mode {
	case RewriteStripLead:
		words = stripLead(words)
	case RewriteStopWords:
		words = dropStopWords(words, false)
	case RewriteStopWordsDE:
		words = dropStopWords(words, true)
	}
	return strings.Join(words, " ")
}

var (
	questionWords = setOf("how", "where", "what", "which", "when", "why", "who")
	auxiliaries   = setOf("does", "do", "did", "is", "are", "was", "were", "can", "could", "should", "will", "would", "happens", "happen")
	conjunctions  = setOf("when", "if")
	determiners   = setOf("the", "a", "an")
)

// stripLead removes a leading question phrase ("how does the", "where is the",
// "what happens when", "which") as long as a word is left.
func stripLead(words []string) []string {
	lower := func(i int) string { return strings.ToLower(words[i]) }
	if _, ok := questionWords[lower(0)]; !ok {
		return words
	}
	i := 1
	for n := 0; n < 2 && i < len(words); n++ {
		if _, ok := auxiliaries[lower(i)]; !ok {
			break
		}
		i++
	}
	if i < len(words) {
		if _, ok := conjunctions[lower(i)]; ok {
			i++
		}
	}
	if i < len(words) {
		if _, ok := determiners[lower(i)]; ok {
			i++
		}
	}
	if i >= len(words) {
		return words
	}
	return words[i:]
}

// dropStopWords removes stop words; it keeps the words unchanged when nothing
// else would be left.
func dropStopWords(words []string, german bool) []string {
	kept := make([]string, 0, len(words))
	for _, w := range words {
		key := foldKey(strings.Trim(w, "-,?"))
		if _, stop := stopWordsEN[key]; stop {
			continue
		}
		if _, stop := stopWordsDE[key]; stop && german {
			continue
		}
		kept = append(kept, w)
	}
	if len(kept) == 0 {
		return words
	}
	return kept
}

var stopWordsEN = setOf(
	"a", "about", "after", "again", "all", "also", "am", "an", "and", "any", "are", "as", "at",
	"be", "because", "been", "before", "being", "between", "both", "but", "by",
	"can", "could", "did", "do", "does", "doing", "down", "during", "each", "for", "from",
	"had", "has", "have", "he", "her", "his", "how", "i", "if", "in", "into", "is", "it", "its",
	"just", "may", "me", "might", "must", "my", "no", "not", "of", "on", "only", "onto", "or",
	"our", "out", "over", "own", "same", "she", "should", "so", "some", "such",
	"than", "that", "the", "their", "them", "then", "there", "these", "they", "this", "those",
	"through", "to", "too", "under", "until", "up", "very", "was", "we", "were", "what", "when",
	"where", "which", "while", "who", "whom", "why", "will", "with", "would", "you", "your",
)

var stopWordsDE = setOf(
	"aber", "als", "am", "an", "auch", "auf", "aus", "bei", "bis", "da", "dann", "das", "dass",
	"dem", "den", "der", "des", "die", "durch", "ein", "eine", "einem", "einen", "einer", "eines",
	"er", "es", "für", "haben", "hat", "hatte", "ich", "im", "in", "ist", "kann", "können",
	"man", "mit", "muss", "müssen", "nach", "nicht", "noch", "nur", "ob", "oder", "sich", "sie",
	"sind", "soll", "sollen", "über", "um", "und", "unter", "von", "vor", "war", "waren", "was",
	"wann", "warum", "welche", "welchen", "welcher", "welches", "wenn", "wer", "werden", "wie",
	"wir", "wird", "wo", "wurde", "wurden", "zu", "zum", "zur",
)

func setOf(words ...string) map[string]struct{} {
	m := make(map[string]struct{}, len(words))
	for _, w := range words {
		m[w] = struct{}{}
	}
	return m
}

// minStemRunes is the shortest stem searched as a prefix; shorter ones match
// too many unrelated words.
const minStemRunes = 4

var stemSuffixes = []string{"ations", "ation", "ings", "ing", "ed", "es", "s"}

// stemPrefixes returns the prefix stems of the content words of words: the
// word without one common suffix and without a trailing "e". Words equal to
// their stem, stop words and short stems give none.
func stemPrefixes(words []string) []string {
	var stems []string
	seen := make(map[string]struct{})
	for _, w := range words {
		w = foldKey(strings.Trim(w, "-,?"))
		if _, stop := stopWordsEN[w]; stop || w == "" {
			continue
		}
		stem := w
		for _, suffix := range stemSuffixes {
			if strings.HasSuffix(w, suffix) && len([]rune(w))-len(suffix) >= minStemRunes {
				stem = strings.TrimSuffix(w, suffix)
				break
			}
		}
		stem = strings.TrimSuffix(stem, "e")
		if stem == w || len([]rune(stem)) < minStemRunes || !isPlainTerm(stem) {
			continue
		}
		if _, dup := seen[stem]; dup {
			continue
		}
		seen[stem] = struct{}{}
		stems = append(stems, stem)
	}
	return stems
}
