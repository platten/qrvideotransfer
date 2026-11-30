package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode"

	qrvt "github.com/platten/qrvideotransfer"
	"github.com/platten/qrvideotransfer/internal/frame"
)

// guidanceVerbs are the imperatives a guidance's action sentence may start with.
var guidanceVerbs = []string{"Record", "Film", "Decode", "Update"}

// sentences splits a guidance into sentences: a full stop followed by a space and a capital ends
// one.
func sentences(s string) []string {
	var out []string
	start := 0
	for i := 0; i+2 < len(s); i++ {
		if s[i] == '.' && s[i+1] == ' ' && unicode.IsUpper(rune(s[i+2])) {
			out = append(out, s[start:i+1])
			start = i + 2
		}
	}
	return append(out, s[start:])
}

// TestFailureClasses: the guidance of each failure class of DESIGN.md section 13 is one sentence
// saying what is missing, with its numbers, and one action sentence starting with an imperative
// from a fixed list; each class's own numbers and words appear.
func TestFailureClasses(t *testing.T) {
	one := &qrvt.DecodeOptions{Recordings: []string{"a"}}
	stats := &qrvt.Stats{BlocksTotal: 4, CleanFraction: 0.35}
	short := []qrvt.Shortfall{{Block: 0, Have: 980, Need: 1000}, {Block: 3, Have: 970, Need: 1000}}
	cases := []struct {
		name  string
		err   error
		exit  int
		words []string
	}{
		{"no code", &qrvt.NotEnoughDataError{Captures: 412}, 3, []string{"412 captures", "Film the whole code"}},
		{"finders, header refused", &qrvt.NotEnoughDataError{Captures: 412, Located: 37}, 3,
			[]string{"37 of 412 captures", "no frame header"}},
		{"header refused, agreed", &qrvt.NotEnoughDataError{Captures: 412, Located: 37, Reject: "header reserved bits are not zero"}, 3,
			[]string{"37 of 412 captures", "header reserved bits are not zero"}},
		{"headers, no descriptor", &qrvt.NotEnoughDataError{Captures: 412, Located: 130, HeadersRead: 120, FramesSeen: 30, FramesTotal: 96}, 3,
			[]string{"120 of 412 captures", "30 of 96 code frames", "stream descriptor", "Record one more loop"}},
		{"blocks short", &qrvt.NotEnoughDataError{Blocks: short, Captures: 412, Located: 400, HeadersRead: 400, FramesSeen: 90,
			FramesTotal: 96, Descriptor: true}, 3,
			[]string{"1.2% short", "50 shards missing in 2 of 4 blocks", "90 of 96 code frames", "Record one more loop and pass both files"}},
		{"other session", &qrvt.NotEnoughDataError{Captures: 412, Located: 300, HeadersRead: 290, Other: 210, FramesSeen: 20, FramesTotal: 96}, 3,
			[]string{"210 of the 290 captures", "another transfer", "Decode each transfer"}},
		// Another transfer beside a blocks shortfall: the shortfall's numbers and action stay.
		{"other session, blocks short", &qrvt.NotEnoughDataError{Blocks: short, Captures: 412, Located: 400, HeadersRead: 400,
			Other: 12, FramesSeen: 90, FramesTotal: 96, Descriptor: true}, 3,
			[]string{"1.2% short", "50 shards missing", "12 of the 400 captures", "another transfer", "Record one more loop"}},
		{"unsupported version", &qrvt.UnsupportedVersionError{What: "format version", Value: 2}, 5,
			[]string{"format version 2", "newer qrvt", "Update qrvt"}},
		{"locked rate, blocks short", &qrvt.NotEnoughDataError{Blocks: short, Captures: 16, Located: 16, HeadersRead: 16, FramesSeen: 4,
			FramesTotal: 4, Descriptor: true, LockedRate: true}, 3,
			[]string{"1.2% short", "35% of each capture clean on average", "locked to the display rate", "at least twice the display rate"}},
		{"locked rate, no descriptor", &qrvt.NotEnoughDataError{Captures: 16, Located: 16, HeadersRead: 16, FramesSeen: 4, FramesTotal: 4,
			LockedRate: true}, 3, []string{"stream descriptor", "locked to the display rate", "at least twice the display rate"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := guide(tc.err, stats, one)
			if ExitCode(g) != tc.exit {
				t.Errorf("exit %d, want %d", ExitCode(g), tc.exit)
			}
			_, text := splitGuidance(g)
			ss := sentences(text)
			if len(ss) != 2 {
				t.Fatalf("%d sentences, want 2: %q", len(ss), text)
			}
			if !strings.ContainsAny(ss[0], "0123456789") || !strings.HasSuffix(ss[0], ".") {
				t.Errorf("the missing sentence has no quantity: %q", ss[0])
			}
			verb, _, _ := strings.Cut(ss[1], " ")
			if !slices.Contains(guidanceVerbs, verb) || !strings.HasSuffix(ss[1], ".") {
				t.Errorf("the action sentence does not start with an imperative of %v: %q", guidanceVerbs, ss[1])
			}
			for _, w := range tc.words {
				if !strings.Contains(text, w) {
					t.Errorf("%q does not contain %q", text, w)
				}
			}
		})
	}
	// Without a locked rate, the shortfall gets the generic action.
	if _, text := splitGuidance(guide(&qrvt.NotEnoughDataError{Blocks: short, Captures: 16, Descriptor: true, Located: 16,
		HeadersRead: 16}, stats, one)); strings.Contains(text, "twice") {
		t.Errorf("generic shortfall: %q", text)
	}
}

// descriptorWords are what the guidance of a refused stream descriptor says: what was read, the
// likely causes, that nothing was written, and what to check.
var descriptorWords = []string{"stream descriptor", "not one qrvt can read", "made by another program or a newer qrvt", "altered",
	"Nothing was written", "Check that the video playing is one qrvt encode wrote"}

// TestDescriptorGuidance: a stream descriptor that decodes but is refused (its CRC, or a field
// against the header; FORMAT.md section 10) keeps its error and exit 1 (designer's ruling, M5) and
// gains guidance, for decode and inspect alike, in plain output and as the JSON error line's
// guidance.
func TestDescriptorGuidance(t *testing.T) {
	for _, cmd := range []string{"decode", "inspect"} {
		for _, reason := range []string{"CRC mismatch", "wrong magic, version or reserved byte", "frame count 8 does not match header 4"} {
			err := fmt.Errorf("%w: %s", frame.ErrDescriptor, reason)
			g := guideFor(cmd, err, nil, nil)
			var ge *guidedError
			if !errors.As(g, &ge) || !errors.Is(ge.err, err) || !errors.Is(g, frame.ErrDescriptor) || ExitCode(g) != exitFailure {
				t.Fatalf("%s, %s: %v (exit %d)", cmd, reason, g, ExitCode(g))
			}
			for _, w := range descriptorWords {
				if !strings.Contains(ge.guidance, w) {
					t.Errorf("%s, %s: %q lacks %q", cmd, reason, ge.guidance, w)
				}
			}
		}
	}
	f := newFiles(t)
	err := fmt.Errorf("pipeline: %w: CRC mismatch", frame.ErrDescriptor)
	out, _, rerr := run(t, &fakeAPI{err: err}, nil, "--json", "decode", f.r1, "-o", f.dir)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	var last struct{ Type, Message, Guidance string }
	if ExitCode(rerr) != exitFailure || json.Unmarshal([]byte(lines[len(lines)-1]), &last) != nil || last.Type != "error" ||
		!strings.Contains(last.Message, "CRC mismatch") || !strings.Contains(last.Guidance, "Nothing was written") {
		t.Errorf("exit %d, last line %q", ExitCode(rerr), lines[len(lines)-1])
	}
}

// TestFailureClassJSON: in --json mode a class's guidance is the error line's guidance field, and
// the exit code follows the class: 5 for an unsupported version.
func TestFailureClassJSON(t *testing.T) {
	f := newFiles(t)
	for _, c := range []struct {
		err  error
		exit int
		want string
	}{
		{&qrvt.NotEnoughDataError{Captures: 12, Located: 9}, 3, "9 of 12 captures"},
		{&qrvt.UnsupportedVersionError{What: "format version", Value: 2}, 5, "format version 2"},
	} {
		out, _, err := run(t, &fakeAPI{err: c.err}, nil, "--json", "decode", f.r1, "-o", f.dir)
		if ExitCode(err) != c.exit {
			t.Errorf("%v: exit %d, want %d", c.err, ExitCode(err), c.exit)
		}
		lines := strings.Split(strings.TrimSpace(out), "\n")
		var last struct{ Type, Guidance string }
		if err := json.Unmarshal([]byte(lines[len(lines)-1]), &last); err != nil || last.Type != "error" ||
			!strings.Contains(last.Guidance, c.want) {
			t.Errorf("%v: last line %q, want an error line whose guidance names %q", c.err, lines[len(lines)-1], c.want)
		}
	}
}

// TestInspectGuidance: inspect's failure guidance follows the same classes as decode's, with its
// own action: it never tells the user to pass recordings to qrvt decode or to decode them, as if
// they had run decode; where it asks to try again, it names qrvt inspect.
func TestInspectGuidance(t *testing.T) {
	cases := []struct {
		name  string
		err   *qrvt.NotEnoughDataError
		words []string
	}{
		{"no code", &qrvt.NotEnoughDataError{Captures: 12}, []string{"12 captures", "Film the whole code", "qrvt inspect again"}},
		{"finders", &qrvt.NotEnoughDataError{Captures: 12, Located: 9}, []string{"9 of 12 captures", "no frame header"}},
		{"headers, no descriptor", &qrvt.NotEnoughDataError{Captures: 12, Located: 12, HeadersRead: 11, FramesSeen: 3, FramesTotal: 4},
			[]string{"11 of 12 captures", "not the stream descriptor", "Record", "qrvt inspect"}},
		{"other transfer", &qrvt.NotEnoughDataError{Captures: 12, Located: 12, HeadersRead: 12, Other: 8, FramesTotal: 4},
			[]string{"8 of the 12 captures", "another transfer", "inspect follows the first transfer"}},
		{"locked rate", &qrvt.NotEnoughDataError{Captures: 16, Located: 16, HeadersRead: 16, FramesSeen: 4, FramesTotal: 4, LockedRate: true},
			[]string{"stream descriptor", "locked to the display rate", "at least twice the display rate"}},
		{"no diagnostics", &qrvt.NotEnoughDataError{}, []string{"qrvt inspect"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, text := splitGuidance(guideFor("inspect", tc.err, nil, nil))
			if strings.Contains(text, "qrvt decode") || strings.Contains(text, "Decode ") || strings.Contains(text, "a decode") {
				t.Errorf("inspect's guidance speaks of decode: %q", text)
			}
			for _, w := range tc.words {
				if !strings.Contains(text, w) {
					t.Errorf("%q does not contain %q", text, w)
				}
			}
			if ss := sentences(text); tc.err.Captures > 0 && len(ss) != 2 {
				t.Errorf("%d sentences, want 2: %q", len(ss), text)
			}
		})
	}
	// Through the command: inspect's partial result carries inspect's guidance.
	f := newFiles(t)
	partial := &qrvt.StreamInfo{Width: 1920, Height: 1080, GridX: 480, GridY: 270, Modulation: qrvt.Gray4, Protection: qrvt.Normal, Frames: 840}
	_, _, err := run(t, &fakeAPI{info: partial, err: cases[2].err}, nil, "inspect", f.r1)
	if _, g := splitGuidance(err); !strings.Contains(g, "qrvt inspect") || strings.Contains(g, "qrvt decode") {
		t.Errorf("inspect command's guidance %q", g)
	}
	// Decode's guidance is unchanged by it.
	if _, g := splitGuidance(guide(cases[2].err, nil, nil)); !strings.Contains(g, "qrvt decode") {
		t.Errorf("decode's guidance %q", g)
	}
}
