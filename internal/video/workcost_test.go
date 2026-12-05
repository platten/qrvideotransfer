package video

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestFrameWork (M7 security review, M3): every check of MaxDecodedPixelsPerInputByte counts a frame
// as its pixels plus FrameWorkPixels: from the probe, while decoding, and in the worker's own output
// bound.
func TestFrameWork(t *testing.T) {
	if got := frameWork(4, 2); got != 8+FrameWorkPixels {
		t.Fatalf("frameWork(4, 2) = %v", got)
	}
	// tiny: 4 x 2 frames of a 1,000-byte file.
	allowed := int(MaxDecodedPixelsPerInputByte * float64(tiny.Size) / frameWork(4, 2))

	t.Run("probe", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "in.mp4")
		if err := os.WriteFile(path, make([]byte, tiny.Size), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, n := range []int{allowed, allowed + 1} {
			out := fmt.Appendf(nil, `{"streams":[{"codec_name":"h264","width":4,"height":2,"pix_fmt":"yuv420p",`+
				`"avg_frame_rate":"10/1","nb_frames":"%d"}],"format":{"format_name":"mov,mp4"}}`, n)
			d, err := (&ff{r: probeRunner(out)}).NewDecoder(t.Context(), path, DecodeConfig{})
			if d != nil {
				_ = d.Close()
			}
			var le *LimitError
			refused := errors.As(err, &le) && le.Limit == "MaxDecodedPixelsPerInputByte"
			if refused != (n > allowed) || (!refused && err != nil) {
				t.Errorf("%d frames stated, %d allowed: %v", n, allowed, err)
			}
		}
	})

	t.Run("decoding", func(t *testing.T) {
		d := startDecoder(t.Context(), frameRunner(allowed+10, 0, true), "x", tiny, DecodeConfig{}, "yuv420p")
		n := 0
		var f Frame
		var err error
		for err = d.Next(&f); err == nil; err = d.Next(&f) {
			n++
		}
		_ = d.Close()
		var le *LimitError
		if !errors.As(err, &le) || le.Limit != "MaxDecodedPixelsPerInputByte" || n != allowed {
			t.Errorf("%d frames returned, then %v; want %d, then the MaxDecodedPixelsPerInputByte refusal", n, err, allowed)
		}
	})

	t.Run("worker bound", func(t *testing.T) {
		if got, want := maxOutput(tiny, DecodeConfig{}), int64((allowed+1)*tinyFrame); got < want || got >= want+tinyFrame {
			t.Errorf("maxOutput %d, want %d frames and a part: %d to %d bytes", got, allowed+1, want, want+tinyFrame-1)
		}
	})
}

// TestFrameWorkOrdinary: FrameWorkPixels adds little to an ordinary recording's work. The preset sizes
// (internal/cli's TestPresetFrameWork checks the presets themselves), 8K, and 640 x 360, below every
// preset (the docs name no smallest supported recording size), count at most 7.2% more work a frame;
// the recordings measured (SECURITY.md section 5: at most 75 pixels a byte) then stay over 100 times
// inside the limit.
func TestFrameWorkOrdinary(t *testing.T) {
	const worstMeasured = 75.0 // pixels per byte, a 4K60 HEVC clip (spike S1)
	for _, s := range [][2]int{{640, 360}, {848, 480}, {1280, 720}, {1920, 1080}, {2560, 1440}, {3840, 2160}, {7680, 4320}} {
		px := float64(s[0] * s[1])
		gain := frameWork(s[0], s[1]) / px
		if gain > 1.072 || MaxDecodedPixelsPerInputByte/(worstMeasured*gain) < 100 {
			t.Errorf("%d x %d: each frame counts %.3f times its pixels", s[0], s[1], gain)
		}
	}
}
