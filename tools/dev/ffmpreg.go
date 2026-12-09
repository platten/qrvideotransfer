package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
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
	line                                int
}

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
		p := ffmpregPin{name: f[0], kind: f[1], version: f[2], url: f[3], pin: f[4], note: strings.Join(f[5:], " "), line: i + 1}
		for _, w := range f[5:] {
			if u, ok := strings.CutPrefix(w, "checksum="); ok {
				p.checksum = strings.TrimRight(u, ";,")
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
		if p.kind != "file" {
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
		if p.checksum == "" {
			continue
		}
		up, err := upstreamSHA256(c, p.checksum, delay)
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
		return fmt.Errorf("the SHA-256 of %s differs from upstream's published checksum", strings.Join(mismatched, ", "))
	}
	return nil
}

// checksumFileLimit caps a published checksum file: one line, or a few.
const checksumFileLimit = 64 << 10

// upstreamSHA256 fetches a published checksum file with fetchCapped and returns its first SHA-256:
// the first word that is 64 hex digits, lower-cased.
func upstreamSHA256(c *http.Client, url string, delay time.Duration) (string, error) {
	b, _, err := fetchCapped(c, url, delay, checksumFileLimit)
	if err != nil {
		return "", err
	}
	for _, f := range strings.Fields(string(b)) {
		f = strings.ToLower(strings.TrimPrefix(f, "*"))
		if len(f) == 64 && strings.Trim(f, "0123456789abcdef") == "" {
			return f, nil
		}
	}
	return "", fmt.Errorf("%s holds no SHA-256", url)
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

// ffmpregPins is the ffmpreg-pins task.
func ffmpregPins(args []string) error {
	fs := newFlags("ffmpreg-pins")
	dir := fs.String("dir", "", "folder outside the repository to download into (required)")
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
	return fetchPinnedTarballs(&http.Client{Timeout: 10 * time.Minute}, pins, *dir, root, os.Stdout, 5*time.Second)
}
