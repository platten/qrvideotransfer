package cli

import (
	"fmt"
	"strings"
	"testing"

	"github.com/platten/qrvideotransfer/internal/video"
)

// TestCodecRefusalExit (M7 security review, R1 S3): a recording whose video is neither H.264 nor HEVC
// is refused by the probe with video.ErrUnsupported naming the codec (internal/video's
// TestCodecWhitelist); the command exits 1, as for any other failure, with that message. Whether it
// should exit 5 like the other refusals is a question for the designer.
func TestCodecRefusalExit(t *testing.T) {
	err := fmt.Errorf("scan clip.mp4:%w", fmt.Errorf("%w: video codec %q (qrvt reads H.264 and HEVC only)", video.ErrUnsupported, "mpeg4"))
	if got := ExitCode(err); got != exitFailure {
		t.Errorf("exit %d, want %d", got, exitFailure)
	}
	if !strings.Contains(err.Error(), `video codec "mpeg4" (qrvt reads H.264 and HEVC only)`) {
		t.Errorf("message %q", err)
	}
}
