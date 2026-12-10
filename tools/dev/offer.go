package main

import (
	"errors"
	"strings"
)

// sourceOffer is the written offer of the embedded ffmpeg's complete corresponding source (the
// owner's answer of 2026-12-09, M8's engine swap), which replaces a source bundle in each release.
// NOTICE, which every archive and package carries, and each release's notes (.goreleaser.yaml's
// release footer) hold it, compared with whitespace normalised. check-dist runs after GoReleaser has
// published, so it fails the release workflow, not the release, when the offer is missing; the gate
// before publication is TestRepositoryOffer and TestReleaseOfferGuard, in the tag commit's CI, which
// the verify job's ci-result requires. This constant is the one place its wording lives: NOTICE
// and the footer are checked against it, and TestRepositoryOffer ties its references to the pins.
const sourceOffer = "Source of the embedded ffmpeg (written offer). qrvt embeds ffmpeg n5.1.10 in a WebAssembly " +
	"module, built by tools/ffmpreg (build.sh) from the sources pinned in tools/ffmpreg/pins at the release's " +
	"tag (the letter v followed by the version, for example v1.2.3). For at least three years from the " +
	"date of each release, the qrvt maintainers offer " +
	"anyone who has a copy of that release the complete corresponding source of its module, at no charge: " +
	"the source of ffmpeg and of every library pinned in tools/ffmpreg/pins, with the build scripts and the " +
	"pins. The toolchain's runtime libraries in the module (wasi-libc, libc++ and compiler-rt) come from " +
	"wasi-sdk 33, whose project publishes their source at its wasi-sdk-33 tag. The source of ffmpeg and of " +
	"the pinned libraries, with the build scripts and the pins, is also published once for each engine " +
	"version, as " + engineSourceURL + ". To request it, open an issue at https://github.com/platten/qrvideotransfer/issues naming the release. You " +
	"need not ask: anyone can fetch the same source and rebuild the module with tools/ffmpreg at the " +
	"release's tag, where fetch-sources.sh fetches every pinned source and checks it against its pin, and " +
	"build.sh builds the module from them. The source of qrvt itself is in the same repository at that tag."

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
