package pipeline

import (
	"fmt"
	"runtime"
	"testing"

	"github.com/platten/qrvideotransfer/internal/frame"
)

// TestRecordHeapCounted (review 3, F2): SECURITY.md section 5 ("Soft-bit store") states 256 MiB for
// the summed soft bits and the per-frame records together, and section 9.5 that a full store adds
// up to 256 MiB to the heap. The records are counted by frameRecordBytes. A hostile recording that
// shows many distinct code frames of a long transfer whose descriptor never decodes fills the store
// with records alone (their soft bits are evicted first). This test fills a store with records
// only, for codewords per frame C across the allocator's size classes, and compares the live heap
// they hold with what the cap counts: it fails when the heap held is more than 1.02 times the bytes
// counted. The C values include those whose slice of soft-bit slice headers (24 C bytes, an object
// that holds pointers) is exactly a size class above 512 bytes, where Go's 8-byte malloc header
// takes it one class higher (24, 64, 256 and 1024), and a C on either side of some of them; and
// 2048, whose 49,152 bytes of slice headers are over 32,760, a large object of exactly six 8 KiB
// pages with no malloc header. From C = 256 the slice headers dominate a record, so there the heap
// must also be at least 0.95 times the count (an overcount, such as a header on a large object,
// fails too); below, the index allowance counted at its worst makes small records read lower.
//
// The figures rest on the Go runtime's size classes and malloc header (runtime/sizeclasses.go,
// internal/runtime/gc/malloc.go): re-check this test, and allocBytes, whenever the Go toolchain is
// bumped.
func TestRecordHeapCounted(t *testing.T) {
	raceSkipStatistics(t)
	for _, c := range []int{2, 23, 24, 25, 29, 63, 64, 65, 256, 1024, 2048} {
		t.Run(fmt.Sprintf("C %d", c), func(t *testing.T) {
			key, _ := fixture(t)
			recordHeap(t, gridOfC(t, key, c))
		})
	}
}

// gridOfC returns key with a grid whose frames hold exactly c codewords.
func gridOfC(t *testing.T, key params, c int) params {
	t.Helper()
	g0, err := newGeometry(key)
	if err != nil {
		t.Fatal(err)
	}
	l0, _ := frame.NewLayout(int(key.gridX), int(key.gridY))
	bpc := g0.mapping.Bits() / len(l0.DataCells())
	cpf := func(gx, gy int) int {
		l, err := frame.NewLayout(gx, gy)
		if err != nil {
			return -1
		}
		return len(l.DataCells()) * bpc / g0.sent
	}
	// The first grid height at which the widest grid holds at least c codewords: below it none does.
	first, top := 30, 2047
	for first < top {
		mid := (first + top) / 2
		if cpf(2047, mid) >= c {
			top = mid
		} else {
			first = mid + 1
		}
	}
	for gy := first; gy <= 2047; gy++ {
		lo, hi := 30, 2047 // the smallest gx whose frame holds at least c codewords
		if cpf(hi, gy) < c {
			continue
		}
		for lo < hi {
			mid := (lo + hi) / 2
			if cpf(mid, gy) >= c {
				hi = mid
			} else {
				lo = mid + 1
			}
		}
		if cpf(lo, gy) != c {
			continue
		}
		k := key
		k.gridX, k.gridY = uint16(lo), uint16(gy)
		if g, err := newGeometry(k); err == nil && g.cpf == c {
			return k
		}
	}
	t.Fatalf("no grid holds %d codewords a frame", c)
	return key
}

func recordHeap(t *testing.T, key params) {
	key.frames = 1 << 20 // a long transfer; the descriptor never decodes
	g, err := newGeometry(key)
	if err != nil {
		t.Fatal(err)
	}
	// Enough records to measure, and at most about 300 MB of soft bits handed in.
	n := min(100000, max(200, 300<<20/(g.cpf*g.sent)))
	d := &decoder{c: &DecodeConfig{}, tmp: t.TempDir(), frames: map[uint32]*frameAcc{}, softCap: MaxSoftBytes}
	defer d.close()
	// Room for every record and less than one frame's soft bits beside them: the soft bits go at once.
	d.softCap = int64(n)*frameRecordBytes(g.cpf) + int64(g.sent)
	soft := make([]int8, g.cpf*g.sent) // codeword 0 blank: no descriptor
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
	runtime.KeepAlive(soft) // allocated before the first reading: it must not be freed before the second
	held := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	used := d.usedBytes()
	t.Logf("C = %d (grid %d x %d): %d records, %d held soft bytes; counted %d bytes (%.1f a record), live heap grew %d bytes (%.1f a record), ratio %.3f",
		g.cpf, key.gridX, key.gridY, len(d.frames), d.softBytes, used, float64(used)/float64(len(d.frames)), held,
		float64(held)/float64(len(d.frames)), float64(held)/float64(used))
	if len(d.frames) != n {
		t.Fatalf("%d records kept, want %d", len(d.frames), n)
	}
	if float64(held) > 1.02*float64(used) {
		t.Errorf("records hold %d bytes of heap, %.3f times the %d bytes counted against the soft-bit cap", held, float64(held)/float64(used), used)
	}
	// The count is a bound: a record's map, heap and list entries are counted at their worst
	// (recordIndexBytes), so a small record holds less than counted, about 0.76 times it at C = 2;
	// from C = 256 the slice headers dominate, and the count must be close.
	lower := 0.7
	if g.cpf >= 256 {
		lower = 0.95
	}
	if float64(held) < lower*float64(used) {
		t.Errorf("records hold %d bytes of heap, only %.3f times the %d bytes counted: the count is far too high", held, float64(held)/float64(used), used)
	}
	runtime.KeepAlive(d)
}
