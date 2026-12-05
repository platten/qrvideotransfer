package pipeline

import (
	"math"

	"github.com/platten/qrvideotransfer/internal/frame"
)

// Failure diagnostics (DESIGN.md section 13, failure guidance).
const (
	// agreeCaptures is the fewest captures that must give the same header refusal, the same reason
	// and value, for it to be reported. A noise pattern can pass the header's CRC-16 by chance and
	// then fail Validate with a random value; the same value in three captures does not happen by
	// chance. The refusal must also be that of at least half of the captures whose finders were
	// found, its headers must name at least two frame indices (a still frame repeating one false
	// CRC pass does not agree), and no header may have been read.
	agreeCaptures = 3
	// agreeKinds is the most distinct refusals, and of transfers read before the decode locks onto
	// one, counted; later ones are ignored, so that a hostile recording cannot grow the counts.
	agreeKinds = 8

	// lockSample bounds the frames the locked-rate check follows: every frame of a loop of up to
	// lockSample frames, else every ceil(F / lockSample)th.
	lockSample = 4096
	// lockTolerance is how far, in magnitude and on average over the frames compared, the later
	// passes' best clean fractions may lie from the first pass's and still count as unchanged. One
	// capture's clean fraction varies with the noise of the phase field. Measured (2026-11-27,
	// simulated): the 27 locked recordings of TestLockedRateSafety that fall short averaged 0.004 to
	// 0.038; frame-periodic cameras (25 and 40 fps against 30, F = 12) up to 0.068; a 24 fps camera,
	// whose phase rotates from pass to pass (F = 12), 0.24 to 0.63.
	lockTolerance = 0.12
	// lockMinPairs is the fewest comparisons of a later pass with the first that the check needs.
	lockMinPairs = 4
	// lockMixed is the mean first-pass clean fraction below which part of every capture is mixed:
	// at or above it, more passes add clean data and the generic guidance holds.
	lockMixed = 0.9
)

// diagnostics counts what the captures showed short of a code.
type diagnostics struct {
	finders, headers, other int64
	disagreed               int64      // captures whose confirmed grid's headers named different transfers
	early                   []keyCount // headers read before the decode locked onto a transfer
	refusals                []refusalCount
	sample                  []frame.Header // the first header of the first sampleHeaders captures with one
}

// sampleHeaders is how many captures' first headers the diagnostics keep, for telling a
// calibration video (ShortError.Headers).
const sampleHeaders = 16

// keyCount is how many captures showed a transfer's header.
type keyCount struct {
	key params
	n   int64
}

// refusalCount is a header refusal, the first seen, and how many captures gave it. With grid set it
// is the refusal of headers claiming a grid over MaxDecodeGridCells, whatever the grid, e.Header
// the first such header; it is not a frame.HeaderError reason (FORMAT.md has none for it).
type refusalCount struct {
	e      frame.HeaderError
	value  uint32
	grid   bool
	n      int64
	spread bool // the refused headers named more than one frame index
}

// note counts capture r; key is the transfer decoded, nil before one is.
func (g *diagnostics) note(r *captureResult, key *params) {
	if r.finders {
		g.finders++
	}
	if r.disagree {
		g.disagreed++
	}
	switch {
	case r.key != params{}:
		g.headers++
		if len(g.sample) < sampleHeaders && len(r.headers) > 0 {
			g.sample = append(g.sample, r.headers[0])
		}
		if key != nil {
			if r.key != *key {
				g.other++
			}
			return
		}
		for i := range g.early {
			if g.early[i].key == r.key {
				g.early[i].n++
				return
			}
		}
		if len(g.early) < agreeKinds {
			g.early = append(g.early, keyCount{r.key, 1})
		}
	case r.gridLimit != nil: // the header passed its CRC and Validate; the decoder's limit refused it
		g.refuse(frame.HeaderError{Header: *r.gridLimit}, 0, true)
	case r.reject.Reason >= frame.HeaderReserved: // a Validate failure: the CRC passed
		g.refuse(r.reject, refusedValue(r.reject), false)
	}
}

// refuse counts one capture's refusal e, naming value v (refusalCount).
func (g *diagnostics) refuse(e frame.HeaderError, v uint32, grid bool) {
	for i := range g.refusals {
		if c := &g.refusals[i]; c.grid == grid && c.e.Reason == e.Reason && c.value == v {
			c.n++
			c.spread = c.spread || e.Header.FrameIndex != c.e.Header.FrameIndex
			return
		}
	}
	if len(g.refusals) < agreeKinds {
		g.refusals = append(g.refusals, refusalCount{e: e, value: v, grid: grid, n: 1})
	}
}

// others returns the captures whose header was of a transfer other than key, the one decoded. When
// none was (no capture was located), the transfer is the one whose header was read most often, the
// first seen of those that tie.
func (g *diagnostics) others(key *params) int64 {
	if key == nil {
		best := -1
		for i, c := range g.early {
			if best < 0 || c.n > g.early[best].n {
				best = i
			}
		}
		if best < 0 {
			return g.other
		}
		key = &g.early[best].key
	}
	n := g.other
	for _, c := range g.early {
		if c.key != *key {
			n += c.n
		}
	}
	return n
}

// refusedValue returns the value a Validate refusal names.
func refusedValue(e frame.HeaderError) uint32 {
	h := e.Header
	switch e.Reason {
	case frame.HeaderReserved:
		return uint32(h.Reserved)
	case frame.HeaderVersion:
		return uint32(h.Version)
	case frame.HeaderFrameCount, frame.HeaderFrameIndex:
		return h.TotalFrames
	case frame.HeaderModulation:
		return uint32(h.Modulation)
	case frame.HeaderInner:
		return uint32(h.InnerCode)
	}
	return uint32(h.GridX)<<11 | uint32(h.GridY)
}

// agreed returns the header refusal the captures agree on (agreeCaptures), or nil; nil too when
// what they agree on is the grid-cell limit (gridAgreed).
func (g *diagnostics) agreed() *frame.HeaderError {
	best := g.best()
	if best == nil || best.grid {
		return nil
	}
	e := best.e
	return &e
}

// gridAgreed returns, when the refusal the captures agree on is the grid-cell limit, the first
// header refused for it; nil otherwise.
func (g *diagnostics) gridAgreed() *frame.Header {
	best := g.best()
	if best == nil || !best.grid {
		return nil
	}
	h := best.e.Header
	return &h
}

// best returns the refusal the captures agree on (agreeCaptures), or nil.
func (g *diagnostics) best() *refusalCount {
	if g.headers > 0 {
		return nil
	}
	var best *refusalCount
	for i := range g.refusals {
		if best == nil || g.refusals[i].n > best.n {
			best = &g.refusals[i]
		}
	}
	if best == nil || best.n < agreeCaptures || 2*best.n < g.finders || !best.spread {
		return nil
	}
	return best
}

// lockTrack tells a camera locked to the display rate from the captures of the decoded transfer
// (DESIGN.md section 13). A pass over a frame is a run of consecutive captures whose first header
// names it; for each followed frame it keeps the best clean fraction of its first pass and of its
// latest. The camera is locked when, for the frames seen in more than one pass, the later passes'
// bests differ from the first's by at most lockTolerance in magnitude on average, over at least
// lockMinPairs comparisons, and the first passes' mean is under lockMixed. The magnitude, not the
// signed difference: a camera whose phase rotates from pass to pass changes every frame's clean
// fraction, though not their mean.
type lockTrack struct {
	stride uint32
	frames []lockFrame // followed frames, frame k at k / stride
	pairs  int         // comparisons of finished later passes with the first
	abs    float64     // the magnitudes of their differences from the first pass, summed
}

// lockFrame is one followed frame's passes.
type lockFrame struct {
	first, cur float32 // best clean fraction of the first pass and of the latest
	last       int     // index of the last capture
	runs       int     // passes seen
}

// newLockTrack follows a loop of f frames.
func newLockTrack(f uint32) lockTrack {
	stride := (f + lockSample - 1) / lockSample
	return lockTrack{stride: stride, frames: make([]lockFrame, (f+stride-1)/stride)}
}

// see adds capture index, whose first header names frame k, with its clean fraction.
func (t *lockTrack) see(k uint32, index int, clean float32) {
	if t.frames == nil || k%t.stride != 0 || int(k/t.stride) >= len(t.frames) {
		return
	}
	e := &t.frames[k/t.stride]
	switch {
	case e.runs > 0 && index == e.last+1: // the same pass
		e.cur = max(e.cur, clean)
	default:
		if e.runs >= 2 {
			t.compare(e)
		}
		e.runs++
		e.cur = clean
	}
	if e.runs == 1 {
		e.first = e.cur
	}
	e.last = index
}

// compare counts the comparison of e's latest pass with its first.
func (t *lockTrack) compare(e *lockFrame) {
	t.pairs++
	t.abs += math.Abs(float64(e.cur - e.first))
}

// locked reports whether the camera is locked to the display rate.
func (t *lockTrack) locked() bool {
	s := t.stats()
	return s.pairs >= lockMinPairs && s.abs <= lockTolerance && s.first < lockMixed
}

// lockStats are the comparisons of later passes with the first: their count, their mean absolute
// difference, and the first passes' mean.
type lockStats struct {
	pairs      int
	abs, first float64
}

// stats returns the comparisons so far, the latest pass of each frame included.
func (t *lockTrack) stats() lockStats {
	u := *t
	sum, n := 0.0, 0
	for i := range t.frames {
		if e := &t.frames[i]; e.runs >= 2 {
			u.compare(e) // the latest pass, not yet compared
			sum += float64(e.first)
			n++
		}
	}
	if u.pairs == 0 {
		return lockStats{}
	}
	return lockStats{u.pairs, u.abs / float64(u.pairs), sum / float64(n)}
}
