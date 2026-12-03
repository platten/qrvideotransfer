package pipeline

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/platten/qrvideotransfer/internal/channel"
	"github.com/platten/qrvideotransfer/internal/prng"
	"github.com/platten/qrvideotransfer/internal/video"
)

// Merging several recordings on the simulator (DESIGN.md sections 7 rule 7, 10 and 15): recordings
// of one loop filmed by the simulated camera, each too short alone, decode together, in either
// order, and a recording of another transfer passed among them is ignored. Accepted on the
// simulator only; not verified on real footage (G1 filmed no stopped and restarted pair, section
// 19). A four greys `normal` code at 30 fps, parity 20 (a budget of 16.7% of frames), filmed at 60
// fps. Always on: the stopped and restarted pair, each alone and together in one order, on
// `handheld-g1` with a 480 x 480 code (120 x 120 grid, a loop of 12 frames) filmed at 1020 x 1020,
// as the committed test clips are. Long (QRVT_LONG_TESTS=1): the pair in both orders, another
// transfer between them, and three recordings, on `handheld`, `tripod` and `handheld-g1`, with an
// 848 x 480 code (212 x 120 grid, 40 frames) filmed at 1600 x 900. Statistical: skipped under the
// race detector, where TestPartialRecordingsAddUp keeps two recordings crossing the goroutines.

// mergeSetting is one camera and code size for the merging tests.
type mergeSetting struct {
	preset        string
	width, frames int // code width (by 480) and the loop's least number of frames
	camW, camH    int
}

// mergeSettings are the always-on setting, or the long ones.
func mergeSettings() []mergeSetting {
	if !rateLong() {
		return []mergeSetting{{"handheld-g1", 480, 12, 1020, 1020}}
	}
	var s []mergeSetting
	for _, p := range []string{"handheld", "tripod", "handheld-g1"} {
		s = append(s, mergeSetting{p, 848, 40, 1600, 900})
	}
	return s
}

// mergeCode encodes, from input seed seed at width x 480, four greys `normal`, 30 fps, parity 20,
// with a session fixed by the seed, a payload whose loop has at least minFrames frames and repeats
// fewer than one frame's packets at its end (sized as lossPlan does), so that the share of the loop
// a recording misses is the share of the shards it misses.
func mergeCode(t *testing.T, seed uint64, width, minFrames int) rateTransfer {
	t.Helper()
	code := func(size int, dry bool) (string, *EncodeResult, map[string][32]byte) {
		in, want := writeInputs(t, seed, size)
		cfg := profile480(in)
		cfg.Width, cfg.FPS, cfg.DryRun = width, 30, dry
		cfg.Random = &prngReader{prng.SplitMix64{State: 0x3e60 + seed}}
		path, res := encodeRaw(t, cfg)
		return path, res, want
	}
	probe := 1000
	_, res, _ := code(probe, true)
	per, overhead := res.Codewords-1, int(res.StreamLen)-probe
	frames := (minFrames + 3) / 4 * 4
	k := 1
	for ; k+(k+4)/5 < frames*per-per+1; k++ { // M = ceil(K/5), parity 20
	}
	path, res, want := code(k*128-overhead, false)
	if slack := res.Frames*per - res.Blocks*(res.K+res.M); res.Frames < minFrames || res.Blocks != 1 || slack >= per {
		t.Fatalf("test design: F %d, B %d, slack %d for %d frames", res.Frames, res.Blocks, slack, minFrames)
	}
	fs, _ := readFrames(t, video.NewRaw(), path)
	return rateTransfer{fs, res, want}
}

// span films share of one pass of tr's loop (2F captures at 60 fps against 30), starting at
// display time start, in loop periods.
func (tr rateTransfer) span(t *testing.T, c channel.Config, start, share float64, seed uint64) string {
	t.Helper()
	period := time.Duration(tr.res.Frames) * time.Second / 30
	captures := int(share*float64(2*tr.res.Frames)) + 1
	return filmFrames(t, tr.frames, 30, 4, c, channel.Run{Start: time.Duration(start*float64(period)) + 7*time.Millisecond,
		Captures: captures, Seed: seed})
}

// shortAlone requires recs to fall short of tr together, with a ShortError naming blocks, and
// returns it.
func (tr rateTransfer) shortAlone(t *testing.T, what string, recs ...string) *ShortError {
	t.Helper()
	_, _, err := decodeTo(t, recs...)
	var short *ShortError
	if !errors.As(err, &short) || len(short.Blocks) == 0 {
		t.Fatalf("%s: %v, want a ShortError naming blocks", what, err)
	}
	if short.FramesSeen >= tr.res.Frames || short.FramesTotal != tr.res.Frames {
		t.Errorf("%s: %d of %d frames seen, header gives %d", what, short.FramesSeen, tr.res.Frames, short.FramesTotal)
	}
	t.Logf("%s: short, %d captures, %d of %d frames seen", what, short.Captures, short.FramesSeen, tr.res.Frames)
	return short
}

// decodeMerged requires recs to decode tr together and logs the captures and frames.
func (tr rateTransfer) decodeMerged(t *testing.T, what string, recs ...string) {
	t.Helper()
	out, dr, err := decodeTo(t, recs...)
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	checkOutput(t, out, tr.want)
	t.Logf("%s: decoded, %d captures read of %d recorded, %d of %d frames seen, clean %.3f", what, dr.Stats.Captures,
		dr.CapturesRecorded, dr.Stats.FramesSeen, tr.res.Frames, dr.Stats.CleanFraction)
}

// TestMergeStopRestart: a recording stopped after 60% of the loop and a second one started after a
// gap of 0.9 loop periods, mid-loop, for another 60%, each short alone, decode together, in either
// order. A pass of another transfer passed between them is ignored (SECURITY.md T2: the decode
// keeps to the transfer of its first located capture): the two still decode, and with the first
// alone the error is the same ShortError, naming the same blocks, the other transfer counted in
// Other. Always on: each alone and the pair in one order; the rest long only.
func TestMergeStopRestart(t *testing.T) {
	raceSkipStatistics(t)
	for _, s := range mergeSettings() {
		t.Run(s.preset, func(t *testing.T) {
			tr := mergeCode(t, 51, s.width, s.frames)
			c := preset(t, s.preset, s.camW, s.camH)
			a := tr.span(t, c, 0, 0.6, 0x3e1)
			b := tr.span(t, c, 1.5, 0.6, 0x3e2) // the first stopped at 0.6; 0.9 periods later, mid-loop
			alone := tr.shortAlone(t, "first alone", a)
			_ = tr.shortAlone(t, "second alone", b)
			tr.decodeMerged(t, "first, then second", a, b)
			if !rateLong() {
				return // the other order and the other transfer: long only (CI budget)
			}
			tr.decodeMerged(t, "second, then first", b, a)

			other := mergeCode(t, 54, s.width, s.frames)
			if other.res.Session == tr.res.Session {
				t.Fatal("test design: one session for both transfers")
			}
			o := other.span(t, c, 0.25, 0.5, 0x3e3)
			tr.decodeMerged(t, "first, other transfer, second", a, o, b)
			mixed := tr.shortAlone(t, "first, then other transfer", a, o)
			if !slices.Equal(mixed.Blocks, alone.Blocks) || mixed.FramesSeen != alone.FramesSeen || mixed.Descriptor != alone.Descriptor {
				t.Errorf("with the other transfer: blocks %+v, %d frames, descriptor %v; alone: %+v, %d, %v", mixed.Blocks,
					mixed.FramesSeen, mixed.Descriptor, alone.Blocks, alone.FramesSeen, alone.Descriptor)
			}
			if alone.Other != 0 || mixed.Other == 0 || mixed.Captures <= alone.Captures {
				t.Errorf("other transfer's captures %d (alone %d), captures %d (alone %d)", mixed.Other, alone.Other,
					mixed.Captures, alone.Captures)
			}
		})
	}
}

// TestMergeThree: three recordings of 40% of the loop each, from 0, 1.3 and 2.65 loop periods, so
// that every one alone and every pair falls short; the three decode together, in either order.
// Long only.
func TestMergeThree(t *testing.T) {
	raceSkipStatistics(t)
	if !rateLong() {
		t.Skip("long only (QRVT_LONG_TESTS=1)")
	}
	for _, s := range mergeSettings() {
		t.Run(s.preset, func(t *testing.T) {
			tr := mergeCode(t, 52, s.width, s.frames)
			c := preset(t, s.preset, s.camW, s.camH)
			recs := []string{tr.span(t, c, 0, 0.4, 0x3e3), tr.span(t, c, 1.3, 0.4, 0x3e4), tr.span(t, c, 2.65, 0.4, 0x3e5)}
			for i, r := range recs {
				_ = tr.shortAlone(t, fmt.Sprintf("recording %d alone", i+1), r)
				j := (i + 1) % len(recs)
				_ = tr.shortAlone(t, fmt.Sprintf("recordings %d and %d", i+1, j+1), r, recs[j])
			}
			tr.decodeMerged(t, "in order", recs...)
			reversed := slices.Clone(recs)
			slices.Reverse(reversed)
			tr.decodeMerged(t, "reversed", reversed...)
		})
	}
}
