package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// recordingsVar names the folder that holds the real-device harness's manifest, realdevice.json,
// and the recordings it lists (DESIGN.md section 17). It is set only on the owner's machine:
// check-workflows refuses a workflow that names it.
const recordingsVar = "QRVT_RECORDINGS"

// realdeviceCommand returns the environment and `go test` arguments that run the root package's
// TestRealDevice over the manifest in dir: alone, uncached, without a time limit (a 4K
// calibration recording takes most of an hour), with the release build's tags, the long tests on
// and QRVT_REALDEVICE=1, which only this task sets. only, when set, narrows the run to the entries whose subtest name matches it.
func realdeviceCommand(dir, only, tags string) (env, goArgs []string) {
	run := "^TestRealDevice$"
	if only != "" {
		run += "/" + only
	}
	env = []string{"CGO_ENABLED=0", longTestsVar + "=1", "QRVT_REALDEVICE=1", recordingsVar + "=" + dir}
	return env, goTest(tags, "-run", run, "-v", "-count=1", "-timeout=0", ".")
}

// realdevice runs the real-device harness: go run ./tools/dev realdevice [-dir recordings] [-run
// entry]. It runs on the owner's machine only, never in CI.
func realdevice(args []string) error {
	fs := newFlags("realdevice")
	dir := fs.String("dir", "recordings", "folder holding realdevice.json and the recordings it lists (git-ignored; never committed)")
	only := fs.String("run", "", "only the entries whose subtest name matches this (go test -run syntax; spaces become _)")
	_ = fs.Parse(args) // ExitOnError: never returns an error
	if fs.NArg() > 0 {
		return fmt.Errorf("realdevice takes no arguments: %s", strings.Join(fs.Args(), " "))
	}
	if os.Getenv("GITHUB_ACTIONS") == "true" {
		return errors.New("the real-device harness runs on the owner's machine only, never in CI")
	}
	abs, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(abs, "realdevice.json")); err != nil {
		return fmt.Errorf("no manifest: %w (DESIGN.md section 17, the real-device harness)", err)
	}
	tags, err := releaseTags()
	if err != nil {
		return err
	}
	env, goArgs := realdeviceCommand(abs, *only, tags)
	return run(env, "go", goArgs...)
}
