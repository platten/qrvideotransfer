package pipeline

import (
	"runtime"
	"testing"
)

// TestRecordHeapCounted (review 3, F2): SECURITY.md section 5 ("Soft-bit store") states 256 MB for
// the summed soft bits and the per-frame records together, and section 9.5 that a full store adds
// up to 256 MiB to the heap. The records are counted by frameRecordBytes. A hostile recording that
// shows many distinct code frames of a long transfer whose descriptor never decodes fills the store
// with records alone (their soft bits are evicted first). This test fills a store with records
// only and compares the live heap they hold with what the cap counts. It fails when the heap held
// is more than 1.2 times the bytes counted.
func TestRecordHeapCounted(t *testing.T) {
	raceSkipStatistics(t)
	t.Run("fixture grid", func(t *testing.T) {
		key, _ := fixture(t)
		recordHeap(t, key)
	})
	t.Run("smallest grid", func(t *testing.T) {
		key, _ := fixture(t)
		// The smallest square grid whose frame holds two codewords: the fewest bytes counted a record.
		for gx := uint16(30); ; gx++ {
			key.gridX, key.gridY = gx, gx
			if _, err := newGeometry(key); err == nil {
				break
			}
		}
		recordHeap(t, key)
	})
}

func recordHeap(t *testing.T, key params) {
	key.frames = 1 << 20 // a long transfer; the descriptor never decodes
	g, err := newGeometry(key)
	if err != nil {
		t.Fatal(err)
	}
	truth := map[uint32][]int8{0: make([]int8, g.cpf*g.sent)}
	const n = 100000
	d := &decoder{c: &DecodeConfig{}, tmp: t.TempDir(), frames: map[uint32]*frameAcc{}, softCap: MaxSoftBytes}
	defer d.close()
	// Room for every record and less than one frame's soft bits beside them: the soft bits go at once.
	d.softCap = n*frameRecordBytes(g.cpf) + int64(g.sent)
	soft := append([]int8(nil), truth[0]...)
	clear(soft[:g.sent]) // no descriptor
	// Lock first, so that the per-transfer allocations (seen bitmap, lock tracker) are not measured.
	if err := d.apply(captureResult{index: -10, located: true, key: key, cells: 1, clean: 1}); err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for i := range n {
		if err := d.apply(captureResult{index: 3 * i, located: true, key: key, cells: 1, clean: 1,
			phases: []phaseBits{{frame: uint32(i), soft: soft}}}); err != nil {
			t.Fatal(err)
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	held := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	used := d.usedBytes()
	t.Logf("C = %d: %d records, %d held soft bytes; counted %d bytes (%.1f a record), live heap grew %d bytes (%.1f a record), ratio %.2f",
		g.cpf, len(d.frames), d.softBytes, used, float64(used)/float64(len(d.frames)), held, float64(held)/float64(len(d.frames)),
		float64(held)/float64(used))
	if len(d.frames) != n {
		t.Fatalf("%d records kept, want %d", len(d.frames), n)
	}
	if float64(held) > 1.2*float64(used) {
		t.Errorf("records hold %d bytes of heap, %.2f times the %d bytes counted against the soft-bit cap", held, float64(held)/float64(used), used)
	}
	runtime.KeepAlive(d)
}
