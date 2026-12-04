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
}
