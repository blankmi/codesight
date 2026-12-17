package keyword

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPathOnlyHitHasNoSnippet(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{
		"payment_gateway.txt": "nothing relevant in here\n",
		"other.txt":           "gateway mentioned in the body\n",
	})
	ix := openIndex(t, root)

	res := search(t, ix, "gateway")
	byPath := map[string]FileResult{}
	for _, f := range res.Files {
		byPath[f.Path] = f
	}
	pathOnly, ok := byPath["payment_gateway.txt"]
	if !ok {
		t.Fatalf("path hit missing: %v", paths(res))
	}
	if !pathOnly.PathOnly || len(pathOnly.Lines) != 0 || len(pathOnly.Ranges) != 0 || pathOnly.Symbol != nil {
		t.Fatalf("path-only hit = %+v, want no snippet", pathOnly)
	}
	body := byPath["other.txt"]
	if body.PathOnly || len(body.Lines) != 1 || body.Lines[0].Line != 1 {
		t.Fatalf("body hit = %+v", body)
	}
}

func TestQueriesWithPunctuationAndCodeIdentifiers(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{
		"calls.go":  "package a\n\nfunc f() {\n\tfoo.bar(1)\n\tx := \"quoted\"\n\ta-b\n}\n",
		"words.txt": "near and far, this AND that, NEAR the end\n",
		"star.txt":  "glob * pattern\n",
	})
	ix := openIndex(t, root)

	tests := []struct {
		query string
		want  string // a path that must be found; "" means only "no error / no terms" is accepted
	}{
		{"foo.bar(", "calls.go"},
		{`"quoted"`, "calls.go"},
		{"a-b", "calls.go"},
		{"NEAR", "words.txt"},
		{"AND", "words.txt"},
		{"NEAR AND OR NOT", "words.txt"},
		{"foo.bar( ) ( ", "calls.go"},
		{`glob * pattern`, "star.txt"},
		{`"`, ""},
		{`pattern"`, "star.txt"},
		{"col:umn ^start {brace} [br]", ""},
		{"unterminated(", ""},
	}
	for _, tt := range tests {
		res, err := ix.Search(context.Background(), SearchOptions{Query: tt.query})
		if err != nil {
			if tt.want == "" && errors.Is(err, ErrNoSearchableTerms) {
				continue
			}
			t.Errorf("Search(%q): %v", tt.query, err)
			continue
		}
		if tt.want != "" && !hasPath(res, tt.want) {
			t.Errorf("Search(%q) = %v, want %s", tt.query, paths(res), tt.want)
		}
	}

	for _, q := range []string{"*", "( )", `""`, "- - -"} {
		if _, err := ix.Search(context.Background(), SearchOptions{Query: q}); !errors.Is(err, ErrNoSearchableTerms) {
			t.Errorf("Search(%q) err = %v, want ErrNoSearchableTerms", q, err)
		}
	}
}

func TestNaturalLanguageQueryMatchesSplitIdentifiers(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{
		"proc.java": "class Proc {\n  void startDueDiligenceProcess() {}\n}\n",
		"noise.txt": "an unrelated sentence\n",
	})
	ix := openIndex(t, root)

	if res := search(t, ix, "due diligence process"); joinPaths(res) != "proc.java" {
		t.Fatalf("natural-language query = %v", paths(res))
	}
	if res := search(t, ix, "startDueDiligenceProcess"); joinPaths(res) != "proc.java" {
		t.Fatalf("identifier query = %v", paths(res))
	}
	if res := search(t, ix, "HTTP server"); len(res.Files) != 0 {
		t.Fatalf("unexpected hit = %v", paths(res))
	}

	write(t, root, "net.go", "package net\ntype HTTPServer struct{}\n")
	if res := search(t, ix, "http server"); joinPaths(res) != "net.go" {
		t.Fatalf("acronym split = %v", paths(res))
	}
}

func TestPathAndIdentifiersOutweighBody(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{
		"notes.txt":       "billing billing billing billing\n",
		"billing_main.go": "package a\n",
		"svc.go":          "package a\nfunc BillingService() {}\n",
	})
	ix := openIndex(t, root)

	res := search(t, ix, "billing")
	if len(res.Files) != 3 {
		t.Fatalf("hits = %v", paths(res))
	}
	if res.Files[2].Path != "notes.txt" {
		t.Fatalf("body-only hit should rank last: %v", paths(res))
	}
	if res.Files[0].Score < res.Files[1].Score || res.Files[1].Score < res.Files[2].Score {
		t.Fatalf("scores not descending: %+v", res.Files)
	}
}

func TestTiesAreBrokenByPath(t *testing.T) {
	testEnv(t)
	files := map[string]string{}
	for _, name := range []string{"z.txt", "m.txt", "a.txt", "k.txt"} {
		files[name] = "tiebreak\n"
	}
	root := newRoot(t, files)
	ix := openIndex(t, root)

	for i := 0; i < 3; i++ {
		if got := joinPaths(search(t, ix, "tiebreak")); got != "a.txt,k.txt,m.txt,z.txt" {
			t.Fatalf("run %d order = %s", i, got)
		}
	}
	if res := search(t, ix, "tiebreak", func(o *SearchOptions) { o.Limit = 2 }); joinPaths(res) != "a.txt,k.txt" {
		t.Fatalf("limited = %v", paths(res))
	}
}

func TestMatchedLinesRangesAndEnclosingSymbols(t *testing.T) {
	testEnv(t)
	src := `package svc

type Server struct{}

func (s *Server) Handle() {
	needle := 1
	_ = needle
}

func other() {}

func Later() {
	// another needle here
}
`
	root := newRoot(t, map[string]string{"svc.go": src, "plain.txt": "a needle\n"})
	ix := openIndex(t, root)

	res := search(t, ix, "needle")
	var f FileResult
	for _, candidate := range res.Files {
		if candidate.Path == "svc.go" {
			f = candidate
		}
	}
	if f.Path == "" {
		t.Fatalf("svc.go missing: %v", paths(res))
	}
	if f.TotalMatchedLines != 3 || len(f.Lines) != 3 {
		t.Fatalf("lines = %+v", f.Lines)
	}
	wantLines := []int{6, 7, 13}
	for i, l := range f.Lines {
		if l.Line != wantLines[i] {
			t.Errorf("line[%d] = %d, want %d", i, l.Line, wantLines[i])
		}
	}
	if f.Lines[0].Symbol == nil || f.Lines[0].Symbol.Name != "Handle" || f.Lines[0].Symbol.Kind != "method" {
		t.Errorf("line 6 symbol = %+v", f.Lines[0].Symbol)
	}
	if f.Lines[2].Symbol == nil || f.Lines[2].Symbol.Name != "Later" || f.Lines[2].Symbol.Kind != "function" {
		t.Errorf("line 13 symbol = %+v", f.Lines[2].Symbol)
	}
	if len(f.Ranges) != 2 || f.Ranges[0] != (LineRange{6, 7}) || f.Ranges[1] != (LineRange{13, 13}) {
		t.Errorf("ranges = %+v, want [6-7 13-13]", f.Ranges)
	}
	if f.Symbol == nil || f.Symbol.Name == "" {
		t.Errorf("file-level symbol missing: %+v", f.Symbol)
	}

	for _, candidate := range res.Files {
		if candidate.Path == "plain.txt" && (candidate.Symbol != nil || candidate.Lines[0].Symbol != nil) {
			t.Errorf("unsupported language should have no symbol: %+v", candidate)
		}
	}
}

func TestMatchedLineCountIsBoundedAndBestLinesWin(t *testing.T) {
	testEnv(t)
	var b strings.Builder
	for i := 0; i < 40; i++ {
		b.WriteString("alpha filler\n")
	}
	b.WriteString("alpha beta together\n")
	root := newRoot(t, map[string]string{"many.txt": b.String()})
	ix := openIndex(t, root)

	res := search(t, ix, "alpha beta", func(o *SearchOptions) { o.MaxLinesPerFile = 3 })
	f := res.Files[0]
	if len(f.Lines) != 3 || f.TotalMatchedLines != 41 {
		t.Fatalf("lines=%d total=%d", len(f.Lines), f.TotalMatchedLines)
	}
	if f.Lines[len(f.Lines)-1].Line != 41 {
		t.Fatalf("the line matching both terms should be kept: %+v", f.Lines)
	}
	for i := 1; i < len(f.Lines); i++ {
		if f.Lines[i].Line <= f.Lines[i-1].Line {
			t.Fatalf("lines not in file order: %+v", f.Lines)
		}
	}
}

func TestSnippetsAreBoundedPerLine(t *testing.T) {
	testEnv(t)
	long := strings.Repeat("x", 400) + " needletoken " + strings.Repeat("é", 400)
	root := newRoot(t, map[string]string{"min.js": long + "\n"})
	ix := openIndex(t, root)

	res := search(t, ix, "NeedleToken")
	text := res.Files[0].Lines[0].Text
	if !strings.Contains(text, "needletoken") || !utf8.ValidString(text) {
		t.Fatalf("snippet lost the match or is invalid UTF-8: %q", text)
	}
	if n := utf8.RuneCountInString(text); n > 182 {
		t.Fatalf("snippet has %d runes, want at most 182", n)
	}
}

func TestInvalidUTF8FilesAreIndexedAndDisplayed(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{"legacy.txt": "caf\xe9 legacytoken\n"})
	ix := openIndex(t, root)

	res := search(t, ix, "legacytoken")
	if joinPaths(res) != "legacy.txt" || !utf8.ValidString(res.Files[0].Lines[0].Text) {
		t.Fatalf("result = %+v", res.Files)
	}
}

func TestFileChangingBetweenRefreshAndDisplayIsRetriedOnce(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{"a.txt": "racetoken first\n"})
	ix := openIndex(t, root)
	search(t, ix, "racetoken")

	calls := 0
	ix.beforeVerify = func() {
		calls++
		if calls == 1 {
			write(t, root, "a.txt", "racetoken second\n")
		}
	}
	res := search(t, ix, "racetoken")
	if !res.Retried || res.Files[0].Lines[0].Text != "racetoken second" {
		t.Fatalf("retried=%v result=%+v", res.Retried, res.Files)
	}
}

func TestFileStillChangingAfterTheRetryIsAnError(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{"a.txt": "racetoken v0\n"})
	ix := openIndex(t, root)
	search(t, ix, "racetoken")

	n := 0
	ix.beforeVerify = func() {
		n++
		write(t, root, "a.txt", "racetoken v"+strings.Repeat("x", n)+"\n")
	}
	_, err := ix.Search(context.Background(), SearchOptions{Query: "racetoken"})
	if !errors.Is(err, ErrChangedDuringSearch) || !strings.Contains(err.Error(), "a.txt") {
		t.Fatalf("err = %v, want ErrChangedDuringSearch naming a.txt", err)
	}
}

func TestFileDeletedBetweenRefreshAndDisplayIsRetried(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{"a.txt": "vanishtoken\n", "b.txt": "vanishtoken\n"})
	ix := openIndex(t, root)
	search(t, ix, "vanishtoken")

	done := false
	ix.beforeVerify = func() {
		if !done {
			done = true
			remove(t, root, "a.txt")
		}
	}
	res := search(t, ix, "vanishtoken")
	if joinPaths(res) != "b.txt" || !res.Retried {
		t.Fatalf("retried=%v result=%v", res.Retried, paths(res))
	}
}

func TestStatusReportsIndexFileCountSizeAndRefreshTime(t *testing.T) {
	stateDir := testEnv(t)
	root := newRoot(t, map[string]string{"a.go": "package a\n", "b.go": "package b\n"})

	missing, err := ReadStatus(Options{Root: root})
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	if missing.Exists || missing.Files != 0 || !strings.HasPrefix(missing.IndexPath, stateDir) {
		t.Fatalf("status before any index = %+v", missing)
	}
	if _, err := os.Stat(missing.IndexPath); !os.IsNotExist(err) {
		t.Fatalf("ReadStatus must not create the index: %v", err)
	}

	ix := openIndex(t, root)
	refresh(t, ix, false)

	st, err := ReadStatus(Options{Root: root})
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	if !st.Exists || st.Files != 2 || st.SizeBytes <= 0 || st.LastRefresh.IsZero() {
		t.Fatalf("status = %+v", st)
	}
	if st.FormatVersion != FormatVersion || st.TokenizerVersion != TokenizerVersion {
		t.Fatalf("versions = %q/%q", st.FormatVersion, st.TokenizerVersion)
	}
	canonical, _ := filepath.EvalSymlinks(root)
	if st.Root != canonical || st.IndexPath != ix.Path() {
		t.Fatalf("root/path = %q/%q", st.Root, st.IndexPath)
	}
}

func TestClearRemovesOnlyThisWorktreesIndex(t *testing.T) {
	stateDir := testEnv(t)
	rootA := newRoot(t, map[string]string{"a.go": "package a\n// cleartoken\n"})
	rootB := newRoot(t, map[string]string{"b.go": "package b\n// cleartoken\n"})
	ixA, ixB := openIndex(t, rootA), openIndex(t, rootB)
	search(t, ixA, "cleartoken")
	search(t, ixB, "cleartoken")
	if err := ixA.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	removed, err := Clear(Options{Root: rootA})
	if err != nil || !removed {
		t.Fatalf("Clear = %v, %v", removed, err)
	}
	if _, err := os.Stat(filepath.Dir(ixA.Path())); !os.IsNotExist(err) {
		t.Fatalf("worktree A index dir still exists: %v", err)
	}
	if _, err := os.Stat(ixB.Path()); err != nil {
		t.Fatalf("worktree B index was removed: %v", err)
	}
	if _, err := os.Stat(rootA); err != nil {
		t.Fatalf("Clear touched the worktree: %v", err)
	}
	if removed, err := Clear(Options{Root: rootA}); err != nil || removed {
		t.Fatalf("second Clear = %v, %v, want false, nil", removed, err)
	}
	if res := search(t, ixB, "cleartoken"); joinPaths(res) != "b.go" {
		t.Fatalf("B after clearing A = %v", paths(res))
	}
	if _, err := os.Stat(stateDir); err != nil {
		t.Fatalf("state dir removed: %v", err)
	}
}

func TestListIndexesReportsRootsAndOrphans(t *testing.T) {
	stateDir := testEnv(t)
	live := newRoot(t, map[string]string{"a.go": "package a\n"})
	gone := newRoot(t, map[string]string{"b.go": "package b\n"})
	for _, root := range []string{live, gone} {
		ix := openIndex(t, root)
		refresh(t, ix, false)
		_ = ix.Close()
	}
	if err := os.RemoveAll(gone); err != nil {
		t.Fatalf("RemoveAll: %v", err)
	}

	infos, err := ListIndexes("")
	if err != nil {
		t.Fatalf("ListIndexes: %v", err)
	}
	if len(infos) != 2 {
		t.Fatalf("indexes = %+v", infos)
	}
	liveCanonical, _ := filepath.EvalSymlinks(live)
	var sawLive, sawOrphan bool
	for _, info := range infos {
		if !strings.HasPrefix(info.DBPath, stateDir) || info.SizeBytes <= 0 {
			t.Errorf("info = %+v", info)
		}
		switch {
		case info.Root == liveCanonical && !info.Orphan:
			sawLive = true
		case info.Root != "" && info.Orphan:
			sawOrphan = true
		}
	}
	if !sawLive || !sawOrphan {
		t.Fatalf("live=%v orphan=%v infos=%+v", sawLive, sawOrphan, infos)
	}

	if infos, err := ListIndexes(t.TempDir()); err != nil || len(infos) != 0 {
		t.Fatalf("empty state dir = %v, %v", infos, err)
	}
}

func TestOpenRejectsMissingRootAndFileRoot(t *testing.T) {
	testEnv(t)
	if _, err := Open(Options{Root: filepath.Join(t.TempDir(), "nope")}); err == nil {
		t.Fatal("Open succeeded for a missing root")
	}
	file := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(Options{Root: file}); err == nil {
		t.Fatal("Open succeeded for a file root")
	}
}

func TestListIndexesKeepsTheRootMarkerExactly(t *testing.T) {
	testEnv(t)
	parent := t.TempDir()
	root := filepath.Join(parent, "trailing space ")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	writeAt(t, root, "a.go", "package a\n", oldTime)
	ix := openIndex(t, root)
	refresh(t, ix, false)
	_ = ix.Close()

	infos, err := ListIndexes("")
	if err != nil || len(infos) != 1 {
		t.Fatalf("ListIndexes = %+v, %v", infos, err)
	}
	canonical, _ := filepath.EvalSymlinks(root)
	if infos[0].Root != canonical {
		t.Errorf("Root = %q, want %q", infos[0].Root, canonical)
	}
	if infos[0].Orphan {
		t.Errorf("a live worktree whose name ends in a space is reported as an orphan")
	}
}

func TestFirstTermInSurvivesCaseFoldingThatChangesByteLengths(t *testing.T) {
	const kelvin, dotI, sharpS, barA = "K", "İ", "ẞ", "Ⱥ"
	for _, tc := range []struct {
		name, line, query, want string
	}{
		{"kelvin sign query against ascii line", "k", kelvin, "k"},
		{"kelvin sign in the line", "a " + kelvin + " b", "k", kelvin},
		{"dotted capital I query", "i", dotI, "i"},
		{"dotted capital I in the line", "x " + dotI + " y", "y", "y"},
		{"capital sharp s query", "ß", sharpS, "ß"},
		{"capital sharp s in the line", "a " + sharpS + " b", "b", "b"},
		// A rune that grows (2 to 3 bytes) and one that shrinks (2 to 1) keep
		// the line length but move every offset after them.
		{"offsets shifted by growing and shrinking runes", barA + " target " + dotI, "target", "target"},
		{"shrinking rune before the match", dotI + " target", "target", "target"},
		{"no match", "plain text", "absent", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := firstTermIn(tc.line, parseQuery(tc.query))
			if got != tc.want {
				t.Fatalf("firstTermIn(%q, %q) = %q, want %q", tc.line, tc.query, got, tc.want)
			}
		})
	}
}

func TestSearchDoesNotPanicOnCaseFoldedTerms(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{
		"plain.txt": "k\n",
		"mixed.txt": "Ⱥ target İ\n",
	})
	ix := openIndex(t, root)
	for _, query := range []string{"K", "İ", "ẞ", "target"} {
		if _, err := ix.Search(context.Background(), SearchOptions{Query: query, Limit: 10}); err != nil && !errors.Is(err, ErrNoSearchableTerms) {
			t.Errorf("Search(%q): %v", query, err)
		}
	}
}

func TestAccentedLineIsLocatedByAnUnaccentedQuery(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{
		"menu.txt":    "welcome\ncafé au lait\nCAFÉ noir\n",
		"decomposed":  "café decomposed\n",
		"unrelated.c": "int main(void) { return 0; }\n",
	})
	ix := openIndex(t, root)

	res := search(t, ix, "cafe")
	for _, f := range res.Files {
		if f.PathOnly {
			t.Errorf("%s was reported without a line although it holds the term", f.Path)
		}
	}
	menu := fileResult(t, res, "menu.txt")
	if got := lineNumbers(menu); got != "2,3" {
		t.Errorf("menu.txt lines = %s, want 2,3", got)
	}
	if got := lineNumbers(fileResult(t, res, "decomposed")); got != "1" {
		t.Errorf("decomposed lines = %s, want 1", got)
	}
	// The other direction: an accented query finds unaccented text.
	if res := search(t, ix, "café"); len(res.Files) != 2 || res.Files[0].PathOnly {
		t.Errorf("accented query = %v", paths(res))
	}
}

func TestFileRankedWithoutAMatchingLineIsNotAPathMatch(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{
		"plain.txt":         "_x\n",
		"billing_report.go": "package p\n\nfunc unrelated() {}\n",
	})
	ix := openIndex(t, root)

	res := search(t, ix, "x()")
	f := fileResult(t, res, "plain.txt")
	if !f.PathOnly || f.PathMatch {
		t.Errorf("plain.txt for x(): PathOnly=%v PathMatch=%v, want a file with no line and no path match", f.PathOnly, f.PathMatch)
	}

	res = search(t, ix, "billing")
	f = fileResult(t, res, "billing_report.go")
	if !f.PathOnly || !f.PathMatch {
		t.Errorf("billing_report.go for billing: PathOnly=%v PathMatch=%v, want a path match", f.PathOnly, f.PathMatch)
	}
}

func fileResult(t *testing.T, res *SearchResult, path string) FileResult {
	t.Helper()
	for _, f := range res.Files {
		if f.Path == path {
			return f
		}
	}
	t.Fatalf("%s not in results %v", path, paths(res))
	return FileResult{}
}

func lineNumbers(f FileResult) string {
	var out []string
	for _, l := range f.Lines {
		out = append(out, strconv.Itoa(l.Line))
	}
	return strings.Join(out, ",")
}

func TestStatusReportsReusablePagesFromTheDatabaseNotTheWAL(t *testing.T) {
	testEnv(t)
	files := map[string]string{}
	for i := 0; i < 60; i++ {
		files[fmt.Sprintf("d%02d/f.txt", i)] = strings.Repeat(fmt.Sprintf("reusable%02d filler words for pages\n", i), 200)
	}
	root := newRoot(t, files)
	ix := openIndex(t, root)
	refresh(t, ix, false)

	st, err := ReadStatus(Options{Root: root})
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	if st.PageSize <= 0 || st.PageCount <= 0 {
		t.Fatalf("page size/count = %d/%d, want both set", st.PageSize, st.PageCount)
	}
	if st.FreePages != 0 {
		t.Fatalf("a fresh index has %d reusable pages, want 0", st.FreePages)
	}

	for i := 0; i < 55; i++ {
		remove(t, root, fmt.Sprintf("d%02d/f.txt", i))
	}
	refresh(t, ix, false)

	st, err = ReadStatus(Options{Root: root})
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	if st.FreePages <= 0 || st.FreePages >= st.PageCount {
		t.Fatalf("after deleting most files: freelist %d of %d pages", st.FreePages, st.PageCount)
	}
	if got, want := st.ReusableBytes(), st.FreePages*st.PageSize; got != want {
		t.Errorf("ReusableBytes = %d, want freelist_count x page_size = %d", got, want)
	}
	// The percentage is relative to the pages of the database, which the
	// printed size (database plus WAL) does not measure.
	want := float64(st.FreePages) / float64(st.PageCount) * 100
	if got := st.ReusablePercent(); got != want {
		t.Errorf("ReusablePercent = %v, want %v", got, want)
	}

	// Reading status writes nothing: no new files and no change to the index.
	before, _ := os.ReadDir(filepath.Dir(ix.Path()))
	if _, err := ReadStatus(Options{Root: root}); err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	after, _ := os.ReadDir(filepath.Dir(ix.Path()))
	if len(before) != len(after) {
		t.Errorf("ReadStatus changed the index directory: %d -> %d entries", len(before), len(after))
	}
}

func TestStatusOfAMissingIndexHasNoPageData(t *testing.T) {
	testEnv(t)
	root := newRoot(t, map[string]string{"a.go": "package a\n"})
	st, err := ReadStatus(Options{Root: root})
	if err != nil || st.Exists || st.PageCount != 0 || st.ReusablePercent() != 0 {
		t.Fatalf("status = %+v, %v", st, err)
	}
	if _, err := os.Stat(st.IndexPath); !os.IsNotExist(err) {
		t.Fatalf("ReadStatus created the index: %v", err)
	}
}
