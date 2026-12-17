package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTree(t *testing.T) (root, cases string) {
	t.Helper()
	root = t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "pool.go"), []byte("package p\n\n// Reuse a connection.\nfunc Reuse() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases = filepath.Join(t.TempDir(), "cases.json")
	data := `{"cases":[{"id":"c1","query":"reuse connection","expected":["pool.go"],"split":"tune","kind":"topical"}]}`
	if err := os.WriteFile(cases, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	return root, cases
}

func TestRunPrintsTableAndVerboseRanks(t *testing.T) {
	root, cases := writeTree(t)
	var out, errOut bytes.Buffer
	args := []string{"--cases", cases, "--root", root, "--variant", "v0,v2+v4", "--split", "tune", "--verbose"}
	if err := run(args, &out, &errOut); err != nil {
		t.Fatalf("run: %v\n%s", err, errOut.String())
	}
	for _, want := range []string{"v0", "v2+v4", "hit@5", "c1"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}

func TestRunJSON(t *testing.T) {
	root, cases := writeTree(t)
	var out bytes.Buffer
	if err := run([]string{"--cases", cases, "--root", root, "--split", "all", "--json"}, &out, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Rows []struct {
			Variant, Split string
			All            struct{ N int }
		}
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out.String())
	}
	if len(got.Rows) != 3 || got.Rows[0].Split != "tune" || got.Rows[0].All.N != 1 || got.Rows[1].All.N != 0 {
		t.Errorf("rows = %+v", got.Rows)
	}
}

func TestRunRejectsBadArguments(t *testing.T) {
	root, cases := writeTree(t)
	tests := map[string][]string{
		"missing root":        {"--cases", cases},
		"verbose on heldout":  {"--cases", cases, "--root", root, "--split", "heldout", "--verbose"},
		"verbose on all":      {"--cases", cases, "--root", root, "--split", "all", "--verbose"},
		"unknown variant":     {"--cases", cases, "--root", root, "--variant", "v99"},
		"unknown split":       {"--cases", cases, "--root", root, "--split", "dev"},
		"missing cases file":  {"--cases", filepath.Join(root, "none.json"), "--root", root},
		"split without cases": {"--cases", cases, "--root", root, "--split", "heldout"},
	}
	for name, args := range tests {
		if err := run(args, &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
			t.Errorf("%s: run succeeded", name)
		}
	}
}
