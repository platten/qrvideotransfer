package pipeline

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/platten/qrvideotransfer/internal/frame"
	"github.com/platten/qrvideotransfer/internal/payload"
	"github.com/platten/qrvideotransfer/internal/video"
	"github.com/platten/qrvideotransfer/internal/vision"
)

// keyFixture is a transfer with the 480 profile (a 212 x 120 grid at 4 pixels a cell): its frames,
// each frame's header, the layout and the inputs' hashes.
type keyFixture struct {
	frames  []*video.Frame
	headers []frame.Header
	layout  *frame.Layout
	want    map[string][32]byte
}

func newKeyFixture(t *testing.T) *keyFixture {
	t.Helper()
	in, want := writeInputs(t, 95, 6000)
	path, _ := encodeRaw(t, profile480(in))
	frames, _ := readFrames(t, video.NewRaw(), path)
	k := &keyFixture{frames: frames, want: want}
	for i, f := range frames {
		var det vision.FinderDetector
		q, ok := det.Detect(f, nil)
		if !ok {
			t.Fatalf("frame %d is not located", i)
		}
		hs, _ := vision.SlotReader{}.Read(f, q)
		if len(hs) != 1 {
			t.Fatalf("frame %d: headers %v", i, hs)
		}
		k.headers = append(k.headers, hs[0])
	}
	l, err := frame.NewLayout(int(k.headers[0].GridX), int(k.headers[0].GridY))
	if err != nil {
		t.Fatal(err)
	}
	k.layout = l
	return k
}

// keyForgeries change one field of a transfer's key, keeping the grid: each a valid header of
// another transfer on the same grid.
var keyForgeries = []struct {
	name string
	mut  func(*frame.Header)
}{
	{"session", func(h *frame.Header) { h.Session++ }},
	{"modulation", func(h *frame.Header) { h.Modulation = 1 + h.Modulation%3 }},
	{"inner code", func(h *frame.Header) { h.InnerCode = 1 + h.InnerCode%4 }},
	{"frame count", func(h *frame.Header) { h.TotalFrames += 4 }},
}

// forge returns frame i with the listed header copies repainted to show its header changed by mut.
func (k *keyFixture) forge(t *testing.T, i int, mut func(*frame.Header), copies ...int) *video.Frame {
	t.Helper()
	h := k.headers[i]
	mut(&h)
	if err := h.Validate(); err != nil {
		t.Fatal(err)
	}
	return paintCopies(k.frames[i], k.layout, 4, h, copies...)
}

// TestSeeKeyAgreement: the headers of the grid Detect confirmed must agree on the transfer (session,
// modulation, inner code and frame count) for a capture to be keyed. With copy 0 forged to name
// another transfer on the true grid, for each field, the capture is not located, has no phases and
// is marked as disagreeing; with all four copies forged it is another transfer's capture, keyed on
// the forgery; a plain capture is keyed on its own header.
func TestSeeKeyAgreement(t *testing.T) {
	k := newKeyFixture(t)
	see := func(f *video.Frame) captureResult {
		var w captureWorker
		var r captureResult
		w.see(f, &r, func(*geometry, uint32, []int8) { r.phases = append(r.phases, phaseBits{}) })
		return r
	}
	if r := see(k.frames[0]); !r.located || r.disagree || r.key != paramsOf(k.headers[0]) {
		t.Fatalf("the plain capture: located %v, disagree %v, key %+v", r.located, r.disagree, r.key)
	}
	for _, fg := range keyForgeries {
		r := see(k.forge(t, 0, fg.mut, 0))
		if r.located || !r.disagree || len(r.phases) != 0 || r.key != (params{}) {
			t.Errorf("copy 0 forging the %s: located %v, disagree %v, %d phases, key %+v; want not located, disagreeing",
				fg.name, r.located, r.disagree, len(r.phases), r.key)
		}
		h := k.headers[0]
		fg.mut(&h)
		if r := see(k.forge(t, 0, fg.mut, 0, 1, 2, 3)); r.disagree || r.key != paramsOf(h) {
			t.Errorf("all copies forging the %s: disagree %v, key %+v; want keyed on the forgery", fg.name, r.disagree, r.key)
		}
	}
}

// TestDecodeKeyForgedMinority: a recording whose first pass has copy 0 forged, naming another
// session on the true grid, in a minority of its frames (every fourth), the first capture among
// them, followed by a plain pass, decodes byte-identically and locks onto the true transfer, not
// the forgery; the forged captures are counted as disagreeing.
func TestDecodeKeyForgedMinority(t *testing.T) {
	k := newKeyFixture(t)
	var rec []*video.Frame
	forged := 0
	for i, f := range k.frames {
		if i%4 == 0 {
			f = k.forge(t, i, keyForgeries[0].mut, 0)
			forged++
		}
		rec = append(rec, f)
	}
	if 2*forged >= len(k.frames) {
		t.Fatalf("%d of %d frames forged: not a minority", forged, len(k.frames))
	}
	rec = append(rec, k.frames...)
	out := filepath.Join(t.TempDir(), "out")
	d, err := decodeWith(t, DecodeConfig{Recordings: []string{writeRaw(t, rec, 12)}, Backend: video.NewRaw(), TempDir: t.TempDir(),
		Unpack: payload.UnpackOptions{OutputDir: out}})
	if err != nil {
		t.Fatalf("%d of %d frames with a forged copy in the first pass: %v", forged, len(k.frames), err)
	}
	checkOutput(t, out, k.want)
	if d.key == nil || *d.key != paramsOf(k.headers[0]) {
		t.Errorf("locked onto %+v, want the true transfer %+v", d.key, paramsOf(k.headers[0]))
	}
	if d.diag.disagreed != int64(forged) {
		t.Errorf("%d captures counted as disagreeing, want %d", d.diag.disagreed, forged)
	}
}

// TestDecodeKeyForgedEvery: a recording with copy 0 forged, naming another session on the true
// grid, in every frame decodes nothing: a denial of service by whoever made the recording, never
// wrong output. The decode ends short, nothing written, and the ShortError reports every capture
// as disagreeing.
func TestDecodeKeyForgedEvery(t *testing.T) {
	k := newKeyFixture(t)
	var rec []*video.Frame
	for i := range k.frames {
		rec = append(rec, k.forge(t, i, keyForgeries[0].mut, 0))
	}
	out, _, err := decodeTo(t, writeRaw(t, rec, 12))
	var short *ShortError
	if !errors.As(err, &short) {
		t.Fatalf("every frame forged: %v, want a ShortError", err)
	}
	if short.Disagreed != int64(len(rec)) || short.Captures != int64(len(rec)) {
		t.Errorf("ShortError %+v: want all %d captures disagreeing", short, len(rec))
	}
	if fs := filesUnder(t, out); len(fs) != 0 {
		t.Errorf("wrote %v", fs)
	}
	if slices.ContainsFunc(short.Headers, func(h frame.Header) bool { return h.Session != k.headers[0].Session }) {
		t.Errorf("the forged session reached the diagnostics' headers: %v", short.Headers)
	}
}
