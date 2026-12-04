package vision

import (
	"testing"

	"github.com/platten/qrvideotransfer/internal/video"
)

// geomMirror returns f mirrored left to right, as a front camera films it.
func geomMirror(f *video.Frame) *video.Frame {
	g := &video.Frame{W: f.W, H: f.H, Bits: f.Bits, Y: make([]uint16, len(f.Y)), Cb: make([]uint16, len(f.Cb)),
		Cr: make([]uint16, len(f.Cr))}
	flip := func(dst, src []uint16, w, h int) {
		for y := range h {
			for x := range w {
				dst[y*w+x] = src[y*w+w-1-x]
			}
		}
	}
	flip(g.Y, f.Y, f.W, f.H)
	flip(g.Cb, f.Cb, f.W/2, f.H/2)
	flip(g.Cr, f.Cr, f.W/2, f.H/2)
	return g
}

// TestDetectGrid: Grid reports the grid Detect confirmed the quad through, not the grid of the first
// header read. Header copy 0 of a 212 x 120 code at 4 pixels a cell is repainted to claim another
// grid: 200 x 120, which passes the 1.5-pixel gate, or 1000 x 565, which fails it. Through the
// four-finder path, the mirrored path and the three-finder path (the bottom-right finder covered),
// the code is located and Grid is 212 x 120, the path taken shown by the detector's trace.
func TestDetectGrid(t *testing.T) {
	c := geomNewCode(t, 212, 120, 4, 2, 1, 42)
	want := geomPlainQuad(c)
	for _, fake := range [][2]int{{200, 120}, {1000, 565}} {
		for _, path := range []struct {
			name  string
			trace byte
			frame func(*video.Frame) *video.Frame
		}{
			{"four finders", traceClockwise, func(f *video.Frame) *video.Frame { return f }},
			{"mirrored", traceMirrored, geomMirror},
			{"three finders", traceThree, func(f *video.Frame) *video.Frame {
				geomPaintDisc(f, want.Centres[3].X, want.Centres[3].Y, 12*float64(c.pitch), 235)
				return f
			}},
		} {
			f := geomPlain(c, 0)
			f.Y = geomFakeCopies(t, c, fake[0], fake[1], 0)
			f = path.frame(f)
			d := FinderDetector{trace: []byte{}}
			q, ok := d.Detect(f, nil)
			if !ok {
				t.Errorf("%v, %s: not located", fake, path.name)
				continue
			}
			if hs, _ := (SlotReader{}).Read(f, q); len(hs) != 2 || int(hs[0].GridX) != fake[0] {
				t.Errorf("%v, %s: headers %v, want the forged one first and the true one", fake, path.name, hs)
			}
			if gx, gy := d.Grid(); gx != 212 || gy != 120 {
				t.Errorf("%v, %s: Grid %d x %d, want 212 x 120", fake, path.name, gx, gy)
			}
			if len(d.trace) == 0 || d.trace[len(d.trace)-1] != path.trace {
				t.Errorf("%v, %s: trace %q, want the last confirmation %q", fake, path.name, d.trace, path.trace)
			}
		}
	}
}

// TestDetectGridReset: Grid does not carry over from one Detect to the next. After a Detect that
// located the code, a Detect on a capture whose four header copies claim a grid failing the
// 1.5-pixel gate, so that its finders are found and its header read but nothing is located, reports
// no grid; so does one on a blank capture.
func TestDetectGridReset(t *testing.T) {
	c := geomNewCode(t, 320, 180, 8, 2, 1, 43)
	hostile := geomPlain(c, 0)
	hostile.Y = geomFakeCopies(t, c, 1600, 900, 0, 1, 2, 3)
	blank := geomPlain(c, 0)
	for i := range blank.Y {
		blank.Y[i] = 128
	}
	for _, next := range []struct {
		name string
		f    *video.Frame
	}{{"hostile", hostile}, {"blank", blank}} {
		var d FinderDetector
		if _, ok := d.Detect(geomPlain(c, 0), nil); !ok {
			t.Fatal("the plain frame is not located")
		}
		if gx, gy := d.Grid(); gx != 320 || gy != 180 {
			t.Fatalf("Grid %d x %d after locating, want 320 x 180", gx, gy)
		}
		if _, ok := d.Detect(next.f, nil); ok {
			t.Fatalf("%s: located", next.name)
		}
		if gx, gy := d.Grid(); gx != 0 || gy != 0 {
			t.Errorf("%s: Grid %d x %d after a Detect that located nothing, want 0 x 0", next.name, gx, gy)
		}
	}
}
