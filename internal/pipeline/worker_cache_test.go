package pipeline

import (
	"math"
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
	m := regexp.MustCompile(rowVisionWorkers + "stated as at most (\\d+) MiB \\(`TestWorkerGeometryCache`\\)").FindStringSubmatch(sec)
	if m == nil {
		t.Fatal("SECURITY.md section 5 no longer states the vision workers' cache figure")
	}
	if n, _ := strconv.Atoi(m[1]); n != workerCacheMost>>20 {
		t.Errorf("TestWorkerGeometryCache holds %d MiB, SECURITY.md section 5 states %d", workerCacheMost>>20, n)
	}
	workerCacheDerived(t, sec, doc)
}

// workerCacheDerived (M8): the figures SECURITY.md derives from the vision workers' cache are
// checked against their derivation, so that a change to the cache figure, a measurement or the
// worker count cannot leave them behind. sec is section 5 with its white space collapsed and doc
// the whole document. Section 5: at most 576 MiB as stated, the 4K decode's workers (decodeWorkers)
// times workerCacheMost; about 480 MiB, those workers times the 79.6 MiB measured (6 x 79.6), to
// the nearest 10 MiB; about 560 MiB at 16 CPUs at 1920 x 1080, 16 workers (which decodeWorkers
// allows there) times the 35 MiB measured. Section 9.5: about 40 MiB a worker for the second
// geometry and layout, half the 79.6 MiB, to the nearest 10 MiB; about 240 MiB, the 4K decode's
// workers times that; and the process figure of about 2.1 GiB, the 1,917 MiB measured with a full
// store at the grid-cell limit plus those 240 MiB, to a tenth of a GiB. The measured figures (79.6
// and 35 MiB, 1,917 MiB) cannot be derived from the cache figure; they are read back as stated, the
// cache figures must be within workerCacheMost, and what is derived from them is checked.
func workerCacheDerived(t *testing.T, sec, doc string) {
	t.Helper()
	i, j := strings.Index(doc, "\n### 9.5 "), strings.Index(doc, "\n### 9.6 ")
	if i < 0 || j < i {
		t.Fatal("SECURITY.md section 9.5 not found")
	}
	res := strings.Join(strings.Fields(doc[i:j]), " ")
	num := func(where, text, re string, groups int) []float64 {
		t.Helper()
		m := regexp.MustCompile(re).FindStringSubmatch(text)
		if m == nil {
			t.Fatalf("SECURITY.md section %s no longer says %q", where, re)
		}
		var v []float64
		for _, s := range m[1 : 1+groups] {
			f, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", ""), 64)
			if err != nil {
				t.Fatalf("section %s: %q: %v", where, s, err)
			}
			v = append(v, f)
		}
		return v
	}
	// Section 9.5 states its figures in prose, not in a table: they are read in its memory bullet
	// only, from its label ("- **Memory: ...") to the next bullet.
	const label = "- **Memory: "
	if c := strings.Count(res, label); c != 1 {
		t.Fatalf("SECURITY.md section 9.5 has %d memory bullets (%q), want 1", c, label)
	}
	k := strings.Index(res, label)
	mem := res[k:]
	if e := strings.Index(mem[1:], " - **"); e >= 0 {
		mem = mem[:1+e]
	}
	const n = `([\d,]+(?:\.\d+)?)`
	measured := num("5", sec, rowVisionWorkers+"For two grids at the grid-cell limit that is "+n+" MiB a worker", 1)[0]
	s5 := num("5", sec, rowVisionWorkers+"about "+n+" MiB for the "+n+" workers of a 4K decode \\("+n+" x "+n+" MiB; at most "+n+" MiB as stated\\)", 5)
	hd := num("5", sec, rowVisionWorkers+"at 1920 x 1080 grids up to [\\d,]+ x [\\d,]+ pass the gate, about "+n+" MiB a worker by the same measure, so about "+n+" MiB at "+n+" CPUs", 3)
	s95 := num("9.5", mem, "a second geometry and layout, about "+n+" MiB a worker, about "+n+" MiB for 4K's "+n+" workers, so about "+n+" GiB with a full store", 4)
	full := num("9.5", mem, "for 4K captures at the grid-cell limit \\([\\d,]+ MiB, and "+n+" MiB with a full store\\)", 1)[0]
	process := num("9.5", mem, "^- \\*\\*Memory: qrvt's process may reach about "+n+" GiB of heap with a full store", 1)[0]
	stage := num("5", sec, rowGridStage+"\\*\\*What the process may reach\\*\\* is section 9.5's stated limit, about "+n+" GiB of heap with a full store", 1)[0]

	w4k, _ := decodeWorkers(1000, 3840, 2160)
	w1080, reduced := decodeWorkers(int(hd[2]), 1920, 1080)
	near := func(x, step float64) float64 { return math.Round(x/step) * step }
	most := float64(workerCacheMost >> 20)
	for _, c := range []struct {
		what      string
		doc, want float64
	}{
		{"section 5: the 4K decode's workers (480 MiB)", s5[1], float64(w4k)},
		{"section 5: the 4K decode's workers (6 x 79.6)", s5[2], float64(w4k)},
		{"section 5: the measured cache in 6 x 79.6", s5[3], measured},
		{"section 5: about 480 MiB, the 4K workers times the measured cache", s5[0], near(float64(w4k)*measured, 10)},
		{"section 5: at most 576 MiB, the 4K workers times the cache figure", s5[4], float64(w4k) * most},
		{"section 5: the workers at 16 CPUs at 1920 x 1080", hd[2], float64(w1080)},
		{"section 5: about 560 MiB at 16 CPUs, the workers times the 35 MiB measured", hd[1], hd[2] * hd[0]},
		{"section 9.5: about 40 MiB a worker, half the measured cache", s95[0], near(measured/2, 10)},
		{"section 9.5: the 4K decode's workers", s95[2], float64(w4k)},
		{"section 9.5: about 240 MiB, the 4K workers times 40 MiB", s95[1], s95[2] * s95[0]},
		{"section 9.5: about 2.1 GiB, the full store at the limit plus 240 MiB", s95[3], near((full+s95[1])/1024, 0.1)},
		{"section 9.5: the process figure", process, s95[3]},
		{"section 5: the process figure", stage, s95[3]},
	} {
		if math.Abs(c.doc-c.want) > 1e-9 {
			t.Errorf("%s: SECURITY.md states %g, its derivation gives %g", c.what, c.doc, c.want)
		}
	}
	if reduced {
		t.Errorf("SECURITY.md section 5 counts %g workers at 1920 x 1080, more than decodeWorkers allows there", hd[2])
	}
	for _, f := range []float64{measured, hd[0]} {
		if f > most {
			t.Errorf("SECURITY.md section 5 measures %g MiB a worker, over the %g MiB it states as the most", f, most)
		}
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
