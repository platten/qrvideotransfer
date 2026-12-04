package calib

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/platten/qrvideotransfer/internal/channel"
	"github.com/platten/qrvideotransfer/internal/frame"
	"github.com/platten/qrvideotransfer/internal/pipeline"
	"github.com/platten/qrvideotransfer/internal/video"
)

// maxOpen bounds the frames open at once in calibrate read: a frame two captures have passed
// without is decoded (finalise), so while a capture is added the open frames were all shown by it
// or by one of the two before it, and a capture shows at most four code frames, one per phase.
const maxOpen = 12

// segFigures returns, for segment s, what calibrate read counts against the soft-bit cap for its
// frame mappings, one per inner code (mappingBytes), and one code frame's soft bits with every inner
// code.
func segFigures(t *testing.T, s Segment) (maps, soft int64) {
	t.Helper()
	l, err := frame.NewLayout(s.GridX, s.GridY)
	if err != nil {
		t.Fatal(err)
	}
	mod, err := frame.LookupModulation(s.Mode)
	if err != nil {
		t.Fatal(err)
	}
	bits := len(l.DataCells()) * mod.BitsPerCell
	for _, id := range Inners {
		in, err := frame.LookupInner(id)
		if err != nil {
			t.Fatal(err)
		}
		maps += mappingBytes(bits)
		soft += int64(bits / in.Sent * in.Sent)
	}
	return maps, soft
}

// planFigures returns, for plan p, the frame mappings counted for all its segments and the largest
// code frame's soft bits of any.
func planFigures(t *testing.T, p Plan) (maps, soft int64) {
	t.Helper()
	for _, s := range p.Segments {
		m, f := segFigures(t, s)
		maps, soft = maps+m, max(soft, f)
	}
	return maps, soft
}

// newPlanAnalysis returns an analysis of plan w x h with soft-bit cap softCap (0: the default).
func newPlanAnalysis(t *testing.T, w, h int, softCap int64) (*analysis, Plan) {
	t.Helper()
	p, err := NewPlan(w, h)
	if err != nil {
		t.Fatal(err)
	}
	a := newAnalysis(AnalyzeConfig{softCap: softCap})
	a.plan, a.segs = &p, make([]segStats, len(p.Segments))
	return a, p
}

// mib formats bytes in MiB.
func mib(n int64) string { return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20)) }

// Every frame mapping calibrate read builds is counted in what it holds against the soft-bit cap,
// once, as 4 bytes per bit position and 8 KiB (mappingBytes), one per segment and inner code; a
// frame's soft bits are counted while it is open, and the mappings stay counted once it is decoded.
func TestMappingsCounted(t *testing.T) {
	a, p := newPlanAnalysis(t, 848, 480, 0)
	for si, s := range p.Segments {
		for k := range Inners {
			a.mapping(si, s, k)
			a.mapping(si, s, k)
		}
	}
	maps, _ := planFigures(t, p)
	if a.held != maps {
		t.Fatalf("%d bytes held for %d segments' mappings, want %d", a.held, len(p.Segments), maps)
	}
	s := p.Segments[0]
	_, soft := segFigures(t, s)
	m := a.mapping(0, s, 0)
	a.add(0, s, pipeline.Phase{Frame: s.FirstIndex, Soft: make([]int8, m.Bits())}, 0)
	if a.held != maps+soft || len(a.open) != 1 {
		t.Errorf("a frame open: %d bytes held, %d frames open, want %d and 1", a.held, len(a.open), maps+soft)
	}
	a.finalise(0, true)
	if a.held != maps || len(a.open) != 0 || a.early != 0 {
		t.Errorf("decoded: %d bytes held, %d open, %d early, want %d, 0 and 0", a.held, len(a.open), a.early, maps)
	}
}

// The soft-bit cap counts the mappings: a frame whose soft bits fit beside its segment's mappings
// stays open, and one byte less decodes it early.
func TestCapCountsMappings(t *testing.T) {
	_, p := newPlanAnalysis(t, 848, 480, 0)
	s := p.Segments[0]
	maps, soft := segFigures(t, s)
	for _, c := range []struct {
		cap   int64
		early int
	}{{maps + soft, 0}, {maps + soft - 1, 1}} {
		a, _ := newPlanAnalysis(t, 848, 480, c.cap)
		m := a.mapping(0, s, 0)
		a.add(0, s, pipeline.Phase{Frame: s.FirstIndex, Soft: make([]int8, m.Bits())}, 0)
		if a.early != c.early || len(a.open) != 1-c.early {
			t.Errorf("cap %d: %d early, %d open, want %d early", c.cap, a.early, len(a.open), c.early)
		}
	}
}

// realPlans are the sizes of DESIGN.md section 13's figures: the common ones, and the plan whose
// mappings count the most of every recoverable size (8016 x 2592) and within the 8K capture limit
// (6768 x 3072), as TestPlanMappingsBound's sweep and exact figures for its top sizes found.
var realPlans = []Size{{848, 480}, {1280, 720}, {1920, 1080}, {2560, 1440}, {3840, 2160}, {5120, 2880}, {7680, 4320},
	{6768, 3072}, {8016, 2592}}

// Real plans never decode a frame early: every frame mapping a plan can need, with the most code
// frames open at once (maxOpen) of its largest, stays within pipeline.MaxSoftBytes.
func TestRealPlansSoftRoom(t *testing.T) {
	for _, sz := range realPlans {
		a, p := newPlanAnalysis(t, sz.W, sz.H, 0)
		maps, soft := planFigures(t, p)
		t.Logf("%d x %d: %d segments, mappings %s, %d open frames %s", sz.W, sz.H, len(p.Segments), mib(maps), maxOpen,
			mib(maxOpen*soft))
		if maps+maxOpen*soft > a.softCap {
			t.Errorf("%d x %d: mappings %s and %d open frames %s exceed the cap, %s", sz.W, sz.H, mib(maps), maxOpen,
				mib(maxOpen*soft), mib(a.softCap))
		}
	}
}

// The plans whose frame mappings are the largest (DESIGN.md section 13): permutation tables of
// 106.0 MiB at 8016 x 2592 and 105.6 MiB within the 8K capture limit at 6768 x 3072, besides 80.9
// MiB at 7680 x 4320, 69.0 at 4K and 28.8 at 1080p. Counted with 8 KiB per mapping, the worst is
// at most half of pipeline.MaxSoftBytes.
func TestWorstPlanMappings(t *testing.T) {
	for _, c := range []struct {
		w, h int
		want string
	}{{8016, 2592, "106.0 MiB"}, {6768, 3072, "105.6 MiB"}, {7680, 4320, "80.9 MiB"}, {3840, 2160, "69.0 MiB"},
		{1920, 1080, "28.8 MiB"}} {
		_, p := newPlanAnalysis(t, c.w, c.h, 0)
		maps, _ := planFigures(t, p)
		tables := maps - int64(len(p.Segments)*len(Inners))*mappingBytes(0)
		t.Logf("%d x %d: tables %s, counted %s", c.w, c.h, mib(tables), mib(maps))
		if mib(tables) != c.want || maps > pipeline.MaxSoftBytes/2 {
			t.Errorf("%d x %d: tables %s, want %s; counted %s, at most %s", c.w, c.h, mib(tables), c.want, mib(maps),
				mib(pipeline.MaxSoftBytes/2))
		}
	}
}

// TestPlanMappingsBound sweeps every recoverable video size, long only: an upper bound of its plan's
// frame mappings, 4 bytes per bit position of every cell of each segment's grid and 8 KiB, per
// segment and inner code, is at most half of pipeline.MaxSoftBytes. A size is recoverable when a
// slot gives it a segment (Recover); every cell is a multiple of 4 and a grid at most 2047 a side
// (FORMAT.md section 3), so every such size is 4a x 4b with a and b at most 2047 x 16 / 4.
func TestPlanMappingsBound(t *testing.T) {
	if os.Getenv("QRVT_LONG_TESTS") != "1" {
		t.Skip("long test: QRVT_LONG_TESTS=1")
	}
	const g = 2048
	// bound[i][gx*g+gy] is the bound for the segments of cell slotCells[i] on a gx x gy grid.
	var bound [4][]uint32
	minRate := slices.Min(Rates)
	for i, cell := range slotCells {
		bound[i] = make([]uint32, g*g)
		for gx := MinGridX; gx < g; gx++ {
			for gy := MinGridY; gy < g; gy++ {
				if DisplayBitrate(gx, gy, minRate, ModeBW) > MaxDisplayBitrate {
					break // the cheapest segment's display video is over condition 4's cap, and so is every larger grid's
				}
				var n int64
				for _, s := range slots {
					if s.Cell != cell {
						continue
					}
					if _, ok := segmentOf(s, gx*cell, gy*cell); ok {
						mod, _ := frame.LookupModulation(s.Mode)
						n += int64(len(Inners)) * mappingBytes(gx*gy*mod.BitsPerCell)
					}
				}
				bound[i][gx*g+gy] = uint32(n) //nolint:gosec // under 4 GiB: at most 9 segments of 3 mappings of 2047 x 2047 x 2 bits
			}
		}
	}
	var worst, worst8K int64
	var at, at8K Size
	for w := 4 * MinGridX; w < g*16; w += 4 {
		for h := 4 * MinGridY; h < g*16; h += 4 {
			var n int64
			for i, cell := range slotCells {
				if w%cell == 0 && h%cell == 0 && w/cell < g && h/cell < g {
					n += int64(bound[i][(w/cell)*g+h/cell])
				}
			}
			if n > worst {
				worst, at = n, Size{w, h}
			}
			if n > worst8K && w <= 7680 && h <= 4320 {
				worst8K, at8K = n, Size{w, h}
			}
		}
	}
	t.Logf("upper bound: %s at %d x %d; within 7680 x 4320, %s at %d x %d", mib(worst), at.W, at.H, mib(worst8K), at8K.W, at8K.H)
	if worst > pipeline.MaxSoftBytes/2 {
		t.Errorf("upper bound %s at %d x %d, over %s", mib(worst), at.W, at.H, mib(pipeline.MaxSoftBytes/2))
	}
}

// filmedRecording makes TestAnalyzeFilmed's recording: an 848 x 480 monitor's 30 fps steps of
// 4-pixel cells in black and white and four greys, 2 code frames each, filmed by `ideal` at 1280 x
// 720, 10 captures.
func filmedRecording(t *testing.T) string {
	t.Helper()
	shortSlots(t, 2)
	frames := makeRaw(t, 848, 480, func(s Segment) bool { return s.Rate == 30 && s.Cell == 4 && s.Mode != ModeColor })
	c, err := channel.Preset("ideal")
	if err != nil {
		t.Fatal(err)
	}
	return filmRaw(t, frames, c.Resize(1280, 720), len(frames)+2)
}

// A calibration that decodes frames early, forced by a soft-bit cap below its mappings, reports
// its results correctly: each frame is decoded as it comes rather than once its captures are
// summed, and every step, the recommendation and the best established step are those of the run
// without a cap. A frame decoded early and seen again is decoded again, and a codeword counts once
// it decodes in either; frames seen and codewords tried are counted once per frame.
func TestAnalyzeEarly(t *testing.T) {
	rec := filmedRecording(t)
	full, err := analyzeRaw(t, rec)
	if err != nil {
		t.Fatal(err)
	}
	capped, err := Analyze(context.Background(), AnalyzeConfig{Recordings: []string{rec}, Backend: video.NewRaw(), softCap: 1})
	if err != nil {
		t.Fatal(err)
	}
	if full.early != 0 || capped.early == 0 {
		t.Fatalf("%d frames decoded early without a cap, %d with", full.early, capped.early)
	}
	t.Logf("%d frames decoded early", capped.early)
	if !slices.Equal(full.Steps, capped.Steps) {
		t.Errorf("steps\n%+v\nwith the cap\n%+v", full.Steps, capped.Steps)
	}
	if full.Recommendation != capped.Recommendation || full.Established == nil || capped.Established == nil ||
		*full.Established != *capped.Established {
		t.Errorf("recommendation %+v, %+v; with the cap %+v, %+v", full.Recommendation, full.Established, capped.Recommendation,
			capped.Established)
	}
}
