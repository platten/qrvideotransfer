package qrvt

import (
	"crypto/sha256"
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/platten/qrvideotransfer/internal/video"
)

// payloadDirSub is payloadDir with a subfolder docs/sub holding one more file, so that a decode
// creates out/docs/sub.
func payloadDirSub(t *testing.T, seed uint64, sizes ...int) (string, map[string][32]byte) {
	t.Helper()
	in, want := payloadDir(t, seed, sizes...)
	if err := os.Mkdir(filepath.Join(in, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	b := []byte("a file in a subfolder\n")
	if err := os.WriteFile(filepath.Join(in, "sub", "x.bin"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	want["docs/sub/x.bin"] = sha256.Sum256(b)
	fixTimes(t, in)
	return in, want
}

// TestReportLinkThenDotDot (review of the CLI fix pull request, M1): a report path through a
// symbolic link into the output folder followed by ".." (link -> out/docs/sub, link/../filea.bin,
// which the kernel resolves to out/docs/filea.bin) is refused, with Overwrite, and the decoded file
// is untouched. Cleaning the path as written removed "link/.." and let the rename replace it.
// Since N1 a decode whose link still dangles is refused up front (the report's folder does not
// exist), so the files are decoded first and the report written after, as Decode's write does, and
// a decode with the link in place is refused before any work.
func TestReportLinkThenDotDot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need a privilege on Windows")
	}
	in, want := payloadDirSub(t, 11, 300, 200)
	vid, _ := encodeTest(t, EncodeOptions{Inputs: []string{in}})
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	if err := os.Symlink(filepath.Join(out, "docs", "sub"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	sep := string(filepath.Separator)
	report := dir + sep + "link" + sep + ".." + sep + "filea.bin"
	_, _, err := decodeTest(t, DecodeOptions{Recordings: []string{vid}, OutputDir: out, Report: report, Overwrite: true})
	if !errors.Is(err, ErrReportPath) {
		t.Errorf("decode, the link dangling: %v, want ErrReportPath", err)
	}
	if _, _, err := decodeTest(t, DecodeOptions{Recordings: []string{vid}, OutputDir: out}); err != nil {
		t.Fatal(err)
	}
	if err := writeReport(report, out, true, []byte("{}\n")); !errors.Is(err, ErrReportPath) {
		t.Errorf("write, the link resolving into out: %v, want ErrReportPath", err)
	}
	_, _, err = decodeTest(t, DecodeOptions{Recordings: []string{vid}, OutputDir: out, Report: report, Overwrite: true})
	if !errors.Is(err, ErrReportPath) {
		t.Errorf("decode, the link resolving into out: %v, want ErrReportPath", err)
	}
	sameFiles(t, out, want)
}

// TestReportRelativeParent: a plain "../reports/x.json", outside the output folder, is accepted and
// written where the user meant, relative to the working folder.
func TestReportRelativeParent(t *testing.T) {
	in, _ := payloadDir(t, 12, 100)
	vid, _ := encodeTest(t, EncodeOptions{Inputs: []string{in}})
	root := t.TempDir()
	for _, d := range []string{"work", "reports"} {
		if err := os.Mkdir(filepath.Join(root, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(filepath.Join(root, "work"))
	sep := string(filepath.Separator)
	_, _, err := decodeTest(t, DecodeOptions{Recordings: []string{vid}, OutputDir: filepath.Join(root, "out"),
		Report: ".." + sep + "reports" + sep + "x.json"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "reports", "x.json")); err != nil {
		t.Errorf("the report is not in ../reports: %v", err)
	}
}

// TestReportBadName: a report path whose base name is ".." or ".", or that ends in a separator,
// names no file and is refused with ErrReportPath before any work.
func TestReportBadName(t *testing.T) {
	in, _ := payloadDir(t, 13, 100)
	vid, _ := encodeTest(t, EncodeOptions{Inputs: []string{in}})
	dir := t.TempDir()
	sep := string(filepath.Separator)
	for _, report := range []string{dir + sep + "..", dir + sep + ".", dir + sep + "x.json" + sep, ".", ".."} {
		out := filepath.Join(dir, "out")
		_, _, err := decodeTest(t, DecodeOptions{Recordings: []string{vid}, OutputDir: out, Report: report, Overwrite: true})
		if !errors.Is(err, ErrReportPath) {
			t.Errorf("report %q: %v, want ErrReportPath", report, err)
		}
		if _, err := os.Stat(out); err == nil {
			t.Errorf("report %q: the output folder was made before the refusal", report)
		}
	}
}

// TestEngineLimitUnbounded (review of the CLI fix pull request, L1): an engine limit whose value is
// unbounded (+Inf, a file stating a frame count too large to use) converts to the largest value,
// not to math.MinInt64, which int64(+Inf) gives on amd64.
func TestEngineLimitUnbounded(t *testing.T) {
	l := engineLimitError(&video.LimitError{Limit: "MaxDecodedPixelsPerInputByte", Value: math.Inf(1), Max: 10000})
	if l.Value != math.MaxInt64 || l.Max != 10000 {
		t.Errorf("value %d, limit %d; want %d and 10000", l.Value, l.Max, int64(math.MaxInt64))
	}
	if l := engineLimitError(&video.LimitError{Limit: "x", Value: 1e30, Max: 1e30}); l.Value != math.MaxInt64 || l.Max != math.MaxInt64 {
		t.Errorf("1e30: value %d, limit %d; want both %d", l.Value, l.Max, int64(math.MaxInt64))
	}
}
