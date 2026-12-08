package payload

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestWithinFolderLinkThenDotDot (review of the CLI fix pull request, M1): a symbolic link followed
// by ".." is resolved as the kernel resolves it, the link first and then its target's parent, not
// cleaned away as written. The paths are built by concatenation, since filepath.Join would clean
// "link/.." away before the check sees it.
func TestWithinFolderLinkThenDotDot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need a privilege on Windows")
	}
	root := t.TempDir()
	out := filepath.Join(root, "out")
	for _, d := range []string{filepath.Join(out, "docs", "sub"), filepath.Join(root, "other", "deep"), filepath.Join(root, "reports")} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	// A link into the output folder, then "..": the parent of out/docs/sub is out/docs.
	if err := os.Symlink(filepath.Join(out, "docs", "sub"), filepath.Join(root, "in")); err != nil {
		t.Fatal(err)
	}
	// A link outside the output folder, then "../.." back into it: other/deep/../../out is out.
	if err := os.Symlink(filepath.Join(root, "other", "deep"), filepath.Join(root, "away")); err != nil {
		t.Fatal(err)
	}
	sep := string(filepath.Separator)
	for _, c := range []struct {
		path string
		want bool
	}{
		{root + sep + "in" + sep + ".." + sep + "filea.bin", true},
		{root + sep + "in" + sep + ".." + sep + ".." + sep + "a.json", true},
		{root + sep + "away" + sep + ".." + sep + ".." + sep + "out" + sep + "a.json", true},
		{root + sep + "away" + sep + ".." + sep + "a.json", false},                         // other/a.json
		{out + sep + ".." + sep + "reports" + sep + "x.json", false},                       // no link: reports/x.json
		{root + sep + "in" + sep + ".." + sep + ".." + sep + ".." + sep + "a.json", false}, // root/a.json
	} {
		if got := WithinFolder(c.path, out); got != c.want {
			t.Errorf("WithinFolder(%s, out) = %v, want %v", c.path, got, c.want)
		}
	}
	// A folder that does not exist after the link, then "..": the existing part, the link, is
	// resolved first and the missing tail is applied to its target, so ".." cannot step back into
	// the output folder unseen. Each lands in it (out/docs, out itself, and through the link that
	// points away, out again) and is refused; the folder is also reported missing, as the kernel
	// cannot traverse it anyway.
	for _, p := range []string{
		root + sep + "in" + sep + "missing" + sep + ".." + sep + ".." + sep + "x.json",
		root + sep + "in" + sep + "missing" + sep + ".." + sep + ".." + sep + ".." + sep + "x.json",
		root + sep + "in" + sep + "missing" + sep + "more" + sep + ".." + sep + ".." + sep + ".." + sep + ".." + sep + "x.json",
		root + sep + "away" + sep + "missing" + sep + ".." + sep + ".." + sep + ".." + sep + "out" + sep + "x.json",
	} {
		resolved, exists, err := ResolveBeside(p, out)
		if !errors.Is(err, ErrInsideFolder) || exists {
			t.Errorf("ResolveBeside(%s, out) = %s, folder exists %v, %v; want ErrInsideFolder and a missing folder", p, resolved, exists, err)
		}
	}
	// A missing tail whose ".." lands outside the output folder resolves outside it, with the folder
	// reported missing, which the callers refuse (the command line and root Decode, N1).
	// The helper returns paths with their links resolved, and the temporary folder may itself lie
	// under one (on macOS /var is a link to /private/var), so the expectation is resolved too.
	p := root + sep + "in" + sep + "missing" + sep + ".." + sep + ".." + sep + ".." + sep + ".." + sep + "x.json"
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(realRoot, "x.json")
	if resolved, exists, err := ResolveBeside(p, out); err != nil || exists || resolved != want {
		t.Errorf("ResolveBeside(%s, out) = %s, folder exists %v, %v; want %s, a missing folder and no error",
			p, resolved, exists, err, want)
	}
	// Relative to the working folder: ../reports/x.json from a folder beside out is outside it.
	work := filepath.Join(root, "work")
	if err := os.Mkdir(work, 0o750); err != nil {
		t.Fatal(err)
	}
	t.Chdir(work)
	if WithinFolder(".."+sep+"reports"+sep+"x.json", ".."+sep+"out") {
		t.Errorf("../reports/x.json is reported inside ../out")
	}
	if !WithinFolder(".."+sep+"in"+sep+".."+sep+"a.json", ".."+sep+"out") {
		t.Errorf("../in/../a.json, through a link into ../out/docs/sub, is not reported inside ../out")
	}
}
