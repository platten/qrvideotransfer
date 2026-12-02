package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestTestVideosRuns: the testvideos task regenerates the committed synthetic clips and their
// manifest through the root package's TestTestVideosRegenerate, with the release build's tags;
// with -o it writes every clip, committed or generated at test time, to that folder as an
// absolute path, and checks them against the manifest instead of rewriting it.
func TestTestVideosRuns(t *testing.T) {
	head := "test -tags=noasm,nounsafe -count=1 -timeout=60m -run ^TestTestVideosRegenerate$ . -args "
	if s := strings.Join(testVideosRuns("noasm,nounsafe", ""), " "); s != head+"-update-testvideos" {
		t.Errorf("testVideosRuns = %q", s)
	}
	abs := filepath.Join(t.TempDir(), "clips")
	if s := strings.Join(testVideosRuns("", abs), " "); s != strings.Replace(head, "-tags=noasm,nounsafe ", "", 1)+"-testvideos-out "+abs {
		t.Errorf("testVideosRuns with -o = %q", s)
	}
	if tasks["testvideos"] == nil {
		t.Error("no testvideos task")
	}
}
