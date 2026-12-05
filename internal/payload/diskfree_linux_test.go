//go:build linux

package payload

import (
	"archive/tar"
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"syscall"
	"testing"
)

// TestArchiveBeyondFreeSpace (M7 review, finding M1). SECURITY.md T4: "Decompression is streaming and
// stops at the archive length declared in the stream header. That length must not exceed --max-size
// or the free space on disk." Before the fix, Unpack checked the archive length and the files' total
// against --max-size only, and nothing compared them with the free space of the output folder, so a
// transfer that declared more than was free was extracted until the disk was full (zstd's RLE blocks
// let a small stream declare gigabytes of non-zero data, which the sparse writer does not skip).
//
// The test declares one file larger than the output folder's free space, with --max-size raised
// above it, and gives only the first bytes of its data, so nothing large is written. The decoder must
// refuse the transfer with a LimitError for free space before writing.
func TestArchiveBeyondFreeSpace(t *testing.T) {
	out := t.TempDir()
	var st syscall.Statfs_t
	must(t, syscall.Statfs(out, &st))
	free := int64(st.Bavail) * st.Bsize //nolint:gosec // test
	size := free + 1<<30

	m := manifestFor(fileHdr("big", ""))
	m[0].Size = size
	man := marshal(m)
	var tb bytes.Buffer
	tw := tar.NewWriter(&tb)
	must(t, tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "big", Size: size, Mode: 0o644, ModTime: testTime, Format: tar.FormatPAX}))
	// WriteHeader has written the header blocks; only the first bytes of the data follow.
	tb.Write(bytes.Repeat([]byte{1}, 4096))

	var a bytes.Buffer
	must(t, binary.Write(&a, binary.BigEndian, uint32(len(man))))
	a.Write(man)
	declared := int64(a.Len()) + int64(tb.Len()) - 4096 + size + 1024
	a.Write(tb.Bytes())
	h := Header{Method: MethodNone, ArchiveLen: declared, BodyLen: int64(a.Len())}.Marshal()
	stream := append(h[:], a.Bytes()...)

	_, err := unpack(stream, UnpackOptions{OutputDir: out, MaxSize: size + 2<<30})
	var le *LimitError
	if !errors.As(err, &le) || !strings.Contains(le.Limit, "free") {
		t.Errorf("a transfer declaring %d bytes beside %d bytes free was not refused for free disk space; Unpack returned %v", size, free, err)
	}
}
