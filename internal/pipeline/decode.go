package pipeline

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/platten/qrvideotransfer/internal/fec"
	"github.com/platten/qrvideotransfer/internal/fec/ldpc"
	"github.com/platten/qrvideotransfer/internal/fec/rs"
	"github.com/platten/qrvideotransfer/internal/frame"
	"github.com/platten/qrvideotransfer/internal/payload"
	"github.com/platten/qrvideotransfer/internal/video"
	"github.com/platten/qrvideotransfer/internal/vision"
)

// MaxSoftBytes caps the summed soft bits kept for codewords not yet decoded (SECURITY.md section 5).
// Beyond it the least confident code frames are evicted.
const MaxSoftBytes = 256 << 20

// MaxDecodeGridCells is the most grid cells, GridX x GridY, a capture's header may claim
// (SECURITY.md section 5): vision.MaxGridCells, the grid of the largest frame an encode can write,
// 1920 x 1080. A capture whose header claims more is refused before any layout is built, counted as
// a refused header is and never locked onto (ShortError.GridLimit).
const MaxDecodeGridCells = vision.MaxGridCells

// statsEvery is how many captures pass between two KindStats events.
const statsEvery = 16

// Decode recovers the stream carried by the recordings and unpacks it (DESIGN.md section 10).
// Recordings are read in order, each by one video decoder whose captures go to a pool of vision
// workers; the workers' results come back to this goroutine, which alone owns the soft-bit
// accumulators, the shard store and the events. Reading stops as soon as every block can be
// reconstructed. Temporary files go in a folder of their own under TempDir, removed on return.
func Decode(ctx context.Context, c DecodeConfig) (*DecodeResult, error) {
	return decode(ctx, c, nil)
}

// processCapture runs the vision chain on one capture; tests replace it to stall a worker.
var processCapture = (*captureWorker).process

// decode is Decode; when seen is not nil it receives the decoder, for tests to inspect.
func decode(ctx context.Context, c DecodeConfig, seen **decoder) (*DecodeResult, error) {
	switch {
	case len(c.Recordings) == 0:
		return nil, errors.New("pipeline: no recordings")
	case c.Backend == nil:
		return nil, errors.New("pipeline: no video backend")
	case c.Unpack.OutputDir == "":
		return nil, errors.New("pipeline: no output folder")
	}
	tmp, err := os.MkdirTemp(c.TempDir, "qrvt-decode-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	d := &decoder{c: &c, ctx: ctx, emit: emitter(c.Progress), tmp: tmp, frames: map[uint32]*frameAcc{}, softCap: MaxSoftBytes}
	d.scanRun = scanRun{backend: c.Backend, workers: c.Workers, emit: d.emit, warn: d.warn}
	defer d.close()
	if seen != nil {
		*seen = d
	}
	d.emit.stage(StageDemodulate, KindStarted, 0, 0, UnitFrames)
	for _, rec := range c.Recordings {
		if d.complete() {
			break
		}
		if err := d.recording(ctx, rec); err != nil {
			return nil, err
		}
	}
	d.sendStats()
	d.emit.stage(StageDemodulate, KindFinished, d.stats.Captures, d.stats.Captures, UnitFrames)
	if eb, ok := c.Backend.(*video.Embedded); ok {
		if err := eb.InProcess(); err != nil {
			d.warn(StageDecodeVideo, WarnEngineInProcess, err.Error())
		}
	}
	if !d.complete() {
		return nil, d.shortfall()
	}
	stream, err := d.repair(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = stream.Close() }()
	up := c.Unpack
	up.Progress = func(p payload.Progress) { d.emit.stage(StageUnpack, KindProgress, p.Done, p.Total, UnitBytes) }
	if up.FreeSpace == nil {
		up.FreeSpace = diskFree // the output folder's check (SECURITY.md T4), through the same seam as the temporary folder's
	}
	d.emit.stage(StageUnpack, KindStarted, 0, 0, UnitBytes)
	res, err := payload.Unpack(ctx, stream, d.desc.StreamLen, up)
	if err != nil {
		return nil, err
	}
	d.emit.stage(StageUnpack, KindFinished, res.Bytes, res.Bytes, UnitBytes)
	return &DecodeResult{Session: d.desc.Session, Stats: d.stats, Unpacked: res, Warnings: d.warnings,
		CapturesRecorded: d.recorded.total()}, nil
}

// frameAcc holds the summed soft bits of one code frame's codewords.
type frameAcc struct {
	frame   uint32
	soft    [][]int8 // by codeword; nil when none yet, or decoded, or evicted
	done    []bool   // by codeword: decoded and stored
	left    int      // codewords 1..C-1 not yet decoded
	last    int      // index of the last capture that added to it
	dirty   bool     // soft bits added since the last attempt
	absSum  int64    // the magnitudes of the soft bits held, summed (evict.go)
	held    int64    // the soft bits held
	confPos int      // place in the decoder's byConf, or -1
	seenPos int      // place in the decoder's bySeen, or -1
}

// decoder is the owner of a decode's state. Only the goroutine running Decode touches it.
type decoder struct {
	c      *DecodeConfig
	ctx    context.Context // the decode's, checked between LDPC attempts; nil: never cancelled
	emit   emitter
	tmp    string
	key    *params // the transfer locked onto: the first located capture's
	geom   *geometry
	code   *ldpc.Code
	shard  []byte
	cwBits []byte

	descSoft []int8 // summed soft bits of codeword 0, until the descriptor decodes
	desc     *frame.Descriptor
	plan     fec.Plan
	store    *rs.Store
	ready    int // blocks with at least K shards

	frames     map[uint32]*frameAcc
	pending    []uint32 // frames with soft bits added since their last attempt
	softBytes  int64    // summed soft bits held, each codeword's at its allocation's size class
	bookBytes  int64    // frame records held, beside their soft bits
	softCap    int64    // MaxSoftBytes, for both; lower in tests
	seen       []uint64 // frames seen, one bit each (F bits, at most 512 KiB)
	framesSeen int
	byConf     byConfidence // the frames holding soft bits, least confident first (evict.go)
	bySeen     bySeen       // the frame records, the one seen least recently first
	evictSteps int          // frames taken off the eviction order, for tests

	scanRun // the reading of the recordings: captures processed, the stage gate (scan.go)

	stats            Stats
	located          int64
	cleanSum         float64
	bitErrs, bitsAll int64
	warnings         []Warning
	warned           map[string]bool

	recorded recordedCount // the captures the recordings opened hold, by their probes

	diag diagnostics   // what the captures showed short of a code
	lock lockTrack     // the decoded transfer's clean fractions pass after pass
	exp  exposureCount // the recording's captures of the transfer, for ExposureTooLong
}

func (d *decoder) close() {
	if d.store != nil {
		_ = d.store.Close()
	}
}

func (d *decoder) complete() bool { return d.store != nil && d.ready == d.plan.Blocks }

func (d *decoder) warn(s Stage, code, text string) {
	if d.warned == nil {
		d.warned = map[string]bool{}
	}
	if d.warned[code] {
		return
	}
	d.warned[code] = true
	w := Warning{Code: code, Text: text}
	d.warnings = append(d.warnings, w)
	d.emit.warn(s, w)
}

// exposure raises ExposureTooLong, once per decode, when the recording just read, probed as info,
// meets calibrate's criterion (ExposureBlends).
func (d *decoder) exposure(info *video.ClipInfo) {
	exposureWarn(d.warn, info, d.desc, d.framesSeen, d.stats.FramesTotal, d.exp)
}

func (d *decoder) sendStats() {
	if d.located > 0 {
		d.stats.CleanFraction = d.cleanSum / float64(d.located)
	}
	if d.bitsAll > 0 {
		d.stats.RawBitErrors = float64(d.bitErrs) / float64(d.bitsAll)
	}
	d.stats.FramesSeen = d.framesSeen
	st := d.stats
	d.emit.send(Event{Stage: StageDemodulate, Kind: KindStats, Stats: &st})
}

// recording reads one recording through the vision workers, adding every capture's soft bits,
// then judges its exposure.
func (d *decoder) recording(ctx context.Context, path string) error {
	d.exp = exposureCount{}
	read, info, err := d.scanRun.recording(ctx, path, func(r *captureResult, read, frames int64) (bool, error) {
		if err := d.apply(*r); err != nil {
			return false, err
		}
		d.emit.stage(StageDecodeVideo, KindProgress, read, frames, UnitFrames)
		if d.stats.Captures%statsEvery == 0 {
			d.sendStats()
		}
		return d.complete(), nil
	})
	if err != nil {
		return err
	}
	if err := d.flush(); err != nil {
		return err
	}
	d.recorded.add(info.Frames)
	d.exposure(info)
	d.emit.stage(StageDecodeVideo, KindFinished, read, info.Frames, UnitFrames)
	d.sendStats()
	return nil
}

// recordedCount sums the frame counts the recordings' probes announce; unknown once any probe
// did not know its count.
type recordedCount struct {
	sum     int64
	unknown bool
}

func (r *recordedCount) add(frames int64) {
	if frames <= 0 {
		r.unknown = true
	}
	r.sum += frames
}

// total is the sum, or 0 when unknown.
func (r recordedCount) total() int64 {
	if r.unknown {
		return 0
	}
	return r.sum
}

// apply adds one capture's soft bits, in capture order.
func (d *decoder) apply(r captureResult) error {
	if err := d.add(r); err != nil {
		return err
	}
	return d.attemptDue(r.index)
}

// add sums one capture's soft bits into the accumulators.
func (d *decoder) add(r captureResult) error {
	d.stats.Captures++
	d.diag.note(&r, d.key)
	if !r.located {
		return nil
	}
	if d.key == nil {
		g, err := newGeometry(r.key)
		if err != nil {
			return nil // a header whose grid holds too few codewords: not a transfer
		}
		d.key, d.geom = &r.key, g
		d.code, _ = ldpc.New(r.key.inner) // known: the header validated it
		d.shard = make([]byte, d.code.ShardSize())
		d.cwBits = make([]byte, (d.code.N()+7)/8)
		d.descSoft = make([]int8, g.sent)
		d.stats.FramesTotal = int(r.key.frames)
		d.seen = make([]uint64, (r.key.frames+63)/64)
		d.lock = newLockTrack(r.key.frames)
	}
	if r.key != *d.key {
		return nil // another transfer, or a false header: counted as a capture, nothing more
	}
	d.located++
	d.exp.see(&r)
	if r.cells > 0 {
		d.cleanSum += float64(r.clean) / float64(r.cells)
		d.lock.see(r.first, r.index, float32(r.clean)/float32(r.cells))
	}
	g := d.geom
	for _, ph := range r.phases {
		fa := d.frames[ph.frame]
		if fa == nil {
			fa = &frameAcc{frame: ph.frame, soft: make([][]int8, g.cpf), done: make([]bool, g.cpf), left: g.cpf - 1, last: -2,
				confPos: -1, seenPos: -1}
			d.frames[ph.frame] = fa
			d.bookBytes += frameRecordBytes(g.cpf)
			if w, bit := ph.frame/64, uint64(1)<<(ph.frame%64); d.seen[w]&bit == 0 {
				d.seen[w] |= bit
				d.framesSeen++
			}
		}
		w := 2 // in halves: adjacent captures of one frame count half (DESIGN.md section 7, rule 7)
		if fa.last == r.index-1 {
			w = 1
		}
		if d.desc == nil {
			addSoft(d.descSoft, ph.soft[:g.sent], w)
		}
		for c := 1; c < g.cpf; c++ {
			if fa.done[c] {
				continue
			}
			if fa.soft[c] == nil {
				fa.soft[c] = make([]int8, g.sent)
				d.softBytes += allocBytes(int64(g.sent)) // the heap it takes: its size class
				fa.held += int64(g.sent)
			}
			fa.absSum += addSoftAbs(fa.soft[c], ph.soft[c*g.sent:(c+1)*g.sent], w)
		}
		fa.last = r.index
		d.reorder(fa)
		if !fa.dirty && fa.left > 0 {
			fa.dirty = true
			d.pending = append(d.pending, ph.frame)
		}
	}
	if d.desc == nil && len(r.phases) > 0 {
		if err := d.tryDescriptor(); err != nil {
			return err
		}
	}
	d.evict()
	return nil
}

// attemptDue attempts, after capture index, every pending frame that two captures have passed
// without, whether or not those captures showed the code (rule 11). The capture that decodes the
// descriptor makes every frame held pending at once (tryDescriptor), so one call can attempt every
// codeword the store holds (SECURITY.md section 9.5); a cancellation is honoured between frames.
func (d *decoder) attemptDue(index int) error {
	if d.store == nil {
		return nil // nothing can be attempted before the descriptor decodes
	}
	keep := d.pending[:0]
	for i, f := range d.pending {
		if err := d.cancelled(); err != nil {
			d.pending = append(keep, d.pending[i:]...)
			return err
		}
		fa := d.frames[f]
		if fa == nil {
			continue // its record was evicted; evict compacts the list
		}
		if fa.last > index-2 {
			keep = append(keep, f)
			continue
		}
		if err := d.attempt(f, fa); err != nil {
			return err
		}
	}
	d.pending = keep
	return nil
}

// cancelled returns the decode's context's error, nil while it runs or when there is none.
func (d *decoder) cancelled() error {
	if d.ctx == nil {
		return nil
	}
	return d.ctx.Err()
}

// addSoft adds w/2 times src to dst, saturating at -127 and 127.
func addSoft(dst, src []int8, w int) { addSoftAbs(dst, src, w) }

// addSoftAbs is addSoft, returning how much the magnitudes of dst grew.
func addSoftAbs(dst, src []int8, w int) int64 {
	var delta int64
	for i, s := range src {
		old := int(dst[i])
		v := max(-127, min(127, old+int(s)*w/2))
		dst[i] = int8(v)
		delta += int64(max(v, -v) - max(old, -old))
	}
	return delta
}

// tryDescriptor decodes codeword 0's summed soft bits; once it decodes and validates, the plan and
// the shard store are made and every frame seen so far is queued for an attempt.
func (d *decoder) tryDescriptor() error {
	desc, plan, ok, err := decodeDescriptor(d.code, d.shard, d.descSoft, d.key, d.geom)
	if !ok || err != nil {
		return err
	}
	size, err := rs.StoreSize(plan)
	if err != nil {
		return err
	}
	// The store and, later, the stream file.
	if err := checkDisk(d.tmp, "shard store and stream", size+desc.StreamLen); err != nil {
		return err
	}
	store, err := rs.Create(filepath.Join(d.tmp, "shards"), plan)
	if err != nil {
		return err
	}
	d.desc, d.plan, d.store, d.descSoft = &desc, plan, store, nil
	d.stats.BlocksTotal = plan.Blocks
	d.pending = d.pending[:0]
	for f, fa := range d.frames {
		if fa.left > 0 {
			fa.dirty = true
			d.pending = append(d.pending, f)
		}
	}
	return nil
}

// decodeDescriptor decodes soft, codeword 0's summed soft bits, into shard and parses the
// descriptor against the header of key, for Decode and Inspect alike: ok is false when the
// codeword does not decode yet, and err is set when it decodes but the descriptor or its plan is
// refused (FORMAT.md section 10).
func decodeDescriptor(code *ldpc.Code, shard []byte, soft []int8, key *params, g *geometry) (frame.Descriptor, fec.Plan, bool, error) {
	if _, ok := code.Decode(shard, soft); !ok {
		return frame.Descriptor{}, fec.Plan{}, false, nil
	}
	desc, err := frame.ParseDescriptor(shard, key.header(), g.cpf)
	if err != nil {
		return desc, fec.Plan{}, true, err
	}
	plan, err := fec.NewPlan(desc.StreamLen, desc.ShardSize, desc.M, desc.OrderSeed)
	return desc, plan, true, err
}

// attempt decodes every codeword of frame f that has soft bits and stores the shards that pass.
func (d *decoder) attempt(f uint32, fa *frameAcc) error {
	fa.dirty = false
	g, p := d.geom, d.plan
	for c := 1; c < g.cpf; c++ {
		if fa.done[c] || fa.soft[c] == nil {
			continue
		}
		if _, ok := d.code.Decode(d.shard, fa.soft[c]); !ok {
			continue
		}
		d.countBitErrors(fa.soft[c])
		b, s := p.Locate(p.Packet(int(f), c, g.cpf))
		before := d.store.Have(b)
		if err := d.store.Put(b, s, d.shard); err != nil {
			return err
		}
		after := d.store.Have(b)
		if before < p.K && after >= p.K {
			d.ready++
			d.stats.BlocksReady = d.ready
		}
		if after > before { // a frame decoded again after its record was dropped adds nothing new
			d.stats.CodewordsOK++
		}
		d.dropSoft(fa, c)
		fa.done[c] = true
		fa.left--
	}
	d.reorder(fa)
	return nil
}

// countBitErrors counts the hard decisions of soft that differ from the codeword just decoded.
func (d *decoder) countBitErrors(soft []int8) {
	d.code.Encode(d.cwBits, d.shard)
	for t, s := range soft {
		bit := d.cwBits[t/8] >> (7 - t%8) & 1
		if s != 0 {
			d.bitsAll++
			if (s < 0) != (bit == 1) {
				d.bitErrs++
			}
		}
	}
}

// flush attempts every frame with soft bits added since its last attempt, at a recording's end.
func (d *decoder) flush() error {
	if d.store == nil {
		return nil
	}
	for _, f := range d.pending {
		if err := d.cancelled(); err != nil {
			return err
		}
		if fa := d.frames[f]; fa != nil { // a dropped record stays listed until the list is compacted
			if err := d.attempt(f, fa); err != nil {
				return err
			}
		}
	}
	d.pending = d.pending[:0]
	return nil
}

// shortfall describes what is missing, and what the captures showed.
func (d *decoder) shortfall() error {
	e := ShortError{Captures: d.stats.Captures, Located: d.diag.finders, HeadersRead: d.diag.headers, Other: d.diag.others(d.key),
		Disagreed:  d.diag.disagreed,
		FramesSeen: d.framesSeen, FramesTotal: d.stats.FramesTotal, Descriptor: d.desc != nil, Reject: d.diag.agreed(),
		GridLimit: d.diag.gridAgreed(), LockedRate: d.lock.locked(), Headers: d.diag.sample}
	if d.store == nil {
		return &e
	}
	for b := range d.plan.Blocks {
		if h := d.store.Have(b); h < d.plan.K {
			e.Blocks = append(e.Blocks, Shortfall{Block: b, Have: h, Need: d.plan.K})
		}
	}
	return &e
}

// repair reconstructs every block's data shards into the stream file and checks the stream's hash
// against the descriptor's.
func (d *decoder) repair(ctx context.Context) (*os.File, error) {
	p := d.plan
	d.emit.stage(StageRepair, KindStarted, 0, int64(p.Blocks), UnitBlocks)
	// The sparse store may have grown into the space counted for the stream since it was made.
	if err := checkDisk(d.tmp, "stream", d.desc.StreamLen); err != nil {
		return nil, err
	}
	f, err := os.Create(filepath.Join(d.tmp, "stream"))
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = f.Close()
		}
	}()
	codec, err := rs.NewCodec(p.K, p.M)
	if err != nil {
		return nil, err
	}
	shards := make([][]byte, p.K+p.M)
	bufs := make([][]byte, p.K+p.M)
	for i := range bufs {
		bufs[i] = make([]byte, p.ShardSize)
	}
	for b := range p.Blocks {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for i := range shards {
			shards[i] = bufs[i][:p.ShardSize]
			has, err := d.store.Get(b, i, shards[i])
			if err != nil {
				return nil, err
			}
			if !has {
				shards[i] = shards[i][:0]
			}
		}
		if err := codec.Reconstruct(shards); err != nil {
			return nil, err
		}
		for i := range p.K {
			off := p.DataOffset(b, i)
			if n := min(int64(p.ShardSize), d.desc.StreamLen-off); n > 0 {
				if _, err := f.WriteAt(shards[i][:n], off); err != nil {
					return nil, err
				}
			}
		}
		d.emit.stage(StageRepair, KindProgress, int64(b+1), int64(p.Blocks), UnitBlocks)
	}
	d.emit.stage(StageRepair, KindFinished, int64(p.Blocks), int64(p.Blocks), UnitBlocks)
	d.emit.stage(StageVerify, KindStarted, 0, d.desc.StreamLen, UnitBytes)
	if err := checkHash(ctx, f, d.desc.StreamLen, d.desc.StreamHash); err != nil {
		return nil, err
	}
	d.emit.stage(StageVerify, KindFinished, d.desc.StreamLen, d.desc.StreamLen, UnitBytes)
	ok = true
	return f, nil
}

// checkHash compares the first 16 bytes of the SHA-256 of the stream's n bytes with want
// (FORMAT.md section 12, order of checks: this comes first).
func checkHash(ctx context.Context, r io.ReaderAt, n int64, want [16]byte) error {
	h := sha256.New()
	buf := make([]byte, 1<<20)
	for off := int64(0); off < n; {
		if err := ctx.Err(); err != nil {
			return err
		}
		k, err := r.ReadAt(buf[:min(int64(len(buf)), n-off)], off)
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if k == 0 {
			return fmt.Errorf("%w: the stream ends at %d of %d bytes", ErrStreamHash, off, n)
		}
		h.Write(buf[:k])
		off += int64(k)
	}
	if [16]byte(h.Sum(nil)[:16]) != want {
		return ErrStreamHash
	}
	return nil
}

// frameRecordBytes bounds the heap a frame record of cpf codewords holds beside its soft bits
// (SECURITY.md section 5, soft-bit store): the record itself, its slice headers (soft) and done
// flags, each allocation rounded up to the Go allocator's size class (with the malloc header for
// the slice headers, which hold pointers), its map entry and its entries in the eviction heaps and
// the pending list. At C = 2 a record holds about 200 bytes of heap (TestRecordHeapCounted), and is
// counted 264; at C = 64 about 1,990, counted 2,064.
func frameRecordBytes(cpf int) int64 {
	c := int64(cpf)
	return allocPtrBytes(frameAccBytes) + allocPtrBytes(24*c) + allocBytes(c) + recordIndexBytes
}

// frameAccBytes is the size of a frameAcc.
var frameAccBytes = int64(reflect.TypeFor[frameAcc]().Size())

// recordIndexBytes bounds what indexes a frame record, per record:
//   - its entry in the frames map: a 16-byte slot and its control byte, in groups of eight, at the
//     lowest load a table has after growing (7/16), its groups' allocation rounded up to its size
//     class (at most 1.06 times for a full table of 1,024 slots): about 41 bytes, counted 48;
//   - its entries in bySeen and byConf, a pointer each, and in pending, at most two frame numbers
//     (evict compacts the list beyond twice the records), each slice at up to twice its length
//     after append grows it: 16 bytes each, 48 in all.
const recordIndexBytes = 48 + 48

// sizeClasses are the Go allocator's size classes for small objects (runtime/sizeclasses.go),
// in bytes. An object above the largest is rounded up to whole 8 KiB pages.
var sizeClasses = []int64{8, 16, 24, 32, 48, 64, 80, 96, 112, 128, 144, 160, 176, 192, 208, 224, 240, 256, 288,
	320, 352, 384, 416, 448, 480, 512, 576, 640, 704, 768, 896, 1024, 1152, 1280, 1408, 1536, 1792, 2048, 2304,
	2688, 3072, 3200, 3456, 4096, 4864, 5376, 6144, 6528, 6784, 6912, 8192, 9472, 9728, 10240, 10880, 12288,
	13568, 14336, 16384, 18432, 19072, 20480, 21760, 24576, 27264, 28672, 32768}

// allocBytes is the heap an allocation of n bytes takes: n rounded up to its size class.
func allocBytes(n int64) int64 {
	if n <= 0 {
		return 0
	}
	if i, _ := slices.BinarySearch(sizeClasses, n); i < len(sizeClasses) {
		return sizeClasses[i]
	}
	const page = 8 << 10
	return (n + page - 1) / page * page
}

// Go's malloc header (internal/runtime/gc/malloc.go): an object that holds pointers and is over
// mallocHeaderMin bytes carries an 8-byte header in front of it, within the small-object classes,
// so up to maxSmallSize - 8 bytes; a larger one is a large object of whole pages, without it.
const (
	mallocHeaderMin  = 512
	mallocHeaderSize = 8
	maxSmallSize     = 32 << 10
)

// allocPtrBytes is the heap an allocation of n bytes that holds pointers takes: allocBytes, with
// the malloc header counted where Go adds it (24 C bytes of slice headers at C = 64 take 1,792
// bytes, not 1,536). Re-check it, and TestRecordHeapCounted, whenever the Go toolchain is bumped.
func allocPtrBytes(n int64) int64 {
	switch {
	case n > maxSmallSize-mallocHeaderSize:
		const page = 8 << 10
		return (n + page - 1) / page * page
	case n > mallocHeaderMin:
		return allocBytes(n + mallocHeaderSize)
	}
	return allocBytes(n)
}

// usedBytes returns the soft bits and frame records held.
func (d *decoder) usedBytes() int64 { return d.softBytes + d.bookBytes }
