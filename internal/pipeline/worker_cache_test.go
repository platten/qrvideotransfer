package pipeline

import (
	"runtime"
	"testing"

	"github.com/platten/qrvideotransfer/internal/frame"
)

// TestWorkerGeometryCache (review 2, F2): SECURITY.md section 5 ("Vision workers per decode") sizes
// the vision workers at about 6 x width x height bytes and 4 MiB each: two captures of 16-bit
// planes, the second covering the reader's spare captures and the worker's detection scratch. The
// grid stage's memory is admitted separately, by the stage gate, per capture. Neither counts what a
// worker keeps between captures: captureWorker.geometry caches the geometry (layout and mapping) of
// the last two grids it located, and the worker's FinderDetector caches two layouts. A recording
// whose captures alternate between two grids within MaxDecodeGridCells, at 3840 x 2160, fills both
// caches in every worker. Here the two geometries alone are built as a located capture builds them
// and the memory a worker then keeps is measured against the model's allowance beyond the capture's
// own planes (3 w h + 4 MiB, as if all of the second capture's share were scratch).
func TestWorkerGeometryCache(t *testing.T) {
	if raceEnabled {
		t.Skip("allocation figures under the race detector are not the shipped build's")
	}
	const w, h = 3840, 2160
	key := func(gx uint16) params {
		return params{session: 1, gridX: gx, gridY: 1080, mod: 3, inner: 4, frames: 4}
	}
	for _, gx := range []uint16{1920, 1919} {
		if int(gx)*1080 > MaxDecodeGridCells {
			t.Fatalf("%d x 1080 is over the grid-cell limit", gx)
		}
		if err := key(gx).header().Validate(); err != nil {
			t.Fatal(err)
		}
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	var wk captureWorker
	for _, gx := range []uint16{1920, 1919, 1920, 1919} { // as alternating captures would
		if _, err := wk.geometry(key(gx)); err != nil {
			t.Fatal(err)
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	held := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	runtime.KeepAlive(&wk)
	allowance := workerBytes(w, h) - 3*int64(w)*int64(h)
	l, _ := frame.NewLayout(1920, 1080)
	t.Logf("%d geometries cached by one worker (%d data cells each, modulation 3): %.1f MiB held; the worker model's allowance beyond its capture %.1f MiB; workerBytes %.1f MiB",
		len(wk.geoms), len(l.DataCells()), float64(held)/(1<<20), float64(allowance)/(1<<20), float64(workerBytes(w, h))/(1<<20))
	if held > allowance {
		t.Errorf("one vision worker keeps %.1f MiB of geometry between captures, beyond the %.1f MiB the decode's memory model allows it for scratch (and its detector's cached layouts come on top)",
			float64(held)/(1<<20), float64(allowance)/(1<<20))
	}
}
