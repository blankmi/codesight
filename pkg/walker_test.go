package pkg

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	csignore "codesight/pkg/ignore"
)

func writeFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("writing %s: %v", path, err)
	}
}

// scanRels scans dir with the ignore rules of dir and returns the relative
// paths of the listed files.
func scanRels(t *testing.T, dir string) map[string]bool {
	t.Helper()
	matcher, err := csignore.NewMatcher(dir, nil)
	if err != nil {
		t.Fatalf("NewMatcher: %v", err)
	}
	files, err := ScanFiles(dir, matcher)
	if err != nil {
		t.Fatalf("ScanFiles: %v", err)
	}
	got := map[string]bool{}
	for _, f := range files {
		got[f.Rel] = true
	}
	return got
}

func TestScanFiles_RespectsCsignoreAlongsideGitignore(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".gitignore"), "*.generated.go\n")
	writeFile(t, filepath.Join(dir, ".csignore"), "build/\n")
	writeFile(t, filepath.Join(dir, "main.go"), "package main")
	writeFile(t, filepath.Join(dir, "types.generated.go"), "package main")
	if err := os.MkdirAll(filepath.Join(dir, "build"), 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	writeFile(t, filepath.Join(dir, "build", "output.go"), "package build")

	got := scanRels(t, dir)
	if !got["main.go"] {
		t.Error("expected main.go")
	}
	if got["types.generated.go"] {
		t.Error("types.generated.go should be ignored via .gitignore")
	}
	if got["build/output.go"] {
		t.Error("build/output.go should be ignored via .csignore")
	}
}

func TestScanFiles_DirectoryPatternDoesNotSubstringMatch(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".gitignore"), "build/\n")
	writeFile(t, filepath.Join(dir, "rebuild.go"), "package main")
	if err := os.MkdirAll(filepath.Join(dir, "build"), 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	writeFile(t, filepath.Join(dir, "build", "output.go"), "package build")

	got := scanRels(t, dir)
	if !got["rebuild.go"] {
		t.Error("rebuild.go should not be ignored by the build/ pattern")
	}
	if got["build/output.go"] {
		t.Error("build/output.go should be ignored via the build/ pattern")
	}
}

func TestScanFiles_ListsRegularFilesOfAnyExtensionWithStat(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "main.go"), "package main")
	writeFile(t, filepath.Join(dir, "notes.md"), "# notes")
	writeFile(t, filepath.Join(dir, "noext"), "plain")
	if err := os.MkdirAll(filepath.Join(dir, "node_modules", "dep"), 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	writeFile(t, filepath.Join(dir, "node_modules", "dep", "index.js"), "ignored")
	writeFile(t, filepath.Join(dir, ".gitignore"), "*.log\n")
	writeFile(t, filepath.Join(dir, "debug.log"), "ignored")

	matcher, err := csignore.NewMatcher(dir, nil)
	if err != nil {
		t.Fatalf("NewMatcher: %v", err)
	}
	files, err := ScanFiles(dir, matcher)
	if err != nil {
		t.Fatalf("ScanFiles: %v", err)
	}

	resolvedDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	var rels []string
	for _, f := range files {
		rels = append(rels, f.Rel)
		if f.Path != filepath.Join(resolvedDir, filepath.FromSlash(f.Rel)) {
			t.Errorf("Path = %q for rel %q", f.Path, f.Rel)
		}
	}
	want := []string{".gitignore", "main.go", "noext", "notes.md"}
	if strings.Join(rels, ",") != strings.Join(want, ",") {
		t.Fatalf("rels = %v, want %v", rels, want)
	}

	info, err := os.Stat(filepath.Join(dir, "main.go"))
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	for _, f := range files {
		if f.Rel == "main.go" && (f.Size != info.Size() || f.ModTimeNs != info.ModTime().UnixNano()) {
			t.Errorf("stat = (%d, %d), want (%d, %d)", f.Size, f.ModTimeNs, info.Size(), info.ModTime().UnixNano())
		}
	}
}

func TestScanFiles_SkipsSymlinks(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "real.go"), "package real")
	if err := os.Symlink(filepath.Join(dir, "real.go"), filepath.Join(dir, "link.go")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	writeFile(t, filepath.Join(dir, "sub", "inner.go"), "package inner")
	if err := os.Symlink(filepath.Join(dir, "sub"), filepath.Join(dir, "sublink")); err != nil {
		t.Fatalf("Symlink: %v", err)
	}

	matcher, _ := csignore.NewMatcher(dir, nil)
	files, err := ScanFiles(dir, matcher)
	if err != nil {
		t.Fatalf("ScanFiles: %v", err)
	}

	var rels []string
	for _, f := range files {
		rels = append(rels, f.Rel)
	}
	if strings.Join(rels, ",") != "real.go,sub/inner.go" {
		t.Fatalf("rels = %v, want only regular files reached without following links", rels)
	}
}

func TestScanFiles_ResolvesSymlinkedRoot(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.go"), "package a")
	link := filepath.Join(t.TempDir(), "root-link")
	if err := os.Symlink(dir, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	matcher, _ := csignore.NewMatcher(link, nil)
	files, err := ScanFiles(link, matcher)
	if err != nil {
		t.Fatalf("ScanFiles: %v", err)
	}
	if len(files) != 1 || files[0].Rel != "a.go" {
		t.Fatalf("files = %+v, want a.go", files)
	}
}

func TestScanFiles_UnreadableDirectoryIsAnError(t *testing.T) {
	skipIfRoot(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "ok.go"), "package ok")
	locked := filepath.Join(dir, "locked")
	if err := os.MkdirAll(locked, 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	writeFile(t, filepath.Join(locked, "hidden.go"), "package hidden")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0755) })

	matcher, _ := csignore.NewMatcher(dir, nil)
	files, err := ScanFiles(dir, matcher)
	if err == nil {
		t.Fatalf("ScanFiles returned %d files and no error for an unreadable directory", len(files))
	}
	if !strings.Contains(err.Error(), "locked") {
		t.Errorf("error should name the unreadable path: %v", err)
	}
}

func TestScanFiles_MissingRootIsAnError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "gone")
	matcher, _ := csignore.NewMatcher(missing, nil)
	if _, err := ScanFiles(missing, matcher); err == nil {
		t.Fatal("ScanFiles succeeded for a missing root")
	}
}

// skipIfRoot skips tests that rely on file permissions, which do not apply to
// root.
func skipIfRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("permission checks do not apply to root")
	}
}
