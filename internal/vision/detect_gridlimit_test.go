package vision

import (
	"slices"
	"testing"

	"github.com/platten/qrvideotransfer/internal/frame"
	"github.com/platten/qrvideotransfer/internal/video"
)

// TestMaxGridCells: the limit is the grid of the largest frame an encode can write, the video
// frame cap at the smallest cell: (7680 / 4) x (4320 / 4).
func TestMaxGridCells(t *testing.T) {
	long, short, cell := video.MaxCaptureLongSide, video.MaxCaptureShortSide, 4
	got := (long / cell) * (short / cell)
	if MaxGridCells != got {
		t.Errorf("MaxGridCells %d, the frame cap's grid at 4-pixel cells %d", MaxGridCells, got)
	}
	if got != 2_073_600 {
		t.Errorf("the frame cap's grid at 4-pixel cells %d, want 2,073,600", got)
	}
}

// TestDetectGridLimit: a quad whose header claims more than MaxGridCells grid cells is refused
// before any layout is built for it, and GridLimit reports the header; one at the limit, in either
// orientation, is tried as before. The four header copies of a real code are repainted to claim
// the grid, at a capture where the claim passes the 1.5-pixel gate (2 pixels a cell or more), so
// that only the limit refuses: 1921 x 1080 and 2047 x 1393 on a 3840 x 2160 capture, 1920 x 1080 on
// the same and 1080 x 1920 on a 2880 x 3840 one (a 360 x 480 code). None is located: the claimed
// grid is not the code's.
func TestDetectGridLimit(t *testing.T) {
	land := geomNewCode(t, 480, 270, 8, 2, 1, 46)
	port := geomNewCode(t, 360, 480, 8, 2, 1, 47)
	for _, tc := range []struct {
		c       *geomCode
		gx, gy  int
		refused bool
	}{{land, 1921, 1080, true}, {land, 2047, 1393, true}, {land, 1920, 1080, false}, {port, 1080, 1920, false}} {
		f := geomPlain(tc.c, 0)
		f.Y = geomFakeCopies(t, tc.c, tc.gx, tc.gy, 0, 1, 2, 3)
		var d FinderDetector
		if _, ok := d.Detect(f, nil); ok {
			t.Errorf("%d x %d: located", tc.gx, tc.gy)
			continue
		}
		h, refused := d.GridLimit()
		built := slices.ContainsFunc(d.layouts, func(l *frame.Layout) bool { return l.GridX() == tc.gx && l.GridY() == tc.gy })
		if refused != tc.refused || built == tc.refused {
			t.Errorf("%d x %d: refused %v, layout built %v; want refused %v, layout built %v", tc.gx, tc.gy, refused, built, tc.refused, !tc.refused)
		}
		if refused && (int(h.GridX) != tc.gx || int(h.GridY) != tc.gy) {
			t.Errorf("%d x %d: GridLimit reports %d x %d", tc.gx, tc.gy, h.GridX, h.GridY)
		}
		if finders, _ := d.Refusal(); !finders {
			t.Errorf("%d x %d: Refusal reports no finders", tc.gx, tc.gy)
		}
	}
}

// TestGridLimitEveryPath: no path of Detect confirms a quad through a grid over MaxGridCells.
// Header copy 0 of a 212 x 120 code at 4 pixels a cell claims 2047 x 1393: through the four-finder
// path, the mirrored path and the three-finder path (the bottom-right finder covered) the code is
// located through its own grid, and Grid never reports the claim. With all four copies claiming
// it, nothing is located on any path, GridLimit reports it and no layout of it is built.
func TestGridLimitEveryPath(t *testing.T) {
	c := geomNewCode(t, 212, 120, 4, 2, 1, 48)
	want := geomPlainQuad(c)
	paths := []struct {
		name  string
		trace byte
		frame func(*video.Frame) *video.Frame
	}{
		{"four finders", traceClockwise, func(f *video.Frame) *video.Frame { return f }},
		{"mirrored", traceMirrored, geomMirrored},
		{"three finders", traceThree, func(f *video.Frame) *video.Frame {
			geomPaintDisc(f, want.Centres[3].X, want.Centres[3].Y, 12*float64(c.pitch), 235)
			return f
		}},
	}
	for _, copies := range [][]int{{0}, {0, 1, 2, 3}} {
		for _, path := range paths {
			f := geomPlain(c, 0)
			f.Y = geomFakeCopies(t, c, 2047, 1393, copies...)
			f = path.frame(f)
			d := FinderDetector{trace: []byte{}}
			_, ok := d.Detect(f, nil)
			gx, gy := d.Grid()
			_, refused := d.GridLimit()
			built := slices.ContainsFunc(d.layouts, func(l *frame.Layout) bool { return l.GridX() == 2047 })
			switch {
			case built || gx*gy > MaxGridCells:
				t.Errorf("copies %v, %s: layout of the claim built %v, Grid %d x %d", copies, path.name, built, gx, gy)
			case len(copies) == 1 && (!ok || gx != 212 || gy != 120):
				t.Errorf("copies %v, %s: located %v through %d x %d, want 212 x 120", copies, path.name, ok, gx, gy)
			case len(copies) == 4 && (ok || !refused || !slices.Contains(d.trace, path.trace)):
				t.Errorf("copies %v, %s: located %v, GridLimit %v, confirmations %q", copies, path.name, ok, refused, d.trace)
			}
		}
	}
}
