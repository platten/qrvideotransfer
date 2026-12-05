package vision

import (
	"fmt"
	"slices"
	"testing"

	"github.com/platten/qrvideotransfer/internal/frame"
	"github.com/platten/qrvideotransfer/internal/video"
)

// geomMirrorPlane mirrors a w x h plane left to right in place.
func geomMirrorPlane(p []uint16, w, h int) {
	for y := range h {
		slices.Reverse(p[y*w : (y+1)*w])
	}
}

// geomMirrored returns a copy of f mirrored left to right, brightness and colour planes alike.
func geomMirrored(f *video.Frame) *video.Frame {
	g := *f
	g.Y, g.Cb, g.Cr = slices.Clone(f.Y), slices.Clone(f.Cb), slices.Clone(f.Cr)
	geomMirrorPlane(g.Y, f.W, f.H)
	geomMirrorPlane(g.Cb, f.W/2, f.H/2)
	geomMirrorPlane(g.Cr, f.W/2, f.H/2)
	return &g
}

// TestDetectMirroredLast: the mirrored quads are tried last, within what the clockwise quads left
// of detectQuads confirmations on the last scan. With that budget spent, a mirror image is not
// located; with one confirmation left, it is, and the four-finder confirmations on the scan never
// exceed detectQuads. A mirror image whose four header copies are blank is not located either.
func TestDetectMirroredLast(t *testing.T) {
	c := geomNewCode(t, 212, 120, 4, 2, 1, 22)
	f := geomMirrored(geomPlain(c, 0))
	var d FinderDetector
	want, ok := d.Detect(f, nil)
	if !ok || d.tried < 1 || d.tried > detectQuads {
		t.Fatalf("located %v after %d confirmations, want located within %d", ok, d.tried, detectQuads)
	}
	v, _ := geomView(f)
	d.tried = detectQuads
	if _, ok := d.mirrored(f, &v); ok {
		t.Error("located with the budget spent")
	}
	d.tried = detectQuads - 1
	if q, ok := d.mirrored(f, &v); !ok || q != want || d.tried != detectQuads {
		t.Errorf("one confirmation left: %v %v after %d, want %v", q, ok, d.tried, want)
	}
	blank := geomPlain(c, 0)
	for cp := range 4 {
		for s := range 236 {
			geomPaintSlot(c, blank, cp, s, 126)
		}
	}
	if _, ok := d.Detect(geomMirrored(blank), nil); ok || d.tried > detectQuads {
		t.Errorf("blank headers: located %v after %d confirmations", ok, d.tried)
	}
}

// geomFinderLattice returns a 1280 x 1280 mid-grey brightness frame, scanned once (it is at most
// 1280 pixels wide), with finder patterns of 5-pixel modules drawn at the corners of a 600-pixel
// square, copies copies at each corner, 70 pixels apart: copies^4 quads of either orientation pass
// the geometric checks (FORMAT.md section 4.1: on a square the mirror image passes them too), and
// none has a header.
func geomFinderLattice(copies int) *video.Frame {
	const w, m = 1280, 5
	f := &video.Frame{W: w, H: w, Bits: 8, Y: make([]uint16, w*w)}
	for i := range f.Y {
		f.Y[i] = 126
	}
	draw := func(cx, cy int, c frame.Corner) {
		for my := -1; my < 8; my++ {
			for mx := -1; mx < 8; mx++ {
				dark := frame.SeparatorDark(c)
				if mx >= 0 && my >= 0 && mx < 7 && my < 7 {
					dark = frame.FinderModuleDark(c, mx, my)
				}
				v := uint16(235)
				if dark {
					v = 16
				}
				for y := range m {
					for x := range m {
						f.Y[(cy+(my-3)*m-m/2+y)*w+cx+(mx-3)*m-m/2+x] = v
					}
				}
			}
		}
	}
	for k := range copies {
		draw(300+70*k, 300, frame.TopLeft)
		draw(900+70*k, 300, frame.TopRight)
		draw(300+70*k, 900, frame.BottomLeft)
		draw(900+70*k, 900, frame.BottomRight)
	}
	return f
}

// geomMoustacheDecoyPoses films n handheld poses, through the moustache lens at 1280 x 720 with
// the code filling 0.9 of the width, of a 212 x 120 code carrying, in every frame, an inverted copy
// of its top-left finder and separator 6 cells inward along the diagonal: a second inverted
// candidate, so more quads of either orientation.
func geomMoustacheDecoyPoses(t *testing.T, n int) []*video.Frame {
	t.Helper()
	c := geomNewCode(t, 212, 120, 4, 2, 4, 27)
	r := c.layout.Separator(frame.TopLeft).Pixels(c.pitch)
	d := 6 * c.pitch
	for _, f := range c.input.Frames {
		src := slices.Clone(f.Y)
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				f.Y[(y+d)*f.W+x+d] = 16 + 235 - src[y*f.W+x]
			}
		}
	}
	var out []*video.Frame
	for _, p := range geomPoses(t, c, geomMoustache(t, "handheld", 1280, 720, 0.9), n, 960) {
		out = append(out, p.f)
	}
	return out
}

// geomTraceOrder checks the order of d's last-scan confirmations (FinderDetector.trace): the
// clockwise four-finder quads, then the three-finder candidates, then the mirrored quads, and at
// most detectQuads four-finder quads. It returns the counts of each.
func geomTraceOrder(t *testing.T, name string, d *FinderDetector) (cw, three, mirrored int) {
	t.Helper()
	stage := 0
	for _, e := range d.trace {
		s := map[byte]int{traceClockwise: 0, traceThree: 1, traceMirrored: 2}[e]
		if s < stage {
			t.Errorf("%s: confirmations in the order %q, want clockwise, three-finder, then mirrored", name, d.trace)
			break
		}
		stage = s
	}
	for _, e := range d.trace {
		switch e {
		case traceClockwise:
			cw++
		case traceThree:
			three++
		default:
			mirrored++
		}
	}
	if cw+mirrored > detectQuads {
		t.Errorf("%s: %d four-finder confirmations on the last scan (%q), want at most %d", name, cw+mirrored, d.trace, detectQuads)
	}
	return cw, three, mirrored
}

// TestDetectMirrorIdentity: a capture that is not mirrored, located or not, gets from Detect
// exactly the quad, refusal and hidden corner it got before the mirrored attempt existed, and the
// last scan confirms clockwise quads, then three-finder candidates, then mirrored quads, at most
// detectQuads four-finder quads in all. On handheld and budget-android poses at the smallest finder
// modules, where many fail, and with the screen rolled, on a 16:9 and a square grid; on handheld
// moustache-lens poses with a decoy finder; and on finder lattices whose clockwise and mirrored
// quads together exceed detectQuads.
func TestDetectMirrorIdentity(t *testing.T) {
	type shot struct {
		name string
		f    *video.Frame
	}
	var shots []shot
	codes := []*geomCode{geomModuleCode(t), geomNewCode(t, 120, 120, 4, 2, 4, 23)}
	for _, preset := range []string{"handheld", "budget-android"} {
		for k, c := range codes {
			cfg := geomModuleConfig(t, preset, 0.4) // 3.2 camera pixels per finder module
			if k == 1 {
				cfg = geomConfig(t, preset, 1280, 1280)
				cfg.Geometry.Fill = 0.35
			}
			cfg.Geometry.Roll = 20
			for i, p := range geomPoses(t, c, cfg, raceSize(16, 4), 950) {
				shots = append(shots, shot{fmt.Sprintf("%s grid %d pose %d", preset, k, i), p.f})
			}
		}
	}
	for i, p := range geomMoustacheDecoyPoses(t, raceSize(8, 2)) {
		shots = append(shots, shot{fmt.Sprintf("moustache decoy pose %d", i), p})
	}
	for _, n := range []int{1, 2} {
		shots = append(shots, shot{fmt.Sprintf("lattice of %d", n), geomFinderLattice(n)})
	}
	located, failed, both, threeThen := 0, 0, 0, 0
	for _, s := range shots {
		var on, off FinderDetector
		on.trace, off.mirrorOff = []byte{}, true
		qa, oka := on.Detect(s.f, nil)
		qb, okb := off.Detect(s.f, nil)
		fa, ra := on.Refusal()
		fb, rb := off.Refusal()
		if qa != qb || oka != okb || fa != fb || ra != rb || on.hidden != off.hidden {
			t.Errorf("%s: %v %v %v %v %d, without the mirrored attempt %v %v %v %v %d",
				s.name, qa, oka, fa, ra, on.hidden, qb, okb, fb, rb, off.hidden)
		}
		cw, three, mirrored := geomTraceOrder(t, s.name, &on)
		if cw > 0 && (mirrored > 0 || cw == detectQuads) {
			both++ // clockwise quads, and mirrored ones tried or left out for want of budget
		}
		if three > 0 && mirrored > 0 {
			threeThen++
		}
		if oka {
			located++
		} else {
			failed++
		}
	}
	t.Logf("%d located, %d not; %d with clockwise and mirrored candidates, %d with three-finder and mirrored", located, failed, both, threeThen)
	if located == 0 || failed == 0 || both == 0 || threeThen == 0 {
		t.Error("the test needs captures located and not, and captures confirming clockwise, three-finder and mirrored quads")
	}
}

// TestDetectMirroredBudget: on a finder lattice of 16 clockwise and 16 mirrored candidates, none
// with a header, one scan confirms exactly detectQuads four-finder quads, all clockwise: the
// clockwise ones count against the budget the mirrored ones share.
func TestDetectMirroredBudget(t *testing.T) {
	d := FinderDetector{trace: []byte{}}
	if _, ok := d.Detect(geomFinderLattice(2), nil); ok {
		t.Fatal("a lattice without headers was located")
	}
	if cw, _, mirrored := geomTraceOrder(t, "lattice of 2", &d); cw != detectQuads || mirrored != 0 {
		t.Errorf("%d clockwise and %d mirrored confirmations (%q), want %d and 0", cw, mirrored, d.trace, detectQuads)
	}
}

// TestDetectTraceOff: a detector whose trace was not set, as every production detector, records
// nothing: the trace costs it no allocation and no work beyond a nil check.
func TestDetectTraceOff(t *testing.T) {
	var d FinderDetector
	if _, ok := d.Detect(geomFinderLattice(2), nil); ok {
		t.Fatal("a lattice without headers was located")
	}
	if d.trace != nil {
		t.Errorf("trace %q recorded without being set", d.trace)
	}
}

// TestDetectMirroredRefusal: a mirrored attempt that confirms nothing leaves the refusal, and the
// gate's flag, as the search before it set them, although it read a header.
func TestDetectMirroredRefusal(t *testing.T) {
	c := geomNewCode(t, 212, 120, 4, 2, 1, 24)
	blank := geomPlain(c, 0)
	for cp := range 4 {
		for s := range frame.HeaderSlots {
			geomPaintSlot(c, blank, cp, s, 126)
		}
	}
	f := geomMirrored(blank)
	var d FinderDetector
	if _, ok := d.Detect(f, nil); ok {
		t.Fatal("blank headers located")
	}
	v, _ := geomView(f)
	want := frame.HeaderError{Reason: frame.HeaderVersion, Header: frame.Header{Version: 9}}
	d.finders, d.reject, d.gateFailed, d.tried, d.trace = false, want, true, 0, []byte{}
	if _, ok := d.mirrored(f, &v); ok {
		t.Fatal("blank headers located")
	}
	if len(d.trace) == 0 {
		t.Fatal("no mirrored quad was confirmed; the test needs one")
	}
	if d.finders || d.reject != want || !d.gateFailed {
		t.Errorf("after the mirrored attempt: finders %v, reject %+v, gate %v; want false, %+v, true", d.finders, d.reject, d.gateFailed, want)
	}
}

// TestDetectMirroredAfterThree: the mirrored attempt comes after the three-finder path. A capture
// that shows a code with its bottom-right finder hidden above a complete mirrored code gets the
// first code's quad, located from three finders, not the mirrored one.
func TestDetectMirroredAfterThree(t *testing.T) {
	a, b := geomNewCode(t, 212, 120, 4, 2, 1, 25), geomNewCode(t, 212, 120, 4, 2, 1, 26)
	fa, fb := geomPlain(a, 0), geomMirrored(geomPlain(b, 0))
	want := geomPlainQuad(a)
	geomPaintDisc(fa, want.Centres[3].X, want.Centres[3].Y, 12*float64(a.pitch), 235)
	const w, h, gap = 1280, 1000, 520
	f := &video.Frame{W: w, H: h, Bits: 8, Y: make([]uint16, w*h)}
	for i := range f.Y {
		f.Y[i] = 126
	}
	for y := range fa.H {
		copy(f.Y[y*w:], fa.Y[y*fa.W:(y+1)*fa.W])
		copy(f.Y[(y+gap)*w:], fb.Y[y*fb.W:(y+1)*fb.W])
	}
	d := FinderDetector{trace: []byte{}}
	q, ok := d.Detect(f, nil)
	if !ok || d.hidden != 3 {
		t.Fatalf("located %v with corner %d hidden (confirmations %q), want the first code from three finders", ok, d.hidden, d.trace)
	}
	for k := range 4 {
		if e := geomDist(q.Centres[k], want.Centres[k]); e > want.Module {
			t.Errorf("centre %d at %v, want %v (confirmations %q)", k, q.Centres[k], want.Centres[k], d.trace)
		}
	}
	if !slices.Contains(d.trace, traceThree) {
		t.Errorf("confirmations %q: no three-finder candidate", d.trace)
	}
	geomTraceOrder(t, "two codes", &d)
}

// TestDetectMirroredHostile4K: the mirrored attempt's worst case at 4K. A real 480 x 270 code at 8
// pixels per cell, mirrored, whose four header copies claim, call by call, each grid of
// hostileMirrored4KClaims (1600 x 720 and its neighbours, the costliest on the mirrored path in M7's
// sweep, 5.20 times the cost reference), inside the 1.5-pixel gate and MaxGridCells, so that its
// mirrored quad builds a layout and searches the anchors after the clockwise and three-finder
// searches have failed. Three claims, more than layoutFor keeps, so that every call rebuilds its
// layout. It is never located; each Detect allocates at most 32 MB and takes at most
// geomMirrored4KMost times as long as locating the cost reference (docs/SECURITY.md section 9.1).
func TestDetectMirroredHostile4K(t *testing.T) {
	geomCostSkip(t)
	c := geomNewCode(t, 480, 270, 8, 2, 1, 37)
	var planes [][]uint16
	for _, p := range hostileClaimPlanes(t, c, hostileMirrored4KClaims) {
		g := geomPlain(c, 0)
		g.Y = p
		planes = append(planes, geomMirrored(g).Y)
	}
	geomCostRatio(t, "4K mirrored header at the gate, 1600 x 720 cycled", geomCostReference(t, c), geomPlain(c, 0), planes,
		geomMirrored4KMost, geomCost4KAlloc)
}
