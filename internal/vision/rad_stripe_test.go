package vision

import (
	"fmt"
	"testing"
	"time"

	"github.com/platten/qrvideotransfer/internal/modem"
)

// decodeFrame collects the soft bits of frame fr's codewords from soft (b per data cell, data-cell
// order), descrambles and decodes them. It returns how many codewords had at least 90% of their bits
// stated and how many of those decoded to the shard sent.
func (s *radSession) decodeFrame(soft []int8, fr int) (tried, good int) {
	m := s.mapping
	scr := m.Scrambler(uint32(fr))
	llr := make([]int8, m.Sent())
	shard := make([]byte, s.code.ShardSize())
	for c := range m.CodewordsPerFrame() {
		stated := 0
		for t := range llr {
			q := m.Position(uint32(fr), c, t)
			v := soft[q]
			if scr.Bit(q) == 1 {
				v = -v
			}
			llr[t] = v
			if v != 0 {
				stated++
			}
		}
		if 10*stated < 9*len(llr) {
			continue
		}
		tried++
		if _, ok := s.code.Decode(shard, llr); ok && string(shard) == string(s.shards[fr][c]) {
			good++
		}
	}
	return tried, good
}

// decodeCaptures runs the radiometry chain on every capture, with or without stripe cancellation,
// and decodes every code frame it credits cells to. The frame index stands in for the header: it
// is the true frame that most credited cells of the phase show.
func (s *radSession) decodeCaptures(t testing.TB, caps []*radCapture, stripes bool) (tried, good int) {
	t.Helper()
	soft := make([]int8, len(s.layout.DataCells())*s.mod.BitsPerCell())
	for _, rc := range caps {
		pf := s.phaseOf(rc)
		obs := append([]modem.Obs(nil), rc.obs...)
		f := (&TileEqualiser{Mod: s.mod, Stripes: stripes}).Fit(obs, rc.palette, s.layout, rc.anchors)
		mix := rc.trueMix(s.layout)
		for p := range 4 {
			if SoftBits(soft, obs, s.layout, f, s.mod, &pf, p) == 0 {
				continue
			}
			votes := map[int]int{}
			for i := range mix {
				if q, ok := pf.Phase(i); ok && q == p {
					fr, _ := credited(mix[i], p)
					votes[fr]++
				}
			}
			fr, best := -1, 0
			for k, v := range votes {
				if v > best || v == best && k < fr {
					fr, best = k, v
				}
			}
			if fr < 0 {
				continue
			}
			a, b := s.decodeFrame(soft, fr)
			tried, good = tried+a, good+b
		}
	}
	return tried, good
}

// fringeAmp is the fringe amplitude, in 8-bit code values per colour channel, at which the stripe
// assertion is made on `handheld`.
const fringeAmp = 24

// fringeAmpG1 is the amplitude at which it is made on `handheld-g1`, whose sharper optics (blur
// 0.8) decode every codeword at fringeAmp with stripe cancellation off, so that amplitude no longer
// tests it there (DESIGN.md section 19); at 32 cancellation off fails and on succeeds (M5).
const fringeAmpG1 = 32

// TestStripeCancellation asserts DESIGN.md section 15 for moire fringes: on `handheld` with fringes
// of amplitude fringeAmp, and on `handheld-g1` with fringes of amplitude fringeAmpG1, Gray4 frames
// with the `normal` inner code decode with stripe cancellation on (every codeword whose bits are at
// least 90% stated) and fail with it off (fewer than half do). The CI version films a 212 x 120
// grid (29 codewords per frame) with a 1600 x 900 camera, 3 recordings of `handheld` and 1 of
// `handheld-g1` (3 in the long version) with different fringe periods and directions (fixed seeds),
// 2 captures each of 8 frames shown at 15 fps (6 in the long version). The long version also sweeps
// the amplitude on `handheld` and logs both success rates.
// Statistical: skipped under the race detector (raceSkipStatistics).
func TestStripeCancellation(t *testing.T) {
	raceSkipStatistics(t)
	t.Parallel()
	s := newRadSession(t, 212, 120, 4, 2, 8, 0x5719, true)
	type run struct {
		preset string
		amp    float64
		assert bool
	}
	runs := []run{{"handheld", fringeAmp, true}}
	if longTests() {
		runs = nil
		for _, amp := range []float64{0, 4, 8, 12, 16, 20, 24, 28, 32, 40, 48} {
			runs = append(runs, run{"handheld", amp, amp == fringeAmp})
		}
	}
	runs = append(runs, run{"handheld-g1", fringeAmpG1, true})
	for _, r := range runs {
		seeds, stripeCaps := uint64(3), 2 // CI; the long version films 6 captures per recording
		if r.preset != "handheld" && !longTests() {
			seeds = 1 // CI: one recording of handheld-g1, for the always-on cost
		}
		if longTests() {
			stripeCaps = 6
		}
		name := ""
		if r.preset != "handheld" {
			name = r.preset + "/"
		}
		for seed := uint64(1); seed <= seeds; seed++ {
			t.Run(fmt.Sprintf("%samp%.0f/seed%d", name, r.amp, seed), func(t *testing.T) {
				c := preset(t, r.preset, 1600, 900)
				c.Sensor.Fringe = r.amp
				caps := s.shoot(t, c, time.Second/15, stripeCaps, 0x900+seed)
				offT, offG := s.decodeCaptures(t, caps, false)
				onT, onG := s.decodeCaptures(t, caps, true)
				t.Logf("%s, amplitude %.0f: decoded %d of %d codewords with stripe cancellation off, %d of %d with it on", r.preset, r.amp,
					offG, offT, onG, onT)
				if !r.assert {
					return
				}
				if onT == 0 || onG != onT {
					t.Errorf("with stripe cancellation on, %d of %d codewords decoded", onG, onT)
				}
				if 2*offG >= offT {
					t.Errorf("with stripe cancellation off, %d of %d codewords decoded: the amplitude does not test it", offG, offT)
				}
			})
		}
	}
}

// TestStripeMeasure: the equaliser's stripe measure (Field.Stripe), on which calibrate's moire
// warning rests, separates fringes from none on the simulator. On `handheld` (212 x 120 grid, four
// greys, 1600 x 900 camera, one capture each), its own fringes of amplitude 2 measure under 0.02 of
// the black-to-white span (0.010 to 0.013 over 6 captures in M5) and fringes of amplitude fringeAmp
// over 0.06 (0.082 to 0.104), either side of calib.MoireWarn (0.04); without stripe cancellation
// it is 0.
// Statistical: skipped under the race detector (raceSkipStatistics).
func TestStripeMeasure(t *testing.T) {
	raceSkipStatistics(t)
	t.Parallel()
	s := newRadSession(t, 212, 120, 4, 2, 8, 0x5719, true)
	for _, k := range []struct {
		amp, lo, hi float64
	}{{-1, 0, 0.02}, {fringeAmp, 0.06, 1}} {
		c := preset(t, "handheld", 1600, 900)
		if k.amp >= 0 {
			c.Sensor.Fringe = k.amp
		}
		for i, rc := range s.shoot(t, c, time.Second/15, 1, 0x901) {
			obs := append([]modem.Obs(nil), rc.obs...)
			f := (&TileEqualiser{Mod: s.mod, Stripes: true}).Fit(obs, rc.palette, s.layout, rc.anchors)
			t.Logf("fringe amplitude %.0f, capture %d: stripes %.4f of the span", c.Sensor.Fringe, i, f.Stripe)
			if !(f.Stripe >= k.lo && f.Stripe < k.hi) {
				t.Errorf("fringe amplitude %.0f, capture %d: stripes %.4f of the span, want [%.2f, %.2f)", c.Sensor.Fringe, i, f.Stripe, k.lo, k.hi)
			}
			if off := (&TileEqualiser{Mod: s.mod}).Fit(append([]modem.Obs(nil), rc.obs...), rc.palette, s.layout, rc.anchors); off.Stripe != 0 {
				t.Errorf("without stripe cancellation: %v", off.Stripe)
			}
		}
	}
	if v := stripeShare(nil, nil, &Field{}, nil); v != 0 {
		t.Errorf("no cells: %v", v)
	}
}
