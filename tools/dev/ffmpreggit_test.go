package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitIn runs git in dir for a test, with a fixed identity and no user or system configuration.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid", "GIT_COMMITTER_NAME=t",
		"GIT_COMMITTER_EMAIL=t@example.invalid", "GIT_AUTHOR_DATE=2026-01-01T00:00:00Z",
		"GIT_COMMITTER_DATE=2026-01-01T00:00:00Z")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// localRepo makes a bare repository holding two commits, the first tagged v0 (annotated) and the
// second v1 (lightweight), on branch main, and returns its path and the two commits.
func localRepo(t *testing.T) (bare, c0, c1 string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	work, bare := t.TempDir(), filepath.Join(t.TempDir(), "src.git")
	gitIn(t, work, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(work, "autogen.sh"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, work, "add", ".")
	gitIn(t, work, "commit", "-q", "-m", "zero")
	gitIn(t, work, "tag", "-a", "-m", "v0", "v0")
	c0 = gitIn(t, work, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(work, "README"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, work, "add", ".")
	gitIn(t, work, "commit", "-q", "-m", "one")
	gitIn(t, work, "tag", "v1")
	c1 = gitIn(t, work, "rev-parse", "HEAD")
	gitIn(t, work, "clone", "-q", "--bare", work, bare)
	return bare, c0, c1
}

// TestFfmpregPinsGit: ffmpreg-pins -git <names> fetches each named git input at its pinned commit
// into -dir/<name>, checks it (a tag must still name its pinned commit; a branch input is fetched by
// its commit), prints "<name> <url> commit=<sha> checked", and executes nothing from the checkout.
// It refuses a name that is not a git input, an existing -dir/<name>, a -dir inside the module
// root, and, outside tests, any URL but https.
func TestFfmpregPinsGit(t *testing.T) {
	bare, c0, c1 := localRepo(t)
	url := "file://" + filepath.ToSlash(bare)
	local := func(string) bool { return true } // tests allow file:// URLs
	pins, err := parsePins([]byte("a git-tag v0 " + url + " " + c0 + " tag v0, peeled commit\n" +
		"b git main " + url + " " + c0 + " a branch's older commit\n" +
		"c git-tag v1 " + url + " " + c0 + " a tag that moved\n" +
		"t file 1 https://example.invalid/t.tar.gz " + unpinned + " first fetch, no upstream checksum\n"))
	if err != nil {
		t.Fatal(err)
	}
	root, dir := t.TempDir(), t.TempDir()
	var out strings.Builder
	if err := fetchPinnedGit(pins, []string{"a", "b"}, dir, root, &out, local); err != nil {
		t.Fatal(err)
	}
	want := "a " + url + " commit=" + c0 + " checked\nb " + url + " commit=" + c0 + " checked\n"
	if out.String() != want {
		t.Errorf("printed:\n%s\nwant:\n%s", out.String(), want)
	}
	for _, n := range []string{"a", "b"} {
		if got := gitIn(t, filepath.Join(dir, n), "rev-parse", "HEAD"); got != c0 {
			t.Errorf("%s is at %s, want %s", n, got, c0)
		}
		if _, err := os.Stat(filepath.Join(dir, n, "autogen.sh")); err != nil {
			t.Errorf("%s: the checkout lacks autogen.sh: %v", n, err)
		}
		if _, err := os.Stat(filepath.Join(dir, n, "README")); err == nil {
			t.Errorf("%s: the checkout holds the later commit's README", n)
		}
	}
	_ = c1
	for name, c := range map[string]struct {
		names []string
		dir   string
		allow func(string) bool
		want  string
	}{
		"moved tag":   {[]string{"c"}, t.TempDir(), local, "names"},
		"not git":     {[]string{"t"}, t.TempDir(), local, "not a git input"},
		"unknown":     {[]string{"zz"}, t.TempDir(), local, "no input"},
		"exists":      {[]string{"a"}, dir, local, "exists"},
		"inside root": {[]string{"a"}, filepath.Join(root, "x"), local, "inside the repository"},
		"not https":   {[]string{"a"}, t.TempDir(), httpsOnly, "https"},
		"none":        {nil, t.TempDir(), local, "-git"},
	} {
		err := fetchPinnedGit(pins, c.names, c.dir, root, &strings.Builder{}, c.allow)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error containing %q", name, err, c.want)
		}
	}
	if es, _ := os.ReadDir(root); len(es) != 0 {
		t.Errorf("the module root gained %d entries", len(es))
	}
}
