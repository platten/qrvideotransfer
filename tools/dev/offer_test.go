package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// issuesURL is where the written offer says to ask for the source: the repository's issue tracker.
const issuesURL = "https://github.com/platten/qrvideotransfer/issues"

// offerTagForm is how the written offer names a release's tag, in words, with no angle brackets.
const offerTagForm = "(the letter v followed by the version, for example v1.2.3)"

// offerToolchain is the offer's sentence on the toolchain's runtime libraries in the module (the
// owner's answer of 2026-12-10: the offer's scope narrowed to the pinned sources).
const offerToolchain = "The toolchain's runtime libraries in the module (wasi-libc, libc++ and compiler-rt) come from " +
	"wasi-sdk 33, whose project publishes their source at its wasi-sdk-33 tag."

// offerBundle is the offer's sentence on the hosted bundle, which says what the bundle holds: not
// the toolchain's source (the designer's wording).
const offerBundle = "The source of ffmpeg and of the pinned libraries, with the build scripts and the pins, is also " +
	"published once for each engine version, as " + engineSourceURL + "."

var (
	offerFfmpeg = regexp.MustCompile(`\bffmpeg (n\d+(?:\.\d+)*)`)
	offerPath   = regexp.MustCompile(`\btools/ffmpreg(?:/[A-Za-z0-9_-]+(?:\.[A-Za-z0-9]+)?)?`)
	offerScript = regexp.MustCompile(`\b[a-z-]+\.sh\b`)
	offerURL    = regexp.MustCompile(`https?://[^\s,;)]*[^\s,;).]`)
)

// offerRefs checks the references of a written offer against the repository at root and its pins:
// the ffmpeg version it names is the ffmpeg pin's; each tools/ffmpreg path and each script it names
// exists there; it names the tag form v<version>, at least three years, and the repository's issue
// tracker as its only URL; and it holds no e-mail address (no "@") and no "{{", since the release
// footer is a Go template.
func offerRefs(offer string, ps []ffmpregPin, root string) error {
	text := normalSpace(offer)
	var errs []error
	fail := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	i := slices.IndexFunc(ps, func(p ffmpregPin) bool { return p.name == "ffmpeg" })
	versions := offerFfmpeg.FindAllStringSubmatch(text, -1)
	switch {
	case i < 0:
		fail("the pins have no ffmpeg entry")
	case len(versions) == 0:
		fail("the offer names no ffmpeg version (ffmpeg n<version>)")
	}
	for _, v := range versions {
		if i >= 0 && v[1] != ps[i].version {
			fail("the offer names ffmpeg %s, the ffmpeg pin is %s", v[1], ps[i].version)
		}
	}
	paths := offerPath.FindAllString(text, -1)
	if !slices.Contains(paths, "tools/ffmpreg/pins") {
		fail("the offer does not name tools/ffmpreg/pins")
	}
	for _, p := range paths {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(p))); err != nil {
			fail("the offer names %s: %v", p, err)
		}
	}
	scripts := offerScript.FindAllString(text, -1)
	for _, s := range []string{"fetch-sources.sh", "build.sh"} {
		if !slices.Contains(scripts, s) {
			fail("the offer does not name %s", s)
		}
	}
	for _, s := range scripts {
		if _, err := os.Stat(filepath.Join(root, "tools", "ffmpreg", s)); err != nil {
			fail("the offer names %s, not in tools/ffmpreg: %v", s, err)
		}
	}
	if !strings.Contains(text, offerTagForm) {
		fail("the offer does not name the release's tag form %q", offerTagForm)
	}
	// GitHub's markdown would take <word> for an HTML tag and drop it from the release notes.
	if strings.ContainsAny(text, "<>") {
		fail("the offer holds < or >, which the release notes' markdown could drop as HTML")
	}
	if !strings.Contains(text, "three years") {
		fail("the offer does not say three years")
	}
	// Exactly two URLs: the issue tracker, and the hosted engine source bundle.
	urls := offerURL.FindAllString(text, -1)
	for _, want := range []string{issuesURL, engineSourceURL} {
		if !slices.Contains(urls, want) {
			fail("the offer does not name %s", want)
		}
	}
	for _, u := range urls {
		if u != issuesURL && u != engineSourceURL {
			fail("the offer names %s; its only URLs are %s and %s", u, issuesURL, engineSourceURL)
		}
	}
	// The toolchain's runtime libraries are named, with where their source is published, and the
	// hosted bundle is said to hold what it holds (review addendum A2).
	for _, s := range []string{offerToolchain, offerBundle} {
		if !strings.Contains(text, s) {
			fail("the offer does not say %q", s)
		}
	}
	if strings.Contains(text, "@") {
		fail("the offer holds an @: no e-mail address")
	}
	// GoReleaser runs the release footer as a Go template.
	if strings.Contains(text, "{{") {
		fail("the offer holds {{, which GoReleaser's footer template would read as an action")
	}
	return errors.Join(errs...)
}

// TestOfferRefs: offerRefs accepts an offer whose references match the repository and pins, and
// refuses each kind of mismatch.
func TestOfferRefs(t *testing.T) {
	root := filepath.Join("..", "..")
	b, err := os.ReadFile(filepath.Join(ffmpregDir, "pins"))
	if err != nil {
		t.Fatal(err)
	}
	ps, err := parsePins(b)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(ps, func(p ffmpregPin) bool { return p.name == "ffmpeg" })
	if i < 0 {
		t.Fatal("the pins have no ffmpeg entry")
	}
	good := "Offer. qrvt embeds ffmpeg " + ps[i].version + " in a WebAssembly module, built by tools/ffmpreg (build.sh) from\n" +
		"tools/ffmpreg/pins at the tag " + strings.Replace(offerTagForm, " ", "\n", 2) + ". For at least three years; ask at " + issuesURL + " naming the\n" +
		"release, or rebuild with fetch-sources.sh and build.sh. " + offerToolchain + " " + offerBundle
	if err := offerRefs(good, ps, root); err != nil {
		t.Fatalf("a matching offer: %v", err)
	}
	for name, c := range map[string]struct{ old, new, want string }{
		"ffmpeg version": {"ffmpeg " + ps[i].version, "ffmpeg n4.4.4", "the ffmpeg pin is"},
		"no version":     {"ffmpeg " + ps[i].version, "an ffmpeg", "names no ffmpeg version"},
		"missing path":   {"tools/ffmpreg/pins", "tools/ffmpreg/pinz", "tools/ffmpreg/pinz"},
		"missing script": {"(build.sh)", "(make.sh)", "make.sh"},
		"tag form":       {"for example v1.2.3", "for example 1.2.3", "tag form"},
		"angle tag":      {"at the tag", "at the tag v<version>", "< or >"},
		"angle only >":   {"at the tag", "at the tag ->", "< or >"},
		"years":          {"three years", "two years", "three years"},
		"other URL":      {"ask at", "ask at https://example.invalid/x or", "example.invalid"},
		"no URL":         {issuesURL, "the issues", "does not name " + issuesURL},
		"no bundle URL":  {"as " + engineSourceURL, "elsewhere", "does not name " + engineSourceURL},
		"bundle scope":   {"The source of ffmpeg and of the pinned libraries, with the build scripts and the pins,", "The same source", "is also published"},
		"old bundle":     {engineSourceTag + "/", "engine-source-00000000/", "engine-source-00000000"},
		"toolchain":      {"wasi-sdk-33 tag", "wasi-sdk site", "toolchain's runtime libraries"},
		"e-mail":         {"naming the", "or mail someone@example.invalid naming the", "@"},
		"template":       {"naming the", "naming {{ .Tag }}, the", "{{"},
	} {
		bad := strings.Replace(good, c.old, c.new, 1)
		if bad == good {
			t.Fatalf("%s: %q is not in the offer", name, c.old)
		}
		if err := offerRefs(bad, ps, root); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error containing %q", name, err, c.want)
		}
	}
}

// TestCheckReleaseNotesOffer: the release footer must hold the offer, as a folded or literal block
// or inline, wrapped anywhere, with mode append; keep-existing, a missing footer, a footer without
// the offer, a footer outside the release block and a missing release block are refused.
func TestCheckReleaseNotesOffer(t *testing.T) {
	folded := strings.ReplaceAll(sourceOffer, " the ", "\n    the ")
	head := "version: 2\nproject_name: qrvt\n"
	tail := "\nsnapshot:\n  version_template: x\n"
	for name, c := range map[string]struct {
		yaml string
		want string
	}{
		"folded":       {head + "release:\n  github:\n    owner: o\n  mode: append\n  footer: >-\n    " + folded + "\n" + tail, ""},
		"literal":      {head + "release:\n  mode: append\n  footer: |\n    ## Source\n\n    " + folded + "\n  prerelease: auto\n" + tail, ""},
		"inline":       {head + "release:\n  mode: 'append'\n  footer: \"" + sourceOffer + "\"\n", ""},
		"keep":         {head + "release:\n  mode: keep-existing\n  footer: >-\n    " + folded + "\n" + tail, "want append"},
		"no footer":    {head + "release:\n  mode: append\n" + tail, "footer lacks"},
		"other text":   {head + "release:\n  mode: append\n  footer: >-\n    other words\n" + tail, "footer lacks"},
		"outside":      {head + "release:\n  mode: append\nsnapshot:\n  footer: >-\n    " + folded + "\n", "footer lacks"},
		"next key cut": {head + "release:\n  mode: append\n  footer: >-\n    other\n  header: >-\n    " + folded + "\n", "footer lacks"},
		"no release":   {head + tail, "no release block"},
	} {
		err := checkReleaseNotesOffer([]byte(c.yaml))
		if c.want == "" && err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v, want an error containing %q", name, err, c.want)
		}
	}
}

// TestRepositoryOffer: sourceOffer, the one source of the written offer's text, passes offerRefs
// against this repository's pins, and NOTICE and .goreleaser.yaml's release footer (mode append)
// both hold it, compared with white space normalised.
func TestRepositoryOffer(t *testing.T) {
	root := filepath.Join("..", "..")
	if err := offerRefs(sourceOffer, readPins(t), root); err != nil {
		t.Errorf("sourceOffer: %v", err)
	}
	notice, err := os.ReadFile(filepath.Join(root, "NOTICE"))
	if err != nil {
		t.Fatal(err)
	}
	if !holdsOffer(notice) {
		t.Error("NOTICE lacks the written offer (sourceOffer)")
	}
	yaml, err := os.ReadFile(filepath.Join(root, ".goreleaser.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := checkReleaseNotesOffer(yaml); err != nil {
		t.Error(err)
	}
}

// noticeShipped checks .goreleaser.yaml's text: the archives' files list NOTICE, and the Linux
// packages' contents install it (src: NOTICE), so that the written offer reaches every archive and
// package. checkDist checks the archives themselves; the packages are checked here only.
func noticeShipped(yaml string) error {
	var errs []error
	if !regexp.MustCompile(`(?m)^archives:\n(?:[ #].*\n|\n)*?    files:\n(?:      - .*\n)*      - NOTICE\n`).MatchString(yaml) {
		errs = append(errs, errors.New(".goreleaser.yaml's archives do not list NOTICE in files"))
	}
	if !regexp.MustCompile(`(?m)^nfpms:\n(?:[ #].*\n|\n)*?    contents:\n(?:      .*\n)*      - src: NOTICE\n        dst: /usr/share/doc/qrvt/NOTICE\n`).MatchString(yaml) {
		errs = append(errs, errors.New(".goreleaser.yaml's packages do not install NOTICE (src: NOTICE)"))
	}
	return errors.Join(errs...)
}

// TestGoreleaserShipsNotice: every archive and every Linux package carries NOTICE, and with it the
// written offer of the engine's source.
func TestGoreleaserShipsNotice(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", ".goreleaser.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	yaml := strings.ReplaceAll(string(b), "\r\n", "\n")
	if err := noticeShipped(yaml); err != nil {
		t.Error(err)
	}
	for name, old := range map[string]string{
		"archive": "      - LICENSE\n      - NOTICE\n",
		"package": "      - src: NOTICE\n        dst: /usr/share/doc/qrvt/NOTICE\n",
	} {
		if !strings.Contains(yaml, old) {
			t.Fatalf("%s: .goreleaser.yaml lacks %q", name, old)
		}
		if err := noticeShipped(strings.Replace(yaml, old, "", 1)); err == nil {
			t.Errorf("%s: a configuration without NOTICE passed", name)
		}
	}
}
