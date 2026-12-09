package pipeline

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// securitySection5 returns SECURITY.md section 5 with its white space collapsed.
func securitySection5(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../docs/SECURITY.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	i, j := strings.Index(doc, "\n## 5. Limits"), strings.Index(doc, "\n## 6. ")
	if i < 0 || j < i {
		t.Fatal("SECURITY.md section 5 not found")
	}
	return strings.Join(strings.Fields(doc[i:j]), " ")
}

// rowVisionWorkers and rowGridStage anchor a pattern to its row of SECURITY.md section 5: the row's
// name cell, then anything but a cell separator, so that a phrase is read in that row only, never
// in another row or sentence that repeats it.
const (
	rowVisionWorkers = `\| Vision workers per decode \| [^|]*?`
	rowGridStage     = `\| Grid stage per decode \| [^|]*?`
)

// TestMemoryModelDocumented: the decode's memory model as SECURITY.md section 5 states it is read
// back from it and compared with the code, so that neither can change without the other, as the
// root package's TestLimitsDocumented does for the exported limits (M8). The vision workers' row:
// half of 640 MiB (decodeMemBudget) at about 6 x width x height bytes and 4 MiB each (workerBytes),
// 6 workers at 3840 x 2160 and 1 at 7680 x 4320 (decodeWorkers); the grid stage's row: the rest of
// the 640 MiB, at 600 bytes a data cell and 16 MiB (unitCellBytes, unitBaseBytes).
func TestMemoryModelDocumented(t *testing.T) {
	sec := securitySection5(t)
	const mib = 1 << 20
	perPixel := workerBytes(2, 1) - workerBytes(1, 1) // the factor of w h
	w4k, _ := decodeWorkers(1000, 3840, 2160)
	w8k, _ := decodeWorkers(1000, 7680, 4320)
	for _, c := range []struct {
		name string
		re   string // one group: the number, with commas
		unit int64
		code int64
	}{
		{"decodeMemBudget (workers)", `\| Vision workers per decode \| As many as fit half of ([\d,]+) MiB at about`, mib, decodeMemBudget},
		{"workerBytes (per pixel)", `\| Vision workers per decode \| As many as fit half of [\d,]+ MiB at about ([\d,]+) x width x height bytes`, 1, perPixel},
		{"workerBytes (besides)", `\| Vision workers per decode \| As many as fit half of [\d,]+ MiB at about [\d,]+ x width x height bytes and ([\d,]+) MiB each`, mib, workerBytes(0, 0)},
		{"decodeWorkers (4K)", rowVisionWorkers + `for the recording's probed capture size \(([\d,]+) at 3840 x 2160, [\d,]+ at 7680 x 4320\)`, 1, int64(w4k)},
		{"decodeWorkers (8K)", rowVisionWorkers + `for the recording's probed capture size \([\d,]+ at 3840 x 2160, ([\d,]+) at 7680 x 4320\)`, 1, int64(w8k)},
		{"decodeMemBudget (grid stage)", `\| Grid stage per decode \| The rest of the ([\d,]+) MiB, at least half`, mib, decodeMemBudget},
		{"unitCellBytes", rowGridStage + `admitted by a gate at ([\d,]+) bytes a data cell and [\d,]+ MiB`, 1, unitCellBytes},
		{"unitBaseBytes", rowGridStage + `admitted by a gate at [\d,]+ bytes a data cell and ([\d,]+) MiB`, mib, unitBaseBytes},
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
