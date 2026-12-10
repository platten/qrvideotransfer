package cli

import (
	"fmt"
	"strings"
	"testing"

	qrvt "github.com/platten/qrvideotransfer"
	"github.com/platten/qrvideotransfer/internal/video"
)

// TestNotOnWhitelistGuidance: a decode with --ffmpeg system or a path whose ffmpeg lacks the
// built-in h264 or hevc decoder fails with ffmpeg's "not on whitelist" error (video.ErrEngine with
// the end of ffmpeg's log, SECURITY.md T1). It gets guidance (designer's ruling Q3, M8): use the
// embedded engine, or an ffmpeg with the built-in h264 and hevc decoders; the error line and exit 1
// stay. Any other engine failure gets none.
func TestNotOnWhitelistGuidance(t *testing.T) {
	native := fmt.Errorf("%w: exit status 1: [h264 @ 0x55d0] Codec (id 27) not on whitelist 'h264,hevc'", video.ErrEngine)
	for _, command := range []string{"decode", "inspect", "calibrate read"} {
		err := guideFor(command, native, nil, &qrvt.DecodeOptions{Backend: "system"})
		msg, g := splitGuidance(err)
		if msg != native.Error() || ExitCode(err) != exitFailure {
			t.Errorf("%s: message %q, exit %d; want the engine's error and exit 1", command, msg, ExitCode(err))
		}
		for _, w := range []string{"built-in h264 and hevc decoders", "--ffmpeg", "embedded engine"} {
			if !strings.Contains(g, w) {
				t.Errorf("%s: guidance %q lacks %q", command, g, w)
			}
		}
	}
	other := fmt.Errorf("%w: exit status 1: Invalid data found when processing input", video.ErrEngine)
	if _, g := splitGuidance(guide(other, nil, nil)); g != "" {
		t.Errorf("another engine failure got guidance %q", g)
	}
}
