//go:build unsandboxedhevc

package video

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestFastPathLimitsDocumented: the HEVC fast path's limits as SECURITY.md section 5 states them are
// read back from it and compared with their constants, so that neither can change without the
// other, as the root package's TestLimitsDocumented does for the limits it can reach (M8). These
// exist only under the unsandboxedhevc tag, so the root test cannot: fastMaxPixels (7680 x 4320
// luma samples), fastMaxDPB (6 pictures), FastPathCopySize (twice the input plus 64 MiB) and
// FastPathPictureTime (10 s).
func TestFastPathLimitsDocumented(t *testing.T) {
	b, err := os.ReadFile("../../docs/SECURITY.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	i, j := strings.Index(doc, "\n## 5. Limits"), strings.Index(doc, "\n## 6. ")
	if i < 0 || j < i {
		t.Fatal("SECURITY.md section 5 not found")
	}
	sec := strings.Join(strings.Fields(doc[i:j]), " ")
	const pixels = `\| HEVC fast path \(opt-in only\) \| Exactly ` + "`Threads\\(1\\)`" + `\. Before decoding, every sequence parameter set is checked, and the slice goes to the engine unless it is 4:2:0 at 8 or 10 bits, at most `
	for _, c := range []struct {
		name string
		re   string // the number or numbers, with commas, multiplied together
		unit int64
		code int64
	}{
		{"fastMaxPixels", pixels + `([\d,]+) x ([\d,]+) luma samples`, 1, fastMaxPixels},
		{"fastMaxDPB", `\| HEVC fast path \(opt-in only\) \| [^|]*?` + "with `sps_max_dec_pic_buffering_minus1\\[i\\] \\+ 1 <= ([\\d,]+)` for every sub-layer i", 1, fastMaxDPB},
		{"FastPathCopySize", "\\| HEVC fast path \\(opt-in only\\): copy size \\| Twice the input file's size plus ([\\d,]+) MiB for the copy instance's temporary directory \\(`video.FastPathCopySize`\\)", 1 << 20, FastPathCopySize},
		{"FastPathPictureTime", "\\| HEVC fast path \\(opt-in only\\): decode time \\| ([\\d,]+) s per picture, counted from its first slice \\(`video.FastPathPictureTime`\\)", int64(time.Second), int64(FastPathPictureTime)},
	} {
		m := regexp.MustCompile(c.re).FindStringSubmatch(sec)
		if m == nil {
			t.Errorf("%s: SECURITY.md section 5 no longer says %q", c.name, c.re)
			continue
		}
		doc := c.unit
		for _, s := range m[1:] {
			n, err := strconv.ParseInt(strings.ReplaceAll(s, ",", ""), 10, 64)
			if err != nil {
				t.Fatalf("%s: %q: %v", c.name, s, err)
			}
			doc *= n
		}
		if doc != c.code {
			t.Errorf("%s: the code says %d, SECURITY.md section 5 states %d (%q)", c.name, c.code, doc, m[1:])
		}
	}
	// The picture size factor by factor, not only as the product above, which a size of the same
	// area in other proportions (3840 x 8640) would pass: the longer side by the shorter, the capture
	// limit's sides, since the capture size row says that limit matches the fast path's.
	m := regexp.MustCompile(pixels + `([\d,]+) x ([\d,]+) luma samples`).FindStringSubmatch(sec)
	if m == nil {
		return // reported above
	}
	for k, side := range []struct {
		name string
		code int64
	}{{"MaxCaptureLongSide", int64(MaxCaptureLongSide)}, {"MaxCaptureShortSide", int64(MaxCaptureShortSide)}} {
		n, err := strconv.ParseInt(strings.ReplaceAll(m[1+k], ",", ""), 10, 64)
		if err != nil {
			t.Fatalf("fastMaxPixels: %q: %v", m[1+k], err)
		}
		if n != side.code {
			t.Errorf("fastMaxPixels: the code's %s is %d, SECURITY.md section 5's fast-path row states %d (%q)", side.name, side.code, n, m[1:])
		}
	}
}
