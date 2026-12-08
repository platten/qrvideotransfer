package pipeline

import (
	"context"
	"errors"
	"testing"
)

// TestFlushCancelled: flush, which attempts every pending frame at a recording's end, honours the
// decode's cancellation between frames as attemptDue does (SECURITY.md section 9.5): with the
// descriptor decoded and frames still pending, a cancelled decode's flush returns the
// cancellation and attempts none of them.
func TestFlushCancelled(t *testing.T) {
	key, truth := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d := &decoder{c: &DecodeConfig{}, ctx: ctx, tmp: t.TempDir(), frames: map[uint32]*frameAcc{}, softCap: MaxSoftBytes}
	defer d.close()
	for f := range uint32(4) {
		if err := d.apply(captureResult{index: int(f), located: true, key: key, cells: 1, clean: 1,
			phases: []phaseBits{{frame: f, soft: truth[f]}}}); err != nil {
			t.Fatal(err)
		}
	}
	if d.desc == nil {
		t.Fatal("the descriptor did not decode")
	}
	pending := append([]uint32(nil), d.pending...)
	if len(pending) < 2 {
		t.Fatalf("%d frames pending, want several", len(pending))
	}
	cancel()
	err := d.flush()
	if !errors.Is(err, context.Canceled) {
		t.Errorf("flush of a cancelled decode: %v, want %v", err, context.Canceled)
	}
	for _, f := range pending {
		if fa := d.frames[f]; fa == nil || !fa.dirty {
			t.Errorf("frame %d was attempted after the decode was cancelled", f)
		}
	}
}
