package main

import (
	"errors"
	"strings"
)

// sourceOffer is the written offer of the embedded ffmpeg's complete corresponding source (the
// owner's answer of 2026-12-09, M8's engine swap), which replaces a source bundle in each release.
// NOTICE, which every archive and package carries, and each release's notes (.goreleaser.yaml's
// release footer) hold it, compared with whitespace normalised; check-dist refuses a release that
// lacks it. The text is the placeholder below until the owner approves the wording.
const sourceOffer = "PLACEHOLDER: the written offer of the embedded ffmpeg's source, awaiting the owner's approval."

// normalSpace returns s with every run of white space made one space, and none at either end.
func normalSpace(s string) string { return strings.Join(strings.Fields(s), " ") }

// holdsOffer reports whether text holds sourceOffer, however its lines are wrapped.
func holdsOffer(text []byte) bool {
	return strings.Contains(normalSpace(string(text)), normalSpace(sourceOffer))
}

// releaseSettings reads, from the text of .goreleaser.yaml, the top-level release block's mode and
// footer: an inline footer value, or a block scalar (|, >, with an optional - or +) whose lines are
// indented deeper than the footer key. White space in the footer is normalised.
func releaseSettings(yaml []byte) (mode, footer string, found bool) {
	ls := lines(yaml)
	for i := 0; i < len(ls); i++ {
		if strings.TrimRight(ls[i], " ") != "release:" {
			continue
		}
		found = true
		for i++; i < len(ls); i++ {
			l := ls[i]
			if l != "" && !strings.HasPrefix(l, " ") && !strings.HasPrefix(l, "#") {
				return mode, footer, found
			}
			if v, ok := strings.CutPrefix(l, "  mode:"); ok {
				mode = strings.Trim(strings.TrimSpace(v), `"'`)
			}
			v, ok := strings.CutPrefix(l, "  footer:")
			if !ok {
				continue
			}
			v = strings.TrimSpace(v)
			if v == "" || strings.ContainsAny(v[:1], "|>") {
				var body []string
				for i+1 < len(ls) && (strings.TrimSpace(ls[i+1]) == "" || strings.HasPrefix(ls[i+1], "   ")) {
					i++
					body = append(body, ls[i])
				}
				footer = normalSpace(strings.Join(body, "\n"))
			} else {
				footer = normalSpace(strings.Trim(v, `"'`))
			}
		}
	}
	return mode, footer, found
}

// checkReleaseNotesOffer checks, from the text of .goreleaser.yaml, that each release's notes carry
// the written offer: the release block's footer holds sourceOffer, and its mode is append, since
// release-please creates the release and its notes first and keep-existing would drop the footer.
func checkReleaseNotesOffer(yaml []byte) error {
	mode, footer, found := releaseSettings(yaml)
	var errs []error
	if !found {
		errs = append(errs, errors.New(".goreleaser.yaml has no release block"))
	}
	if mode != "append" {
		errs = append(errs, errors.New(".goreleaser.yaml's release mode is "+mode+", want append, so that the footer is added to release-please's notes"))
	}
	if !holdsOffer([]byte(footer)) {
		errs = append(errs, errors.New(".goreleaser.yaml's release footer lacks the written offer of the engine's source"))
	}
	return errors.Join(errs...)
}
