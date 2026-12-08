package pipeline

import (
	"runtime"
	"testing"
)

// TestSoftHeapCounted: SECURITY.md section 5 ("Soft-bit store") caps the summed soft bits and the
// frame records together at 256 MB, and section 9.5 says a full store adds up to 256 MiB to the
// heap. A codeword's soft bits are one allocation of its sent bits, which the Go allocator rounds
// up to its size class (1,542 to 1,792 for `normal`, 1,892 to 2,048 for inner code 1), so the cap
// must count the size class, not the sent bits. This test fills a store with frames holding soft
// bits for every codeword, from a transfer whose descriptor never decodes, and compares the live
// heap they hold with what the cap counts. It fails when the heap is more than 1.05 times it.
func TestSoftHeapCounted(t *testing.T) {
	raceSkipStatistics(t)
	key, _ := fixture(t)
	key.frames = 1 << 16 // a long transfer; the descriptor never decodes
	g, err := newGeometry(key)
	if err != nil {
		t.Fatal(err)
	}
	const n = 2000
	d := &decoder{c: &DecodeConfig{}, tmp: t.TempDir(), frames: map[uint32]*frameAcc{}, softCap: MaxSoftBytes}
	defer d.close()
	soft := make([]int8, g.cpf*g.sent)
	for i := g.sent; i < len(soft); i++ { // codeword 0 blank: no descriptor
		soft[i] = int8(i%15) - 7
	}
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
	t.Logf("C = %d, %d sent bits a codeword: %d frames holding soft bits; counted %d bytes (%d soft, %d records), live heap grew %d bytes, ratio %.3f",
		g.cpf, g.sent, len(d.frames), used, d.softBytes, d.bookBytes, held, float64(held)/float64(used))
	if len(d.frames) != n || d.softBytes == 0 {
		t.Fatalf("%d frames kept, %d soft bytes; want %d frames holding soft bits", len(d.frames), d.softBytes, n)
	}
	if float64(held) > 1.05*float64(used) {
		t.Errorf("the store holds %d bytes of heap, %.3f times the %d bytes counted against the soft-bit cap", held, float64(held)/float64(used), used)
	}
	runtime.KeepAlive(d)
}
