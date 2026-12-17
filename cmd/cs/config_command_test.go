package main

import (
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var configOutputPattern = regexp.MustCompile(`^([a-z0-9_.]+) = (.*) \(([^)]+)\)$`)

func TestConfig_DefaultsOnly(t *testing.T) {
	setTestHome(t)
	clearTestEnv(t)

	projectDir := t.TempDir()
	resolvedProjectDir := mustResolvePath(t, projectDir)

	stdout, _, err := executeRootCommand(t, "config", projectDir)
	if err != nil {
		t.Fatalf("config command returned error: %v", err)
	}

	entries := parseConfigOutput(t, stdout)
	want := map[string]configOutputEntry{
		"index.warm_lsp":             {Value: "false", Source: "default"},
		"lsp.daemon.idle_timeout":    {Value: "10m", Source: "default"},
		"lsp.go.build_flags":         {Value: "", Source: "default"},
		"lsp.java.args":              {Value: "", Source: "default"},
		"lsp.java.lombok":            {Value: "", Source: "default"},
		"lsp.java.gradle_java_home":  {Value: "", Source: "default"},
		"lsp.java.runtime_java_home": {Value: "", Source: "default"},
		"lsp.java.timeout":           {Value: "60s", Source: "default"},
		"project_root":               {Value: resolvedProjectDir, Source: "default"},
		"state_dir":                  {Value: "", Source: "default"},
	}

	if len(entries) != len(want) {
		t.Fatalf("line count = %d, want %d\noutput:\n%s", len(entries), len(want), stdout)
	}

	for key, wantEntry := range want {
		gotEntry, ok := entries[key]
		if !ok {
			t.Fatalf("missing key %q in output:\n%s", key, stdout)
		}
		if gotEntry != wantEntry {
			t.Fatalf("%s = %#v, want %#v", key, gotEntry, wantEntry)
		}
	}
}

func TestConfig_WithProjectConfig(t *testing.T) {
	setTestHome(t)
	clearTestEnv(t)

	projectDir := t.TempDir()
	writeTestFile(t, filepath.Join(projectDir, ".codesight", "config.toml"), `
[lsp.java]
timeout = "90s"

[lsp.daemon]
idle_timeout = "25s"
`)

	stdout, _, err := executeRootCommand(t, "config", projectDir)
	if err != nil {
		t.Fatalf("config command returned error: %v", err)
	}

	entries := parseConfigOutput(t, stdout)
	if got := entries["lsp.java.timeout"]; got.Value != "90s" || got.Source != ".codesight/config.toml" {
		t.Fatalf("lsp.java.timeout = %#v, want value 90s with source .codesight/config.toml", got)
	}
	if got := entries["lsp.daemon.idle_timeout"]; got.Value != "25s" || got.Source != ".codesight/config.toml" {
		t.Fatalf("lsp.daemon.idle_timeout = %#v, want value 25s with source .codesight/config.toml", got)
	}
	if got := entries["lsp.go.build_flags"]; got.Source != "default" {
		t.Fatalf("lsp.go.build_flags source = %q, want default", got.Source)
	}
}

func TestConfig_WithEnvOverride(t *testing.T) {
	setTestHome(t)
	clearTestEnv(t)
	t.Setenv("CODESIGHT_LSP_JAVA_RUNTIME_HOME", "/opt/jdks/jdk-21")
	t.Setenv("CODESIGHT_LSP_DAEMON_IDLE_TIMEOUT", "40s")

	projectDir := t.TempDir()

	stdout, _, err := executeRootCommand(t, "config", projectDir)
	if err != nil {
		t.Fatalf("config command returned error: %v", err)
	}

	entries := parseConfigOutput(t, stdout)
	if got := entries["lsp.daemon.idle_timeout"]; got.Value != "40s" || got.Source != "CODESIGHT_LSP_DAEMON_IDLE_TIMEOUT" {
		t.Fatalf("lsp.daemon.idle_timeout = %#v, want value 40s with source CODESIGHT_LSP_DAEMON_IDLE_TIMEOUT", got)
	}
	if got := entries["lsp.java.runtime_java_home"]; got.Value != "/opt/jdks/jdk-21" || got.Source != "CODESIGHT_LSP_JAVA_RUNTIME_HOME" {
		t.Fatalf("lsp.java.runtime_java_home = %#v, want value /opt/jdks/jdk-21 with source CODESIGHT_LSP_JAVA_RUNTIME_HOME", got)
	}
}

// The retired Milvus/Ollama settings are ignored: they are not listed, whether
// they come from the defaults, a config file or the environment.
func TestConfig_RetiredSettingsAreNotListed(t *testing.T) {
	setTestHome(t)
	clearTestEnv(t)
	t.Setenv("CODESIGHT_DB_ADDRESS", "milvus.example.com:19530")
	t.Setenv("CODESIGHT_EMBEDDING_MODEL", "env-model")

	projectDir := t.TempDir()
	writeTestFile(t, filepath.Join(projectDir, ".codesight", "config.toml"), `
[db]
collection_name = "shared_collection"

[embedding]
model = "project-model"
`)

	stdout, _, err := executeRootCommand(t, "config", projectDir)
	if err != nil {
		t.Fatalf("config command returned error: %v", err)
	}

	for key := range parseConfigOutput(t, stdout) {
		if strings.HasPrefix(key, "db.") || strings.HasPrefix(key, "embedding.") {
			t.Fatalf("retired key %q is listed:\n%s", key, stdout)
		}
	}
	for _, retired := range []string{"milvus.example.com", "env-model", "shared_collection", "project-model"} {
		if strings.Contains(stdout, retired) {
			t.Fatalf("retired setting value %q appears in output:\n%s", retired, stdout)
		}
	}
}

func TestConfig_OutputSorted(t *testing.T) {
	setTestHome(t)
	clearTestEnv(t)

	projectDir := t.TempDir()

	stdout, _, err := executeRootCommand(t, "config", projectDir)
	if err != nil {
		t.Fatalf("config command returned error: %v", err)
	}

	lines := outputLines(stdout)
	keys := make([]string, 0, len(lines))
	for _, line := range lines {
		matches := configOutputPattern.FindStringSubmatch(line)
		if matches == nil {
			t.Fatalf("line %q did not match output format", line)
		}
		keys = append(keys, matches[1])
	}

	sortedKeys := append([]string(nil), keys...)
	sort.Strings(sortedKeys)
	if strings.Join(keys, "\n") != strings.Join(sortedKeys, "\n") {
		t.Fatalf("keys not sorted\n got: %v\nwant: %v", keys, sortedKeys)
	}
}

func TestConfig_OutputFormat(t *testing.T) {
	setTestHome(t)
	clearTestEnv(t)

	projectDir := t.TempDir()
	writeTestFile(t, filepath.Join(projectDir, ".codesight", "config.toml"), `
[lsp.go]
build_flags = ["-tags=integration", "-mod=mod"]
`)

	stdout, _, err := executeRootCommand(t, "config", projectDir)
	if err != nil {
		t.Fatalf("config command returned error: %v", err)
	}

	for _, line := range outputLines(stdout) {
		if !configOutputPattern.MatchString(line) {
			t.Fatalf("line %q did not match <key> = <value> (<source>)", line)
		}
	}

	entries := parseConfigOutput(t, stdout)
	if got := entries["lsp.go.build_flags"]; got.Value != "-tags=integration,-mod=mod" {
		t.Fatalf("lsp.go.build_flags value = %q, want %q", got.Value, "-tags=integration,-mod=mod")
	}
}

type configOutputEntry struct {
	Value  string
	Source string
}

func parseConfigOutput(t *testing.T, stdout string) map[string]configOutputEntry {
	t.Helper()

	lines := outputLines(stdout)
	entries := make(map[string]configOutputEntry, len(lines))

	for _, line := range lines {
		matches := configOutputPattern.FindStringSubmatch(line)
		if matches == nil {
			t.Fatalf("line %q did not match output format", line)
		}

		key := matches[1]
		if _, exists := entries[key]; exists {
			t.Fatalf("duplicate key %q in output", key)
		}
		entries[key] = configOutputEntry{
			Value:  matches[2],
			Source: matches[3],
		}
	}

	return entries
}

func outputLines(stdout string) []string {
	trimmed := strings.TrimSpace(stdout)
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "\n")
}
