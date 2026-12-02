package pipeline

import (
	"testing"
	"time"

	"github.com/platten/qrvideotransfer/internal/channel"
)

// TestDecodeMirrored: a recording mirrored left to right, as a front camera films it, decodes, on
// a 16:9 code and on a square one, whose mirror image only the header tells apart (FORMAT.md
// section 4.1). Simulated only: no mirrored real footage exists.
func TestDecodeMirrored(t *testing.T) {
	raceSkipStatistics(t)
	in, want := writeInputs(t, 41, 3000)
	for _, k := range []struct {
		name         string
		vw, vh, w, h int
		fill         float64
	}{{"16:9", 848, 480, 1920, 1080, 0.9}, {"square", 480, 480, 1280, 1280, 0.6}} {
		cfg := profile480(in)
		cfg.Width, cfg.Height = k.vw, k.vh
		path, res := encodeRaw(t, cfg)
		c := preset(t, "ideal", k.w, k.h)
		c.Geometry.Mirror, c.Geometry.Fill = true, k.fill
		period := time.Duration(res.Frames) * time.Second / 12
		rec := film(t, path, 4, c, channel.Run{Captures: int(1.25*period.Seconds()*float64(c.Timing.FPS)) + 2, Seed: 43})
		out, dr, err := decodeTo(t, rec)
		if err != nil {
			t.Errorf("%s: %v", k.name, err)
			continue
		}
		checkOutput(t, out, want)
		t.Logf("%s: F %d, %d captures, clean %.3f", k.name, res.Frames, dr.Stats.Captures, dr.Stats.CleanFraction)
	}
}
