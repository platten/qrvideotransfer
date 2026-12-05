package video

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// mp4Box is an MP4 box of type typ holding the parts given.
func mp4Box(typ string, parts ...[]byte) []byte {
	n := 8
	for _, p := range parts {
		n += len(p)
	}
	b := binary.BigEndian.AppendUint32(nil, uint32(n)) //nolint:gosec // test
	b = append(b, typ...)
	for _, p := range parts {
		b = append(b, p...)
	}
	return b
}

// mp4U32 is the big-endian bytes of vs.
func mp4U32(vs ...uint32) []byte {
	var b []byte
	for _, v := range vs {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	return b
}

// mp4Find returns the box at path inside b (a sequence of boxes), header included, or nil.
func mp4Find(b []byte, path ...string) []byte {
	for len(b) >= 8 {
		n := int(binary.BigEndian.Uint32(b))
		if n < 8 || n > len(b) {
			return nil
		}
		if string(b[4:8]) == path[0] {
			if len(path) == 1 {
				return b[:n]
			}
			return mp4Find(b[8:n], path[1:]...)
		}
		b = b[n:]
	}
	return nil
}

// aliasedMP4 builds an MP4 of chunks x perChunk frames of w x h from an engine-made clip of perChunk
// all-intra frames: every sample padded with a filler NAL unit to one size, and every chunk offset
// pointing at the same perChunk samples. It returns the file's bytes and the frames it declares.
func aliasedMP4(t *testing.T, b *Embedded, w, h, perChunk, chunks int) ([]byte, int) {
	t.Helper()
	dir := t.TempDir()
	run := filepath.Join(dir, "run.h264")
	e, err := b.NewEncoder(t.Context(), run, EncodeConfig{Width: w, Height: h, FPS: 12})
	if err != nil {
		t.Fatal(err)
	}
	// One more frame than the chunk holds (and one more to keep the run even): the first carries
	// x264's long version SEI, and is left out so that every sample stays small.
	for i := range perChunk + 2 {
		f, _ := codeFrame(w, h, 2, 3, i)
		if err := e.WriteFrame(f); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "src.mp4")
	if err := b.Concat(t.Context(), []string{run}, src, 12); err != nil {
		t.Fatal(err)
	}
	m, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	stbl := []string{"moov", "trak", "mdia", "minf", "stbl"}
	stsd := mp4Find(m, append(stbl, "stsd")...)
	stsz := mp4Find(m, append(stbl, "stsz")...)
	stco := mp4Find(m, append(stbl, "stco")...)
	if stsd == nil || stsz == nil || stco == nil {
		t.Fatal("source MP4 lacks stsd, stsz or stco")
	}
	if binary.BigEndian.Uint32(stsz[12:]) != 0 || int(binary.BigEndian.Uint32(stsz[16:])) != perChunk+2 {
		t.Fatalf("source stsz: %x", stsz[:20])
	}
	off := int(binary.BigEndian.Uint32(stco[16:])) + int(binary.BigEndian.Uint32(stsz[20:]))
	var sizes []int
	maxSize := 0
	for i := 1; i <= perChunk; i++ {
		s := int(binary.BigEndian.Uint32(stsz[20+4*i:]))
		sizes = append(sizes, s)
		maxSize = max(maxSize, s)
	}
	size := maxSize + 6 // room for the smallest filler NAL unit: 4-byte length, type 12, 0x80
	var data []byte
	for _, s := range sizes {
		data = append(data, m[off:off+s]...)
		fill := size - s - 4
		data = binary.BigEndian.AppendUint32(data, uint32(fill)) //nolint:gosec // test
		data = append(data, 0x0c)
		data = append(data, bytes.Repeat([]byte{0xff}, fill-2)...)
		data = append(data, 0x80)
		off += s
	}
	frames := perChunk * chunks
	ftyp := mp4Box("ftyp", []byte("isom"), mp4U32(512), []byte("isomiso2avc1mp41"))
	mdat := mp4Box("mdat", data)
	dataAt := uint32(len(ftyp) + 8) //nolint:gosec // test
	unity := mp4U32(0x00010000, 0, 0, 0, 0x00010000, 0, 0, 0, 0x40000000)
	mvhd := mp4Box("mvhd", mp4U32(0, 0, 0, 12, uint32(frames), 0x00010000), []byte{1, 0}, make([]byte, 10), unity, //nolint:gosec // test
		make([]byte, 24), mp4U32(2))
	tkhd := mp4Box("tkhd", mp4U32(3, 0, 0, 1, 0, uint32(frames), 0, 0), make([]byte, 8), unity, //nolint:gosec // test
		mp4U32(uint32(w)<<16, uint32(h)<<16)) //nolint:gosec // test
	mdhd := mp4Box("mdhd", mp4U32(0, 0, 0, 12, uint32(frames)), []byte{0x55, 0xc4, 0, 0}) //nolint:gosec // test
	hdlr := mp4Box("hdlr", mp4U32(0, 0), []byte("vide"), make([]byte, 12), []byte("VideoHandler\x00"))
	vmhd := mp4Box("vmhd", mp4U32(1), make([]byte, 8))
	dinf := mp4Box("dinf", mp4Box("dref", mp4U32(0, 1), mp4Box("url ", mp4U32(1))))
	stts := mp4Box("stts", mp4U32(0, 1, uint32(frames), 1))        //nolint:gosec // test
	stsc := mp4Box("stsc", mp4U32(0, 1, 1, uint32(perChunk), 1))   //nolint:gosec // test
	stszN := mp4Box("stsz", mp4U32(0, uint32(size), uint32(frames))) //nolint:gosec // test
	co := mp4U32(0, uint32(chunks))                                  //nolint:gosec // test
	for range chunks {
		co = binary.BigEndian.AppendUint32(co, dataAt)
	}
	stcoN := mp4Box("stco", co)
	moov := mp4Box("moov", mvhd, mp4Box("trak", tkhd, mp4Box("mdia", mdhd, hdlr,
		mp4Box("minf", vmhd, dinf, mp4Box("stbl", stsd, stts, stsc, stszN, stcoN)))))
	return append(append(ftyp, mdat...), moov...), frames
}

// statedSecondsPerByte is SECURITY.md section 5's figure for a file at MaxDecodedPixelsPerInputByte:
// about 5 instance-minutes per megabyte.
const statedSecondsPerByte = 300.0 / 1e6

// workLimits are the limits whose refusal of a file that demands too much decoding work passes
// TestTinyFrameWork.
var workLimits = map[string]bool{"MaxDecodedPixelsPerInputByte": true}

// TestTinyFrameWork (M7 security review, M3): MaxDecodedPixelsPerInputByte counted pixels, but the
// cost of a decoded frame does not shrink with the frame. A 2 x 2 file whose sample table repeats one
// chunk of 1,000 frames 10,000 times (about 100 KB declaring 10 million frames) passed both the
// probe's check and the check while decoding (about 380 pixels per byte against the limit of
// 10,000), and took about 53 us a frame through a worker, about 17 times SECURITY.md's "about 5
// instance-minutes" per megabyte; the stall watchdog never fires, since every frame is progress. It
// must now be refused for its work, or decode, within twice the time SECURITY.md states a file of its
// size may demand at the limit.
func TestTinyFrameWork(t *testing.T) {
	b := embedded(t)
	mp4, frames := aliasedMP4(t, b, 2, 2, 1000, 10000)
	path := filepath.Join(t.TempDir(), "tiny.mp4")
	if err := os.WriteFile(path, mp4, 0o600); err != nil {
		t.Fatal(err)
	}
	allow := time.Duration(2 * statedSecondsPerByte * float64(len(mp4)) * float64(time.Second))
	t.Logf("file %d bytes declaring %d frames of 2 x 2 (%.0f pixels per byte); allowed %v",
		len(mp4), frames, float64(frames)*4/float64(len(mp4)), allow)
	ctx, cancel := context.WithTimeout(t.Context(), allow)
	defer cancel()
	start := time.Now()
	n := 0
	d, err := b.NewDecoder(ctx, path, DecodeConfig{})
	if err == nil {
		t.Logf("probe: %+v", d.Info())
		var f Frame
		for {
			err = d.Next(&f)
			if err != nil {
				break
			}
			n++
		}
		_ = d.Close()
	}
	el := time.Since(start)
	var le *LimitError
	switch {
	case errors.As(err, &le) && workLimits[le.Limit] && el <= allow:
		t.Logf("refused after %d frames in %v: %v", n, el, err)
		return
	case errors.Is(err, io.EOF) && el <= allow:
		t.Logf("decoded %d frames in %v", n, el)
		return
	}
	per := el / time.Duration(max(n, 1))
	t.Fatalf("after %v (%v), %d of %d frames decoded, %v a frame: the whole file would take about %v, "+
		"%.0f times SECURITY.md's 5 instance-minutes per megabyte for its %d bytes",
		el.Round(time.Millisecond), err, n, frames, per, (per * time.Duration(frames)).Round(time.Second),
		(per * time.Duration(frames)).Seconds()/(statedSecondsPerByte*float64(len(mp4))), len(mp4))
}
