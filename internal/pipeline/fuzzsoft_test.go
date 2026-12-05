package pipeline

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/platten/qrvideotransfer/internal/payload"
	"github.com/platten/qrvideotransfer/internal/video"
)

// softFuzzMax is the most captures one FuzzDecodeSoft input describes.
const softFuzzMax = 64

// softCaptures turns a FuzzDecodeSoft input into the vision results of its captures, from the
// transfer key and its true soft bits by code frame (see FuzzDecodeSoft for the layout).
func softCaptures(b []byte, key params, truth map[uint32][]int8) []captureResult {
	var rs []captureResult
	for len(b) > 0 && len(rs) < softFuzzMax {
		c := b[0]
		n := 0
		if len(b) > 1 {
			n = int(b[1])
		}
		data := b[min(2, len(b)):]
		data = data[:min(n, len(data))]
		b = b[min(2, len(b))+len(data):]
		i := len(rs)
		if c&16 != 0 {
			rs = append(rs, captureResult{index: i})
			continue
		}
		f := uint32(c&3) % key.frames
		ref := truth[f]
		soft := make([]int8, len(ref))
		switch c >> 2 & 3 {
		case 0:
			copy(soft, ref)
		case 1:
			for k, v := range ref {
				soft[k] = neg(v)
			}
		case 2:
			if len(data) > 0 {
				for k := range soft {
					soft[k] = int8(data[k%len(data)])
				}
			}
		case 3:
			copy(soft, ref)
			for p := data; len(p) >= 3; p = p[3:] {
				soft[int(binary.BigEndian.Uint16(p))%len(soft)] = int8(p[2])
			}
		}
		if c&128 != 0 {
			for k := range soft {
				soft[k] /= 8
			}
		}
		r := captureResult{index: i, located: true, finders: true, key: key, first: f, cells: 1, clean: 1,
			phases: []phaseBits{{frame: f, soft: soft}}}
		if c&32 != 0 {
			r.key.session++
		}
		if c&64 != 0 {
			r.phases = append(r.phases, phaseBits{frame: (f + 1) % key.frames, soft: soft})
		}
		rs = append(rs, r)
	}
	if len(rs) == 0 {
		rs = append(rs, captureResult{})
	}
	return rs
}

// FuzzDecodeSoft is a cheaper second whole-decode target (SECURITY.md section 9.1): FuzzDecode's
// must-holds, on arbitrary soft bits instead of arbitrary frames. The vision chain is replaced
// (processCapture) and everything after it runs as Decode runs it: the accumulators, the inner and
// outer codes, the descriptor, the shard store, the repair, the stream hash and the unpacking into
// the output folder. The input is a list of at most 64 captures of a small transfer of F = 4 code
// frames, each a control byte c, a length byte n and n bytes of data (fewer at the input's end):
// c&3 is the code frame the capture shows; c>>2&3 its soft bits, 0 the true ones, 1 the true ones
// negated (confident and wrong), 2 the data repeated over them, 3 the true ones patched by the data,
// three bytes a patch (a position, big-endian 16 bits, and the value); c&16 shows no code; c&32
// names another transfer in its header (the session plus one); c&64 credits the next frame with the
// same soft bits as well; c&128 divides them by 8. Must hold: no panic; a decode that succeeds
// writes exactly the transfer's files; nothing is written outside the output folder and the
// temporary folder, and the temporary folder is left empty.
func FuzzDecodeSoft(f *testing.F) {
	sf := newSoftFixture(f)
	for _, s := range softSeeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		_ = sf.decode(t, b) // the must-holds are checked inside
	})
}

// softSeeds are FuzzDecodeSoft's seeds; TestDecodeSoftSeeds checks the first two's outcomes.
var softSeeds = [][]byte{
	{0, 0, 1, 0, 2, 0, 3, 0},                                                // each frame once: decodes
	{4, 0, 5, 0, 6, 0, 7, 0},                                                // each frame confidently wrong
	{32, 0, 0, 0, 1, 0, 2, 0, 3, 0},                                         // another transfer first
	{8, 2, 0x7f, 0x81, 9, 1, 0x40, 10, 0, 11, 0},                            // arbitrary soft bits
	{12, 6, 0, 0, 0x81, 0, 1, 0x7f, 1, 0, 2, 0, 3, 0},                       // patched
	{128, 0, 129, 0, 130, 0, 131, 0, 16, 0, 128, 0, 129, 0, 130, 0, 131, 0}, // weak, summed
	{64, 0, 66, 0}, // two frames a capture
}

// softFixture is FuzzDecodeSoft's transfer: its parameters, its true soft bits by code frame, and
// the SHA-256 of its files.
type softFixture struct {
	key   params
	truth map[uint32][]int8
	want  map[string][32]byte
}

// softShared is the fixture, made once per test binary for TestDecodeSoftSeeds,
// TestOverconfidentSoftBits and FuzzDecodeSoft, which never run at once; it is read only.
var softShared *softFixture

func newSoftFixture(tb testing.TB) *softFixture {
	tb.Helper()
	if softShared != nil {
		return softShared
	}
	in, want := writeInputs(tb, 50, 2500)
	path, res := encodeRaw(tb, profile480(in))
	frames, _ := readFrames(tb, video.NewRaw(), path)
	if res.Frames != len(frames) || len(frames) != 4 {
		tb.Fatalf("%d frames, F %d", len(frames), res.Frames)
	}
	sf := &softFixture{truth: map[uint32][]int8{}, want: want}
	var w captureWorker
	for i, fr := range frames {
		r := w.process(fr, i)
		if !r.located || len(r.phases) != 1 {
			tb.Fatalf("frame %d: located %v, %d phases", i, r.located, len(r.phases))
		}
		sf.key, sf.truth[r.phases[0].frame] = r.key, r.phases[0].soft
	}
	softShared = sf
	return sf
}

// decode decodes the captures input b describes, as Decode does with the vision chain replaced,
// checks FuzzDecodeSoft's must-holds and returns Decode's error.
func (sf *softFixture) decode(t *testing.T, b []byte) error {
	t.Helper()
	rs := softCaptures(b, sf.key, sf.truth)
	blank := &video.Frame{W: 16, H: 16, Bits: 8, Y: make([]uint16, 16*16), Cb: make([]uint16, 8*8), Cr: make([]uint16, 8*8)}
	recording := make([]*video.Frame, len(rs))
	for i := range recording {
		recording[i] = blank
	}
	dir := t.TempDir()
	rec := writeRawIn(t, dir, recording, 12)
	tmp, out := filepath.Join(dir, "tmp"), filepath.Join(dir, "out")
	if err := os.Mkdir(tmp, 0o750); err != nil {
		t.Fatal(err)
	}
	defer func() { processCapture = (*captureWorker).process }()
	processCapture = func(_ *captureWorker, _ *video.Frame, i int) captureResult { return rs[i] }
	_, err := Decode(context.Background(), DecodeConfig{Recordings: []string{rec}, Backend: video.NewRaw(), Workers: 1, TempDir: tmp,
		Unpack: payload.UnpackOptions{OutputDir: out}})
	if err == nil {
		checkOutput(t, out, sf.want)
	} else if fs := filesUnder(t, out); len(fs) != 0 {
		t.Fatalf("a failed decode (%v) wrote %v", err, fs)
	}
	if fs := filesUnder(t, tmp); len(fs) != 0 {
		t.Fatalf("temporary files left: %v", fs)
	}
	es, rerr := os.ReadDir(dir)
	if rerr != nil {
		t.Fatal(rerr)
	}
	for _, e := range es {
		if n := e.Name(); n != "tmp" && n != "out" && n != filepath.Base(rec) {
			t.Fatalf("written beside the output folder: %s", n)
		}
	}
	return err
}

// TestDecodeSoftSeeds: FuzzDecodeSoft reaches both outcomes: its first seed, each frame's true soft
// bits once, decodes the transfer, and its second, each frame's confidently wrong, does not.
func TestDecodeSoftSeeds(t *testing.T) {
	sf := newSoftFixture(t)
	if err := sf.decode(t, softSeeds[0]); err != nil {
		t.Errorf("true soft bits: %v", err)
	}
	if err := sf.decode(t, softSeeds[1]); err == nil {
		t.Error("confidently wrong soft bits decoded")
	}
}

// TestSoftCaptures: the input layout of FuzzDecodeSoft, so that its seeds mean what they say.
func TestSoftCaptures(t *testing.T) {
	key := params{frames: 4}
	truth := map[uint32][]int8{}
	for fr := range uint32(4) {
		truth[fr] = []int8{int8(fr + 1), -100, 50, 127}
	}
	rs := softCaptures([]byte{
		0, 0, // frame 0, true
		5, 0, // frame 1, negated
		10, 2, 7, 9, // frame 2, data repeated
		15, 3, 0, 1, 99, // frame 3, patched at 1
		16, 0, // no code
		32 | 64 | 128 | 2, 0, // another transfer, frames 2 and 3, divided by 8
		11, 200, 1, // frame 3, data repeated, which runs short
	}, key, truth)
	if len(rs) != 7 {
		t.Fatalf("%d captures", len(rs))
	}
	for i, r := range rs {
		if r.index != i {
			t.Errorf("capture %d has index %d", i, r.index)
		}
	}
	soft := func(i int) []int8 { return rs[i].phases[0].soft }
	eq := slices.Equal[[]int8]
	if !eq(soft(0), truth[0]) || !eq(soft(1), []int8{-2, 100, -50, -127}) || !eq(soft(2), []int8{7, 9, 7, 9}) ||
		!eq(soft(3), []int8{4, 99, 50, 127}) {
		t.Errorf("soft bits %v %v %v %v", soft(0), soft(1), soft(2), soft(3))
	}
	if rs[4].located {
		t.Error("capture 4 located")
	}
	if r := rs[5]; r.key.session != 1 || len(r.phases) != 2 || r.phases[1].frame != 3 || !eq(r.phases[0].soft, []int8{0, -12, 6, 15}) {
		t.Errorf("capture 5: %+v", r)
	}
	if r := rs[6]; !r.located || r.phases[0].frame != 3 || !eq(r.phases[0].soft, []int8{1, 1, 1, 1}) {
		t.Errorf("capture 6: %+v", r)
	}
	if rs := softCaptures(nil, key, truth); len(rs) != 1 || rs[0].located {
		t.Errorf("empty input: %+v", rs)
	}
	many := make([]byte, 2*(softFuzzMax+10))
	if rs := softCaptures(many, key, truth); len(rs) != softFuzzMax {
		t.Errorf("%d captures, want at most %d", len(rs), softFuzzMax)
	}
}
