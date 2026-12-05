package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	qrvt "github.com/platten/qrvideotransfer"
	"github.com/platten/qrvideotransfer/internal/calib"
	"github.com/platten/qrvideotransfer/internal/fec/ldpc"
	"github.com/platten/qrvideotransfer/internal/frame"
	"github.com/platten/qrvideotransfer/internal/prng"
	"github.com/platten/qrvideotransfer/internal/render"
	"github.com/platten/qrvideotransfer/internal/video"
)

// runRoot runs the command line with the real root package as its API.
func runRoot(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	env := &Env{API: Root{}, In: strings.NewReader(""), Out: &out, Err: &errOut, Version: "1.2.3",
		IsTerminal:   func(any) bool { return false },
		ReadPassword: func(string) (string, error) { return "", errors.New("no terminal") }}
	err := Execute(context.Background(), env, args)
	return out.String(), errOut.String(), err
}

// writeMP4 writes frames to an MP4 at 30 fps with the embedded engine.
func writeMP4(t *testing.T, frames []*video.Frame) string {
	t.Helper()
	be, err := video.NewEmbedded(video.Options{})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "rec.mp4")
	f0 := frames[0]
	e, err := be.NewEncoder(context.Background(), path, video.EncodeConfig{Width: f0.W, Height: f0.H, FPS: 30, BitDepth: 8})
	if err != nil {
		t.Fatal(err)
	}
	for i, f := range frames {
		f.Index = i
		if err := e.WriteFrame(f); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// codeFrame renders a frame of a 212 x 120 grid at 4-pixel cells (848 x 480) with header h drawn
// as given: real codewords of random shards (zero when zero is set), placed by the mapping of a
// valid copy of h, so that a header refused by Validate can still be drawn.
func codeFrame(t *testing.T, h frame.Header, zero bool, g *prng.SplitMix64) *video.Frame {
	t.Helper()
	r, err := render.New(int(h.GridX), int(h.GridY), 4, h.Modulation)
	if err != nil {
		t.Fatal(err)
	}
	valid := h
	valid.Version, valid.Reserved = frame.Version, 0
	m, err := frame.NewMapping(valid)
	if err != nil {
		t.Fatal(err)
	}
	code, _ := ldpc.New(valid.InnerCode)
	cws := make([][]byte, m.CodewordsPerFrame())
	for i := range cws {
		cws[i] = make([]byte, (code.N()+7)/8)
		if !zero {
			sh := make([]byte, code.ShardSize())
			for j := range sh {
				sh[j] = byte(g.Next())
			}
			code.Encode(cws[i], sh)
		}
	}
	sym := make([]uint8, len(r.Layout().DataCells()))
	if err := render.NewMapper(m).Symbols(sym, h.FrameIndex, cws); err != nil {
		t.Fatal(err)
	}
	w, hh := r.Size()
	f := &video.Frame{Y: make([]uint16, w*hh), Cb: make([]uint16, w*hh/4), Cr: make([]uint16, w*hh/4)}
	if err := r.Render(f, h, sym); err != nil {
		t.Fatal(err)
	}
	return f
}

// TestFailureGuidanceEndToEnd (long only) asserts the failure classes of DESIGN.md section 13 end
// to end: a small recording made for the class (MP4, embedded engine) is decoded through the
// command line with the real root package; the root API's typed error, the exit code, a sentence
// of what is missing with a number and an action sentence are checked. Not repeated here: an
// agreed refusal and an unsupported version, whose headers the renderer refuses to draw (their
// captures are stubbed in internal/pipeline's TestShortDiagnostics, converted by root
// TestShortDiagnosticsConverted and guided by TestFailureClasses), and the locked rate, which
// needs a filmed recording (root TestLockedRateNotEnoughData, internal/pipeline
// TestLockedRateGuidance, and TestLockedRateGuidanceText).
func TestFailureGuidanceEndToEnd(t *testing.T) {
	if os.Getenv("QRVT_LONG_TESTS") != "1" {
		t.Skip("long test: QRVT_LONG_TESTS=1")
	}
	g := prng.SplitMix64{State: 11}
	hdr := func(session uint16, idx uint32) frame.Header {
		return frame.Header{Version: frame.Version, Session: session, FrameIndex: idx, TotalFrames: 8, GridX: 212, GridY: 120,
			Modulation: 2, InnerCode: 2}
	}
	var noise []*video.Frame
	for range 3 {
		f := &video.Frame{W: 848, H: 480, Bits: 8, Y: make([]uint16, 848*480), Cb: make([]uint16, 424*240), Cr: make([]uint16, 424*240)}
		for _, p := range [][]uint16{f.Y, f.Cb, f.Cr} {
			for i := range p {
				p[i] = uint16(g.Next() & 0xff)
			}
		}
		noise = append(noise, f)
	}
	// Codewords all zero: codeword 0 then fails the inner code's CRC, so no descriptor is read.
	frames := func(make func(i int) frame.Header, n int) []*video.Frame {
		var out []*video.Frame
		for i := range n {
			out = append(out, codeFrame(t, make(i), true, &g))
		}
		return out
	}
	same := func(i int) frame.Header { return hdr(7, uint32(i)) }
	// Finders but no header: code frames whose header slots are painted mid-grey. The slots are
	// found as the pixels that change when only the header's session does (the anchors follow the
	// frame index, the cells the symbols, both kept).
	noHeader := func(n int) []*video.Frame {
		var out []*video.Frame
		for i := range n {
			h := hdr(7, uint32(i))
			base := codeFrame(t, h, true, &g)
			slot := make([]bool, len(base.Y))
			for _, sess := range []uint16{1, 2, 0xfff0, 0x5555, 0xaaaa, 0xffff} {
				h2 := h
				h2.Session = sess
				o := codeFrame(t, h2, true, &g)
				for k := range o.Y {
					slot[k] = slot[k] || o.Y[k] != base.Y[k]
				}
			}
			for k, in := range slot {
				if in {
					base.Y[k] = 128
				}
			}
			out = append(out, base)
		}
		return out
	}
	other := func(i int) frame.Header {
		if i == 0 {
			return hdr(7, 0)
		}
		return hdr(9, uint32(i))
	}
	plan, _ := calib.NewPlan(848, 480)
	seg := plan.Segments[0]
	var cal []*video.Frame
	for k := range 3 {
		cal = append(cal, codeFrame(t, seg.Header(seg.FirstIndex+uint32(k)), true, &g))
	}
	cases := []struct {
		name   string
		frames []*video.Frame
		exit   int
		check  func(err error) bool
		words  []string
	}{
		{"no code", noise, exitShort, func(err error) bool {
			var e *qrvt.NotEnoughDataError
			return errors.As(err, &e) && e.Captures == 3 && e.Located == 0
		}, []string{"No code was found in any of the 3 captures", "Film the whole code"}},
		{"finders, no header", noHeader(3), exitShort, func(err error) bool {
			var e *qrvt.NotEnoughDataError
			return errors.As(err, &e) && e.Located == 3 && e.HeadersRead == 0
		}, []string{"found in 3 of 3 captures, but no frame header could be read", "Film closer and steadier"}},
		{"another transfer", frames(other, 4), exitShort, func(err error) bool {
			var e *qrvt.NotEnoughDataError
			return errors.As(err, &e) && e.Other == 3
		}, []string{"3 of the 4 captures with a frame header showed another transfer", "Decode each transfer's recordings separately"}},
		{"headers, no descriptor", frames(same, 3), exitShort, func(err error) bool {
			var e *qrvt.NotEnoughDataError
			return errors.As(err, &e) && e.HeadersRead == 3 && !e.Descriptor
		}, []string{"Frame headers were read in 3 of 3 captures (3 of 8 code frames seen), but not the stream descriptor", "Record one more loop"}},
		{"calibration video", cal, exitShort, func(err error) bool {
			var e *qrvt.NotEnoughDataError
			return errors.As(err, &e) && e.Calibration
		}, []string{"3 of 3 captures are those of the calibration video", "Measure it with qrvt calibrate read"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := writeMP4(t, c.frames)
			_, apiErr := qrvt.Decode(context.Background(), qrvt.DecodeOptions{Recordings: []string{rec}, OutputDir: filepath.Join(t.TempDir(), "o")})
			if !c.check(apiErr) {
				t.Errorf("root API: %v (%+v)", apiErr, apiErr)
			}
			_, errOut, err := runRoot(t, "decode", rec, "-o", filepath.Join(t.TempDir(), "out"))
			checkGuided(t, err, errOut, c.exit, c.words)
		})
	}
	// A stream descriptor that decodes but is refused (DESIGN.md section 19's reproduction): 3
	// frames of a 212 x 120 transfer whose every codeword is a valid codeword of random shards, so
	// codeword 0 decodes and its CRC-32C fails. The error and exit 1 stay; guidance is added.
	t.Run("descriptor refused", func(t *testing.T) {
		var fs []*video.Frame
		for i := range 3 {
			fs = append(fs, codeFrame(t, same(i), false, &g))
		}
		rec := writeMP4(t, fs)
		_, apiErr := qrvt.Decode(context.Background(), qrvt.DecodeOptions{Recordings: []string{rec}, OutputDir: filepath.Join(t.TempDir(), "o")})
		if !errors.Is(apiErr, frame.ErrDescriptor) || !strings.Contains(apiErr.Error(), "CRC mismatch") {
			t.Errorf("root API: %v", apiErr)
		}
		for _, args := range [][]string{{"decode", rec, "-o", filepath.Join(t.TempDir(), "out")}, {"inspect", rec}} {
			_, errOut, err := runRoot(t, args...)
			msg, text := splitGuidance(err)
			if ExitCode(err) != exitFailure || !errors.Is(err, frame.ErrDescriptor) || msg != apiErr.Error() {
				t.Errorf("%s: exit %d, %v", args[0], ExitCode(err), err)
			}
			for _, w := range descriptorWords {
				if !strings.Contains(text, w) || !strings.Contains(errOut, w) {
					t.Errorf("%s: guidance %q lacks %q (stderr %q)", args[0], text, w, errOut)
				}
			}
		}
	})
	// A forged copy in every frame (M7): header copy 0 of each frame names another session on the
	// true grid, so the copies of every capture disagree and none is located. The decode ends short
	// (exit 3, as before), every capture counted as disagreeing, and the guidance says the
	// recording is damaged or altered, not how to film.
	t.Run("forged copy in every frame", func(t *testing.T) {
		r, err := render.New(212, 120, 4, 2)
		if err != nil {
			t.Fatal(err)
		}
		l := r.Layout()
		var fs []*video.Frame
		for i := range 3 {
			h := same(i)
			f := codeFrame(t, h, true, &g)
			h.Session++
			forged := codeFrame(t, h, true, &g)
			for s := range frame.HeaderSlots {
				px := l.Slot(frame.Corner(0), s/4, s%4).Pixels(4)
				for y := px.Min.Y; y < px.Max.Y; y++ {
					for x := px.Min.X; x < px.Max.X; x++ {
						f.Y[y*f.W+x] = forged.Y[y*f.W+x]
					}
				}
			}
			fs = append(fs, f)
		}
		rec := writeMP4(t, fs)
		out := filepath.Join(t.TempDir(), "o")
		_, apiErr := qrvt.Decode(context.Background(), qrvt.DecodeOptions{Recordings: []string{rec}, OutputDir: out})
		var e *qrvt.NotEnoughDataError
		if !errors.As(apiErr, &e) || e.Disagreed != 3 || e.Captures != 3 {
			t.Errorf("root API: %v (%+v)", apiErr, e)
		}
		if _, err := os.Stat(out); err == nil {
			t.Error("the output folder was created")
		}
		jsonOut, _, err := runRoot(t, "--json", "decode", rec, "-o", filepath.Join(t.TempDir(), "out"))
		lines := strings.Split(strings.TrimSpace(jsonOut), "\n")
		if ExitCode(err) != exitShort || !strings.Contains(lines[len(lines)-1], `"disagreed":3`) ||
			!strings.Contains(lines[len(lines)-1], "disagree in 3 of 3 captures") {
			t.Errorf("--json: exit %d, last line %q", ExitCode(err), lines[len(lines)-1])
		}
		_, errOut, err := runRoot(t, "decode", rec, "-o", filepath.Join(t.TempDir(), "out"))
		if ExitCode(err) != exitShort || !strings.Contains(errOut, "damaged or altered") || strings.Contains(errOut, "Film the") ||
			strings.Contains(errOut, "Film closer") {
			t.Errorf("exit %d, stderr %q", ExitCode(err), errOut)
		}
	})
	// Blocks short: a transfer's code video with half its frames.
	t.Run("blocks short", func(t *testing.T) {
		dir := t.TempDir()
		in := filepath.Join(dir, "in.bin")
		b := make([]byte, 40000)
		for i := range b {
			b[i] = byte(g.Next())
		}
		if err := os.WriteFile(in, b, 0o600); err != nil {
			t.Fatal(err)
		}
		code := filepath.Join(dir, "code.mp4")
		rep, err := qrvt.Encode(context.Background(), qrvt.EncodeOptions{Inputs: []string{in}, Output: code, Compression: qrvt.CompressNone,
			Profile: qrvt.Profile{Width: 848, Height: 480}, TempDir: dir})
		if err != nil {
			t.Fatal(err)
		}
		all := readMP4(t, code)
		if len(all) != rep.Frames || rep.Frames < 4 {
			t.Fatalf("%d frames, report %d", len(all), rep.Frames)
		}
		rec := writeMP4(t, all[:rep.Frames/2])
		_, apiErr := qrvt.Decode(context.Background(), qrvt.DecodeOptions{Recordings: []string{rec}, OutputDir: filepath.Join(dir, "o")})
		var e *qrvt.NotEnoughDataError
		if !errors.As(apiErr, &e) || len(e.Blocks) == 0 || !e.Descriptor {
			t.Errorf("root API: %v (%+v)", apiErr, e)
		}
		_, errOut, err := runRoot(t, "decode", rec, "-o", filepath.Join(dir, "out"))
		checkGuided(t, err, errOut, exitShort, []string{"% short:", "shards missing in", "Record one more loop and pass both files to qrvt decode"})
	})
}

// readMP4 reads every frame of an MP4 with the embedded engine.
func readMP4(t *testing.T, path string) []*video.Frame {
	t.Helper()
	be, err := video.NewEmbedded(video.Options{})
	if err != nil {
		t.Fatal(err)
	}
	d, err := be.NewDecoder(context.Background(), path, video.DecodeConfig{BitDepth: 8})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	var out []*video.Frame
	for {
		f := &video.Frame{}
		if err := d.Next(f); errors.Is(err, io.EOF) {
			return out
		} else if err != nil {
			t.Fatal(err)
		}
		out = append(out, f)
	}
}

// checkGuided checks a failed command's exit code and guidance: a sentence of what is missing
// with a number, an action sentence starting with an imperative, and the class's words.
func checkGuided(t *testing.T, err error, errOut string, exit int, words []string) {
	t.Helper()
	if ExitCode(err) != exit {
		t.Errorf("exit %d, want %d (%v)", ExitCode(err), exit, err)
	}
	_, text := splitGuidance(err)
	ss := sentences(text)
	if len(ss) != 2 || !strings.ContainsAny(ss[0], "0123456789") {
		t.Errorf("guidance %q: not a missing sentence with a number and an action", text)
	} else if verb, _, _ := strings.Cut(ss[1], " "); !slices.Contains(append(guidanceVerbs, "Measure"), verb) {
		t.Errorf("action sentence %q", ss[1])
	}
	for _, w := range words {
		if !strings.Contains(text, w) {
			t.Errorf("guidance %q lacks %q (stderr %q)", text, w, errOut)
		}
	}
}
