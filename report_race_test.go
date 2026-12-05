package qrvt

import (
	"errors"
	"os"
	"path/filepath"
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
