package pipeline

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"testing"

	"github.com/platten/qrvideotransfer/internal/fec/ldpc"
	"github.com/platten/qrvideotransfer/internal/payload"
	"github.com/platten/qrvideotransfer/internal/video"
)

// overconfident turns codeword bits (one per sent bit, 0 or 1) into the most confident soft bits
// the decoder holds, 127 for a 0 and -127 for a 1.
func overconfident(bits []byte) []int8 {
	s := make([]int8, len(bits))
	for t, b := range bits {
		s[t] = 127
		if b == 1 {
			s[t] = -127
		}
	}
	return s
}

// xorBits returns the bitwise sum of codewords of equal length.
func xorBits(cws ...[]byte) []byte {
	out := slices.Clone(cws[0])
	for _, cw := range cws[1:] {
		for t := range out {
			out[t] ^= cw[t]
		}
	}
	return out
}

// treeUnder lists every entry under dir, of any type, folders included, relative, slash-separated
// and sorted.
func treeUnder(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != dir {
			r, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(r))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

// decodeResults decodes captures rs as Decode does with the vision chain replaced, as
// FuzzDecodeSoft does, and returns the decoder's final state and Decode's error. It checks the whole
// tree of the decode's folder: a decode that succeeds leaves exactly the transfer's files and their
// folders in the output folder, one that fails leaves no output folder, and either leaves the
// recording and an empty temporary folder and nothing else.
func (sf *softFixture) decodeResults(t *testing.T, rs []captureResult) (*decoder, error) {
	t.Helper()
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
	var d *decoder
	_, err := decode(context.Background(), DecodeConfig{Recordings: []string{rec}, Backend: video.NewRaw(), Workers: 1, TempDir: tmp,
		Unpack: payload.UnpackOptions{OutputDir: out}}, &d)
	want := []string{filepath.Base(rec), "tmp"}
	if err == nil {
		checkOutput(t, out, sf.want)
		// The transfer's folders: writeInputs' payload and payload/sub, empty in this transfer.
		want = append(want, "out", "out/payload", "out/payload/sub")
		for p := range sf.want {
			for q := "out/" + p; q != "out"; q = path.Dir(q) {
				if !slices.Contains(want, q) {
					want = append(want, q)
				}
			}
		}
	}
	slices.Sort(want)
	if got := treeUnder(t, dir); !slices.Equal(got, want) {
		t.Errorf("decode (error %v) left %q, want %q", err, got, want)
	}
	return d, err
}

// TestOverconfidentSoftBits: overconfident soft bits can make a decode fail with an error, never
// emit wrong output (DESIGN.md section 19, M7, "overconfident soft bits and wrong output"; SECURITY.md
// T8). FuzzDecodeSoft's transfer is shown once a code frame, every soft bit at the decoder's full
// confidence, 127, with codeword c of frame f forged from the frame's true codewords. Every inner
// codeword's information ends in a CRC-32C of its shard (FORMAT.md section 8), and the code and the
// CRC are linear but for the CRC's constant, so:
//   - the sum of two codewords satisfies every parity check, and its CRC is off by the CRC of a zero
//     shard: the LDPC decoder accepts it at once, and only the CRC refuses it. The codeword is never
//     stored, the outer code rebuilds its shard, and the decode writes exactly the transfer's files.
//   - the sum of three codewords satisfies every parity check and its CRC: the inner code accepts it,
//     with a wrong shard, a data shard of the stream. Only the stream hash refuses it: the decode
//     ends in ErrStreamHash and writes nothing.
//
// And the true codewords negated at full confidence decode nothing: an error, nothing written.
func TestOverconfidentSoftBits(t *testing.T) {
	sf := newSoftFixture(t)
	g, err := newGeometry(sf.key)
	if err != nil {
		t.Fatal(err)
	}
	code, err := ldpc.New(sf.key.inner)
	if err != nil {
		t.Fatal(err)
	}
	n := g.sent
	// The true codewords and shards, by frame and codeword.
	type truthCW struct {
		bits  []byte
		shard []byte
	}
	cws := map[uint32][]truthCW{}
	packed := make([]byte, (code.N()+7)/8)
	for f, soft := range sf.truth {
		for c := range g.cpf {
			shard := make([]byte, code.ShardSize())
			if _, ok := code.Decode(shard, soft[c*n:(c+1)*n]); !ok {
				t.Fatalf("frame %d codeword %d: the true soft bits do not decode", f, c)
			}
			code.Encode(packed, shard)
			bits := make([]byte, n)
			for i := range bits {
				bits[i] = packed[i/8] >> (7 - i%8) & 1
			}
			cws[f] = append(cws[f], truthCW{bits, shard})
		}
	}
	desc, plan, ok, err := decodeDescriptor(code, make([]byte, code.ShardSize()), sf.truth[0][:n], &sf.key, g)
	if !ok || err != nil {
		t.Fatalf("descriptor: %v %v", ok, err)
	}
	// The target: codeword c of frame f carrying a data shard within the stream, and two other
	// codewords of the frame whose shards differ, so that the three sum to a wrong shard.
	tf, tc, o1, o2 := -1, -1, -1, -1
	for f := 0; f < int(sf.key.frames) && tf < 0; f++ {
		for c := 1; c < g.cpf && tf < 0; c++ {
			b, s := plan.Locate(plan.Packet(f, c, g.cpf))
			if s >= plan.K || plan.DataOffset(b, s) >= desc.StreamLen {
				continue
			}
			for a := range g.cpf {
				for z := a + 1; z < g.cpf; z++ {
					if a != c && z != c && tf < 0 && !bytes.Equal(cws[uint32(f)][a].shard, cws[uint32(f)][z].shard) {
						tf, tc, o1, o2 = f, c, a, z
					}
				}
			}
		}
	}
	if tf < 0 {
		t.Fatal("no data shard with two other distinct codewords in its frame")
	}
	frameCW := cws[uint32(tf)]
	two := xorBits(frameCW[tc].bits, frameCW[o1].bits)
	three := xorBits(frameCW[tc].bits, frameCW[o1].bits, frameCW[o2].bits)
	// The guards, directly: the inner code's parity checks pass for both forgeries before any
	// iteration; the CRC refuses the first and passes the second, whose shard is wrong.
	shard := make([]byte, code.ShardSize())
	if iters, ok := code.Decode(shard, overconfident(two)); iters != 0 || ok {
		t.Fatalf("the sum of two codewords: %d iterations, accepted %v; want parity passing at once and the CRC refusing", iters, ok)
	}
	if iters, ok := code.Decode(shard, overconfident(three)); iters != 0 || !ok || bytes.Equal(shard, frameCW[tc].shard) {
		t.Fatalf("the sum of three codewords: %d iterations, accepted %v, shard true %v; want a wrong shard accepted at once",
			iters, ok, bytes.Equal(shard, frameCW[tc].shard))
	}

	// captures shows each code frame once, every codeword at full confidence: the true bits, with
	// codeword tc of frame tf replaced by forged, unless forged is nil; negated when neg.
	captures := func(forged []byte, negate bool) []captureResult {
		var rs []captureResult
		for f := range sf.key.frames {
			soft := make([]int8, 0, g.cpf*n)
			for c, cw := range cws[f] {
				bits := cw.bits
				if forged != nil && int(f) == tf && c == tc {
					bits = forged
				}
				soft = append(soft, overconfident(bits)...)
			}
			if negate {
				for k := range soft {
					soft[k] = neg(soft[k])
				}
			}
			rs = append(rs, captureResult{index: int(f), located: true, finders: true, key: sf.key, first: f, cells: 1, clean: 1,
				phases: []phaseBits{{frame: f, soft: soft}}})
		}
		return rs
	}

	if _, err := sf.decodeResults(t, captures(nil, false)); err != nil {
		t.Fatalf("the true codewords at full confidence: %v", err)
	}
	d, err := sf.decodeResults(t, captures(two, false))
	if err != nil {
		t.Errorf("the sum of two codewords: %v, want the shard rebuilt and the transfer decoded", err)
	} else if fa := d.frames[uint32(tf)]; fa == nil || fa.done[tc] {
		t.Error("the sum of two codewords was stored as a shard")
	}
	if _, err := sf.decodeResults(t, captures(three, false)); !errors.Is(err, ErrStreamHash) {
		t.Errorf("the sum of three codewords: %v, want %v", err, ErrStreamHash)
	}
	var short *ShortError
	if _, err := sf.decodeResults(t, captures(nil, true)); !errors.As(err, &short) {
		t.Errorf("the true codewords negated: %v, want a ShortError", err)
	}
}
