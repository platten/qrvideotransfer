package main

import (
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
