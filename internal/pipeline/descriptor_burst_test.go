package pipeline

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/platten/qrvideotransfer/internal/prng"
	"github.com/platten/qrvideotransfer/internal/video"
)

// TestDescriptorBurst (review 3, F3): the LDPC decoder runs serially on the decode's own goroutine.
// Before the descriptor decodes nothing is attempted, and every frame's soft bits wait in the store
// (up to its 256 MB cap). The capture whose codeword 0 completes the descriptor then queues every
// frame held for an attempt (tryDescriptor), and attemptDue attempts all of them within that one
// capture. A hostile recording that withholds codeword 0 until the store is full therefore makes
// one capture bring every codeword the store holds: at the cap about 256 MiB / 1,792 = 150,000
// attempts with the `normal` code (1,542 sent bits, counted at their size class, 1,792 bytes),
// 75 to 90 s at 0.5 to 0.6 ms each, against the 4 x (C - 1) of any other capture. SECURITY.md section 9.5 states that burst, bounded by the store (the review's first
// assertion, at most 4 x (C - 1), is the figure it restated), and the burst honours a
// cancellation between frames.
// This test builds a transfer of a few hundred frames, shows every frame but one with codeword 0
// blank and the other codewords noise, then shows the last frame's true soft bits, and counts the
// attempts that one capture brings: at most the codewords the store held, one per codeword's soft
// bits as counted, plus the last frame's own. Then it does the same with the decode cancelled
// shortly after the burst starts, which must end it early with the cancellation.
func TestDescriptorBurst(t *testing.T) {
	in, _ := writeInputs(t, 1, 400000)
	path, _ := encodeRaw(t, profile480(in))
	frames, _ := readFrames(t, video.NewRaw(), path)
	var w captureWorker
	r0 := w.process(frames[0], 0)
	if !r0.located || len(r0.phases) != 1 {
		t.Fatalf("frame 0: located %v, %d phases", r0.located, len(r0.phases))
	}
	key, f0, truth0 := r0.key, r0.phases[0].frame, r0.phases[0].soft
	g, err := newGeometry(key)
	if err != nil {
		t.Fatal(err)
	}
	// burst fills a decoder with every frame but f0, codeword 0 blank, then shows f0; it returns the
	// time that took, the bytes held before it, the attempts it made and apply's error.
	burst := func(ctx context.Context, cancel func()) (took time.Duration, held int64, attempts int, err error) {
		d := &decoder{c: &DecodeConfig{}, ctx: ctx, tmp: t.TempDir(), frames: map[uint32]*frameAcc{}, softCap: MaxSoftBytes}
		t.Cleanup(d.close)
		rng := prng.SplitMix64{State: 7}
		idx := 0
		for f := range key.frames {
			if f == f0 {
				continue
			}
			soft := make([]int8, g.cpf*g.sent)
			for i := g.sent; i < len(soft); i++ { // codeword 0 blank: the descriptor waits
				soft[i] = int8(rng.Next()%31) - 15
			}
			if err := d.apply(captureResult{index: idx, located: true, key: key, cells: 1, clean: 1,
				phases: []phaseBits{{frame: f, soft: soft}}}); err != nil {
				t.Fatal(err)
			}
			idx += 3
		}
		if d.desc != nil {
			t.Fatal("the descriptor decoded early")
		}
		held = d.softBytes
		if cancel != nil {
			time.AfterFunc(50*time.Millisecond, cancel)
		}
		start := time.Now()
		err = d.apply(captureResult{index: idx, located: true, key: key, cells: 1, clean: 1,
			phases: []phaseBits{{frame: f0, soft: truth0}}})
		took = time.Since(start)
		if d.desc == nil {
			t.Fatal("the descriptor did not decode")
		}
		for _, fa := range d.frames {
			if fa.dirty {
				continue // not attempted yet
			}
			for c := 1; c < g.cpf; c++ {
				if fa.soft[c] != nil || fa.done[c] {
					attempts++
				}
			}
		}
		return took, held, attempts, err
	}

	took, held, attempts, err := burst(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	bound := int(held/allocBytes(int64(g.sent))) + g.cpf - 1 // a codeword's soft bits count their size class
	t.Logf("F %d, C %d: one capture brought %d LDPC attempts in %v (%.2f ms each); %d soft bytes held before it, bound %d; any other capture's figure is 4 x (C - 1) = %d",
		key.frames, g.cpf, attempts, took, float64(took.Microseconds())/1000/float64(max(attempts, 1)), held, bound, 4*(g.cpf-1))
	if attempts <= 4*(g.cpf-1) {
		t.Fatalf("one capture brought %d attempts; the test needs a burst over 4 x (C - 1) = %d", attempts, 4*(g.cpf-1))
	}
	if attempts > bound {
		t.Errorf("one capture brought %d attempts, more than the %d codewords the store held and the frame's own", attempts, bound)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cut, _, partial, err := burst(ctx, cancel)
	t.Logf("cancelled 50 ms into the burst: %v after %v, %d of %d attempts made", err, cut, partial, attempts)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("the burst ended with %v, want %v", err, context.Canceled)
	}
	if partial >= attempts {
		t.Errorf("the cancelled burst made all %d attempts", partial)
	}
}
