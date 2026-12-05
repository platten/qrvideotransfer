package video

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// probeRunner answers every ffprobe job with out, and lets every other job end at once with nothing
// written.
func probeRunner(out []byte) fakeRunner {
	return func(_ context.Context, j *job, _ *meter) (int, error) {
		if j.prog == "ffprobe" {
			_, _ = j.stdout.Write(out)
		}
		return 0, nil
	}
}

// TestProbeWorkPromise (M7 security review, R1 F2): SECURITY.md section 5 says that
// MaxDecodedPixelsPerInputByte is checked first from the probe (frame count x frame size against the
// file size), so that a hostile file is refused before decoding starts. A file whose stated frame
// count, duration or frame rate is too large to use must count as the most work, not as a file that
// states nothing: before the fix parseProbe dropped such a value, and the files that promise the most
// work skipped the probe's check (the check while decoding remained).
func TestProbeWorkPromise(t *testing.T) {
	const size = 10_000 // bytes
	stream := `{"streams":[{"codec_name":"h264","width":3840,"height":2160,"pix_fmt":"yuv420p",` +
		`"r_frame_rate":%q,"avg_frame_rate":%q,"nb_frames":%q,"duration":%q}],"format":{"format_name":"matroska,webm","duration":%q}}`
	path := filepath.Join(t.TempDir(), "in.mkv")
	if err := os.WriteFile(path, make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                         string
		rate, frames, dur, formatDur string
	}{
		// About 5e8 4K frames; a Matroska Segment Duration can state this.
		{"duration over 1e9 s", "60/1", "", "", "2000000000.0"},
		// 2^41 frames stated.
		{"frame count over 2^40", "60/1", "2199023255552", "", ""},
		// 100,000 s at 2,000 frames a second, 2e8 frames.
		{"frame rate over 1000", "2000/1", "", "100000.0", ""},
	} {
		out := fmt.Appendf(nil, stream, tc.rate, tc.rate, tc.frames, tc.dur, tc.formatDur)
		d, err := (&ff{r: probeRunner(out)}).NewDecoder(t.Context(), path, DecodeConfig{})
		if d != nil {
			var f Frame
			for d.Next(&f) == nil {
			}
			_ = d.Close()
		}
		var le *LimitError
		if !errors.As(err, &le) || le.Limit != "MaxDecodedPixelsPerInputByte" {
			t.Errorf("%s: the probe of a %d-byte file gives %v, want the MaxDecodedPixelsPerInputByte refusal",
				tc.name, size, err)
		}
	}
}
