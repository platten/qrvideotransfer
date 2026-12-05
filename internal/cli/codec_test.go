package cli

import (
	"strings"
	"testing"

	qrvt "github.com/platten/qrvideotransfer"
	"github.com/platten/qrvideotransfer/internal/video"
)

// TestUnsupportedCodecRefused (M7 security review, R1 S3, ruling (b)): a recording refused for its
// video codec is refused input, exit 5, as an unsupported format version is, with guidance that
// names the codec found, says qrvt reads H.264 and HEVC only, and says to record with a camera
// setting that gives one of them; in the plain form on stderr and as the --json error line.
func TestUnsupportedCodecRefused(t *testing.T) {
	err := &video.UnsupportedCodecError{Codec: "vp9"}
	// The root's type, as a caller of the API (or a fake) may build it, is refused alike.
	if code := ExitCode(&qrvt.UnsupportedCodecError{Codec: "prores"}); code != exitRefused {
		t.Errorf("root type: exit code %d, want %d", code, exitRefused)
	}
	if _, g := splitGuidance(guide(&qrvt.UnsupportedCodecError{Codec: "prores"}, nil, nil)); !strings.Contains(g, `"prores"`) {
		t.Errorf("root type: guidance %q", g)
	}
	if _, g := splitGuidance(guide(&video.UnsupportedCodecError{Codec: strings.Repeat("x", 40) + "\x1b[2J"}, nil, nil)); strings.Contains(g, "\x1b") ||
		strings.Contains(g, strings.Repeat("x", 33)) {
		t.Errorf("a long codec name with a control character: guidance %q, want it cut to 32 bytes", g)
	}
	if code := ExitCode(err); code != exitRefused {
		t.Errorf("exit code %d, want %d", code, exitRefused)
	}
	wants := []string{`"vp9"`, "H.264 and HEVC", "camera"}
	f := newFiles(t)
	_, errOut, runErr := run(t, &fakeAPI{err: err}, nil, "decode", f.r1, "-o", f.dir)
	if ExitCode(runErr) != exitRefused {
		t.Errorf("plain: exit %d, want %d", ExitCode(runErr), exitRefused)
	}
	for _, w := range wants {
		if !strings.Contains(errOut, w) {
			t.Errorf("plain: stderr %q lacks %q", errOut, w)
		}
	}
	out, _, runErr := run(t, &fakeAPI{err: err}, nil, "decode", f.r1, "-o", f.dir, "--json")
	if ExitCode(runErr) != exitRefused || !strings.Contains(out, `"exit":5`) {
		t.Errorf("json: exit %d, stdout %q; want exit 5 in the error line", ExitCode(runErr), out)
	}
	for _, w := range []string{`\"vp9\"`, "H.264 and HEVC", "camera"} {
		if !strings.Contains(out, w) {
			t.Errorf("json: stdout %q lacks %q", out, w)
		}
	}
}
