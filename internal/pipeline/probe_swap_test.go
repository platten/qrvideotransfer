package pipeline

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/platten/qrvideotransfer/internal/payload"
	"github.com/platten/qrvideotransfer/internal/video"
)

// swapBackend is the raw backend, except that once Probe has described a recording it replaces the
// file with another: a recording whose contents change between the two times qrvt opens it (a file
// on a share or a FUSE mount the attacker serves, or one still being written). With lie set, the
// decoder it opens reports the first probe's description whatever it reads.
type swapBackend struct {
	video.Backend
	with string
	lie  bool
	lied video.ClipInfo // the first probe's description, when lie is set
}

func (b *swapBackend) Probe(ctx context.Context, path string) (video.ClipInfo, error) {
	info, err := b.Backend.Probe(ctx, path)
	if err == nil {
		err = os.Rename(b.with, path)
	}
	if b.lie {
		b.lied = info
	}
	return info, err
}

func (b *swapBackend) NewDecoder(ctx context.Context, path string, c video.DecodeConfig) (video.Decoder, error) {
	dec, err := b.Backend.NewDecoder(ctx, path, c)
	if err != nil || !b.lie {
		return dec, err
	}
	return lyingDecoder{dec, b.lied}, nil
}

// lyingDecoder is a decoder whose Info is info, whatever its frames are.
type lyingDecoder struct {
	video.Decoder
	info video.ClipInfo
}

func (d lyingDecoder) Info() video.ClipInfo { return d.info }

// flatFrames returns n mid-grey frames of w x h, 8 bits.
func flatFrames(n, w, h int) []*video.Frame {
	var out []*video.Frame
	for range n {
		f := &video.Frame{W: w, H: h, Bits: 8, Y: make([]uint16, w*h), Cb: make([]uint16, w*h/4), Cr: make([]uint16, w*h/4)}
		for i := range f.Y {
			f.Y[i] = 128
		}
		for i := range f.Cb {
			f.Cb[i], f.Cr[i] = 128, 128
		}
		out = append(out, f)
	}
	return out
}

// TestRecordingChangedNoFrames: the comparison of the decoder's description with the budgeted probe
// is a check of its own, not only the per-capture size check under another name. The recording is
// replaced, after the probe, by a raw file of no frames at 3840 x 2160: no capture is ever read, so
// only the comparison can refuse it, as video.ErrInvalidVideo; without it the decode ends short.
func TestRecordingChangedNoFrames(t *testing.T) {
	small := writeRawIn(t, t.TempDir(), flatFrames(2, 64, 64), 12)
	empty := filepath.Join(t.TempDir(), "empty.raw")
	enc, err := video.NewRaw().NewEncoder(context.Background(), empty, video.EncodeConfig{Width: 3840, Height: 2160, FPS: 12})
	if err != nil {
		t.Fatal(err)
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	_, err = Decode(context.Background(), DecodeConfig{Recordings: []string{small},
		Backend: &swapBackend{Backend: video.NewRaw(), with: empty},
		TempDir: t.TempDir(), Unpack: payload.UnpackOptions{OutputDir: filepath.Join(t.TempDir(), "out")}})
	if !errors.Is(err, video.ErrInvalidVideo) {
		t.Errorf("decode of a recording replaced by a 3840 x 2160 file of no frames: %v, want %v", err, video.ErrInvalidVideo)
	}
}

// TestRecordingChangedAfterProbe (review A, M4): the pipeline sizes its vision workers and the
// grid-stage budget (SECURITY.md section 5, "Vision workers per decode") from the probe it makes
// itself (scanRun.recording calls Backend.Probe), and then opens the recording a second time with
// NewDecoder, which probes again. A recording that reads as 64 x 64 at the first open and as
// 3840 x 2160 at the second must not be decoded with the worker count of a 64 x 64 capture: the
// decode is refused (video.ErrInvalidVideo) and no capture of another size reaches the vision
// workers, whether the decoder reports the new size (Info) or only its frames show it.
func TestRecordingChangedAfterProbe(t *testing.T) {
	for _, lie := range []bool{false, true} {
		name := "the decoder reports it"
		if lie {
			name = "only the frames show it"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			small := writeRawIn(t, dir, flatFrames(2, 64, 64), 12)
			bigDir := t.TempDir()
			big := writeRawIn(t, bigDir, flatFrames(4, 3840, 2160), 12)

			var mu sync.Mutex
			sizes := map[[2]int]int{}
			old := processCapture
			processCapture = func(w *captureWorker, f *video.Frame, i int) captureResult {
				mu.Lock()
				sizes[[2]int{f.W, f.H}]++
				mu.Unlock()
				return captureResult{index: i}
			}
			t.Cleanup(func() { processCapture = old })

			_, err := Decode(context.Background(), DecodeConfig{Recordings: []string{small},
				Backend: &swapBackend{Backend: video.NewRaw(), with: big, lie: lie},
				TempDir: t.TempDir(), Unpack: payload.UnpackOptions{OutputDir: filepath.Join(t.TempDir(), "out")}})
			t.Logf("decode: %v; capture sizes seen by the vision workers: %v", err, sizes)
			wSmall, _ := decodeWorkers(0, 64, 64)
			wBig, _ := decodeWorkers(0, 3840, 2160)
			t.Logf("workers budgeted for the probed 64 x 64: %d; the budget allows %d for 3840 x 2160", wSmall, wBig)
			for s := range sizes {
				if s != [2]int{64, 64} {
					t.Fatalf("the vision workers received %d x %d captures from a recording probed, and budgeted for, as 64 x 64", s[0], s[1])
				}
			}
			if !errors.Is(err, video.ErrInvalidVideo) {
				t.Errorf("decode: %v, want %v", err, video.ErrInvalidVideo)
			}
		})
	}
}
