package cli

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	qrvt "github.com/platten/qrvideotransfer"
)

// gridLimitWords are what the guidance of a recording refused for its grid says: that the
// recording is damaged or hostile, and that no flag raises the limit.
var gridLimitWords = []string{"grid", "damaged or hostile", "No flag raises"}

// TestGridLimitGuidance: a decode, an inspect or a calibrate read refused because the captures
// agree that the header claims a grid over the decode's limit (a LimitError "grid cells") exits 5,
// and the guidance says the recording is damaged or hostile and that no flag raises the limit, in
// plain output and as the JSON error line's guidance.
func TestGridLimitGuidance(t *testing.T) {
	err := &qrvt.LimitError{Limit: "grid cells", Value: 2047 * 1393, Max: 2_073_600}
	for _, cmd := range []string{"decode", "inspect", "calibrate read"} {
		g := guideFor(cmd, err, nil, nil)
		var ge *guidedError
		if !errors.As(g, &ge) || ExitCode(g) != exitRefused {
			t.Fatalf("%s: %v (exit %d)", cmd, g, ExitCode(g))
		}
		for _, w := range gridLimitWords {
			if !strings.Contains(ge.guidance, w) {
				t.Errorf("%s: %q lacks %q", cmd, ge.guidance, w)
			}
		}
	}
	f := newFiles(t)
	out, _, rerr := run(t, &fakeAPI{err: err}, nil, "--json", "decode", f.r1, "-o", f.dir)
	if ExitCode(rerr) != exitRefused {
		t.Errorf("--json decode: exit %d, want %d", ExitCode(rerr), exitRefused)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	var line map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &line); err != nil {
		t.Fatal(err)
	}
	if g, _ := line["guidance"].(string); !strings.Contains(g, "damaged or hostile") || line["exit"] != float64(exitRefused) {
		t.Errorf("--json decode: error line %v", line)
	}
}
