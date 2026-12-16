package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	extractpkg "codesight/pkg/extract"
)

type fakeLister struct {
	output    string
	warnings  []string
	err       error
	gotPath   string
	gotDir    bool
	callCount int
}

func (f *fakeLister) List(path string, directory bool) (string, []string, error) {
	f.callCount++
	f.gotPath = path
	f.gotDir = directory
	return f.output, f.warnings, f.err
}

const samplePathSource = "package sample\n\nfunc Alpha() {}\n\ntype Beta struct{}\n"

func writeSample(t *testing.T) (dir, file string) {
	t.Helper()
	dir = t.TempDir()
	file = filepath.Join(dir, "sample.go")
	if err := os.WriteFile(file, []byte(samplePathSource), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return dir, file
}

func TestQueryPathReturnsListOutline(t *testing.T) {
	_, file := writeSample(t)
	lister := &fakeLister{output: "function\tAlpha\tL3-L3\tLOC=1\n"}
	eng := &Engine{WorkspaceRoot: "/workspace", Lister: lister}

	result, err := eng.Query(context.Background(), QueryOptions{Query: file})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Status != "ok" {
		t.Fatalf("Status = %q, want ok", result.Status)
	}
	if lister.gotPath != file || lister.gotDir {
		t.Errorf("List called with (%q, dir=%v), want (%q, dir=false)", lister.gotPath, lister.gotDir, file)
	}
	if got := RenderMarkdown(result, false); got != lister.output {
		t.Errorf("rendered output = %q, want the list output %q", got, lister.output)
	}
}

func TestQueryPathDirectoryUsesSummary(t *testing.T) {
	dir, _ := writeSample(t)
	lister := &fakeLister{output: "summary\n"}
	eng := &Engine{Lister: lister}

	result, _ := eng.Query(context.Background(), QueryOptions{Query: dir, Mode: "path"})
	if result.Status != "ok" || !lister.gotDir {
		t.Fatalf("Status = %q, directory = %v; want ok and directory", result.Status, lister.gotDir)
	}
}

func TestQueryPathMissingFile(t *testing.T) {
	lister := &fakeLister{}
	eng := &Engine{Lister: lister}

	result, _ := eng.Query(context.Background(), QueryOptions{Query: filepath.Join(t.TempDir(), "absent.go")})
	if result.Status != "not_found" {
		t.Fatalf("Status = %q, want not_found", result.Status)
	}
	if lister.callCount != 0 {
		t.Errorf("List called %d times for a missing path", lister.callCount)
	}
	out := RenderMarkdown(result, false)
	if !strings.Contains(out, "file or directory not found") {
		t.Errorf("output missing explicit not-found hint:\n%s", out)
	}
}

func TestQueryPathOutlineUnavailable(t *testing.T) {
	_, file := writeSample(t)
	eng := &Engine{Lister: &fakeLister{err: errors.New(`unsupported language for extension ".md"`)}}

	result, _ := eng.Query(context.Background(), QueryOptions{Query: file})
	if result.Status != "outline_unavailable" {
		t.Fatalf("Status = %q, want outline_unavailable", result.Status)
	}
	out := RenderMarkdown(result, false)
	for _, want := range []string{"# No Outline", `unsupported language for extension ".md"`} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "# Symbol") {
		t.Errorf("unavailable outline must not render a symbol result:\n%s", out)
	}
}

func TestQueryPathLargeFileStillReturnsOutline(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "big.go")
	body := "package big\n" + strings.Repeat("// filler line\n", 3000) + "func Last() {}\n"
	if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	eng := &Engine{Lister: &TreeSitterListAdapter{}}

	result, _ := eng.Query(context.Background(), QueryOptions{Query: file})
	out := RenderMarkdown(result, false)
	if result.Status != "ok" || strings.Contains(out, "Too Large") || !strings.Contains(out, "Last") {
		t.Fatalf("Status = %q, output:\n%s", result.Status, out)
	}
}

func TestTreeSitterListAdapterMatchesListSymbols(t *testing.T) {
	dir, file := writeSample(t)
	adapter := &TreeSitterListAdapter{}

	got, _, err := adapter.List(file, false)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	want, err := extractpkg.ListSymbols(resolveListPath(file), "", "raw", "")
	if err != nil {
		t.Fatalf("ListSymbols: %v", err)
	}
	if got != want.Output || !strings.Contains(got, "Alpha") || !strings.Contains(got, "Beta") {
		t.Errorf("adapter output = %q, want %q", got, want.Output)
	}

	summary, _, err := adapter.List(dir, true)
	if err != nil || !strings.Contains(summary, "sample.go") {
		t.Errorf("directory summary = %q, err = %v", summary, err)
	}
}
