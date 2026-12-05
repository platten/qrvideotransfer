package pipeline

import (
	"testing"
	"time"

	"github.com/platten/qrvideotransfer/internal/prng"
	"github.com/platten/qrvideotransfer/internal/video"
)

// TestDescriptorBurst (review 3, F3): SECURITY.md section 9.5 states that the LDPC decoder runs
// serially on the decode's own goroutine and that "a capture can bring 4 x (C - 1) attempts", about
// 9 s at most. Before the descriptor decodes nothing is attempted, and every frame's soft bits wait
// in the store (up to its 256 MB cap). The capture whose codeword 0 completes the descriptor then
// queues every frame held for an attempt (tryDescriptor), and attemptDue attempts all of them
// within that one capture. A hostile recording that withholds codeword 0 until the store is full
// therefore makes one capture bring every codeword the store holds: at the cap about
// 256 MiB / 1,542 = 174,000 attempts with the `normal` code, about 90 s at 0.5 ms each.
// This test builds a transfer of a few hundred frames, shows every frame but one with codeword 0
// blank and the other codewords noise, then shows the last frame's true soft bits, and counts the
// attempts that one capture brings. It fails when they exceed 4 x (C - 1).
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
	d := &decoder{c: &DecodeConfig{}, tmp: t.TempDir(), frames: map[uint32]*frameAcc{}, softCap: MaxSoftBytes}
	defer d.close()
	g, err := newGeometry(key)
	if err != nil {
		t.Fatal(err)
	}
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
	start := time.Now()
	if err := d.apply(captureResult{index: idx, located: true, key: key, cells: 1, clean: 1,
		phases: []phaseBits{{frame: f0, soft: truth0}}}); err != nil {
		t.Fatal(err)
	}
	took := time.Since(start)
	if d.desc == nil {
		t.Fatal("the descriptor did not decode")
	}
	attempts := 0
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
	t.Logf("F %d, C %d: one capture brought %d LDPC attempts in %v (%.2f ms each); the stated figure is 4 x (C - 1) = %d",
		key.frames, g.cpf, attempts, took, float64(took.Microseconds())/1000/float64(max(attempts, 1)), 4*(g.cpf-1))
	if attempts > 4*(g.cpf-1) {
		t.Errorf("one capture brought %d attempts, more than 4 x (C - 1) = %d", attempts, 4*(g.cpf-1))
	}
}
