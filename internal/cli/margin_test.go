package cli

import (
	"strings"
	"testing"

	qrvt "github.com/platten/qrvideotransfer"
)

// TestDecodeMarginSummary: decode's summary says how much it had to spare, in one line: the
// captures it applied before it had enough, of those its recordings hold, and the code frames seen
// of F. The figures are a real phone recording's: enough after 1,859 of 2,131 captures, 895 of
// 1,000 frames seen.
func TestDecodeMarginSummary(t *testing.T) {
	f := newFiles(t)
	real := qrvt.DecodeReport{Files: 1, Captures: 1859, CapturesRecorded: 2131, FramesSeen: 895, FramesTotal: 1000}
	tests := []struct {
		name string
		rep  qrvt.DecodeReport
		recs []string
		want string
	}{
		{"one recording", real, []string{f.r1},
			"  Margin      had enough after 1859 of 2131 captures (87.2%); 895 of 1000 code frames seen (89.5%)\n"},
		{"two recordings", real, []string{f.r1, f.r2},
			"  Margin      had enough after 1859 of the 2131 captures in the recordings opened (87.2%); 895 of 1000 code frames seen (89.5%)\n"},
		{"frame count unknown", qrvt.DecodeReport{Files: 1, Captures: 1859, FramesSeen: 895, FramesTotal: 1000}, []string{f.r1},
			"  Margin      had enough after 1859 captures; 895 of 1000 code frames seen (89.5%)\n"},
		{"probe below the captures", qrvt.DecodeReport{Files: 1, Captures: 1859, CapturesRecorded: 1800, FramesSeen: 895, FramesTotal: 1000},
			[]string{f.r1}, "  Margin      had enough after 1859 captures; 895 of 1000 code frames seen (89.5%)\n"},
		{"no margin", qrvt.DecodeReport{Files: 1, Captures: 96, CapturesRecorded: 96, FramesSeen: 96, FramesTotal: 96}, []string{f.r1},
			"  Margin      had enough after 96 of 96 captures (100.0%); 96 of 96 code frames seen (100.0%)\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rep := tc.rep
			out, _, err := run(t, &fakeAPI{decRep: &rep}, nil, append(append([]string{"decode"}, tc.recs...), "-o", f.dir)...)
			if err != nil || !strings.Contains(out, tc.want) {
				t.Errorf("%v: want %q in\n%s", err, tc.want, out)
			}
			// The line follows Frames, and the other lines are as before it.
			if i, j := strings.Index(out, "  Frames "), strings.Index(out, "  Margin "); i < 0 || j < i {
				t.Errorf("Margin not after Frames:\n%s", out)
			}
			out, _, err = run(t, &fakeAPI{decRep: &rep}, nil, append(append([]string{"--json", "decode"}, tc.recs...), "-o", f.dir)...)
			want := `{"key":"Margin","value":"` + strings.TrimSuffix(strings.TrimPrefix(tc.want, "  Margin      "), "\n") + `"}`
			if err != nil || !strings.Contains(out, want) {
				t.Errorf("%v: want %s in\n%s", err, want, out)
			}
		})
	}
	// No captures, as the fake's default report: no margin line.
	out, _, err := run(t, &fakeAPI{}, nil, "decode", f.r1, "-o", f.dir)
	if err != nil || strings.Contains(out, "  Margin ") {
		t.Errorf("%v: a margin without captures:\n%s", err, out)
	}
}

// TestFilmingAdvice: encode's summary and calibrate read's recommendation advise filming two
// loops, because one loop left a thin margin on real footage (a real phone recording had enough
// after 1,859 of 2,131 captures), and say that one and a half loops is the least to plan for.
func TestFilmingAdvice(t *testing.T) {
	f := newFiles(t)
	const why = "two loops; one loop left a thin margin on real footage, and one and a half loops is the least to plan for"
	// The fake's loop is 70 s, so two loops are 2:20.
	for _, args := range [][]string{{"encode", f.a, "-o", "o.mp4"}, {"encode", f.a, "-o", "o.mp4", "--dry-run"}} {
		out, _, err := run(t, &fakeAPI{}, nil, args...)
		if want := "  Filming time  2:20: " + why + "\n"; err != nil || !strings.Contains(out, want) {
			t.Errorf("%v: %v: want %q in\n%s", args, err, want, out)
		}
		out, _, err = run(t, &fakeAPI{}, nil, append([]string{"--json"}, args...)...)
		if want := `{"key":"Filming time","value":"2:20: ` + why + `"}`; err != nil || !strings.Contains(out, want) {
			t.Errorf("%v: %v: want %s in\n%s", args, err, want, out)
		}
	}
	const advice = "film two loops of the video that command makes; one loop left a thin margin on real footage, " +
		"and one and a half loops is the least to plan for"
	out, _, err := run(t, &fakeAPI{}, nil, "calibrate", "read", f.r1)
	if err != nil || !strings.Contains(out, "  Filming ") || !strings.Contains(out, "  "+advice+"\n") {
		t.Errorf("%v: calibrate read lacks the filming advice:\n%s", err, out)
	}
	out, _, err = run(t, &fakeAPI{}, nil, "--json", "calibrate", "read", f.r1)
	if want := `{"key":"Planning rate","value":"488.3 KiB/s"},{"key":"Filming","value":"` + advice + `"}`; err != nil ||
		!strings.Contains(out, want) {
		t.Errorf("%v: want %s in\n%s", err, want, out)
	}
}
