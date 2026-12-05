package cli

import (
	"encoding/json"
	"strings"
	"testing"

	qrvt "github.com/platten/qrvideotransfer"
)

// disagreedWords are what the guidance says when most captures' frame-header copies disagreed:
// the count, that the recording is damaged or altered, that nothing was written, and that filming
// again does not help if the video itself is at fault.
var disagreedWords = []string{"disagree in 9 of 12 captures", "damaged or altered", "Nothing was written",
	"Filming again will not help if the video itself is at fault"}

// filmingWords are the advice on filming that the guidance must not give when the video is at fault.
var filmingWords = []string{"Film the whole code", "Film closer", "focus", "glare", "framing", "evenly lit"}

// TestDisagreedGuidance: when the captures whose frame-header copies disagreed on the transfer are
// a majority of those read, decode and inspect say so, with the count, that the recording is
// damaged or altered and that nothing was written, and never point at the filming; the exit code
// is the shortfall's, 3. Below a majority, or at half, the guidance is today's.
func TestDisagreedGuidance(t *testing.T) {
	major := &qrvt.NotEnoughDataError{Captures: 12, Located: 12, Disagreed: 9}
	for _, cmd := range []string{"decode", "inspect"} {
		g := guideFor(cmd, major, nil, nil)
		if ExitCode(g) != exitShort {
			t.Errorf("%s: exit %d, want %d", cmd, ExitCode(g), exitShort)
		}
		_, text := splitGuidance(g)
		for _, w := range disagreedWords {
			if !strings.Contains(text, w) {
				t.Errorf("%s: %q lacks %q", cmd, text, w)
			}
		}
		for _, w := range filmingWords {
			if strings.Contains(text, w) {
				t.Errorf("%s: %q points at the filming (%q)", cmd, text, w)
			}
		}
	}
	for _, minor := range []*qrvt.NotEnoughDataError{
		{Captures: 12, Located: 12, HeadersRead: 6, FramesSeen: 3, FramesTotal: 8, Disagreed: 6},
		{Captures: 412, Located: 37, Disagreed: 30},
	} {
		without := *minor
		without.Disagreed = 0
		_, got := splitGuidance(guide(minor, nil, nil))
		_, want := splitGuidance(guide(&without, nil, nil))
		if got != want {
			t.Errorf("%d of %d disagreeing: guidance %q, want today's %q", minor.Disagreed, minor.Captures, got, want)
		}
	}
}

// TestDisagreedOutput: through the command, the count reaches the --json error line as the
// additive key "disagreed" (absent when zero, so that other error lines are unchanged), and below
// a majority the plain guidance names it only with --verbose.
func TestDisagreedOutput(t *testing.T) {
	f := newFiles(t)
	errorLine := func(e error, args ...string) map[string]any {
		t.Helper()
		out, _, rerr := run(t, &fakeAPI{err: e}, nil, append([]string{"--json", "decode", f.r1, "-o", f.dir}, args...)...)
		if ExitCode(rerr) != exitShort {
			t.Errorf("exit %d, want %d", ExitCode(rerr), exitShort)
		}
		lines := strings.Split(strings.TrimSpace(out), "\n")
		var line map[string]any
		if err := json.Unmarshal([]byte(lines[len(lines)-1]), &line); err != nil || line["type"] != "error" {
			t.Fatalf("last line %q: %v", lines[len(lines)-1], err)
		}
		return line
	}
	major := &qrvt.NotEnoughDataError{Captures: 12, Located: 12, Disagreed: 9}
	if l := errorLine(major); l["disagreed"] != float64(9) || !strings.Contains(l["guidance"].(string), "disagree in 9 of 12 captures") {
		t.Errorf("majority: error line %v", l)
	}
	if l := errorLine(&qrvt.NotEnoughDataError{Captures: 12, Located: 9}); l["disagreed"] != nil {
		t.Errorf("no disagreement: error line %v has the key", l)
	}
	minor := &qrvt.NotEnoughDataError{Captures: 12, Located: 12, HeadersRead: 6, FramesSeen: 3, FramesTotal: 8, Disagreed: 2}
	if l := errorLine(minor); l["disagreed"] != float64(2) {
		t.Errorf("minority: error line %v", l)
	}
	const note = "2 captures were not used: the copies of their frame header disagreed"
	_, errOut, _ := run(t, &fakeAPI{err: minor}, nil, "decode", f.r1, "-o", f.dir)
	if strings.Contains(errOut, note) {
		t.Errorf("without --verbose the note is printed: %q", errOut)
	}
	_, errOut, rerr := run(t, &fakeAPI{err: minor}, nil, "--verbose", "decode", f.r1, "-o", f.dir)
	if !strings.Contains(errOut, note) || ExitCode(rerr) != exitShort {
		t.Errorf("--verbose: exit %d, stderr %q lacks %q", ExitCode(rerr), errOut, note)
	}
}
