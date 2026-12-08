package pipeline

import (
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/platten/qrvideotransfer/internal/frame"
)

// workerCacheMost is what one vision worker may keep between captures beyond its capture and
// scratch, as SECURITY.md section 5 ("Vision workers per decode") states it: two geometries and
// its detector's two layouts, of grids at the grid-cell limit (79.6 MiB measured).
const workerCacheMost = 96 << 20

// TestWorkerGeometryCache (review 2, F2): SECURITY.md section 5 ("Vision workers per decode") sizes
// the vision workers at about 6 x width x height bytes and 4 MiB each: two captures of 16-bit
// planes, the second covering the reader's spare captures and the worker's detection scratch. The
// grid stage's memory is admitted separately, by the stage gate, per capture. Neither counts what a
// worker keeps between captures: captureWorker.geometry caches the geometry (layout and mapping) of
// the last two grids it located, and the worker's FinderDetector caches two layouts. A recording
// whose captures alternate between two grids within MaxDecodeGridCells, at 3840 x 2160, fills both
// caches in every worker. The review asserted that the two geometries fit the model's allowance
// beyond the capture's own planes (3 w h + 4 MiB, as if all of the second capture's share were
// scratch); they do not (61.2 MiB against 27.7). Counting them in workerBytes would cut an ordinary
// 4K decode from 6 workers to 2, so the section states them apart instead, outside the 640 MiB
// model and inside section 9.5's process figure, and this test holds the figure it states
// (workerCacheMost). Here the two geometries are built as a located capture builds them and the
// detector's two layouts as its confirmation builds them, and the memory then kept is measured.
func TestWorkerGeometryCache(t *testing.T) {
	if raceEnabled {
		t.Skip("allocation figures under the race detector are not the shipped build's")
	}
	for mod := uint8(1); mod <= 4; mod++ {
		key := func(gx uint16) params {
			return params{session: 1, gridX: gx, gridY: 1080, mod: mod, inner: 4, frames: 4}
		}
		if key(1920).header().Validate() != nil {
			continue
		}
		workerCache(t, mod, key)
	}
}

// TestWorkerCacheDocumented: the per-worker cache figure TestWorkerGeometryCache holds
// (workerCacheMost) is the one SECURITY.md section 5 states, read back from it, so that neither can
// change without the other.
func TestWorkerCacheDocumented(t *testing.T) {
	b, err := os.ReadFile("../../docs/SECURITY.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	i, j := strings.Index(doc, "\n## 5. "), strings.Index(doc, "\n## 6. ")
	if i < 0 || j < i {
		t.Fatal("SECURITY.md section 5 not found")
	}
	sec := strings.Join(strings.Fields(doc[i:j]), " ")
	m := regexp.MustCompile("stated as at most (\\d+) MiB \\(`TestWorkerGeometryCache`\\)").FindStringSubmatch(sec)
	if m == nil {
		t.Fatal("SECURITY.md section 5 no longer states the vision workers' cache figure")
	}
	if n, _ := strconv.Atoi(m[1]); n != workerCacheMost>>20 {
		t.Errorf("TestWorkerGeometryCache holds %d MiB, SECURITY.md section 5 states %d", workerCacheMost>>20, n)
	}
}

func workerCache(t *testing.T, mod uint8, key func(gx uint16) params) {
	const w, h = 3840, 2160
	for _, gx := range []uint16{1920, 1919} {
		if int(gx)*1080 > MaxDecodeGridCells {
			t.Fatalf("%d x 1080 is over the grid-cell limit", gx)
		}
		if err := key(gx).header().Validate(); err != nil {
			t.Fatal(err)
		}
	}
	var before, mid, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	var wk captureWorker
	for _, gx := range []uint16{1920, 1919, 1920, 1919} { // as alternating captures would
		if _, err := wk.geometry(key(gx)); err != nil {
			t.Fatal(err)
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&mid)
	var layouts []*frame.Layout // as the detector's layoutFor keeps them
	for _, gx := range []int{1920, 1919} {
		l, err := frame.NewLayout(gx, 1080)
		if err != nil {
			t.Fatal(err)
		}
		layouts = append(layouts, l)
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	geoms := int64(mid.HeapAlloc) - int64(before.HeapAlloc)
	held := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	runtime.KeepAlive(&wk)
	runtime.KeepAlive(layouts)
	allowance := workerBytes(w, h) - 3*int64(w)*int64(h)
	t.Logf("%d geometries cached by one worker (%d data cells each, modulation %d): %.1f MiB; with its detector's %d layouts %.1f MiB; the worker model's allowance beyond its capture %.1f MiB; workerBytes %.1f MiB; stated %d MiB",
		len(wk.geoms), len(layouts[0].DataCells()), mod, float64(geoms)/(1<<20), len(layouts), float64(held)/(1<<20),
		float64(allowance)/(1<<20), float64(workerBytes(w, h))/(1<<20), workerCacheMost>>20)
	if held > workerCacheMost {
		t.Errorf("one vision worker keeps %.1f MiB of geometry and layouts between captures, over the %d MiB SECURITY.md section 5 states",
			float64(held)/(1<<20), workerCacheMost>>20)
	}
}
