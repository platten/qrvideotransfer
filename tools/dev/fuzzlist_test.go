package main

import (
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
