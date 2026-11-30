package pipeline

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/platten/qrvideotransfer/internal/payload"
	"github.com/platten/qrvideotransfer/internal/video"
)

// The ExposureTooLong warning of decode and inspect follows calibrate's criterion, judged per
// recording (DESIGN.md section 13): the camera films the display rate (condition 1, within 1%),
// fewer than 90% of the transfer's code frames were seen, and more than half the recording's
// captures of the transfer show no single code frame. A camera rate or display rate that is not
// known never warns.

// TestExposureBlends: the criterion's table, its edges and the unknown values.
func TestExposureBlends(t *testing.T) {
	for _, c := range []struct {
		name              string
		fps               float64
		rate, seen, total int
		captures, unclean int64
		want              bool
	}{
		{"a real phone recording: 2x the display rate, 895 of 1000 frames seen, 1 capture in 10 unclean", 59.96, 30, 895, 1000,
			2000, 190, false},
		{"a second real phone recording: about 2x the display rate, 703 of 816 frames seen, about 18% of captures unclean",
			59.96, 30, 703, 816, 1632, 294, false},
		{"most captures blend two frames and frames are missed", 59.96, 30, 600, 1000, 2000, 1500, true},
		{"every frame seen", 59.96, 30, 1000, 1000, 2000, 2000, false},
		{"exactly 90% seen", 60, 30, 900, 1000, 2000, 2000, false},
		{"just under 90% seen", 60, 30, 899, 1000, 2000, 2000, true},
		{"exactly half unclean", 60, 30, 10, 1000, 2000, 1000, false},
		{"just over half unclean", 60, 30, 10, 1000, 2000, 1001, true},
		{"a camera at the display rate", 30, 30, 10, 1000, 1000, 1000, false},
		{"29.97 fps against 15, within 1%", 29.97, 15, 10, 1000, 1000, 1000, true},
		{"50 fps against 30, a real shortfall", 50, 30, 10, 1000, 1000, 1000, false},
		{"camera rate unknown", 0, 30, 10, 1000, 1000, 1000, false},
		{"display rate unknown", 60, 0, 10, 1000, 1000, 1000, false},
		{"frame total unknown", 60, 30, 0, 0, 1000, 1000, false},
		{"no captures", 60, 30, 0, 1000, 0, 0, false},
	} {
		if got := ExposureBlends(c.fps, c.rate, c.seen, c.total, c.captures, c.unclean); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// exposureEvents decodes a recording of len(rs) blank captures at fps, whose vision results
// processCapture replaces by rs, in order, through backend b (video.NewRaw when nil), and returns
// the result, the error and the ExposureTooLong warnings among the events.
func exposureEvents(t *testing.T, b video.Backend, rs []captureResult, fps int) (*DecodeResult, string, int, error) {
	t.Helper()
	if b == nil {
		b = video.NewRaw()
	}
	res, out, events, err := exposureRecordings(t, func([]string) video.Backend { return b }, [][]captureResult{rs}, fps)
	return res, out, exposureWarnings(events), err
}

// exposureWarnings counts the ExposureTooLong warnings among events.
func exposureWarnings(events []Event) int {
	n := 0
	for _, e := range events {
		if e.Kind == KindWarning && e.Warn.Code == WarnExposureTooLong {
			n++
		}
	}
	return n
}

// exposureRecordings decodes one recording per element of recs, each of len(recs[k]) blank
// captures at fps whose vision results processCapture replaces by recs[k], in order, through the
// backend backend makes for the recordings' paths, and returns the result, the output folder, every
// event and the error. A capture's recording is told by its first luma sample, k.
func exposureRecordings(t *testing.T, backend func(paths []string) video.Backend, recs [][]captureResult, fps int) (*DecodeResult,
	string, []Event, error) {
	t.Helper()
	var paths []string
	for k, rs := range recs {
		f := &video.Frame{W: 32, H: 32, Bits: 8, Y: make([]uint16, 32*32), Cb: make([]uint16, 16*16), Cr: make([]uint16, 16*16)}
		f.Y[0] = uint16(k) //nolint:gosec // a few recordings
		frames := make([]*video.Frame, len(rs))
		for i := range frames {
			frames[i] = f
		}
		paths = append(paths, writeRawIn(t, t.TempDir(), frames, fps))
	}
	defer func() { processCapture = (*captureWorker).process }()
	processCapture = func(_ *captureWorker, f *video.Frame, i int) captureResult {
		r := recs[f.Y[0]][i]
		r.index = i
		return r
	}
	out := filepath.Join(t.TempDir(), "out")
	var events []Event
	res, err := Decode(context.Background(), DecodeConfig{Recordings: paths, Backend: backend(paths), TempDir: t.TempDir(),
		Unpack: payload.UnpackOptions{OutputDir: out}, Progress: func(e Event) { events = append(events, e) }})
	return res, out, events, err
}

// failOn is a backend whose decoder of the recording at path fails on its first frame with err.
type failOn struct {
	video.Backend
	path string
	err  error
}

func (b failOn) NewDecoder(ctx context.Context, p string, c video.DecodeConfig) (video.Decoder, error) {
	d, err := b.Backend.NewDecoder(ctx, p, c)
	if p != b.path || err != nil {
		return d, err
	}
	return &faultyDecoder{d, b.err}, nil
}

// TestDecodeExposureRecordings: the exposure is judged per recording (DESIGN.md section 13): each
// recording's captures are counted afresh, against the frames seen by any recording so far, and
// the warning, once per decode, comes at the end of the recording that meets the criterion. The
// fixture (12 fps, F = 4) is filmed at 24 fps.
func TestDecodeExposureRecordings(t *testing.T) {
	key, truth := fixture(t)
	most := func(i int) bool { return i%4 != 3 }
	none := func(int) bool { return false }
	raw := func([]string) video.Backend { return video.NewRaw() }
	all := func(int) bool { return true }
	g, err := newGeometry(key)
	if err != nil {
		t.Fatal(err)
	}
	// keep keeps the first n soft bits of each phase and zeroes the rest, so that a recording adds
	// to the frames seen without completing the decode: n = 0 decodes nothing, n = g.sent only the
	// stream descriptor (codeword 0).
	keep := func(rs []captureResult, n int) []captureResult {
		for i := range rs {
			for j, ph := range rs[i].phases {
				soft := make([]int8, len(ph.soft))
				copy(soft[:n], ph.soft[:n])
				rs[i].phases[j].soft = soft
			}
		}
		return rs
	}
	noPhases := func(rs []captureResult) []captureResult {
		for i := range rs {
			rs[i].phases = nil
		}
		return rs
	}
	finished := func(events []Event) []int { // the places of the recordings' decode-video Finished events
		var at []int
		for i, e := range events {
			if e.Stage == StageDecodeVideo && e.Kind == KindFinished {
				at = append(at, i)
			}
		}
		return at
	}
	warnedAt := func(events []Event) []int {
		var at []int
		for i, e := range events {
			if e.Kind == KindWarning && e.Warn.Code == WarnExposureTooLong {
				at = append(at, i)
			}
		}
		return at
	}

	// (a) A clean first recording (its soft bits left out, so that it decodes nothing), then one in
	// which most captures blend and frames are missed: one warning, at the end of the second.
	// Counted across both, 5 of 10 captures are unclean, not more than half: the second's own
	// captures, 5 of 6, are what is judged.
	t.Run("a clean recording, then a blended one", func(t *testing.T) {
		recs := [][]captureResult{noPhases(blended(key, truth, []uint32{0, 1}, none, 100)),
			blended(key, truth, []uint32{0, 1, 2}, most, 100)}
		_, _, events, err := exposureRecordings(t, raw, recs, 24)
		var short *ShortError
		if err != nil && !errors.As(err, &short) {
			t.Fatal(err)
		}
		fin, w := finished(events), warnedAt(events)
		if len(fin) != 2 || len(w) != 1 || w[0] < fin[0] || w[0] > fin[1] {
			t.Errorf("decode-video finished at %v, ExposureTooLong at %v: want one warning, at the end of the second", fin, w)
		}
	})
	// (b) Two recordings that together see every frame, the second all unclean: the frames seen are
	// the union, so no warning, though the second alone saw 2 of 4. The first's soft bits are zero,
	// so that it sees frames 0 and 1 without completing the decode.
	t.Run("together every frame seen", func(t *testing.T) {
		recs := [][]captureResult{keep(blended(key, truth, []uint32{0, 1}, none, 100), 0),
			blended(key, truth, []uint32{2, 3}, all, 100)}
		_, _, events, err := exposureRecordings(t, raw, recs, 24)
		var short *ShortError
		if err != nil && !errors.As(err, &short) {
			t.Fatal(err)
		}
		if fin, w := finished(events), warnedAt(events); len(fin) != 2 || len(w) != 0 {
			t.Errorf("decode-video finished at %v, ExposureTooLong at %v: want no warning", fin, w)
		}
		// Silent for the union, not for want of a display rate: the descriptor was read.
		var last *Stats
		for _, e := range events {
			if e.Kind == KindStats {
				last = e.Stats
			}
		}
		if last == nil || last.BlocksTotal == 0 || last.FramesSeen != 4 {
			t.Errorf("last statistics %+v: want the descriptor read and 4 frames seen", last)
		}
	})
	// (c) A first recording that meets the criterion, then a second whose reading fails: the first's
	// warning stands and the decode ends in the read error, unchanged. The first keeps only the
	// descriptor's soft bits, so that the decode goes on to the second.
	t.Run("an error in the second recording", func(t *testing.T) {
		recs := [][]captureResult{keep(blended(key, truth, []uint32{0, 1, 2}, most, 100), g.sent),
			blended(key, truth, []uint32{0, 1}, none, 100)}
		res, _, events, err := exposureRecordings(t, func(paths []string) video.Backend {
			return failOn{video.NewRaw(), paths[1], errInjected}
		}, recs, 24)
		if res != nil || !errors.Is(err, errInjected) || err.Error() != errInjected.Error() {
			t.Fatalf("got %v, %+v; want the read error, unchanged", err, res)
		}
		if fin, w := finished(events), warnedAt(events); len(fin) != 1 || len(w) != 1 || w[0] > fin[0] {
			t.Errorf("decode-video finished at %v, ExposureTooLong at %v: want the first recording's warning", fin, w)
		}
	})
}

// blended returns the fixture's captures of frames, two per frame as a camera at twice the display
// rate takes them: a capture is unclean (no cell credited to one frame) when unclean says so, and
// then carries half the soft bits of its frame and of the frame shown before it, as a capture
// spanning a frame change; a clean one carries its frame's soft bits, with clean cells of 100.
func blended(key params, truth map[uint32][]int8, frames []uint32, unclean func(i int) bool, clean int) []captureResult {
	half := func(s []int8) []int8 {
		out := make([]int8, len(s))
		for i, v := range s {
			out[i] = v / 2
		}
		return out
	}
	var rs []captureResult
	for k, f := range frames {
		prev := frames[(k+len(frames)-1)%len(frames)]
		for range 2 {
			i := len(rs)
			r := captureResult{located: true, key: key, cells: 100, clean: clean, first: f}
			if unclean(i) {
				r.clean = 0
				r.phases = []phaseBits{{frame: prev, soft: half(truth[prev])}, {frame: f, soft: half(truth[f])}}
			} else {
				r.phases = []phaseBits{{frame: f, soft: truth[f]}}
			}
			rs = append(rs, r)
		}
	}
	return rs
}

// TestDecodeExposure: decode's ExposureTooLong, case by case, with the captures stubbed: the
// fixture (display rate 12 fps, F = 4) filmed at 24 fps, twice the display rate, unless stated.
func TestDecodeExposure(t *testing.T) {
	key, truth := fixture(t)
	if key.frames != 4 {
		t.Fatalf("fixture F %d, want 4", key.frames)
	}
	most := func(i int) bool { return i%4 != 3 }           // 3 captures in 4 unclean
	all := func(int) bool { return true }                  // every capture unclean
	some := func(i int) bool { return i%2 == 0 }           // half unclean: not more than half
	noPhases := func(rs []captureResult) []captureResult { // no soft bits: the descriptor is never read
		for i := range rs {
			rs[i].phases = nil
		}
		return rs
	}
	noCells := func(rs []captureResult) []captureResult { // the unclean captures without data cells
		for i := range rs {
			if rs[i].clean == 0 {
				rs[i].cells = 0
			}
		}
		return rs
	}
	for _, c := range []struct {
		name string
		b    video.Backend
		rs   []captureResult
		fps  int
		want int
	}{
		// A true positive: most captures blend two frames, and frame 3 is never seen (3 of 4).
		{"most captures blend and frames are missed", nil, blended(key, truth, []uint32{0, 1, 2}, most, 100), 24, 1},
		// Every frame seen: never, though every capture is unclean.
		{"every frame seen", nil, blended(key, truth, []uint32{0, 1, 2, 3}, all, 100), 24, 0},
		// Half the captures unclean, frames missed: not more than half.
		{"half the captures unclean", nil, blended(key, truth, []uint32{0, 1, 2}, some, 100), 24, 0},
		// A camera at the display rate spans two code frames in every capture whatever the exposure.
		{"a camera at the display rate", nil, blended(key, truth, []uint32{0, 1, 2}, most, 100), 12, 0},
		// Unknown values never warn: the camera's rate, or the display rate, the descriptor unread.
		{"camera rate unknown", noRate{video.NewRaw()}, blended(key, truth, []uint32{0, 1, 2}, most, 100), 24, 0},
		{"display rate unknown", nil, noPhases(blended(key, truth, []uint32{0, 1, 2}, most, 100)), 24, 0},
		// A located capture without data cells is not unclean: most captures with cells 0 and clean 0,
		// frames missed, at twice the display rate.
		{"captures without data cells", nil, noCells(blended(key, truth, []uint32{0, 1, 2}, most, 100)), 24, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, _, warned, err := exposureEvents(t, c.b, c.rs, c.fps)
			var short *ShortError
			if err != nil && !errors.As(err, &short) {
				t.Fatal(err)
			}
			if warned != c.want {
				t.Errorf("%d ExposureTooLong warnings, want %d", warned, c.want)
			}
		})
	}
}

// noRate is a backend whose probe does not know the frame rate.
type noRate struct{ video.Backend }

func (b noRate) Probe(ctx context.Context, path string) (video.ClipInfo, error) {
	info, err := b.Backend.Probe(ctx, path)
	info.FPSNum, info.FPSDen = 0, 0
	return info, err
}

// TestDecodeExposureRealPhone: a real phone recording saw 895 of 1000 code frames, about 90% of
// each capture clean, filmed at twice the display rate, and decoded, yet decode warned that the
// exposure was too long, because a few captures showed no single code frame. Its like, stubbed:
// a transfer of 28 code frames at 12 fps (480 x 480, a 120 x 120 grid) filmed at 24 fps, two
// captures per frame, 3 frames never seen (25 of 28, 89.3%), 1 capture in 10 unclean: it decodes,
// with no warning. Skipped under the race detector: the truth runs the vision chain on every frame.
func TestDecodeExposureRealPhone(t *testing.T) {
	raceSkipStatistics(t)
	in, want := writeInputs(t, 61, 40000)
	cfg := profile480(in)
	cfg.Width = 480
	path, res := encodeRaw(t, cfg)
	key, truth := truthOf(t, path)
	if res.Frames != 28 {
		t.Fatalf("F %d, want 28", res.Frames)
	}
	var frames []uint32
	for f := range uint32(28) {
		if f%10 != 5 { // 5, 15 and 25: never seen
			frames = append(frames, f)
		}
	}
	rs := blended(key, truth, frames, func(i int) bool { return i%10 == 9 }, 100)
	dr, out, warned, err := exposureEvents(t, nil, rs, 24)
	if err != nil {
		t.Fatal(err)
	}
	checkOutput(t, out, want)
	st := dr.Stats
	if 10*st.FramesSeen >= 9*st.FramesTotal || st.CleanFraction < 0.85 || st.CleanFraction > 0.95 {
		t.Fatalf("frames %d of %d, clean %.3f: not the real recording's like", st.FramesSeen, st.FramesTotal, st.CleanFraction)
	}
	t.Logf("frames %d of %d, clean %.3f, %d captures", st.FramesSeen, st.FramesTotal, st.CleanFraction, st.Captures)
	if warned != 0 || len(dr.Warnings) != 0 {
		t.Errorf("%d ExposureTooLong events, warnings %+v", warned, dr.Warnings)
	}
}

// TestInspectExposure: inspect's ExposureTooLong follows the same criterion over the captures it
// reads before the descriptor decodes, filmed at 60 fps against the code's 30 (rateCode: F = 4):
// one unclean capture of two does not warn; two of three do, with 1 of 4 frames seen.
func TestInspectExposure(t *testing.T) {
	tr := rateCode(t, 2, 2, 480, 500)
	for _, c := range []struct {
		name    string
		unclean int // the first captures, unclean and without soft bits
		fps     int
		want    int
	}{
		{"one capture of two unclean", 1, 60, 0},
		{"two captures of three unclean", 2, 60, 1},
		{"a camera at the display rate", 2, 30, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec := writeRaw(t, []*video.Frame{tr.frames[0], tr.frames[0], tr.frames[0], tr.frames[0]}, c.fps)
			defer func() { scanCapture = (*captureWorker).scan }()
			scanCapture = func(w *captureWorker, f *video.Frame, i int) captureResult {
				r := w.scan(f, i)
				if i < c.unclean {
					r.clean, r.phases = 0, nil
				}
				return r
			}
			warned := 0
			res, err := Inspect(context.Background(), InspectConfig{Path: rec, Backend: video.NewRaw(), Workers: 1,
				Progress: func(e Event) {
					if e.Kind == KindWarning && e.Warn.Code == WarnExposureTooLong {
						warned++
					}
				}})
			if err != nil || res.Descriptor == nil || res.Stats.Captures != int64(c.unclean+1) {
				t.Fatalf("inspect: %v, %+v", err, res)
			}
			if warned != c.want || len(res.Warnings) != c.want {
				t.Errorf("%d ExposureTooLong events, warnings %+v; want %d", warned, res.Warnings, c.want)
			}
		})
	}
}
