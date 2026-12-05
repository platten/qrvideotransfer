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

// TestSkipRSSAssertedByBuild: TestSkipPictures asserts its bound on a worker's resident memory in
// ordinary builds and logs it under the race detector only (race_test.go sets skipRSSAsserted;
// bitrateRace reports the build).
func TestSkipRSSAssertedByBuild(t *testing.T) {
	if skipRSSAsserted == bitrateRace {
		t.Errorf("skipRSSAsserted is %v in a build with the race detector %v; want it asserted exactly when the race detector is off",
			skipRSSAsserted, bitrateRace)
	}
}

// TestSkipRSSReport: TestSkipPictures' bound on a worker's resident memory fails the test when it is
// asserted (ordinary builds) and exceeded; under the race detector (skipRSSAsserted false,
// race_test.go) it is logged instead, with a marker. A figure within the bound is logged either way.
func TestSkipRSSReport(t *testing.T) {
	const marker = "logged rather than asserted under the race detector"
	for _, k := range []struct {
		rss        uint64
		asserted   bool
		logs, errs int
	}{
		{3106 << 20, true, 0, 1},
		{3106 << 20, false, 1, 0},
		{450 << 20, true, 1, 0},
		{450 << 20, false, 1, 0},
	} {
		r := &skipRecorder{TB: t}
		skipRSSReport(r, k.rss, 1<<30, k.asserted)
		if len(r.logs) != k.logs || len(r.errs) != k.errs {
			t.Errorf("%d MiB, asserted %v: logged %q, failed %q; want %d logged, %d failed", k.rss>>20, k.asserted, r.logs, r.errs, k.logs, k.errs)
			continue
		}
		over := k.rss > 1<<30
		for _, s := range append(r.logs, r.errs...) {
			if !strings.Contains(s, fmt.Sprintf("%d MiB", k.rss>>20)) || strings.Contains(s, marker) != (over && !k.asserted) {
				t.Errorf("%d MiB, asserted %v: %q; want the figure, and %q only when logged over the bound", k.rss>>20, k.asserted, s, marker)
			}
		}
	}
}

// TestSkipTimeReport: TestSkipPictures' decode-time bound fails the test natively when exceeded;
// under emulation (QRVT_EMULATED=1) it is logged instead, with the phrase tools/dev platforms
// collects. A time within the bound does neither. Its other checks (the limit error, the frames
// decoded, the heap) are asserted everywhere, and a worker's resident memory everywhere but under
// the race detector (TestSkipRSSReport).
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
