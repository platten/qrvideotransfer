package qrvt

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/platten/qrvideotransfer/internal/fec"
	"github.com/platten/qrvideotransfer/internal/fec/ldpc"
	"github.com/platten/qrvideotransfer/internal/fec/rs"
	"github.com/platten/qrvideotransfer/internal/frame"
	"github.com/platten/qrvideotransfer/internal/payload"
	"github.com/platten/qrvideotransfer/internal/pipeline"
	"github.com/platten/qrvideotransfer/internal/video"
)

// TestLimitsDocumented: the exported limits stated in docs/SECURITY.md section 5 are read back from
// it and compared with their constants, so that neither can change without the other (section 10's
// exit: the limits table matches the constants in the code). Each case matches the sentence of its
// row, with white space collapsed, and takes the number in it, with commas removed, times its unit.
func TestLimitsDocumented(t *testing.T) {
	b, err := os.ReadFile("docs/SECURITY.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	i, j := strings.Index(doc, "\n## 5. Limits"), strings.Index(doc, "\n## 6. ")
	if i < 0 || j < i {
		t.Fatal("SECURITY.md section 5 not found")
	}
	sec := strings.Join(strings.Fields(doc[i:j]), " ")
	const (
		mib = 1 << 20
		gib = 1 << 30
	)
	for _, c := range []struct {
		name string
		re   string // one group: the number, with commas
		unit int64
		code int64
	}{
		{"frame.MaxGrid", `Fixed by the format: grid at most ([\d,]+) cells each way`, 1, int64(frame.MaxGrid)},
		{"fec.MaxFrames", `Fixed by the format: grid at most [\d,]+ cells each way; at most ([\d,]+) frames`, 1, int64(fec.MaxFrames)},
		{"fec.MaxShards (data)", `; at most ([\d,]+) data and [\d,]+ parity shards per block`, 1, int64(fec.MaxShards)},
		{"fec.MaxShards (parity)", `; at most [\d,]+ data and ([\d,]+) parity shards per block`, 1, int64(fec.MaxShards)},
		{"payload.DefaultMaxSize", "\\| Unpacked size \\(`--max-size`\\) \\| ([\\d,]+) GiB\\.", gib, int64(payload.DefaultMaxSize)},
		{"payload.ReserveBytes (stream)", `\| Stream length \| Free disk space less ([\d,]+) GiB,`, gib, int64(payload.ReserveBytes)},
		{"payload.MaxStreamLen", `\| Stream length \| Free disk space less [\d,]+ GiB, and at most ([\d,]+) GiB\.`, gib, int64(payload.MaxStreamLen)},
		{"rs.MaxStreamSize", `\| Stream length \| Free disk space less [\d,]+ GiB, and at most ([\d,]+) GiB\.`, gib, int64(rs.MaxStreamSize)},
		{"payload.ReserveBytes (archive)", "\\| Archive length \\(`payload.ReserveBytes`\\) \\| `--max-size`, and the free space of the output folder, or of its nearest existing parent while it does not exist, less ([\\d,]+) GiB \\(T4\\)", gib, int64(payload.ReserveBytes)},
		{"payload.ScryptWorkFactor", "\\| scrypt work factor accepted \\(`ScryptWorkFactor`\\) \\| ([\\d,]+),", 1, int64(payload.ScryptWorkFactor)},
		{"payload.MaxZstdWindow", "\\| zstd window accepted \\(`MaxZstdWindow`\\) \\| ([\\d,]+) MiB,", mib, int64(payload.MaxZstdWindow)},
		{"payload.XZDictCap", "\\| xz dictionary accepted \\(`XZDictCap`\\) \\| ([\\d,]+) MiB,", mib, int64(payload.XZDictCap)},
		{"pipeline.MaxSoftBytes", "\\| Soft-bit store \\| ([\\d,]+) MiB \\(`pipeline.MaxSoftBytes`\\)", mib, int64(pipeline.MaxSoftBytes)},
		{"ldpc.MaxIterations", `\| LDPC iterations per codeword \| ([\d,]+) \|`, 1, int64(ldpc.MaxIterations)},
		{"video.EngineStallTimeout", "\\| Engine progress \\(`EngineStallTimeout`\\) \\| ([\\d,]+) s\\.", int64(time.Second), int64(video.EngineStallTimeout)},
		{"video.EngineLoadLimit", "\\| Engine load \\(`EngineLoadLimit`\\) \\| ([\\d,]+) minutes", int64(time.Minute), int64(video.EngineLoadLimit)},
		{"video.EngineProbeTime", "\\| Probe \\(`EngineProbeTime`, `MaxProbeReads`\\) \\| ([\\d,]+) s of running time", int64(time.Second), int64(video.EngineProbeTime)},
		{"video.MaxProbeReads", "\\| Probe \\(`EngineProbeTime`, `MaxProbeReads`\\) \\| [^|]*? at most 4 times the file's size plus ([\\d,]+) MiB read", mib, int64(video.MaxProbeReads)},
		{"video.MaxInputOpens", "\\| Input opens per instance \\(`MaxInputOpens`\\) \\| ([\\d,]+)\\.", 1, int64(video.MaxInputOpens)},
		{"video.FrameWorkPixels", "Each frame counts its pixels plus ([\\d,]+) \\(`video.FrameWorkPixels`", 1, int64(video.FrameWorkPixels)},
		{"video.EngineMemoryLimit", `\| Engine memory per instance \| ([\d,]+) MiB of linear memory`, mib, int64(video.EngineMemoryLimit)},
		{"video.MaxCaptureLongSide", "the longer side at most ([\\d,]+) and the shorter side at most [\\d,]+ pixels \\(`video.MaxCaptureLongSide`, `video.MaxCaptureShortSide`", 1, int64(video.MaxCaptureLongSide)},
		{"video.MaxCaptureShortSide", "the longer side at most [\\d,]+ and the shorter side at most ([\\d,]+) pixels \\(`video.MaxCaptureLongSide`, `video.MaxCaptureShortSide`", 1, int64(video.MaxCaptureShortSide)},
	} {
		m := regexp.MustCompile(c.re).FindStringSubmatch(sec)
		if m == nil {
			t.Errorf("%s: SECURITY.md section 5 no longer says %q", c.name, c.re)
			continue
		}
		n, err := strconv.ParseInt(strings.ReplaceAll(m[1], ",", ""), 10, 64)
		if err != nil {
			t.Errorf("%s: %q: %v", c.name, m[1], err)
			continue
		}
		if doc := n * c.unit; doc != c.code {
			t.Errorf("%s: the code says %d, SECURITY.md section 5 states %d (%s x %d)", c.name, c.code, doc, m[1], c.unit)
		}
	}
}
