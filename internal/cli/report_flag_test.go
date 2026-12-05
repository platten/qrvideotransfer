package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	qrvt "github.com/platten/qrvideotransfer"
)

// TestReportFlagRules (security review 5, F3 and F4): --report inside -o, or naming an existing
// file without --overwrite, is a usage error before the decode; a new file outside -o, or an
// existing one with --overwrite, is accepted.
func TestReportFlagRules(t *testing.T) {
	f := newFiles(t)
	out := filepath.Join(f.dir, "out")
	if err := os.Mkdir(out, 0o755); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(f.dir, "notes.txt")
	if err := os.WriteFile(existing, []byte("notes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		report string
		extra  []string
		ok     bool
	}{
		{filepath.Join(f.dir, "report.json"), nil, true},
		{filepath.Join(out, "report.json"), nil, false},
		{filepath.Join(out, "report.json"), []string{"--overwrite"}, false},
		{existing, nil, false},
		{existing, []string{"--overwrite"}, true},
	} {
		t.Run(fmt.Sprint(filepath.Base(filepath.Dir(c.report)), "/", filepath.Base(c.report), c.extra), func(t *testing.T) {
			fa := &fakeAPI{}
			args := append([]string{"decode", f.r1, "-o", out, "--report", c.report}, c.extra...)
			_, _, err := run(t, fa, nil, args...)
			switch {
			case c.ok && err != nil:
				t.Errorf("refused: %v", err)
			case !c.ok && (ExitCode(err) != exitUsage || fa.dec != nil):
				t.Errorf("error %v (exit %d), API called %v; want a usage error before the decode", err, ExitCode(err), fa.dec != nil)
			}
		})
	}
}

// TestReportPathExitCode: the root package's ErrReportPath, met when the report is written, is a
// usage error too.
func TestReportPathExitCode(t *testing.T) {
	if code := ExitCode(fmt.Errorf("%w: x", qrvt.ErrReportPath)); code != exitUsage {
		t.Errorf("exit code %d, want %d", code, exitUsage)
	}
}
