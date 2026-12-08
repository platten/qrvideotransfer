package main

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

// TestFuzzListingFailureShowsStderr: when `go test -list` fails while the fuzz and fuzz-corpus tasks
// list their targets, the error carries the command's own error output and exit status. The nightly
// run of 2026-12-07 failed with only "listing fuzz targets: exit status 1" (DESIGN.md section 19).
// An unknown flag in GOFLAGS makes the listing fail with a known message.
func TestFuzzListingFailureShowsStderr(t *testing.T) {
	t.Chdir("../..") // the tasks read .goreleaser.yaml and list ./... from the module root
	t.Setenv("GOFLAGS", "-qrvtbogus")
	for name, task := range map[string]func() error{
		"fuzz":        func() error { return fuzz([]string{"-time", "1s"}) },
		"fuzz-corpus": func() error { return fuzzCorpus(nil) },
	} {
		t.Run(name, func(t *testing.T) {
			err := task()
			if err == nil {
				t.Fatal("the listing succeeded with an unknown flag in GOFLAGS")
			}
			for _, want := range []string{"listing fuzz targets", "exit status 1", "unknown flag -qrvtbogus"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q lacks %q", err, want)
				}
			}
		})
	}
}

// TestCommandFailure: the error keeps the last stderrTail bytes of the output, shows control
// characters as '?', and is the plain wrapped error without output or for an error that is not an
// exit.
func TestCommandFailure(t *testing.T) {
	ee := &exec.ExitError{Stderr: []byte(strings.Repeat("a", 2*stderrTail) + "\x1b[31mboom\r\n")}
	got := commandFailure("x", ee).Error()
	if !strings.HasSuffix(got, "?[31mboom") || strings.Count(got, "a") > stderrTail || !strings.Contains(got, "x: ") {
		t.Errorf("commandFailure = %q", got)
	}
	if got := commandFailure("x", &exec.ExitError{}).Error(); strings.Contains(got, "error output") {
		t.Errorf("no output gave %q", got)
	}
	if got := commandFailure("x", errors.New("e")).Error(); got != "x: e" {
		t.Errorf("a plain error gave %q", got)
	}
}
