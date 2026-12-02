package vision

import (
	"slices"
	"testing"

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

// TestDetectMirrorIdentity: a capture that is not mirrored, located or not, gets from Detect
// exactly the quad, refusal and hidden corner it got before the mirrored attempt existed: on
// handheld and budget-android poses at the smallest finder modules, where many fail, and with the
// screen rolled, on a 16:9 and a square grid.
func TestDetectMirrorIdentity(t *testing.T) {
	codes := []*geomCode{geomModuleCode(t), geomNewCode(t, 120, 120, 4, 2, 4, 23)}
	located, failed := 0, 0
	for _, preset := range []string{"handheld", "budget-android"} {
		for k, c := range codes {
			cfg := geomModuleConfig(t, preset, 0.4) // 3.2 camera pixels per finder module
			if k == 1 {
				cfg = geomConfig(t, preset, 1280, 1280)
				cfg.Geometry.Fill = 0.35
			}
			cfg.Geometry.Roll = 20
			for i, p := range geomPoses(t, c, cfg, raceSize(16, 4), 950) {
				var on, off FinderDetector
				off.mirrorOff = true
				qa, oka := on.Detect(p.f, nil)
				qb, okb := off.Detect(p.f, nil)
				fa, ra := on.Refusal()
				fb, rb := off.Refusal()
				if qa != qb || oka != okb || fa != fb || ra != rb || on.hidden != off.hidden {
					t.Errorf("%s grid %d pose %d: %v %v %v %v %d, without the mirrored attempt %v %v %v %v %d",
						preset, k, i, qa, oka, fa, ra, on.hidden, qb, okb, fb, rb, off.hidden)
				}
				if oka {
					located++
				} else {
					failed++
				}
			}
		}
	}
	t.Logf("%d located, %d not", located, failed)
	if located == 0 || failed == 0 {
		t.Errorf("%d located, %d not: the test needs both", located, failed)
	}
}

// TestDetectMirroredHostile4K: the mirrored attempt's worst case at 4K. A real 480 x 270 code at 8
// pixels per cell, mirrored, whose four header copies claim 2047 x 1393, alternating with
// 2046 x 1393, inside the 1.5-pixel gate, so that its mirrored quad builds a layout and searches
// the anchors after the clockwise and three-finder searches have failed. It is never located; each
// Detect allocates at most 32 MB and takes at most 6 times as long as locating the real code, the
// bound of the clockwise case (TestDetectHostileGrid4K).
func TestDetectMirroredHostile4K(t *testing.T) {
	geomCostSkip(t)
	c := geomNewCode(t, 480, 270, 8, 2, 1, 37)
	var planes [][]uint16
	for _, gx := range []int{2047, 2046} {
		g := geomPlain(c, 0)
		g.Y = geomFakeCopies(t, c, gx, 1393, 0, 1, 2, 3)
		planes = append(planes, geomMirrored(g).Y)
	}
	geomCostRatio(t, "4K mirrored header at the gate", geomCostReference(t, c), geomPlain(c, 0), planes, 6, 32<<20)
}
