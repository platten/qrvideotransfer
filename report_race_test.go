package qrvt

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestReportCreateExclusive (review of the CLI fix pull request, L2): without Overwrite the report
// is created exclusively, so a file that appears at its path after the check, before the create,
// is neither truncated nor written through: the write fails with ErrReportPath and the file is
// untouched. The re-check refuses every file that is already there, so only a file appearing in
// between (testBeforeReportCreate) reaches the create.
func TestReportCreateExclusive(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	report := filepath.Join(dir, "report.json")
	testBeforeReportCreate = func(path string) {
		if err := os.WriteFile(path, []byte("appeared\n"), 0o600); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { testBeforeReportCreate = nil })
	err := writeReport(report, out, false, []byte("{}\n"))
	if !errors.Is(err, ErrReportPath) {
		t.Errorf("write: %v, want ErrReportPath", err)
	}
	if b, err := os.ReadFile(report); err != nil || string(b) != "appeared\n" {
		t.Errorf("the file that appeared holds %q (%v), want it untouched", b, err)
	}
}

// TestReportMissingFolder (re-review of the CLI fix pull request, N1): a report path whose folder
// does not exist is refused before any decoding, with ErrReportPath saying so, as the command line
// refuses it; "missing/../r.json" is not cleaned to "r.json" and written there.
func TestReportMissingFolder(t *testing.T) {
	in, _ := payloadDir(t, 14, 100)
	vid, _ := encodeTest(t, EncodeOptions{Inputs: []string{in}})
	dir := t.TempDir()
	sep := string(filepath.Separator)
	for _, report := range []string{dir + sep + "missing" + sep + "r.json", dir + sep + "missing" + sep + ".." + sep + "r.json"} {
		out := filepath.Join(t.TempDir(), "out")
		_, _, err := decodeTest(t, DecodeOptions{Recordings: []string{vid}, OutputDir: out, Report: report})
		if !errors.Is(err, ErrReportPath) || !strings.Contains(err.Error(), "does not exist") {
			t.Errorf("report %s: %v, want ErrReportPath saying the folder does not exist", report, err)
		}
		if _, err := os.Stat(out); err == nil {
			t.Errorf("report %s: the output folder was made before the refusal", report)
		}
		if err := writeReport(report, out, false, []byte("{}\n")); !errors.Is(err, ErrReportPath) {
			t.Errorf("report %s: write: %v, want ErrReportPath", report, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "r.json")); err == nil {
		t.Errorf("missing/../r.json was written as r.json")
	}
}

// TestReportWrittenWhereChecked (re-review of the CLI fix pull request): with Overwrite, the report
// is renamed to the path that was checked, not to the path as written. A link in the path is
// repointed between the check and the write; the report still goes where the link pointed when
// checked.
func TestReportWrittenWhereChecked(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need a privilege on Windows")
	}
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	for _, d := range []string{a, b} {
		if err := os.Mkdir(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(a, link); err != nil {
		t.Fatal(err)
	}
	testBeforeReportCreate = func(string) {
		if err := errors.Join(os.Remove(link), os.Symlink(b, link)); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { testBeforeReportCreate = nil })
	if err := writeReport(filepath.Join(link, "r.json"), filepath.Join(dir, "out"), true, []byte("{}\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(a, "r.json")); err != nil {
		t.Errorf("the report is not where the link pointed when checked: %v", err)
	}
	if _, err := os.Stat(filepath.Join(b, "r.json")); err == nil {
		t.Errorf("the report went through the repointed link")
	}
}
