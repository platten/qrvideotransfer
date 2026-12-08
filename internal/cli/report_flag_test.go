package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	qrvt "github.com/platten/qrvideotransfer"
)

// TestReportFlagRules (security review 5, F3 and F4): --report inside -o, or naming an existing
// file without --overwrite, is a usage error before the decode; a new file outside -o, or an
// existing one with --overwrite, is accepted.
func TestReportFlagRules(t *testing.T) {
	f := newFiles(t)
	out := filepath.Join(f.dir, "out")
	if err := os.Mkdir(out, 0o750); err != nil {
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

// TestReportFlagLinksAndNames (review of the CLI fix pull request, M1): --report through a symbolic
// link into -o followed by ".." is a usage error before the decode, as is a base name of ".." or
// "." or a trailing separator; ../reports/x.json beside -o is accepted. The paths are built by
// concatenation, since filepath.Join would clean "link/.." away.
func TestReportFlagLinksAndNames(t *testing.T) {
	f := newFiles(t)
	out := filepath.Join(f.dir, "out")
	for _, d := range []string{filepath.Join(out, "docs", "sub"), filepath.Join(f.dir, "reports"), filepath.Join(f.dir, "work")} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	sep := string(filepath.Separator)
	cases := []struct {
		report string
		ok     bool
	}{
		{f.dir + sep + "reports" + sep + ".." + sep + "x.json", true},
		{f.dir + sep + "x.json" + sep, false},
		{f.dir + sep + "reports" + sep + "..", false},
		{f.dir + sep + "reports" + sep + ".", false},
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(filepath.Join(out, "docs", "sub"), filepath.Join(f.dir, "link")); err != nil {
			t.Fatal(err)
		}
		cases = append(cases, struct {
			report string
			ok     bool
		}{f.dir + sep + "link" + sep + ".." + sep + "a.json", false})
	}
	for _, c := range cases {
		fa := &fakeAPI{}
		_, _, err := run(t, fa, nil, "decode", f.r1, "-o", out, "--report", c.report, "--overwrite")
		switch {
		case c.ok && err != nil:
			t.Errorf("%s: refused: %v", c.report, err)
		case !c.ok && (ExitCode(err) != exitUsage || fa.dec != nil):
			t.Errorf("%s: error %v (exit %d), API called %v; want a usage error before the decode", c.report, err, ExitCode(err), fa.dec != nil)
		}
	}
	// Relative to the working folder.
	t.Chdir(filepath.Join(f.dir, "work"))
	fa := &fakeAPI{}
	if _, _, err := run(t, fa, nil, "decode", f.r1, "-o", ".."+sep+"out", "--report", ".."+sep+"reports"+sep+"x.json"); err != nil {
		t.Errorf("../reports/x.json: refused: %v", err)
	}
}

// TestReportPathExitCode: the root package's ErrReportPath, met when the report is written, is a
// usage error too.
func TestReportPathExitCode(t *testing.T) {
	if code := ExitCode(fmt.Errorf("%w: x", qrvt.ErrReportPath)); code != exitUsage {
		t.Errorf("exit code %d, want %d", code, exitUsage)
	}
}
