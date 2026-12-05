package cli

import (
	"strings"
	"testing"

	"github.com/platten/qrvideotransfer/internal/video"
)

// TestUnsupportedCodecRefused (M7 security review, R1 S3, ruling (b)): a recording refused for its
// video codec is refused input, exit 5, as an unsupported format version is, with guidance that
// names the codec found, says qrvt reads H.264 and HEVC only, and says to record with a camera
// setting that gives one of them; in the plain form on stderr and as the --json error line.
func TestUnsupportedCodecRefused(t *testing.T) {
	err := &video.UnsupportedCodecError{Codec: "vp9"}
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
