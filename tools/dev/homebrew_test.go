package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// caskRepoBlock matches the first homebrew_casks entry's repository owner and name and the entry's
// directory in .goreleaser.yaml's text.
var caskRepoBlock = regexp.MustCompile(`(?m)^homebrew_casks:\n(?:[ #].*\n|\n)*?    repository:\n` +
	`      owner: ([^\s#]+)\n      name: ([^\s#]+)\n(?:      .*\n)*    directory: ([^\s#]+)\n`)

// caskTap reads .goreleaser.yaml's homebrew_casks repository and returns Homebrew's short form of
// it, owner/<name without "homebrew-">, which `brew tap` takes for github.com/owner/homebrew-<name>.
// It refuses a repository whose name lacks the homebrew- prefix, which `brew tap owner/x` cannot
// reach, and a directory other than Casks, where Homebrew looks for casks.
func caskTap(yaml string) (string, error) {
	m := caskRepoBlock.FindStringSubmatch(yaml)
	if m == nil {
		return "", errors.New(".goreleaser.yaml has no homebrew_casks repository (owner, name, directory)")
	}
	owner, name, dir := m[1], m[2], m[3]
	short, ok := strings.CutPrefix(name, "homebrew-")
	if !ok || short == "" {
		return "", fmt.Errorf("the cask repository %s/%s lacks the homebrew- prefix, so brew tap cannot name it", owner, name)
	}
	if dir != "Casks" {
		return "", fmt.Errorf("the cask directory is %s, want Casks", dir)
	}
	return owner + "/" + short, nil
}

// guideTaps checks the install guide's text against the tap: it runs `brew tap <tap>` and installs
// the cask by `brew install --cask qrvt` or `brew install --cask <tap>/qrvt`, and names no other
// tap.
func guideTaps(guide, tap string) error {
	var errs []error
	taps := regexp.MustCompile(`\bbrew tap (\S+)`).FindAllStringSubmatch(guide, -1)
	if len(taps) == 0 {
		errs = append(errs, fmt.Errorf("the install guide has no `brew tap %s`", tap))
	}
	for _, m := range taps {
		if strings.TrimRight(m[1], "`.,") != tap {
			errs = append(errs, fmt.Errorf("the install guide taps %s, .goreleaser.yaml's cask repository is %s", m[1], tap))
		}
	}
	if !strings.Contains(guide, "brew install --cask qrvt") && !strings.Contains(guide, "brew install --cask "+tap+"/qrvt") {
		errs = append(errs, fmt.Errorf("the install guide has no `brew install --cask qrvt` (or %s/qrvt)", tap))
	}
	return errors.Join(errs...)
}

// TestCaskTap: caskTap derives the short form and refuses a name without the homebrew- prefix, a
// directory other than Casks and a missing block; guideTaps refuses a guide that names another tap
// or has no install line.
func TestCaskTap(t *testing.T) {
	yaml := "homebrew_casks:\n  - name: qrvt\n    repository:\n      owner: o\n      name: homebrew-cask\n" +
		"      token: x\n    directory: Casks\n    homepage: h\n"
	tap, err := caskTap(yaml)
	if err != nil || tap != "o/cask" {
		t.Fatalf("caskTap = %q, %v; want o/cask", tap, err)
	}
	for name, c := range map[string]struct{ old, new, want string }{
		"no prefix": {"name: homebrew-cask", "name: tap", "homebrew- prefix"},
		"bare":      {"name: homebrew-cask", "name: homebrew-", "homebrew- prefix"},
		"directory": {"directory: Casks", "directory: Formula", "want Casks"},
		"no block":  {"homebrew_casks:", "brews:", "no homebrew_casks"},
	} {
		if _, err := caskTap(strings.Replace(yaml, c.old, c.new, 1)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error containing %q", name, err, c.want)
		}
	}
	good := "```sh\nbrew tap o/cask\nbrew install --cask qrvt\n```\n"
	if err := guideTaps(good, "o/cask"); err != nil {
		t.Errorf("a matching guide: %v", err)
	}
	if err := guideTaps("brew install --cask o/cask/qrvt after `brew tap o/cask`.", "o/cask"); err != nil {
		t.Errorf("the full name: %v", err)
	}
	for name, c := range map[string]struct{ guide, want string }{
		"other tap":  {strings.Replace(good, "o/cask", "o/tap", 1), "taps o/tap"},
		"no tap":     {"brew install --cask qrvt\n", "no `brew tap"},
		"homebrew":   {"Homebrew tap name\nbrew install --cask qrvt\n", "no `brew tap"},
		"no install": {"brew tap o/cask\n", "no `brew install"},
	} {
		if err := guideTaps(c.guide, "o/cask"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error containing %q", name, err, c.want)
		}
	}
}

// TestGuideNamesCaskTap: docs/guide/install.md's Homebrew commands name the repository that
// .goreleaser.yaml's homebrew_casks entry uploads to.
func TestGuideNamesCaskTap(t *testing.T) {
	root := filepath.Join("..", "..")
	b, err := os.ReadFile(filepath.Join(root, ".goreleaser.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	tap, err := caskTap(strings.ReplaceAll(string(b), "\r\n", "\n"))
	if err != nil {
		t.Fatal(err)
	}
	guide, err := os.ReadFile(filepath.Join(root, "docs", "guide", "install.md"))
	if err != nil {
		t.Fatal(err)
	}
	if err := guideTaps(string(guide), tap); err != nil {
		t.Error(err)
	}
}
