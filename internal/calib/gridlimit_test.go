package calib

import (
	"errors"
	"testing"

	"github.com/platten/qrvideotransfer/internal/frame"
	"github.com/platten/qrvideotransfer/internal/pipeline"
	"github.com/platten/qrvideotransfer/internal/render"
	"github.com/platten/qrvideotransfer/internal/video"
)

// TestGridLimitMargins: what qrvt itself writes stays well inside the decode's grid-cell limit
// (pipeline.MaxDecodeGridCells, 2,073,600). Every --resolution preset at every cell, whose 4-pixel
// rows are section 11's table (DESIGN.md), and every segment of the calibration video at 1080p and
// at 4K is at least 4 times inside it; every segment of the calibration video of any monitor size
// the property tests cover, and of a 6400 x 3600 one, is inside it.
func TestGridLimitMargins(t *testing.T) {
	const limit = pipeline.MaxDecodeGridCells
	for _, p := range presets {
		for _, cell := range slotCells {
			if n := (p.W / cell) * (p.H / cell); 4*n > limit {
				t.Errorf("preset %d x %d, %d-pixel cells: %d grid cells, under 4 times inside the limit", p.W, p.H, cell, n)
			}
		}
	}
	for _, sz := range append([]Size{{6400, 3600}}, monitors...) {
		p, err := NewPlan(sz.W, sz.H)
		if err != nil {
			continue // no cell divides it: no calibration video
		}
		margin := 1
		if sz == (Size{1920, 1080}) || sz == (Size{3840, 2160}) {
			margin = 4
		}
		for _, s := range p.Segments {
			if n := s.GridX * s.GridY; margin*n > limit {
				t.Errorf("calibration video of %d x %d: segment %d x %d, under %d times inside the limit", sz.W, sz.H, s.GridX, s.GridY, margin)
			}
		}
	}
}

// overLimitFrames returns frames of a 212 x 120 transfer at 4-pixel cells, frame indices idxs,
// whose four header copies claim a 2047 x 1393 grid, over the decode's limit.
func overLimitFrames(t *testing.T, idxs []uint32) []*video.Frame {
	t.Helper()
	frames := transferFrames(t, 0x1234, 8, 212, 120, ModeGray4, idxs)
	r, err := render.New(212, 120, 4, ModeGray4)
	if err != nil {
		t.Fatal(err)
	}
	l := r.Layout()
	for i, f := range frames {
		h := frame.Header{Version: frame.Version, Session: 0x1234, FrameIndex: idxs[i], TotalFrames: 8, GridX: 2047, GridY: 1393,
			Modulation: ModeGray4, InnerCode: InnerCode}
		bits := h.Encode()
		for cp := range 4 {
			for s := range frame.HeaderSlots {
				v := uint16(16)
				if bits[s] {
					v = 235
				}
				px := l.Slot(frame.Corner(cp), s/4, s%4).Pixels(4) //nolint:gosec // cp is 0..3
				for y := px.Min.Y; y < px.Max.Y; y++ {
					for x := px.Min.X; x < px.Max.X; x++ {
						f.Y[y*f.W+x] = v
					}
				}
			}
		}
	}
	return frames
}

// TestAnalyzeGridLimit: calibrate read of a recording whose captures are refused for claiming a
// grid over the decode's limit, as a decode is: no header is read (NoHeader), and the refusal,
// agreed by the decode's rule, is the Error's GridLimit; two captures do not agree.
func TestAnalyzeGridLimit(t *testing.T) {
	for _, tc := range []struct {
		idxs   []uint32
		agreed bool
	}{{[]uint32{0, 1, 2}, true}, {[]uint32{0, 1}, false}} {
		_, err := analyzeRaw(t, writeRaw(t, overLimitFrames(t, tc.idxs), 12))
		var e *Error
		if !errors.As(err, &e) || e.Reason != NoHeader || e.Located != int64(len(tc.idxs)) {
			t.Fatalf("%d captures: %v (%+v)", len(tc.idxs), err, e)
		}
		if (e.GridLimit != nil) != tc.agreed || tc.agreed && (e.GridLimit.GridX != 2047 || e.GridLimit.GridY != 1393) {
			t.Errorf("%d captures: GridLimit %+v, want agreed %v", len(tc.idxs), e.GridLimit, tc.agreed)
		}
	}
}
