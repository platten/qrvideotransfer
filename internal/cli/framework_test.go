package cli

import (
	"testing"

	"github.com/platten/qrvideotransfer/internal/video"
)

// TestPresetFrameWork (M7 security review, M3): each decoded frame counts video.FrameWorkPixels
// besides its pixels against MaxDecodedPixelsPerInputByte. Recordings of every --resolution preset
// count at most 4.1% more work a frame (the smallest, 480p, 848 x 480), so the recordings measured
// (at most 75 pixels a byte, SECURITY.md section 5) stay over 100 times inside the limit.
func TestPresetFrameWork(t *testing.T) {
	if len(presets) == 0 {
		t.Fatal("no presets")
	}
	for _, p := range presets {
		px := float64(p.w) * float64(p.h)
		gain := (px + video.FrameWorkPixels) / px
		if gain > 1.041 || video.MaxDecodedPixelsPerInputByte/(75*gain) < 100 {
			t.Errorf("%s (%d x %d): each frame counts %.3f times its pixels", p.name, p.w, p.h, gain)
		}
	}
}
