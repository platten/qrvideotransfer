package pipeline

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/platten/qrvideotransfer/internal/payload"
	"github.com/platten/qrvideotransfer/internal/video"
)

// TestArchiveVersusOutputFreeSpace (M7 review, finding M1): SECURITY.md T4 says the archive length
// declared in the stream header "must not exceed --max-size or the free space on disk". Before the
// fix, the only free-space check a decode made was for the shard store and the stream file in the
// temporary folder; nothing compared the archive length (what extraction writes into the output
// folder) with free space. A tiny stream that decompresses to a large archive of non-zero bytes (so
// the sparse writer cannot skip it) passed every check and was written in full.
//
// Here free space is 4 MiB above the reserve: the store and the stream (a few KiB) fit, the 8 MiB
// archive does not. The decode must end in a LimitError for free disk space and write nothing.
func TestArchiveVersusOutputFreeSpace(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "payload")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	const size = 8 << 20
	if err := os.WriteFile(filepath.Join(dir, "bomb.bin"), bytes.Repeat([]byte{'A'}, size), 0o600); err != nil {
		t.Fatal(err)
	}
	fixTimes(t, dir)
	c := profile480(dir)
	c.Compression = payload.CompressZstd
	path, res := encodeRaw(t, c)
	t.Logf("stream %d bytes for an archive of %d bytes", res.StreamLen, res.ArchiveLen)

	old := diskFree
	diskFree = func(string) (int64, error) { return ReserveBytes + 4<<20, nil }
	t.Cleanup(func() { diskFree = old })

	out := filepath.Join(t.TempDir(), "out")
	_, err := Decode(context.Background(), DecodeConfig{Recordings: []string{path}, Backend: video.NewRaw(), TempDir: t.TempDir(),
		Unpack: payload.UnpackOptions{OutputDir: out}})
	var le *payload.LimitError
	if !errors.As(err, &le) {
		st, _ := os.Stat(filepath.Join(out, "payload", "bomb.bin"))
		n := int64(-1)
		if st != nil {
			n = st.Size()
		}
		t.Fatalf("decode returned %v and wrote %d bytes into the output folder with 4 MiB free beyond the reserve; "+
			"want a LimitError for free disk space (T4)", err, n)
	}
}
