package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The ffmpreg-pins task records the pins of tools/ffmpreg/pins that are downloads (kind file): it
// downloads each into -dir, which must lie outside the repository, and prints its URL, SHA-256
// and size, for a person to compare with what upstream publishes and copy into the pins file. It
// executes nothing, fetches no git source or image, and writes nothing in the repository
// (DESIGN.md section 12, "Rebuild").

// ffmpregPin is one entry of tools/ffmpreg/pins: five fields separated by spaces, then an optional
// note, the rest of the line. A word of the note of the form checksum=<url> names the checksum
// file upstream publishes for a download.
type ffmpregPin struct {
	name, kind, version, url, pin, note string
	checksum                            string
	// archive and gitVersion are a git input's archive=<sha256> and git=<version>: the SHA-256 of
	// fetch-sources.sh's archive of the pinned commit, and the git version that made it.
	archive, gitVersion string
	line                int
}

// pinName is a pins name, which becomes a file name: lower-case letters, digits and hyphens, not
// starting with a hyphen.
var pinName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// parsePins parses a pins file; # starts a comment, and blank lines are skipped.
func parsePins(data []byte) ([]ffmpregPin, error) {
	var pins []ffmpregPin
	for i, l := range lines(data) {
		if j := strings.Index(l, "#"); j >= 0 {
			l = l[:j]
		}
		f := strings.Fields(l)
		if len(f) == 0 {
			continue
		}
		if len(f) < 5 {
			return nil, fmt.Errorf("pins line %d has %d fields, want 5 and an optional note: %q", i+1, len(f), l)
		}
		if !pinName.MatchString(f[0]) {
			return nil, fmt.Errorf("pins line %d: name %q is not lower-case letters, digits and hyphens", i+1, f[0])
		}
		p := ffmpregPin{name: f[0], kind: f[1], version: f[2], url: f[3], pin: f[4], note: strings.Join(f[5:], " "), line: i + 1}
		for _, w := range f[5:] {
			if u, ok := strings.CutPrefix(w, "checksum="); ok {
				p.checksum = strings.TrimRight(u, ";,")
			}
			if a, ok := strings.CutPrefix(w, "archive="); ok {
				p.archive = a
			}
			if g, ok := strings.CutPrefix(w, "git="); ok {
				p.gitVersion = g
			}
		}
		pins = append(pins, p)
	}
	return pins, nil
}

// within reports whether path is dir or lies under it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && (rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))))
}

// realPath returns path made absolute and clean, with the symbolic links of its longest existing
// prefix resolved, so that a path through a link into the repository is seen as inside it.
func realPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	rest := ""
	for p := abs; ; p = filepath.Dir(p) {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(r, rest), nil
		}
		if filepath.Dir(p) == p {
			return abs, nil
		}
		rest = filepath.Join(filepath.Base(p), rest)
	}
}

// fetchPinnedTarballs downloads the download pins of pins into dir with fetchHashed, refusing a
// dir inside root, and prints "<name> <url> sha256=<hex> size=<bytes>" for each to w. delay is the
// retry back-off.
func fetchPinnedTarballs(c *http.Client, pins []ffmpregPin, dir, root string, w io.Writer, delay time.Duration) error {
	return fetchPinnedTarballsOnly(c, pins, nil, dir, root, w, delay)
}

// fetchPinnedTarballsOnly is fetchPinnedTarballs over the downloads named in only (all when it is
// empty). A download whose pin is already recorded is compared with it: "<name> pin=<hex> match" or
// "MISMATCH", which fails the task.
func fetchPinnedTarballsOnly(c *http.Client, pins []ffmpregPin, only []string, dir, root string, w io.Writer, delay time.Duration) error {
	for _, n := range only {
		if !slices.ContainsFunc(pins, func(p ffmpregPin) bool { return p.name == n && p.kind == "file" }) {
			return fmt.Errorf("-only %s: no download of that name in the pins", n)
		}
	}
	if dir == "" {
		return errors.New("-dir is required: a folder outside the repository to download into")
	}
	d, err := realPath(dir)
	if err != nil {
		return err
	}
	r, err := realPath(root)
	if err != nil {
		return err
	}
	if within(d, r) {
		return fmt.Errorf("-dir %s is inside the repository (%s); give a folder outside it", dir, root)
	}
	for _, p := range pins {
		if p.kind != "file" {
			continue
		}
		for _, u := range []string{p.url, p.checksum} {
			if u != "" && !strings.HasPrefix(u, "https://") {
				return fmt.Errorf("pins line %d: %s is not https", p.line, u)
			}
		}
	}
	if err := os.MkdirAll(d, 0o755); err != nil {
		return err
	}
	var mismatched []string
	for _, p := range pins {
		if p.kind != "file" || (len(only) > 0 && !slices.Contains(only, p.name)) {
			continue
		}
		b, sum, err := fetchHashed(c, p.url, delay)
		if err != nil {
			return fmt.Errorf("%s: %w", p.name, err)
		}
		if err := os.WriteFile(filepath.Join(d, p.name+".tar.gz"), b, 0o644); err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "%s %s sha256=%s size=%d\n", p.name, p.url, sum, len(b)); err != nil {
			return err
		}
		if p.pin != unpinnedPin {
			verdict := "match"
			if p.pin != sum {
				verdict = "MISMATCH"
				mismatched = append(mismatched, p.name)
			}
			if _, err := fmt.Fprintf(w, "%s pin=%s %s\n", p.name, p.pin, verdict); err != nil {
				return err
			}
		}
		if p.checksum == "" {
			continue
		}
		up, err := upstreamSHA256(c, p.checksum, path.Base(p.url), delay)
		if err != nil {
			return fmt.Errorf("%s: upstream checksum: %w", p.name, err)
		}
		verdict := "match"
		if up != sum {
			verdict = "MISMATCH"
			mismatched = append(mismatched, p.name)
		}
		if _, err := fmt.Fprintf(w, "%s upstream-sha256=%s %s\n", p.name, up, verdict); err != nil {
			return err
		}
	}
	if len(mismatched) > 0 {
		return fmt.Errorf("the SHA-256 of %s differs from its pin or upstream's published checksum", strings.Join(mismatched, ", "))
	}
	return nil
}

// unpinnedPin is the placeholder of a pin not yet recorded (toBePinned, as tools/dev's checks
// spell it).
const unpinnedPin = toBePinned

// isSHA256 reports whether s is 64 hex digits (either case).
func isSHA256(s string) bool {
	return len(s) == 64 && strings.Trim(strings.ToLower(s), "0123456789abcdef") == ""
}

// upstreamSHA256 fetches a published checksum file with fetchCapped, refusing one over
// maxChecksums, and returns the SHA-256 it lists for the file name: a line "<hex>  <name>" or
// "<hex> *<name>", a BSD line "SHA256 (<name>) = <hex>", or, in a file of one hash naming no file,
// that hash. Lower-cased. A file that lists only other names gives an error.
func upstreamSHA256(c *http.Client, url, name string, delay time.Duration) (string, error) {
	b, err := fetchCapped(c, url, maxChecksums, delay)
	if err != nil {
		return "", err
	}
	var lone []string
	for _, l := range lines(b) {
		f := strings.Fields(l)
		switch {
		case len(f) == 1 && isSHA256(f[0]):
			lone = append(lone, strings.ToLower(f[0]))
		case len(f) == 2 && isSHA256(f[0]) && strings.TrimPrefix(f[1], "*") == name:
			return strings.ToLower(f[0]), nil
		case len(f) == 4 && f[0] == "SHA256" && f[1] == "("+name+")" && f[2] == "=" && isSHA256(f[3]):
			return strings.ToLower(f[3]), nil
		}
	}
	if len(lone) == 1 {
		return lone[0], nil
	}
	return "", fmt.Errorf("%s lists no SHA-256 for %s", url, name)
}

// ffmpregClient is ffmpreg-pins' HTTP client: it follows a redirect only to https, so that a
// first fetch with no upstream checksum (LAME's mirror redirect) cannot be served over plain http.
func ffmpregClient() *http.Client {
	return &http.Client{
		Timeout: 10 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" {
				return fmt.Errorf("redirect to %s refused: https only", req.URL.Redacted())
			}
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			return nil
		},
	}
}

// httpsOnly is the URL check of the real task: a git input is fetched over https only.
func httpsOnly(u string) bool { return strings.HasPrefix(u, "https://") }

// pinGit runs git for fetchPinnedGit: without the user's or the system's configuration (no URL
// rewrites, filters or credential helpers), with hooks off and no prompt, so that nothing from the
// fetched repository is executed.
func pinGit(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "core.hooksPath=" + os.DevNull,
		"-c", "advice.detachedHead=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// fetchPinnedGit fetches each named git input of pins at its pinned commit into dir/<name>, refusing
// a dir inside root and a URL that allow refuses, and prints "<name> <url> commit=<sha> checked"
// for each to w. A git-tag input's tag must still name its pinned commit; a git (branch) input is
// fetched by its commit. The checkout must then be at that commit, unchanged. It runs no command
// from the checkout.
func fetchPinnedGit(pins []ffmpregPin, names []string, dir, root string, w io.Writer, allow func(string) bool) error {
	if len(names) == 0 {
		return errors.New("-git names no input")
	}
	if dir == "" {
		return errors.New("-dir is required: a folder outside the repository to download into")
	}
	d, err := realPath(dir)
	if err != nil {
		return err
	}
	r, err := realPath(root)
	if err != nil {
		return err
	}
	if within(d, r) {
		return fmt.Errorf("-dir %s is inside the repository (%s); give a folder outside it", dir, root)
	}
	var todo []ffmpregPin
	for _, n := range names {
		i := slices.IndexFunc(pins, func(p ffmpregPin) bool { return p.name == n })
		switch {
		case i < 0:
			return fmt.Errorf("-git %s: no input of that name in the pins", n)
		case pins[i].kind != "git" && pins[i].kind != "git-tag":
			return fmt.Errorf("-git %s: %s is not a git input", n, pins[i].kind)
		case !allow(pins[i].url):
			return fmt.Errorf("-git %s: %s is not https", n, pins[i].url)
		}
		if _, err := os.Lstat(filepath.Join(d, n)); err == nil {
			return fmt.Errorf("-git %s: %s exists; give an empty -dir", n, filepath.Join(d, n))
		}
		todo = append(todo, pins[i])
	}
	for _, p := range todo {
		part := filepath.Join(d, p.name+".part")
		if err := os.RemoveAll(part); err != nil {
			return err
		}
		if err := os.MkdirAll(part, 0o755); err != nil {
			return err
		}
		if _, err := pinGit(part, "init", "-q"); err != nil {
			return err
		}
		if p.kind == "git-tag" {
			ref := "refs/tags/" + p.version
			if _, err := pinGit(part, "fetch", "-q", "--depth=1", "--no-tags", p.url, "+"+ref+":"+ref); err != nil {
				return fmt.Errorf("%s: %w", p.name, err)
			}
			got, err := pinGit(part, "rev-parse", ref+"^{commit}")
			if err != nil {
				return fmt.Errorf("%s: %w", p.name, err)
			}
			if got != p.pin {
				return fmt.Errorf("%s: tag %s of %s names %s, pinned %s", p.name, p.version, p.url, got, p.pin)
			}
		} else if _, err := pinGit(part, "fetch", "-q", "--depth=1", "--no-tags", p.url, p.pin); err != nil {
			return fmt.Errorf("%s: %w", p.name, err)
		}
		if _, err := pinGit(part, "checkout", "-q", "--detach", p.pin); err != nil {
			return fmt.Errorf("%s: %w", p.name, err)
		}
		head, err := pinGit(part, "rev-parse", "HEAD")
		if err != nil {
			return fmt.Errorf("%s: %w", p.name, err)
		}
		status, err := pinGit(part, "status", "--porcelain", "--ignored", "--untracked-files=all")
		if err != nil {
			return fmt.Errorf("%s: %w", p.name, err)
		}
		if head != p.pin || status != "" {
			return fmt.Errorf("%s: the checkout is at %s (pinned %s), changes %q", p.name, head, p.pin, status)
		}
		if err := os.Rename(part, filepath.Join(d, p.name)); err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "%s %s commit=%s checked\n", p.name, p.url, head); err != nil {
			return err
		}
	}
	return nil
}

// checkSourceBundle requires dist to hold exactly one ffmpeg source bundle,
// qrvt_<version>_ffmpreg-source.tar.gz, whose ffmpreg/pins equals pinsPath: the release carries the
// sources of the pins at its tag (review finding 10; release prerequisite, SECURITY.md section 8).
func checkSourceBundle(dist, pinsPath string) error {
	found, err := filepath.Glob(filepath.Join(dist, "qrvt_*_ffmpreg-source.tar.gz"))
	if err != nil {
		return err
	}
	if len(found) != 1 {
		return fmt.Errorf("%s holds %d ffmpeg source bundles (qrvt_<version>_ffmpreg-source.tar.gz), want one", dist, len(found))
	}
	want, err := os.ReadFile(pinsPath)
	if err != nil {
		return err
	}
	f, err := os.Open(found[0])
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("%s: %w", found[0], err)
	}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("%s has no ffmpreg/pins", found[0])
		}
		if err != nil {
			return fmt.Errorf("%s: %w", found[0], err)
		}
		if path.Clean(strings.TrimPrefix(h.Name, "./")) != "ffmpreg/pins" {
			continue
		}
		got, err := io.ReadAll(io.LimitReader(tr, 1<<20))
		if err != nil {
			return err
		}
		if !bytes.Equal(got, want) {
			return fmt.Errorf("%s's ffmpreg/pins differs from %s: the bundle is not the sources of this tag's pins", found[0], pinsPath)
		}
		return nil
	}
}

// moduleRoot returns the directory of the main module's go.mod.
func moduleRoot() (string, error) {
	out, err := output("go", "env", "GOMOD")
	if err != nil {
		return "", fmt.Errorf("go env GOMOD: %w: %s", err, out)
	}
	mod := strings.TrimSpace(out)
	if mod == "" || mod == os.DevNull {
		return "", errors.New("not inside the module: run from the repository")
	}
	return filepath.Dir(mod), nil
}

// ffmpregPinsTask is the ffmpreg-pins task.
func ffmpregPinsTask(args []string) error {
	fs := newFlags("ffmpreg-pins")
	dir := fs.String("dir", "", "folder outside the repository to download into (required)")
	gitInputs := fs.String("git", "", "comma-separated git inputs to fetch at their pinned commits into -dir/<name>, instead of the downloads")
	only := fs.String("only", "", "comma-separated downloads to fetch (default every download)")
	_ = fs.Parse(args) // ExitOnError: never returns an error
	root, err := moduleRoot()
	if err != nil {
		return err
	}
	b, err := os.ReadFile(filepath.Join(root, "tools", "ffmpreg", "pins"))
	if err != nil {
		return err
	}
	pins, err := parsePins(b)
	if err != nil {
		return err
	}
	if *gitInputs != "" {
		return fetchPinnedGit(pins, strings.Split(*gitInputs, ","), *dir, root, os.Stdout, httpsOnly)
	}
	var names []string
	if *only != "" {
		names = strings.Split(*only, ",")
	}
	return fetchPinnedTarballsOnly(ffmpregClient(), pins, names, *dir, root, os.Stdout, 5*time.Second)
}
