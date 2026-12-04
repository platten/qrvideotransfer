package pipeline

import (
	"slices"
	"testing"

	"github.com/platten/qrvideotransfer/internal/frame"
	"github.com/platten/qrvideotransfer/internal/video"
	"github.com/platten/qrvideotransfer/internal/vision"
)

// paintCopies returns a copy of f, a code frame of layout l at cell pixels a cell, with the listed
// header copies repainted to show h.
func paintCopies(f *video.Frame, l *frame.Layout, cell int, h frame.Header, copies ...int) *video.Frame {
	g := *f
	g.Y = slices.Clone(f.Y)
	bits := h.Encode()
	for _, cp := range copies {
		for s := range frame.HeaderSlots {
			v := uint16(16)
			if bits[s] {
				v = 235
			}
			r := l.Slot(frame.Corner(cp), s/4, s%4).Pixels(cell) //nolint:gosec // cp is 0..3
			for y := r.Min.Y; y < r.Max.Y; y++ {
				for x := r.Min.X; x < r.Max.X; x++ {
					g.Y[y*g.W+x] = v
				}
			}
		}
	}
	return &g
}

// TestSeeConfirmedGrid: the grid a capture's geometry is built from is one Detect confirmed. Header
// copies 0 and 1 of a 212 x 120 code at 4 pixels a cell claim 2047 x 1393, which implies about 0.4
// pixel a cell and fails the vision's 1.5-pixel gate: all four copies claiming it are not located.
// With copies 2 and 3 true, Detect locates the code through the true grid; the capture's geometry,
// and its key, must then be the true grid's, not the first header's.
func TestSeeConfirmedGrid(t *testing.T) {
	in, _ := writeInputs(t, 91, 2000)
	path, _ := encodeRaw(t, profile480(in))
	frames, _ := readFrames(t, video.NewRaw(), path)
	f := frames[0]
	var det vision.FinderDetector
	q, ok := det.Detect(f, nil)
	if !ok {
		t.Fatal("the plain frame is not located")
	}
	hs, ok := vision.SlotReader{}.Read(f, q)
	if !ok {
		t.Fatal("the plain frame's header is not read")
	}
	want := hs[0]
	l, err := frame.NewLayout(int(want.GridX), int(want.GridY))
	if err != nil {
		t.Fatal(err)
	}
	fake := want
	fake.GridX, fake.GridY = 2047, 1393
	if err := fake.Validate(); err != nil {
		t.Fatal(err)
	}
	if _, ok := (&vision.FinderDetector{}).Detect(paintCopies(f, l, 4, fake, 0, 1, 2, 3), nil); ok {
		t.Fatal("all four copies claiming 2047 x 1393 located: the fake grid passes the gate")
	}
	g := paintCopies(f, l, 4, fake, 0, 1)
	var det2 vision.FinderDetector
	q2, ok := det2.Detect(g, nil)
	if !ok {
		t.Fatal("copies 2 and 3 true: not located")
	}
	if hs, _ := (vision.SlotReader{}).Read(g, q2); len(hs) != 2 || hs[0].GridX != fake.GridX {
		t.Fatalf("headers %v, want the fake one first and the true one", hs)
	}
	var w captureWorker
	var r captureResult
	w.see(g, &r, func(*geometry, uint32, []int8) {})
	for _, gm := range w.geoms {
		if gm.key.gridX != want.GridX || gm.key.gridY != want.GridY {
			t.Errorf("a geometry was built for %d x %d, a grid Detect did not confirm (confirmed %d x %d)",
				gm.key.gridX, gm.key.gridY, want.GridX, want.GridY)
		}
	}
	if r.key.gridX != want.GridX || r.key.gridY != want.GridY || !r.located {
		t.Errorf("capture key %d x %d, located %v; want %d x %d, located", r.key.gridX, r.key.gridY, r.located,
			want.GridX, want.GridY)
	}
	// Scan's callers read the first header (calibrate read, the diagnostics' sample): it is the one
	// that keyed the capture, the forged one after it.
	if len(r.headers) != 2 || r.headers[0] != want || r.headers[1].GridX != fake.GridX {
		t.Errorf("headers %v, want the true one first and the forged one", r.headers)
	}
}

// forgedFrames encodes a transfer with the 480 profile (a 212 x 120 grid at 4 pixels a cell) and
// returns its frames, each with the listed header copies repainted to claim the grid of each of
// grids in turn, the frame's own header otherwise; with the true frames, the layout and the
// inputs' hashes.
func forgedFrames(t *testing.T, copies []int, grids ...[2]uint16) (forged, plain []*video.Frame, l *frame.Layout,
	want map[string][32]byte) {
	t.Helper()
	in, want := writeInputs(t, 93, 6000)
	path, _ := encodeRaw(t, profile480(in))
	plain, _ = readFrames(t, video.NewRaw(), path)
	for i, f := range plain {
		var det vision.FinderDetector
		q, ok := det.Detect(f, nil)
		if !ok {
			t.Fatalf("frame %d is not located", i)
		}
		hs, _ := vision.SlotReader{}.Read(f, q)
		if len(hs) != 1 {
			t.Fatalf("frame %d: headers %v", i, hs)
		}
		if l == nil {
			var err error
			if l, err = frame.NewLayout(int(hs[0].GridX), int(hs[0].GridY)); err != nil {
				t.Fatal(err)
			}
		}
		h := hs[0]
		h.GridX, h.GridY = grids[i%len(grids)][0], grids[i%len(grids)][1]
		if err := h.Validate(); err != nil {
			t.Fatal(err)
		}
		forged = append(forged, paintCopies(f, l, 4, h, copies...))
	}
	return forged, plain, l, want
}

// mirrorFrame returns f mirrored left to right, as a front camera films it.
func mirrorFrame(f *video.Frame) *video.Frame {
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

// coverFinder returns a copy of f, a code frame of layout l at cell pixels a cell, with the finder
// at corner k covered by a white disc of 12 cells' radius.
func coverFinder(f *video.Frame, l *frame.Layout, cell int, k frame.Corner) *video.Frame {
	g := *f
	g.Y = slices.Clone(f.Y)
	gx, gy := float64(l.GridX()), float64(l.GridY())
	c0 := 4.5 * gy / 135
	cx, cy := c0, c0
	if k == frame.TopRight || k == frame.BottomRight {
		cx = gx - c0
	}
	if k == frame.BottomLeft || k == frame.BottomRight {
		cy = gy - c0
	}
	cx, cy, r := cx*float64(cell), cy*float64(cell), 12*float64(cell)
	for y := range g.H {
		for x := range g.W {
			if dx, dy := float64(x)+0.5-cx, float64(y)+0.5-cy; dx*dx+dy*dy <= r*r {
				g.Y[y*g.W+x] = 235
			}
		}
	}
	return &g
}

// TestDecodeForgedCopy: a transfer whose every frame has header copy 0 forged to claim a 1000 x 565
// grid (about 0.85 pixel a cell, failing the 1.5-pixel gate) decodes byte-identically, through the
// four-finder path, the mirrored path and the three-finder path (the bottom-right finder covered):
// every capture is located through the true grid and keyed on it.
func TestDecodeForgedCopy(t *testing.T) {
	forged, _, l, want := forgedFrames(t, []int{0}, [2]uint16{1000, 565})
	for _, path := range []struct {
		name  string
		frame func(*video.Frame) *video.Frame
	}{
		{"four finders", func(f *video.Frame) *video.Frame { return f }},
		{"mirrored", mirrorFrame},
		{"three finders", func(f *video.Frame) *video.Frame { return coverFinder(f, l, 4, frame.BottomRight) }},
	} {
		var frames []*video.Frame
		for _, f := range forged {
			frames = append(frames, path.frame(f))
		}
		out, _, err := decodeTo(t, writeRaw(t, frames, 12))
		if err != nil {
			t.Errorf("%s: %v", path.name, err)
			continue
		}
		checkOutput(t, out, want)
	}
}

// TestSeeRotatingForgedGrids: captures whose header copy 0 claims, in turn, a 300 x 120 grid (inside
// the 1.5-pixel gate), a 1000 x 565 grid and a 2047 x 1393 grid (both outside it) never make a worker
// build a geometry for any grid but the true one. A geometry built goes first in the worker's cache,
// which is checked after every capture; each capture is located and keyed on the true grid.
func TestSeeRotatingForgedGrids(t *testing.T) {
	forged, _, l, _ := forgedFrames(t, []int{0}, [2]uint16{300, 120}, [2]uint16{1000, 565}, [2]uint16{2047, 1393})
	var w captureWorker
	for i, f := range forged[:min(len(forged), 9)] {
		var r captureResult
		w.see(f, &r, func(*geometry, uint32, []int8) {})
		for _, g := range w.geoms {
			if int(g.key.gridX) != l.GridX() || int(g.key.gridY) != l.GridY() {
				t.Errorf("capture %d: a geometry for %d x %d was built", i, g.key.gridX, g.key.gridY)
			}
		}
		if !r.located || int(r.key.gridX) != l.GridX() || int(r.key.gridY) != l.GridY() {
			t.Errorf("capture %d: located %v, key %d x %d", i, r.located, r.key.gridX, r.key.gridY)
		}
	}
}
