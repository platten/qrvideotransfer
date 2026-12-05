package payload

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestMTimeOutsideUnixNano (M7 review, finding R4 F3). FORMAT.md section 12 lets a manifest carry any
// RFC 3339 time in the years 0000 to 9999 (the encoder clamps to them), and the extractor sets each
// time with os.Root.Chtimes, which passes t.UnixNano() to the system: undefined outside about the
// years 1678 to 2262, so such a time was set to an unrelated time without an error, and
// 0001-01-01T00:00:00Z, Go's zero time, left the time unset.
//
// A file system cannot store every such time either (APFS keeps nanoseconds in 64 bits, NTFS starts
// in 1601, ext4 spans 1901 to 2446), so the test does not ask for the manifest's time exactly. It asks
// for the time the file system stores when given the nearest time the extractor can pass, measured on
// a probe file beside the output: never an unrelated time and never an unset one.
func TestMTimeOutsideUnixNano(t *testing.T) {
	lo, hi := time.Unix(math.MinInt64/int64(time.Second), 0), time.Unix(math.MaxInt64/int64(time.Second), 0)
	for _, mt := range []time.Time{
		time.Date(2300, 1, 1, 0, 0, 0, 0, time.UTC), // within ext4's range; beyond int64 nanoseconds
		time.Date(1600, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC),            // the zero time
		time.Date(0, 1, 1, 0, 0, 0, 0, time.UTC),            // the encoder's lower clamp
		time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC),    // the encoder's upper clamp
		time.Date(2026, 11, 13, 10, 0, 0, 0, time.UTC),      // an ordinary time, set exactly
		time.Date(2262, 4, 11, 23, 47, 16, 0, time.UTC),     // the last second int64 nanoseconds hold
		time.Date(1677, 9, 21, 0, 12, 44, 0, time.UTC),      // the first
	} {
		t.Run(mt.Format("2006-01-02T15:04:05"), func(t *testing.T) {
			near := mt
			switch {
			case mt.Before(lo):
				near = lo
			case mt.After(hi):
				near = hi
			}
			probe := filepath.Join(t.TempDir(), "probe")
			must(t, os.WriteFile(probe, nil, 0o600))
			must(t, os.Chtimes(probe, near, near))
			pst, err := os.Stat(probe)
			must(t, err)
			want := pst.ModTime()

			for _, dir := range []bool{false, true} {
				es := []tarEntry{fileHdr("f", "data")}
				if dir {
					es = []tarEntry{dirHdr("d")}
				}
				m := manifestFor(es...)
				m[0].MTime = mt
				stream := rawStream(archive(t, marshal(m), es...))
				out := t.TempDir()
				if _, err := unpack(stream, UnpackOptions{OutputDir: out}); err != nil {
					t.Fatalf("Unpack: %v", err)
				}
				st, err := os.Stat(filepath.Join(out, m[0].Path))
				must(t, err)
				if !st.ModTime().Equal(want) {
					t.Errorf("%s: the manifest's mtime %s was extracted as %s; the file system stores %s for the nearest time that can be set, %s",
						m[0].Path, mt.Format(time.RFC3339), st.ModTime().UTC().Format(time.RFC3339),
						want.UTC().Format(time.RFC3339), near.UTC().Format(time.RFC3339))
				}
			}
		})
	}
}
