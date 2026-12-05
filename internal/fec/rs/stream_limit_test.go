package rs

import (
	"testing"

	"github.com/platten/qrvideotransfer/internal/fec"
)

// TestStoreSizeStreamOverLimit (review 3, F1): SECURITY.md section 5 states the stream length is
// "at most 64 GiB", and StoreSize's documentation says it refuses a plan that "holds more than a
// MaxStreamSize stream". Checking only the fewest data shards that give the plan's B and K lets a
// stream of up to B x S bytes beyond 64 GiB through: it has the same B and K as one within it. With
// 192-byte shards (inner code 1) a descriptor whose stream length is 68,721,573,888 bytes, 2 MiB
// over 64 GiB, must get no store; one of exactly 64 GiB still does.
func TestStoreSizeStreamOverLimit(t *testing.T) {
	const shard = 192 // inner code 1, FORMAT.md section 8
	streamLen := int64(MaxStreamSize) + 2<<20
	p, err := fec.NewPlan(streamLen, shard, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	size, err := StoreSize(p)
	t.Logf("stream %d bytes (%d over %d): B %d, K %d; StoreSize %d, %v", streamLen, streamLen-MaxStreamSize, int64(MaxStreamSize),
		p.Blocks, p.K, size, err)
	if err == nil {
		t.Errorf("a plan for a %d-byte stream, over the %d-byte limit, was accepted", streamLen, int64(MaxStreamSize))
	}
	at, err := fec.NewPlan(MaxStreamSize, shard, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := StoreSize(at); err != nil {
		t.Errorf("a plan for a stream of exactly %d bytes was refused: %v", int64(MaxStreamSize), err)
	}
	// A Plan literal that states its stream length is held to it too; one that does not (0) keeps
	// the check of its B and K alone.
	small := fec.Plan{Blocks: 1, K: 1, M: 1, ShardSize: 64, Packets: 2}
	if _, err := StoreSize(small); err != nil {
		t.Errorf("a one-shard plan literal without a stream length was refused: %v", err)
	}
	small.StreamLen = MaxStreamSize + 1
	if _, err := StoreSize(small); err == nil {
		t.Errorf("a plan literal stating a %d-byte stream was accepted", small.StreamLen)
	}
}
