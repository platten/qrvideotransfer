package video

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// TestLargestCaptureDecodes: a frame at the largest size the probe accepts, 4320 x 7680 (the capture
// limit, portrait-coded), decodes within the existing limits. TestCaptureLimits checks the size limit
// with uncompressed clips, which the probe refuses for their codec, so this is the only check that
// such a frame passes the size check and the codec whitelist and actually decodes. The clip is one
// H.264 frame made with the embedded encoder; each step's time is logged, none asserted. It runs
// always: about 4 s on the development machine (encode 1.9 s, probe 0.7 s, decode 1.5 s).
func TestLargestCaptureDecodes(t *testing.T) {
	const w, h, cell = MaxCaptureShortSide, MaxCaptureLongSide, 8
	b := embedded(t)
	path := filepath.Join(t.TempDir(), "largest.mp4")

	start := time.Now()
	syms := encodeCode(t, b, path, w, h, cell, 10, 1)
	t.Logf("encode of one %d x %d frame: %v", w, h, time.Since(start).Round(time.Millisecond))
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("clip: %d bytes", st.Size())

	start = time.Now()
	info, err := b.Probe(t.Context(), path)
	t.Logf("probe: %v", time.Since(start).Round(time.Millisecond))
	if err != nil {
		t.Fatalf("probe of a %d x %d H.264 clip: %v", w, h, err)
	}
	if info.Codec != "h264" || info.Width != w || info.Height != h {
		t.Fatalf("probe: %+v, want h264 at %d x %d", info, w, h)
	}
	// The probe passing means parseProbe's size check and codec check passed; the decoding job also
	// carries the codec whitelist.
	if err := checkSize(info.Width, info.Height); err != nil {
		t.Fatalf("size check: %v", err)
	}
	if i := slices.Index(inputOptions, "-codec_whitelist"); i < 0 || inputOptions[i+1] != codecWhitelist {
		t.Fatalf("decoding input options %q lack the codec whitelist", inputOptions)
	}

	start = time.Now()
	d, err := b.NewDecoder(t.Context(), path, DecodeConfig{})
	if err != nil {
		t.Fatalf("decoder of a %d x %d H.264 clip: %v", w, h, err)
	}
	var f Frame
	err = d.Next(&f)
	t.Logf("decode of one frame (with the decoder's probe): %v", time.Since(start).Round(time.Millisecond))
	_ = d.Close()
	if err != nil {
		t.Fatalf("decoding the %d x %d frame: %v", w, h, err)
	}
	if f.W != w || f.H != h || len(f.Y) != w*h {
		t.Fatalf("decoded frame %d x %d with %d luma samples, want %d x %d", f.W, f.H, len(f.Y), w, h)
	}
	got, wrong := readSymbols(&f, cell), 0
	for k := range got {
		if got[k] != syms[0][k] {
			wrong++
		}
	}
	t.Logf("symbols read wrong: %d of %d", wrong, len(got))
	if wrong*100 > len(got) {
		t.Errorf("%d of %d symbols read wrong, want under 1%%", wrong, len(got))
	}
}
