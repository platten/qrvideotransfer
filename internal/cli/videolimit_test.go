package cli

import (
	"strings"
	"testing"

	qrvt "github.com/platten/qrvideotransfer"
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

// TestVideoLimitGuidance: an engine limit gets the limit guidance, bare or converted by the root
// package; the limits on time also name a busy computer.
func TestVideoLimitGuidance(t *testing.T) {
	const busy = "or the computer was too busy to run the video engine"
	for limit, wantBusy := range map[string]bool{"MaxDecodedPixelsPerInputByte": false, "MaxCaptureShortSide": false,
		"MaxProbeReads": false, "FastPathCopySize": false, "EngineStallTimeout": true, "EngineProbeTime": true, "EngineLoadLimit": true} {
		for _, err := range []error{&video.LimitError{Limit: limit, Value: 2, Max: 1}, &qrvt.LimitError{Limit: limit, Value: 2, Max: 1}} {
			_, g := splitGuidance(guide(err, nil, nil))
			if !strings.HasPrefix(g, "No flag raises it: the input is unusual, damaged or hostile") || strings.Contains(g, busy) != wantBusy {
				t.Errorf("%s (%T): guidance %q", limit, err, g)
			}
		}
	}
}
