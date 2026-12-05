package vision

import (
	"runtime"
	"testing"
)

// TestFirstDetectAlloc4K (review 2, F1): SECURITY.md section 9.1 (finder detection) said a Detect's
// memory "grows with the image and stays under 32 MB" (geomCost4KAlloc). The cost tests check that
// bound only as a mean over several Detects of one detector, which spreads the first call's buffers
// over the later calls; the first, measured alone, allocated about 42 MB. The section now states
// the first Detect's bound apart, 48 MB at 4K (geomFirst4KAlloc), and 32 MB for every later one.
// Here each Detect is the first of a fresh detector, as it is for every vision worker of a decode,
// on a 3840 x 2160 capture of a real 480 x 270 code whose four header copies claim a grid within
// MaxGridCells that passes the 1.5-pixel gate. One such Detect is measured alone, and the bytes it
// leaves reachable in the detector (its buffers and cached layouts) too.
func TestFirstDetectAlloc4K(t *testing.T) {
	if raceEnabled {
		t.Skip("allocation figures under the race detector are not the shipped build's")
	}
	c := geomNewCode(t, 480, 270, 8, 2, 1, 46)
	for _, claim := range [][2]int{{2047, 1012}, {1920, 1080}} {
		f := geomPlain(c, 0)
		f.Y = geomFakeCopies(t, c, claim[0], claim[1], 0, 1, 2, 3)
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		d := new(FinderDetector)
		if _, ok := d.Detect(f, nil); ok {
			t.Fatalf("%d x %d: located", claim[0], claim[1])
		}
		runtime.ReadMemStats(&after)
		alloc := after.TotalAlloc - before.TotalAlloc
		runtime.GC()
		var kept runtime.MemStats
		runtime.ReadMemStats(&kept)
		retained := int64(kept.HeapAlloc) - int64(before.HeapAlloc)
		runtime.KeepAlive(d)
		runtime.KeepAlive(f)
		t.Logf("%d x %d claim: first Detect of a fresh detector allocated %.1f MB; %.1f MB still held by the detector (%d cached layouts)",
			claim[0], claim[1], float64(alloc)/(1<<20), float64(retained)/(1<<20), len(d.layouts))
		if alloc > geomFirst4KAlloc {
			t.Errorf("%d x %d claim: the first Detect allocated %.1f MB, over the %d MB SECURITY.md section 9.1 states",
				claim[0], claim[1], float64(alloc)/(1<<20), geomFirst4KAlloc>>20)
		}
	}
}
