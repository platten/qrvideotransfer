package vision

import "testing"

// TestHostileClaimsAtTheGate: the claims of the hostile cost-ratio tests are what those tests say
// they are (docs/SECURITY.md section 9.1), checked always, since the cost tests skip under the race
// detector and in a coverage build. Each 4K claim (TestDetectHostileGrid4K's cases,
// TestDetectMirroredHostile4K's and TestDetectThreeHostile4K's) is within MaxGridCells and passes
// the 1.5-pixel gate on a real 480 x 270 code at 8 pixels per cell, so a layout is built, and each
// set cycles more claims than layoutFor keeps; TestDetectHostileGrid's gate case at 848 x 480 is
// within MaxGridCells and refused by the gate alone.
func TestHostileClaimsAtTheGate(t *testing.T) {
	c := geomNewCode(t, 480, 270, 8, 2, 1, 37)
	v, _ := geomView(geomPlain(c, 0))
	sets := map[string][][2]int{
		"TestDetectMirroredHostile4K": hostileMirrored4KClaims,
		"TestDetectThreeHostile4K":    hostileThree4KClaims,
	}
	for _, k := range hostileGrid4KCases {
		sets["TestDetectHostileGrid4K, "+k.name] = k.claims
	}
	for name, claims := range sets {
		if len(claims) <= confirmMaxLayouts {
			t.Errorf("%s: %d claims, want more than layoutFor keeps (%d)", name, len(claims), confirmMaxLayouts)
		}
		for _, g := range claims {
			var d FinderDetector
			if _, ok := d.locateGrid(&v, geomPlainQuad(c), []int{0, 1, 2, 3}, g[0], g[1]); !ok || g[0]*g[1] > MaxGridCells {
				t.Errorf("%s: the claim %d x %d builds no layout (gate failed: %v) or exceeds MaxGridCells", name, g[0], g[1], d.gateFailed)
			}
		}
	}
	small := geomNewCode(t, 212, 120, 4, 2, 1, 26)
	sv, _ := geomView(geomPlain(small, 0))
	for _, g := range hostileGateClaims {
		var d FinderDetector
		if _, ok := d.locateGrid(&sv, geomPlainQuad(small), []int{0, 1, 2, 3}, g[0], g[1]); ok || !d.gateFailed || g[0]*g[1] > MaxGridCells {
			t.Errorf("TestDetectHostileGrid's gate case %d x %d at 848 x 480: located %v, gate failed %v; want refused by the gate alone",
				g[0], g[1], ok, d.gateFailed)
		}
	}
}
