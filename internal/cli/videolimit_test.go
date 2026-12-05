package cli

import (
	"testing"

	"github.com/platten/qrvideotransfer/internal/video"
)

// TestVideoLimitExitCode is a regression test for security review 5, finding F2: ExitCode
// documents exit 5 for "a limit exceeded", and SECURITY.md section 5 says a decode that reaches a
// limit stops with an error naming it. The engine's limits (MaxDecodedPixelsPerInputByte,
// EngineStallTimeout, the capture size, the probe bounds) are a video.LimitError, which exited 1,
// like any other failure.
func TestVideoLimitExitCode(t *testing.T) {
	for _, limit := range []string{"MaxDecodedPixelsPerInputByte", "EngineStallTimeout", "MaxCaptureLongSide", "MaxProbeReads"} {
		err := &video.LimitError{Limit: limit, Value: 2, Max: 1}
		if code := ExitCode(err); code != exitRefused {
			t.Errorf("%s: exit code %d, want %d (a limit exceeded)", limit, code, exitRefused)
		}
	}
}
