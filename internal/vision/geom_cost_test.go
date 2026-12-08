package vision

import (
	"fmt"
	"math"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/platten/qrvideotransfer/internal/video"
)

// geomDetectOnce times one Detect of f with brightness plane y, and fails unless the code is not
// located (hostile) or located (otherwise).
func geomDetectOnce(t *testing.T, d *FinderDetector, f *video.Frame, y []uint16, hostile bool) time.Duration {
	t.Helper()
	f.Y = y
	start := time.Now()
	_, ok := d.Detect(f, nil)
	el := time.Since(start)
	if ok == hostile {
		t.Fatalf("located %v, want %v", ok, !hostile)
	}
	return el
}

// TestGeomPairRatios: each hostile run is set against the mean of the real-code runs either side
// of it, and the median of those ratios is taken. A burst of load on a few hostile runs or on a few
// real-code runs moves the extremes, not the median; a steady ratio comes back exactly.
func TestGeomPairRatios(t *testing.T) {
	ms := func(v ...float64) []time.Duration {
		d := make([]time.Duration, len(v))
		for i, x := range v {
			d[i] = time.Duration(x * float64(time.Millisecond))
		}
		return d
	}
	for _, k := range []struct {
		real, hostile []time.Duration
		lo, med, hi   float64
	}{
		// Steady: every ratio 12.
		{ms(25, 25, 25, 25, 25, 25), ms(300, 300, 300, 300, 300), 12, 12, 12},
		// Neighbours differ: 300 against the mean of 20 and 30 is 12.
		{ms(20, 30, 20, 30), ms(300, 300, 300), 12, 12, 12},
		// One hostile run slowed by load (600) and one real-code run sped up by a quiet moment (15,
		// so its two neighbours read 300/20 = 15): the median stays 12.
		{ms(25, 25, 25, 25, 25, 25, 15, 25), ms(300, 600, 300, 300, 300, 300, 300), 12, 12, 24},
		// One real-code run slowed (75): its neighbours read 300/50 = 6; the median stays 12.
		{ms(25, 25, 75, 25, 25, 25), ms(300, 300, 300, 300, 300), 6, 12, 12},
	} {
		lo, med, hi := geomPairRatios(k.real, k.hostile)
		if math.Abs(lo-k.lo) > 1e-9 || math.Abs(med-k.med) > 1e-9 || math.Abs(hi-k.hi) > 1e-9 {
			t.Errorf("real %v, hostile %v: ratios %.3f / %.3f / %.3f, want %.3f / %.3f / %.3f", k.real, k.hostile, lo, med, hi, k.lo, k.med, k.hi)
		}
	}
}

// geomRecorder records a test's log and error lines, for TestGeomRatioReport.
type geomRecorder struct {
	testing.TB
	logs, errs []string
}

func (r *geomRecorder) Helper() {}
func (r *geomRecorder) Logf(format string, a ...any) {
	r.logs = append(r.logs, fmt.Sprintf(format, a...))
}
func (r *geomRecorder) Errorf(format string, a ...any) {
	r.errs = append(r.errs, fmt.Sprintf(format, a...))
}

// TestGeomRatioReport: a cost ratio over its bound fails the test natively; under emulation
// (QRVT_EMULATED=1) it is logged instead, with the phrase tools/dev platforms collects
// (emulationMarker there). A ratio within its bound does neither.
func TestGeomRatioReport(t *testing.T) {
	const marker = "logged rather than asserted under emulation"
	for _, k := range []struct {
		env        string
		ratio      float64
		logs, errs int
	}{
		{"", 7.5, 0, 1},
		{"1", 7.5, 1, 0},
		{"", 5.5, 0, 0},
		{"1", 5.5, 0, 0},
	} {
		t.Setenv("QRVT_EMULATED", k.env)
		r := &geomRecorder{TB: t}
		geomRatioReport(r, "case", k.ratio, 6)
		if len(r.logs) != k.logs || len(r.errs) != k.errs {
			t.Errorf("QRVT_EMULATED=%q, ratio %.1f over a bound of 6: logged %q, failed %q; want %d logged, %d failed", k.env, k.ratio, r.logs, r.errs, k.logs, k.errs)
			continue
		}
		if k.logs == 1 && (!strings.Contains(r.logs[0], marker) || !strings.Contains(r.logs[0], "7.50")) {
			t.Errorf("logged %q: want the ratio and %q", r.logs[0], marker)
		}
	}
}

// geomCostSkip skips a cost-ratio test under the race detector or in a coverage build: either
// instrumentation slows the hostile and the real-code runs unevenly, so the ratio measured is not
// the shipped detector's. Under coverage the noise case read 8.52 and 8.61 times against 8.99 and
// 8.92 without, pinned to 4 CPUs: a few per cent lenient. The tests assert the shipped build in
// the plain test steps and, on every CI runner, in the check job's "Hostile-cost ratios" step; in
// the coverage step they cost about 20 s of internal/vision's time pinned to 4 CPUs (DESIGN.md
// section 19), and the package's coverage without them is 98.2% (98.3% with them).
func geomCostSkip(t *testing.T) {
	t.Helper()
	if raceEnabled {
		t.Skip("a cost ratio: race instrumentation distorts it unevenly")
	}
	if testing.CoverMode() != "" {
		t.Skip("a cost ratio: coverage instrumentation distorts it unevenly; asserted without coverage, in CI's Hostile-cost ratios step")
	}
}

// geomCostRounds is how many hostile runs geomCostRatio times, each between two real-code runs.
const geomCostRounds = 15

// The cost-ratio tests' bounds, as docs/SECURITY.md section 9.1 states them
// (TestCostBoundsDocumented); TestDetectHostileGrid4K's is hostileGrid4KMost.
const (
	geomThreeMost      = 16       // TestDetectThreeHostile
	geomThree4KMost    = 6        // TestDetectThreeHostile4K
	geomGridMost       = 2        // TestDetectHostileGrid
	geomMirrored4KMost = 8        // TestDetectMirroredHostile4K
	geomCost4KAlloc    = 32 << 20 // bytes per Detect: the 4K tests and TestDetectThreeHostile
	// geomFirst4KAlloc bounds the first Detect of a fresh detector at 4K, which allocates the
	// detector's buffers besides: TestFirstDetectAlloc4K.
	geomFirst4KAlloc = 48 << 20
)

// geomPairRatios sets hostile run i against the mean of real-code runs i and i+1, the runs either
// side of it (real holds one more run than hostile), and returns the smallest, median and largest of
// those ratios.
func geomPairRatios(real, hostile []time.Duration) (lo, med, hi float64) {
	r := make([]float64, len(hostile))
	for i, h := range hostile {
		r[i] = float64(h) / (float64(real[i]+real[i+1]) / 2)
	}
	slices.Sort(r)
	return r[0], r[len(r)/2], r[len(r)-1]
}

// geomCostRatio asserts that a hostile frame's Detect takes at most most times a real code's of the
// same size, measured in the same process, and allocates at most limit bytes. The two are timed in
// turn, geomCostRounds hostile runs each between two real-code runs, and the ratio is the median of
// each hostile run's time over the mean of its two neighbours'. Neighbours see nearly the same load,
// and the median discards the pairs a burst of load upset. A ratio of the fastest runs did not
// hold: under load the short real-code run often finds a quiet moment the long hostile run does
// not, and in CI run 43967374482 that read 16.7 times where the machine's quiet ratio is 12.6. A
// ratio holds on slow and loaded runners alike, where a wall-clock bound does not. The callers run
// serially (no t.Parallel): the package's parallel tests would share the cores unevenly between
// the two runs of a pair.
//
// The real code is geomCostReference's: the slowest clockwise, four-finder legitimate frame of its
// size measured (legitimate mirrored captures cost up to about 7 times it; docs/SECURITY.md section
// 9.1).
//
// The callers skip with geomCostSkip under the race detector and in a coverage build. Under
// emulation the ratio is logged rather than asserted (geomRatioReport).
func geomCostRatio(t *testing.T, name string, real, hostile *video.Frame, hostilePlanes [][]uint16, most float64, limit uint64) {
	t.Helper()
	var dr, dh FinderDetector
	// Allocation, hostile runs only.
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := range len(hostilePlanes) * 2 {
		geomDetectOnce(t, &dh, hostile, hostilePlanes[i%len(hostilePlanes)], true)
	}
	runtime.ReadMemStats(&after)
	alloc := (after.TotalAlloc - before.TotalAlloc) / uint64(len(hostilePlanes)*2)
	realY := real.Y
	refs := []time.Duration{geomDetectOnce(t, &dr, real, realY, false)}
	var els []time.Duration
	for i := range geomCostRounds {
		els = append(els, geomDetectOnce(t, &dh, hostile, hostilePlanes[i%len(hostilePlanes)], true))
		refs = append(refs, geomDetectOnce(t, &dr, real, realY, false))
	}
	lo, ratio, hi := geomPairRatios(refs, els)
	t.Logf("%s: hostile Detect over its real-code neighbours, %d pairs: %.2f / %.2f / %.2f times (smallest / median / largest; fastest %v against %v), %.1f MB allocated",
		name, len(els), lo, ratio, hi, slices.Min(els), slices.Min(refs), float64(alloc)/(1<<20))
	if alloc > limit {
		t.Errorf("%s: %.1f MB allocated per Detect, want at most %.0f", name, float64(alloc)/(1<<20), float64(limit)/(1<<20))
	}
	geomRatioReport(t, name, ratio, most)
}

// emulated reports whether the test binary runs under user-mode emulation, as tools/dev platforms
// runs the linux/arm64 binaries (QRVT_EMULATED=1). Emulation slows the hostile and the real-code
// runs unevenly, so a cost ratio is logged rather than asserted there; the allocation bound and the
// refusal are still asserted.
func emulated() bool { return os.Getenv("QRVT_EMULATED") == "1" }

// geomRatioReport fails t when a cost ratio exceeds most, or under emulation logs it instead with
// the phrase tools/dev platforms collects.
func geomRatioReport(t testing.TB, name string, ratio, most float64) {
	t.Helper()
	if ratio <= most {
		return
	}
	if emulated() {
		t.Logf("%s: median %.2f times a real code's Detect, over the bound of %.0f, logged rather than asserted under emulation", name, ratio, most)
		return
	}
	t.Errorf("%s: median %.2f times a real code's Detect, want at most %.0f", name, ratio, most)
}

// Cost reference lens and fill (docs/SECURITY.md section 9.1). The reference of every cost ratio
// is the slowest clockwise, four-finder legitimate frame measured, the cheapest kind of legitimate
// frame (M7 measured mirrored and three-finder captures slower): the real code filmed by the
// ideal camera through a lens at the edge of the supported range, k1 = k2 = +geomLensMax, so that
// the header's lens search runs on to its later stages and the anchors are refitted, with the
// code filling 70% of the width so that its finders stay in the frame. Of the range's corners it
// is the slowest one located (both at -0.1 fold the image and are not a lens). Until the S2
// geometry fix the reference was the rendered frame itself, whose header reads through the first
// lens tried.
const geomCostFill = 0.7

// geomCostReference films code c through the cost reference's lens at the size of its rendered
// frames.
func geomCostReference(t *testing.T, c *geomCode) *video.Frame {
	t.Helper()
	r := c.input.Frames[0]
	cfg := geomConfig(t, "ideal", r.W, r.H)
	cfg.Geometry.Fill, cfg.Geometry.K1, cfg.Geometry.K2 = geomCostFill, geomLensMax, geomLensMax
	fs, _ := geomFilm(t, c, cfg, 0, 1, 7)
	return fs[0]
}
