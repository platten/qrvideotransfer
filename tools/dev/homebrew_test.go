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

// quarantineHookBody is the cask's post-install hook, as .goreleaser.yaml's install_steps holds it
// (10 spaces in): on macOS only, xattr -dr removes com.apple.quarantine from the installed qrvt
// binary and nothing else (the owner's decision of 2026-12-11; SECURITY.md section 8). GoReleaser
// puts install_steps into the cask's postflight stanza, which takes only Homebrew's step calls
// (on_macos, run) with literal arguments, not arbitrary Ruby; it renders {{ .StagedPath }} as
// Homebrew's {{staged_path}}. must_succeed: false because xattr -d exits non-zero when the
// attribute is absent, which must not abort the install.
var quarantineHookBody = []string{
	"on_macos do",
	`  run "/usr/bin/xattr", args: ["-dr", "com.apple.quarantine", "{{ .StagedPath }}/qrvt"], must_succeed: false`,
	"end",
}

// rawRuby lists Ruby forms that the postflight stanza does not take: the hook must use Homebrew's
// step calls only.
var rawRuby = []string{"system_command", "OS.mac?", "#{"}

// caskBlock returns the homebrew_casks block of .goreleaser.yaml's text, up to the next top-level
// key, or "".
func caskBlock(yaml string) string {
	_, rest, ok := strings.Cut(yaml, "\nhomebrew_casks:\n")
	if !ok {
		return ""
	}
	if i := regexp.MustCompile(`(?m)^[^\s#]`).FindStringIndex(rest); i != nil {
		rest = rest[:i[0]]
	}
	return rest
}

// caskQuarantineHook checks that the homebrew_casks entry has hooks.post.install_steps, a literal
// block whose lines are exactly quarantineHookBody: guarded by `on_macos do`, one run of
// /usr/bin/xattr with -dr, com.apple.quarantine and the one path {{ .StagedPath }}/qrvt, with
// must_succeed: false, and no raw Ruby.
func caskQuarantineHook(yaml string) error {
	_, rest, ok := strings.Cut(caskBlock(yaml), "\n    hooks:\n      post:\n        install_steps: |\n")
	if !ok {
		return errors.New("the homebrew_casks entry has no hooks.post.install_steps literal block")
	}
	var body []string
	for _, l := range strings.Split(rest, "\n") {
		s, ok := strings.CutPrefix(l, "          ")
		if !ok {
			break
		}
		body = append(body, s)
	}
	var errs []error
	for _, r := range rawRuby {
		if strings.Contains(strings.Join(body, "\n"), r) {
			errs = append(errs, fmt.Errorf("install_steps holds raw Ruby (%s), which Homebrew's postflight stanza does not take", r))
		}
	}
	if len(body) == 0 || body[0] != quarantineHookBody[0] || body[len(body)-1] != "end" {
		errs = append(errs, errors.New("install_steps is not guarded by `on_macos do` ... `end`"))
	}
	if len(body) != len(quarantineHookBody) {
		errs = append(errs, fmt.Errorf("install_steps has %d lines, want %d: one xattr command and nothing else", len(body), len(quarantineHookBody)))
	} else if body[1] != quarantineHookBody[1] {
		errs = append(errs, fmt.Errorf("install_steps runs %q, want %q: /usr/bin/xattr -dr com.apple.quarantine on {{ .StagedPath }}/qrvt only, must_succeed: false", strings.TrimSpace(body[1]), strings.TrimSpace(quarantineHookBody[1])))
	}
	return errors.Join(errs...)
}

// macSigningOptional reports whether a release can be made with macOS signing off: signing-mode
// gives macos=off with no secrets, and .goreleaser.yaml's notarize.macos is enabled only on
// SIGN_MACOS.
func macSigningOptional(yaml string) bool {
	_, macos, err := signingMode(map[string]string{})
	return err == nil && macos == "off" &&
		strings.Contains(yaml, "notarize:\n  macos:\n    - enabled: '{{ isEnvSet \"SIGN_MACOS\" }}'\n")
}

// TestCaskQuarantineHook: caskQuarantineHook accepts the hook and refuses a missing hook, a hook
// outside the entry, a missing guard, another path, a glob, two paths, another attribute, another
// program, an extra command, a missing must_succeed: false and raw Ruby.
func TestCaskQuarantineHook(t *testing.T) {
	good := "x: 1\nhomebrew_casks:\n  - name: qrvt\n    binaries: [qrvt]\n    hooks:\n      post:\n        install_steps: |\n" +
		"          " + strings.Join(quarantineHookBody, "\n          ") + "\n    skip_upload: x\n\nscoops:\n"
	if err := caskQuarantineHook(good); err != nil {
		t.Fatalf("the hook: %v", err)
	}
	for name, c := range map[string]struct{ old, new, want string }{
		"no hook":        {"    hooks:\n", "    hookz:\n", "no hooks.post.install_steps"},
		"outside":        {"homebrew_casks:\n  - name: qrvt\n    binaries: [qrvt]\n", "homebrew_casks:\n  - name: qrvt\n    binaries: [qrvt]\nother:\n", "no hooks.post.install_steps"},
		"no guard":       {"on_macos do", "on_linux do", "`on_macos do`"},
		"other path":     {"{{ .StagedPath }}/qrvt", "{{ .StagedPath }}", "on {{ .StagedPath }}/qrvt only"},
		"glob":           {"{{ .StagedPath }}/qrvt", "{{ .StagedPath }}/*", "on {{ .StagedPath }}/qrvt only"},
		"two paths":      {`"{{ .StagedPath }}/qrvt"]`, `"{{ .StagedPath }}/qrvt", "/usr/local"]`, "on {{ .StagedPath }}/qrvt only"},
		"attribute":      {"com.apple.quarantine", "com.apple.provenance", "on {{ .StagedPath }}/qrvt only"},
		"program":        {`run "/usr/bin/xattr"`, `run "xattr"`, "on {{ .StagedPath }}/qrvt only"},
		"extra line":     {"\n          end", "\n            run \"/bin/rm\"\n          end", "nothing else"},
		"must_succeed":   {", must_succeed: false", "", "must_succeed: false"},
		"system_command": {`run "/usr/bin/xattr"`, `system_command "/usr/bin/xattr"`, "raw Ruby (system_command)"},
		"OS.mac?":        {"on_macos do", "if OS.mac?", "raw Ruby (OS.mac?)"},
		"interpolation":  {"{{ .StagedPath }}/qrvt", "#{staged_path}/qrvt", "raw Ruby (#{)"},
	} {
		bad := strings.Replace(good, c.old, c.new, 1)
		if bad == good {
			t.Fatalf("%s: %q is not in the configuration", name, c.old)
		}
		if err := caskQuarantineHook(bad); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error containing %q", name, err, c.want)
		}
	}
	optional := "notarize:\n  macos:\n    - enabled: '{{ isEnvSet \"SIGN_MACOS\" }}'\n      sign:\n"
	if !macSigningOptional(optional) {
		t.Error("macSigningOptional: notarisation enabled on SIGN_MACOS is optional")
	}
	if macSigningOptional(strings.Replace(optional, `'{{ isEnvSet "SIGN_MACOS" }}'`, "true", 1)) {
		t.Error("macSigningOptional: notarisation always enabled is mandatory")
	}
}

// TestGoreleaserCaskQuarantineHook: while macOS signing can be off, the cask removes the quarantine
// attribute from qrvt on macOS (the owner's decision of 2026-12-11). This is a tripwire: once
// notarisation is made mandatory, the hook must go, and this test fails until it does.
func TestGoreleaserCaskQuarantineHook(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", ".goreleaser.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	yaml := strings.ReplaceAll(string(b), "\r\n", "\n")
	hookErr := caskQuarantineHook(yaml)
	switch optional := macSigningOptional(yaml); {
	case optional && hookErr != nil:
		t.Errorf("macOS signing can be off, so the Homebrew cask must remove the quarantine attribute "+
			"from qrvt (remove the hook once notarisation is made mandatory): %v", hookErr)
	case !optional && strings.Contains(caskBlock(yaml), "com.apple.quarantine"):
		t.Error("macOS signing and notarisation are no longer optional: remove the cask's quarantine hook " +
			"now that notarisation is mandatory (SECURITY.md section 8), and this tripwire with it")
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
