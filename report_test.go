package qrvt

import (
	"encoding/json"
	"errors"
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

// TestReportRefusedBeforeDecode: a report path inside the output folder, or an existing file
// without Overwrite, is refused with ErrReportPath before anything is written.
func TestReportRefusedBeforeDecode(t *testing.T) {
	in, _ := payloadDir(t, 9, 100)
	video, _ := encodeTest(t, EncodeOptions{Inputs: []string{in}})
	dir := t.TempDir()
	existing := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(existing, []byte("notes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		report    string
		overwrite bool
	}{
		{filepath.Join(dir, "out", "report.json"), false},
		{filepath.Join(dir, "out", "report.json"), true},
		{existing, false},
		{dir, true},
	} {
		out := filepath.Join(dir, "out")
		_, _, err := decodeTest(t, DecodeOptions{Recordings: []string{video}, OutputDir: out, Report: c.report, Overwrite: c.overwrite})
		if !errors.Is(err, ErrReportPath) {
			t.Errorf("report %s, overwrite %v: %v, want ErrReportPath", c.report, c.overwrite, err)
		}
		if _, err := os.Stat(out); err == nil {
			t.Errorf("report %s, overwrite %v: the output folder was made before the refusal", c.report, c.overwrite)
		}
	}
}

// TestReportOverwrite: with Overwrite, an existing file outside the output folder is replaced by
// the report.
func TestReportOverwrite(t *testing.T) {
	in, _ := payloadDir(t, 10, 100)
	video, _ := encodeTest(t, EncodeOptions{Inputs: []string{in}})
	report := filepath.Join(t.TempDir(), "report.json")
	if err := os.WriteFile(report, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := decodeTest(t, DecodeOptions{Recordings: []string{video}, Report: report, Overwrite: true}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(report)
	var rep DecodeReport
	if err != nil || json.Unmarshal(b, &rep) != nil || rep.Files == 0 {
		t.Errorf("report %q (%v), want the JSON report", b, err)
	}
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
