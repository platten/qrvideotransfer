package qrvt

import (
	"os"
	"path/filepath"
	"testing"
)

// TestReportInsideOutput is a regression test for security review 5, finding F3:
// DecodeOptions.Report (qrvt decode --report) was written with os.WriteFile after the files were
// placed, with no check against the output folder or Overwrite. When the report path is inside the
// output folder and the transfer carries a file of that name (the sender chooses the names), the
// decoded, hash-checked file was replaced by the report and the decode reported success: a file of
// the transfer was silently lost, without --overwrite (SECURITY.md T5 "Existing files are not
// overwritten without --overwrite", T8 "correct files or an error, never quietly wrong files").
// The command line checked --report only before the decode (checkNewFile), when the path did not
// exist yet.
func TestReportInsideOutput(t *testing.T) {
	in, want := payloadDir(t, 7, 3000, 200)
	video, _ := encodeTest(t, EncodeOptions{Inputs: []string{in}})
	out := filepath.Join(t.TempDir(), "out")
	report := filepath.Join(out, "docs", "filea.bin") // a file the transfer carries
	_, _, err := decodeTest(t, DecodeOptions{Recordings: []string{video}, OutputDir: out, Report: report})
	if err != nil {
		t.Logf("decode: %v", err)
		return // refused: the defect is not present
	}
	sameFiles(t, out, want) // failed: docs/filea.bin held the JSON report
}

// TestReportReplacesExisting is a regression test for security review 5, finding F4: --report
// replaced an existing file at its path without --overwrite; only a folder there was refused.
func TestReportReplacesExisting(t *testing.T) {
	in, _ := payloadDir(t, 8, 100)
	video, _ := encodeTest(t, EncodeOptions{Inputs: []string{in}})
	report := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(report, []byte("the user's own notes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := decodeTest(t, DecodeOptions{Recordings: []string{video}, Report: report})
	b, _ := os.ReadFile(report)
	if err == nil && string(b) != "the user's own notes\n" {
		t.Errorf("an existing file at the report path was replaced without Overwrite")
	}
}
