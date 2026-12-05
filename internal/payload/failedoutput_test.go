package payload

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestFailedExtractionLeavesNoOutputFolder (M7 review, finding RA F3): SECURITY.md section 9.1 says a
// whole decode "that fails leaves no output folder at all". The extractor created the output folder
// (MkdirAll) before it had written or checked any file, and nothing removed it when extraction then
// failed. A crafted transfer whose stream hash and signature are fine but whose archive is refused
// during extraction (here a file whose SHA-256 differs from the manifest) left the folder behind. The
// fuzz target's check cannot see it, since a fuzzer cannot produce a stream that passes the
// descriptor's hash; a crafted recording can.
func TestFailedExtractionLeavesNoOutputFolder(t *testing.T) {
	good := fileHdr("f.txt", "the real contents")
	m := manifestFor(good)
	bad := fileHdr("f.txt", "other contents!!!") // same length, other bytes
	stream := rawStream(archive(t, marshal(m), bad))
	parent := t.TempDir()
	for _, out := range []string{filepath.Join(parent, "out"), filepath.Join(parent, "new", "deeper", "out")} {
		_, err := unpack(stream, UnpackOptions{OutputDir: out})
		var ua *UnsafeArchiveError
		if !errors.As(err, &ua) {
			t.Fatalf("want an UnsafeArchiveError, got %v", err)
		}
		if _, err := os.Lstat(out); err == nil {
			es, _ := os.ReadDir(out)
			t.Fatalf("extraction failed (%v) but left the output folder %s, holding %d entries", ua, out, len(es))
		}
	}
	// The folders it created are gone, its parents included; one that existed before stays.
	expectEmpty(t, parent)
	_, err := unpack(stream, UnpackOptions{OutputDir: parent})
	if err == nil {
		t.Fatal("want an error")
	}
	expectEmpty(t, parent)
}
