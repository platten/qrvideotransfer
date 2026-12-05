package video

import (
	"context"
	"errors"
	"fmt"
	"math"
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

// TestPromisedFrames: the frame count the probe's work check counts is the probe's frame count for
// every file that states usable values (ordinary files see no change), unbounded for a stated count
// or duration too large to use, and the duration at 1000 frames a second for a stated rate too high
// where no usable count or rate is stated.
func TestPromisedFrames(t *testing.T) {
	stream := `{"streams":[{"codec_name":"h264","width":1920,"height":1080,"pix_fmt":"yuv420p",` +
		`"r_frame_rate":%q,"avg_frame_rate":%q,"nb_frames":%q,"duration":%q}],"format":{"format_name":"mov,mp4","duration":%q}}`
	inf := math.Inf(1)
	for _, tc := range []struct {
		name                     string
		r, avg, frames, dur, fmt string
		want                     float64
		wantFrames               int64
	}{
		{"stated count", "30/1", "30/1", "600", "20.0", "20.0", 600, 600},
		{"count from duration", "30/1", "30/1", "", "20.0", "", 600, 600},
		{"count from the format's duration", "30/1", "30/1", "", "", "20.0", 600, 600},
		{"rate from r_frame_rate", "60/1", "0/0", "", "10.0", "", 600, 600},
		{"nothing stated", "0/0", "0/0", "", "", "", 0, 0},
		{"no duration, rate too high", "2000/1", "2000/1", "", "", "", 0, 0},
		{"usable count, rate too high", "90000/1", "0/0", "600", "20.0", "", 600, 600},
		{"usable count, duration too long", "30/1", "30/1", "600", "2000000000", "", 600, 600},
		{"usable avg, r too high", "90000/1", "30/1", "", "20.0", "", 600, 600},
		{"count at 2^40", "30/1", "30/1", "1099511627776", "20.0", "", inf, 600},
		{"count past int64", "30/1", "30/1", "99999999999999999999", "", "", inf, 0},
		{"stream duration too long", "30/1", "30/1", "", "1e10", "20.0", inf, 0},
		{"format duration too long", "30/1", "30/1", "", "", "1e10", inf, 0},
		{"infinite duration", "30/1", "30/1", "", "inf", "", inf, 0},
		{"duration past float64", "30/1", "30/1", "", "1e400", "", inf, 0},
		{"rate too high", "2000/1", "0/0", "", "20.0", "", 20_000, 0},
		{"avg too high", "0/0", "1001/1", "", "20.0", "", 20_000, 0},
		{"rate at the bound", "1000/1", "1000/1", "", "20.0", "", 20_000, 20_000},
	} {
		p, err := parseProbe(fmt.Appendf(nil, stream, tc.r, tc.avg, tc.frames, tc.dur, tc.fmt))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if p.Promised != tc.want || p.Frames != tc.wantFrames {
			t.Errorf("%s: promised %v frames, probe frames %d; want %v and %d", tc.name, p.Promised, p.Frames,
				tc.want, tc.wantFrames)
		}
	}
	err := checkWork(inf, 1000)
	if err == nil || err.Error() != "video: MaxDecodedPixelsPerInputByte exceeded: unbounded, limit 10000; "+ratioHint {
		t.Errorf("unbounded work: %v", err)
	}
}
