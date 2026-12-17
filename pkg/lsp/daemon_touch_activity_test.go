//go:build !windows

package lsp

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const touchTestOwnStartID = "own-start-id"

// writeTouchTestState writes a state file for touchActivity tests and returns
// its path and the raw bytes written.
func writeTouchTestState(t *testing.T, pid int, startID string) (string, []byte) {
	t.Helper()

	statePath := filepath.Join(t.TempDir(), "daemon"+lifecycleStateFileExtension)
	state := lifecycleState{
		WorkspaceRoot:        "/workspace",
		Language:             "go",
		StateKey:             "daemon",
		PID:                  pid,
		Binary:               "server",
		DaemonProcessStartID: startID,
		StartedUnixNano:      time.Now().Add(-time.Hour).UnixNano(),
		LastUsedUnixNano:     time.Now().Add(-time.Hour).UnixNano(),
	}
	if err := writeStateFile(statePath, state); err != nil {
		t.Fatalf("writeStateFile returned error: %v", err)
	}
	raw, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("os.ReadFile returned error: %v", err)
	}
	return statePath, raw
}

func stubDaemonStartIDLookup(t *testing.T, lookup func(int) (string, error)) {
	t.Helper()

	previous := daemonProcessStartIDLookup
	daemonProcessStartIDLookup = lookup
	t.Cleanup(func() {
		daemonProcessStartIDLookup = previous
	})
}

func ownStartIDLookup(pid int) (string, error) {
	return touchTestOwnStartID, nil
}

func touchTestRuntime(statePath string) *daemonRuntime {
	return &daemonRuntime{config: daemonProcessConfig{StatePath: statePath}}
}

func assertStateFileUntouched(t *testing.T, statePath string, want []byte) {
	t.Helper()

	got, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("os.ReadFile returned error: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("state file was rewritten:\n got: %s\nwant: %s", got, want)
	}
}

func TestTouchActivityFillsBlankStartIDForOwnPID(t *testing.T) {
	stubDaemonStartIDLookup(t, ownStartIDLookup)
	statePath, _ := writeTouchTestState(t, os.Getpid(), "")
	now := time.Now()

	touchTestRuntime(statePath).touchActivity(now)

	state, err := readStateFile(statePath)
	if err != nil {
		t.Fatalf("readStateFile returned error: %v", err)
	}
	if state.DaemonProcessStartID != touchTestOwnStartID {
		t.Fatalf("start ID = %q, want %q", state.DaemonProcessStartID, touchTestOwnStartID)
	}
	if state.LastUsedUnixNano != now.UnixNano() {
		t.Fatalf("LastUsedUnixNano = %d, want %d", state.LastUsedUnixNano, now.UnixNano())
	}
}

func TestTouchActivityLeavesForeignPIDStateUntouched(t *testing.T) {
	stubDaemonStartIDLookup(t, ownStartIDLookup)
	for name, startID := range map[string]string{
		"non-blank start ID": touchTestOwnStartID,
		"blank start ID":     "",
	} {
		t.Run(name, func(t *testing.T) {
			statePath, raw := writeTouchTestState(t, os.Getpid()+1, startID)

			touchTestRuntime(statePath).touchActivity(time.Now())

			assertStateFileUntouched(t, statePath, raw)
		})
	}
}

func TestTouchActivityLeavesConflictingStartIDStateUntouched(t *testing.T) {
	stubDaemonStartIDLookup(t, ownStartIDLookup)
	statePath, raw := writeTouchTestState(t, os.Getpid(), "other-start-id")

	touchTestRuntime(statePath).touchActivity(time.Now())

	assertStateFileUntouched(t, statePath, raw)
}

func TestTouchActivityLeavesStateUntouchedWhenStartIDLookupFails(t *testing.T) {
	stubDaemonStartIDLookup(t, func(int) (string, error) {
		return "", errors.New("lookup failed")
	})
	for name, startID := range map[string]string{
		"non-blank start ID": touchTestOwnStartID,
		"blank start ID":     "",
	} {
		t.Run(name, func(t *testing.T) {
			statePath, raw := writeTouchTestState(t, os.Getpid(), startID)

			touchTestRuntime(statePath).touchActivity(time.Now())

			assertStateFileUntouched(t, statePath, raw)
		})
	}
}

func TestTouchActivityPersistsLastUsedWhenStartIDMatches(t *testing.T) {
	stubDaemonStartIDLookup(t, ownStartIDLookup)
	statePath, _ := writeTouchTestState(t, os.Getpid(), touchTestOwnStartID)
	now := time.Now()

	touchTestRuntime(statePath).touchActivity(now)

	state, err := readStateFile(statePath)
	if err != nil {
		t.Fatalf("readStateFile returned error: %v", err)
	}
	if state.LastUsedUnixNano != now.UnixNano() {
		t.Fatalf("LastUsedUnixNano = %d, want %d", state.LastUsedUnixNano, now.UnixNano())
	}
	if state.DaemonProcessStartID != touchTestOwnStartID {
		t.Fatalf("start ID = %q, want %q", state.DaemonProcessStartID, touchTestOwnStartID)
	}
}

func TestTouchActivityPersistsLastUsedWhenIdentityUnsupported(t *testing.T) {
	stubDaemonStartIDLookup(t, func(int) (string, error) {
		return "", errProcessIdentityUnsupported
	})
	statePath, _ := writeTouchTestState(t, os.Getpid(), "")
	now := time.Now()

	touchTestRuntime(statePath).touchActivity(now)

	state, err := readStateFile(statePath)
	if err != nil {
		t.Fatalf("readStateFile returned error: %v", err)
	}
	if state.LastUsedUnixNano != now.UnixNano() {
		t.Fatalf("LastUsedUnixNano = %d, want %d", state.LastUsedUnixNano, now.UnixNano())
	}
	if state.DaemonProcessStartID != "" {
		t.Fatalf("start ID = %q, want blank on an unsupported platform", state.DaemonProcessStartID)
	}
}
