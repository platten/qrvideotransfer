package cli

import (
	"strings"
	"testing"
)

// TestJSONSpellings is a regression test for security review 5, finding F5: pflag accepts
// --json=t, --json=T, --json=TRUE and --json=True as true, but jsonRequested recognised only
// --json, --json=true and --json=1. When flag parsing failed before such a --json was parsed, the
// error was printed as text on stderr, not as the single JSON error line on stdout that --json
// promises (events.schema.json).
func TestJSONSpellings(t *testing.T) {
	f := newFiles(t)
	for _, j := range []string{"--json=t", "--json=T", "--json=TRUE", "--json=True"} {
		out, errOut, err := run(t, &fakeAPI{}, nil, "decode", f.r1, "--bogus", j)
		if ExitCode(err) != exitUsage {
			t.Fatalf("%s: exit %d", j, ExitCode(err))
		}
		if errOut != "" || !strings.Contains(out, `"type":"error"`) {
			t.Errorf("%s: stdout %q, stderr %q; want one JSON error line on stdout and nothing on stderr", j, out, errOut)
		}
	}
}
