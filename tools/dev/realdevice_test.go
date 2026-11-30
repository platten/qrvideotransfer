package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestRealdeviceCommand: the realdevice task runs the root package's TestRealDevice alone,
// uncached, without a time limit, with the release tags, the long tests on and the recordings
// folder as given; -run narrows it to the matching entries.
func TestRealdeviceCommand(t *testing.T) {
	env, args := realdeviceCommand("/rec", "", "noasm,nounsafe")
	if !slices.Equal(env, []string{"CGO_ENABLED=0", longTestsVar + "=1", "QRVT_REALDEVICE=1", recordingsVar + "=/rec"}) {
		t.Errorf("env %v", env)
	}
	want := []string{"test", "-tags=noasm,nounsafe", "-run", "^TestRealDevice$", "-v", "-count=1", "-timeout=0", "."}
	if !slices.Equal(args, want) {
		t.Errorf("args %v, want %v", args, want)
	}
	if _, args := realdeviceCommand("/rec", "Phone_A", ""); !slices.Equal(args[:3], []string{"test", "-run", "^TestRealDevice$/Phone_A"}) {
		t.Errorf("args %v", args)
	}
}

// TestRealdeviceRefuses: the task refuses to run in GitHub Actions, without a manifest, and with
// an argument it does not take.
func TestRealdeviceRefuses(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")
	if err := realdevice([]string{"-dir", t.TempDir()}); err == nil || !strings.Contains(err.Error(), "never in CI") {
		t.Errorf("in CI: %v", err)
	}
	t.Setenv("GITHUB_ACTIONS", "")
	dir := t.TempDir()
	if err := realdevice([]string{"-dir", dir}); err == nil || !strings.Contains(err.Error(), "realdevice.json") {
		t.Errorf("no manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "realdevice.json"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := realdevice([]string{"-dir", dir, "extra"}); err == nil || !strings.Contains(err.Error(), "extra") {
		t.Errorf("an extra argument: %v", err)
	}
}
