package vision

import (
	"testing"

	"github.com/platten/qrvideotransfer/internal/frame"
)

// geomFakeCopies returns a rendered frame of c whose listed header copies are repainted to claim a
// gridX x gridY grid, the rest of the header unchanged.
func geomFakeCopies(t *testing.T, c *geomCode, gridX, gridY int, copies ...int) []uint16 {
	t.Helper()
	f := geomPlain(c, 0)
	h := c.headers[0]
	h.GridX, h.GridY = uint16(gridX), uint16(gridY)
	if err := h.Validate(); err != nil {
		t.Fatal(err)
	}
	bits := h.Encode()
	for _, cp := range copies {
		for s := range frame.HeaderSlots {
			v := uint16(16)
			if bits[s] {
				v = 235
			}
			geomPaintSlot(c, f, cp, s, v)
		}
	}
	return f.Y
}

// TestConfirmsTolerance: on a 240 x 135 grid, whose finder module is one cell, a visible finder
// 0.6 module off is rejected and one 0.3 module off is confirmed: the tolerance is the smaller of
// one cell and half a module.
func TestConfirmsTolerance(t *testing.T) {
	c := geomNewCode(t, 240, 135, 8, 2, 1, 35)
	f := geomPlain(c, 0)
	v, _ := geomView(f)
	for _, tc := range []struct {
		by float64
		ok bool
	}{{0.3, true}, {0.6, false}} {
		q := geomPlainQuad(c)
		q.Centres[frame.TopRight].X -= tc.by * q.Module
		var d FinderDetector
		if got := d.confirms(f, &v, q); got != tc.ok {
			t.Errorf("finder %.1f module off: confirmed %v, want %v", tc.by, got, tc.ok)
		}
	}
}

// TestFitFinderOff: with a finder 0.8 cell off on a 240 x 135 grid, Fit no longer pulls the mesh
// corner after it: once eight or more anchors are located the finders leave the refit, and the
// mesh error stays within 0.15 cell (it was up to 0.43).
func TestFitFinderOff(t *testing.T) {
	c := geomNewCode(t, 240, 135, 8, 2, 1, 36)
	f := geomPlain(c, 0)
	q := geomPlainQuad(c)
	q.Centres[frame.TopLeft].X += 0.8 * q.Module
	q.Centres[frame.TopLeft].Y += 0.3 * q.Module
	m, _, err := MeshFitter{}.Fit(f, q, c.layout)
	if err != nil {
		t.Fatal(err)
	}
	if e := geomMeshError(c, m); e > 0.15 {
		t.Errorf("mesh error %.3f cell with a finder 0.8 cell off, want at most 0.15", e)
	}
}

// hostileGrid4KCases are TestDetectHostileGrid4K's claims, each case cycled call by call. Cost
// follows a claim's implied pitch against the real code's cells, not its cell count: the anchor
// search gives up after confirmGiveUp tries only while fewer than confirmMinAnchors are located,
// and some pitches find that many false saddles early, after which every anchor is tried
// (docs/SECURITY.md section 9.1). 1600 x 720 was the costliest clockwise claim of M7's sweep of 4K
// claims, each cycled over three (6.55 times the cost reference, pinned to 4 CPUs); 2047 x 1012,
// the most cells within MaxGridCells at the widest grid, allocates the most. Three claims per
// case, more than layoutFor keeps (confirmMaxLayouts), so that the cache never hides a layout's
// rebuild. Every claim passes the 1.5-pixel gate (TestHostileClaimsAtTheGate).
var hostileGrid4KCases = []struct {
	name   string
	claims [][2]int
}{
	{"4K header at the gate, 1600 x 720 cycled", [][2]int{{1600, 720}, {1599, 720}, {1598, 720}}},
	{"4K header at the gate, 2047 x 1012 cycled", [][2]int{{2047, 1012}, {2046, 1012}, {2045, 1012}}},
}

// hostileGrid4KMost is TestDetectHostileGrid4K's bound on the median cost ratio, for both cases:
// the costliest claim measured, 1600 x 720 cycled, read a median of 6.55 (pairs 6.00 to 6.83)
// pinned to 4 CPUs, and the CI runners read about 1.05 times that machine's ratios
// (docs/SECURITY.md section 9.1).
const hostileGrid4KMost = 10

// hostileMirrored4KClaims and hostileThree4KClaims are the claims TestDetectMirroredHostile4K and
// TestDetectThreeHostile4K cycle: the costliest of M7's sweep on each path (5.20 and 4.01 times the
// cost reference), three each so that the layout cache never spares a rebuild.
var (
	hostileMirrored4KClaims = [][2]int{{1600, 720}, {1599, 720}, {1598, 720}}
	hostileThree4KClaims    = [][2]int{{1600, 900}, {1599, 900}, {1598, 900}}
)

// hostileGateClaims are the claims of TestDetectHostileGrid's second case at 848 x 480: within
// MaxGridCells, refused by the 1.5-pixel gate alone (about 0.85 pixel a cell).
var hostileGateClaims = [][2]int{{1000, 565}, {999, 565}}

// hostileClaimPlanes returns the brightness planes of code c's rendered frame with all four header
// copies claiming each grid of claims in turn, after checking that each claim passes the 1.5-pixel
// gate on the frame's quad (a layout is built for it) and is within MaxGridCells.
func hostileClaimPlanes(t *testing.T, c *geomCode, claims [][2]int) [][]uint16 {
	t.Helper()
	v, _ := geomView(geomPlain(c, 0))
	var planes [][]uint16
	for _, g := range claims {
		var d FinderDetector
		if _, ok := d.locateGrid(&v, geomPlainQuad(c), []int{0, 1, 2, 3}, g[0], g[1]); !ok || g[0]*g[1] > MaxGridCells {
			t.Fatalf("the claim %d x %d: no layout built (gate failed: %v), or over MaxGridCells", g[0], g[1], d.gateFailed)
		}
		planes = append(planes, geomFakeCopies(t, c, g[0], g[1], 0, 1, 2, 3))
	}
	return planes
}

// TestDetectHostileGrid4K: the costliest claims measured inside the 1.5-pixel gate and
// MaxGridCells at 4K (docs/SECURITY.md section 9.1). A real 480 x 270 code at 8 pixels per cell
// whose four header copies claim, call by call, each grid of a case of hostileGrid4KCases in turn.
// Every claim passes the gate, so a layout is built and the anchors are searched, and a case cycles
// more claims than layoutFor keeps, so the layout is built afresh on every call. It is never
// located; each Detect allocates at most 32 MB and takes at most hostileGrid4KMost times as long as
// locating the real code in the same process.
func TestDetectHostileGrid4K(t *testing.T) {
	geomCostSkip(t)
	c := geomNewCode(t, 480, 270, 8, 2, 1, 37)
	ref := geomCostReference(t, c)
	for _, k := range hostileGrid4KCases {
		geomCostRatio(t, k.name, ref, geomPlain(c, 0), hostileClaimPlanes(t, c, k.claims), hostileGrid4KMost, geomCost4KAlloc)
	}
}

// TestHostileGrid4KClaims: each case of TestDetectHostileGrid4K cycles more distinct claims than
// layoutFor keeps (confirmMaxLayouts), each within MaxGridCells, so that every call of the cycle,
// as every frame of a hostile stream can, builds its layout afresh: a claim's layout is never the
// one its previous call built.
func TestHostileGrid4KClaims(t *testing.T) {
	for _, k := range hostileGrid4KCases {
		if len(k.claims) <= confirmMaxLayouts {
			t.Errorf("%s: %d claims, want more than layoutFor keeps (%d)", k.name, len(k.claims), confirmMaxLayouts)
		}
		var d FinderDetector
		built := map[[2]int]*frame.Layout{}
		for i := range 2 * len(k.claims) {
			g := k.claims[i%len(k.claims)]
			if g[0]*g[1] > MaxGridCells {
				t.Errorf("%s: the claim %d x %d exceeds MaxGridCells", k.name, g[0], g[1])
			}
			d.grids = d.grids[:0] // a new Detect, as detect starts one
			l, ok := d.layoutFor(g[0], g[1])
			if !ok {
				t.Fatalf("%s: no layout for %d x %d", k.name, g[0], g[1])
			}
			if prev, ok := built[g]; ok && prev == l {
				t.Errorf("%s: call %d reused the layout of %d x %d: the cycle does not rebuild it", k.name, i, g[0], g[1])
			}
			built[g] = l
		}
	}
}

// TestHeaderConflictingGrid: when copies 0 and 1 decode a header with the same frame index but
// another grid, Read returns both headers, and Detect still locates the code with its true grid
// from copies 2 and 3.
func TestHeaderConflictingGrid(t *testing.T) {
	c := geomNewCode(t, 240, 135, 8, 2, 1, 38)
	f := geomPlain(c, 0)
	f.Y = geomFakeCopies(t, c, 300, 135, 0, 1)
	hs, ok := SlotReader{}.Read(f, geomPlainQuad(c))
	if !ok || len(hs) != 2 {
		t.Fatalf("got %v %v, want the true header and the conflicting one", hs, ok)
	}
	var d FinderDetector
	q, ok := d.Detect(f, nil)
	if !ok {
		t.Fatal("not located")
	}
	want := geomPlainQuad(c)
	for k := range 4 {
		if geomDist(q.Centres[k], want.Centres[k]) > want.Module/2 {
			t.Errorf("centre %d at %v, want %v", k, q.Centres[k], want.Centres[k])
		}
	}
}
