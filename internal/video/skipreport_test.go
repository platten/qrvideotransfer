package video

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// skipRecorder records a test's log and error lines, for TestSkipTimeReport.
type skipRecorder struct {
	testing.TB
	logs, errs []string
}

func (r *skipRecorder) Helper() {}
func (r *skipRecorder) Logf(format string, a ...any) {
	r.logs = append(r.logs, fmt.Sprintf(format, a...))
}
func (r *skipRecorder) Errorf(format string, a ...any) {
	r.errs = append(r.errs, fmt.Sprintf(format, a...))
}

// TestSkipTimeReport: TestSkipPictures' decode-time bound fails the test natively when exceeded;
// under emulation (QRVT_EMULATED=1) it is logged instead, with the phrase tools/dev platforms
// collects. A time within the bound does neither. Its other checks (the limit error, the frames
// decoded, heap and resident memory) are asserted everywhere.
func TestSkipTimeReport(t *testing.T) {
	const marker = "logged rather than asserted under emulation"
	for _, k := range []struct {
		env        string
		el         time.Duration
		logs, errs int
	}{
		{"", 61 * time.Second, 0, 1},
		{"1", 61 * time.Second, 1, 0},
		{"", 14 * time.Second, 0, 0},
		{"1", 14 * time.Second, 0, 0},
	} {
		t.Setenv("QRVT_EMULATED", k.env)
		r := &skipRecorder{TB: t}
		skipTimeReport(r, k.el, 60*time.Second)
		if len(r.logs) != k.logs || len(r.errs) != k.errs {
			t.Errorf("QRVT_EMULATED=%q, %v against 60 s: logged %q, failed %q; want %d logged, %d failed", k.env, k.el, r.logs, r.errs, k.logs, k.errs)
			continue
		}
		if k.logs == 1 && (!strings.Contains(r.logs[0], marker) || !strings.Contains(r.logs[0], "1m1s")) {
			t.Errorf("logged %q: want the time and %q", r.logs[0], marker)
		}
	}
}
