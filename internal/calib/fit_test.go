package calib

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/platten/qrvideotransfer/internal/channel"
	"github.com/platten/qrvideotransfer/internal/frame"
	"github.com/platten/qrvideotransfer/internal/render"
	"github.com/platten/qrvideotransfer/internal/video"
)

// The preset fitted to one phone, handheld-g1 (DESIGN.md section 15, "Fitted to one phone"): simulated
// calibration of Phone A's plan, a 3200 x 2000 display filmed handheld by a 3840 x 2160 camera at
// 60 fps, against Phone A's real per-step results.

// phoneAStep is one segment of Phone A's real calibration: whether it passed decoded with `fast`,
// `normal` and `robust`, and the share of codewords decoded, as calibrate read printed them.
type phoneAStep struct {
	rate, cell int
	mode       uint8
	pass       [3]bool
	pct        [3]int
	fitted     bool // in the fit: a 12 or 30 fps step (condition 1 holds) that the recording saw whole
}

// phoneA are Phone A's real steps. The 12 fps, 4-pixel, black-and-white step is not fitted: the
// recording began during it (17 of 48 frames seen, every codeword of those decoded). The 60 fps
// steps are not fitted: condition 1 does not hold, and the real camera's 59.96 fps drifts against
// the display where the simulator's 60 fps is locked to it.
var phoneA = []phoneAStep{
	{12, 4, ModeBW, [3]bool{false, false, false}, [3]int{100, 100, 100}, false},
	{12, 4, ModeGray4, [3]bool{false, true, true}, [3]int{29, 100, 100}, true},
	{12, 8, ModeBW, [3]bool{true, true, true}, [3]int{100, 100, 100}, true},
	{12, 8, ModeGray4, [3]bool{true, true, true}, [3]int{100, 100, 100}, true},
	{12, 8, ModeColor, [3]bool{false, false, true}, [3]int{0, 61, 100}, true},
	{12, 16, ModeBW, [3]bool{true, true, true}, [3]int{100, 100, 100}, true},
	{12, 16, ModeGray4, [3]bool{true, true, true}, [3]int{100, 100, 100}, true},
	{12, 16, ModeColor, [3]bool{true, true, true}, [3]int{100, 100, 100}, true},
	{30, 4, ModeBW, [3]bool{true, true, true}, [3]int{100, 100, 100}, true},
	{30, 4, ModeGray4, [3]bool{false, true, true}, [3]int{0, 93, 100}, true},
	{30, 8, ModeBW, [3]bool{true, true, true}, [3]int{100, 100, 100}, true},
	{30, 8, ModeGray4, [3]bool{true, true, true}, [3]int{99, 100, 100}, true},
	{30, 8, ModeColor, [3]bool{false, false, true}, [3]int{0, 17, 100}, true},
	{30, 16, ModeBW, [3]bool{true, true, true}, [3]int{100, 100, 100}, true},
	{30, 16, ModeGray4, [3]bool{true, true, true}, [3]int{100, 100, 100}, true},
	{30, 16, ModeColor, [3]bool{true, true, true}, [3]int{100, 100, 100}, true},
	{60, 8, ModeBW, [3]bool{false, false, false}, [3]int{0, 15, 56}, false},
	{60, 8, ModeGray4, [3]bool{false, false, false}, [3]int{0, 0, 0}, false},
	{60, 16, ModeBW, [3]bool{false, false, false}, [3]int{24, 32, 90}, false},
	{60, 16, ModeGray4, [3]bool{true, true, true}, [3]int{100, 100, 100}, false},
	{60, 16, ModeColor, [3]bool{true, true, true}, [3]int{100, 100, 100}, false},
}

// Phone A's plan and camera. Fill puts the untilted screen at Phone A's 6.8 camera pixels per
// cell on 8-pixel cells (6.8 x 400 / 3840); it is the user's distance, not the camera's, so the
// fit overrides it and the presets keep section 11's handheld fill.
const (
	phoneAW, phoneAH = 3200, 2000
	phoneAFill       = 6.8 * 400 / 3840
)

// fitFrames is the code frames each simulated segment shows (real segments show 48, 120 or 240);
// the camera films each for its real share of a 60 fps camera's captures, 60 / rate.
const fitFrames = 6

// fitTolerance is the fit's tolerance: of the fitted steps (15 segments, 45 steps), at most this
// many may pass in one and fail in the other, each of them recorded as a mismatch.
const fitTolerance = 4

// segBackend is a video backend whose "files" are the plan's segments by number, each filmed as
// it is read by the simulated camera cam, as a loop of its own code frames from its start.
type segBackend struct {
	plan Plan
	cam  channel.Config
}

func (b *segBackend) seg(path string) (Segment, int, error) {
	i, err := strconv.Atoi(path)
	if err != nil || i < 0 || i >= len(b.plan.Segments) {
		return Segment{}, 0, fmt.Errorf("segBackend: no segment %q", path)
	}
	s := b.plan.Segments[i]
	return s, s.CodeFrames*(VideoFPS/s.Rate) + 2, nil
}

func (b *segBackend) Probe(_ context.Context, path string) (video.ClipInfo, error) {
	_, n, err := b.seg(path)
	if err != nil {
		return video.ClipInfo{}, err
	}
	fps := b.cam.Timing.FPS
	return video.ClipInfo{Codec: "hevc", Width: b.cam.Geometry.Width, Height: b.cam.Geometry.Height, BitDepth: 8, FPSNum: fps,
		FPSDen: 1, Frames: int64(n), Duration: time.Duration(n) * time.Second / time.Duration(fps), Transfer: "bt709"}, nil
}

func (b *segBackend) NewEncoder(context.Context, string, video.EncodeConfig) (video.Encoder, error) {
	return nil, errors.New("segBackend: no encoder")
}

func (b *segBackend) NewDecoder(ctx context.Context, path string, _ video.DecodeConfig) (video.Decoder, error) {
	s, n, err := b.seg(path)
	if err != nil {
		return nil, err
	}
	info, _ := b.Probe(ctx, path)
	code, err := codeFrames(s)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	d := &segDecoder{info: info, frames: make(chan *video.Frame, 4), cancel: cancel}
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		defer close(d.frames)
		in := channel.Input{Frames: code, Period: time.Duration(len(code)) * time.Second / time.Duration(s.Rate), Cell: s.Cell}
		seed, _ := strconv.Atoi(path)
		d.err = channel.Simulate(ctx, in, b.cam, channel.Run{Captures: n, Seed: uint64(0xf17 + seed), Workers: runtime.GOMAXPROCS(0)},
			func(f *video.Frame, _ *channel.Truth) error {
				select {
				case d.frames <- f:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			})
	}()
	return d, nil
}

type segDecoder struct {
	info   video.ClipInfo
	frames chan *video.Frame
	cancel func()
	wg     sync.WaitGroup
	err    error
}

func (d *segDecoder) Info() video.ClipInfo { return d.info }

func (d *segDecoder) Next(f *video.Frame) error {
	g, ok := <-d.frames
	if !ok {
		if d.err != nil && !errors.Is(d.err, context.Canceled) {
			return d.err
		}
		return io.EOF
	}
	*f = *g
	return nil
}

func (d *segDecoder) Close() error {
	d.cancel()
	for range d.frames {
	}
	d.wg.Wait()
	return nil
}

// codeFrames renders segment s's code frames, as writeSegment does, each at its display time.
func codeFrames(s Segment) ([]*video.Frame, error) {
	r, err := render.New(s.GridX, s.GridY, s.Cell, s.Mode)
	if err != nil {
		return nil, err
	}
	m, err := frame.NewMapping(s.Header(s.FirstIndex))
	if err != nil {
		return nil, err
	}
	w, h := r.Size()
	cws := make([][]byte, m.CodewordsPerFrame())
	for i := range cws {
		cws[i] = make([]byte, (m.Sent()+7)/8)
	}
	mapper := render.NewMapper(m)
	symbols := make([]uint8, len(r.Layout().DataCells()))
	out := make([]*video.Frame, s.CodeFrames)
	for k := range out {
		f := &video.Frame{Y: make([]uint16, w*h), Cb: make([]uint16, w*h/4), Cr: make([]uint16, w*h/4)}
		idx := s.FirstIndex + uint32(k)
		_ = mapper.Symbols(symbols, idx, cws)
		if err := r.Render(f, s.Header(idx), symbols); err != nil {
			return nil, err
		}
		f.Index, f.PTS = k, time.Duration(k)*time.Second/time.Duration(s.Rate)
		out[k] = f
	}
	return out, nil
}

// fitRow is one segment's simulated outcome beside Phone A's.
type fitRow struct {
	real   phoneAStep
	pixels float64
	seen   int
	frames int
	pass   [3]bool
	pct    [3]float64
}

// fitRun films Phone A's plan with camera c (fill phoneAFill) and returns each segment's outcome,
// in phoneA's order, and the number of fitted steps whose pass or fail differs from Phone A's.
func fitRun(t *testing.T, c channel.Config) ([]fitRow, int) {
	t.Helper()
	shortSlots(t, fitFrames)
	plan, err := NewPlan(phoneAW, phoneAH)
	if err != nil {
		t.Fatal(err)
	}
	c.Geometry.Fill = phoneAFill
	be := &segBackend{plan: plan, cam: c}
	recs := make([]string, len(plan.Segments))
	for i := range recs {
		recs[i] = strconv.Itoa(i)
	}
	a, err := Analyze(context.Background(), AnalyzeConfig{Recordings: recs, Backend: be})
	if a == nil {
		t.Fatal(err)
	}
	rows := make([]fitRow, len(phoneA))
	bad := 0
	for i, p := range phoneA {
		rows[i].real = p
		for k, inner := range Inners {
			var st *Step
			for j := range a.Steps {
				if a.Steps[j].Setting == (Setting{Rate: p.rate, Cell: p.cell, Mode: p.mode, Inner: inner}) {
					st = &a.Steps[j]
				}
			}
			if st == nil {
				continue // not seen at all: fails
			}
			rows[i].pixels, rows[i].seen, rows[i].frames = st.Pixels, st.Seen, st.Frames
			rows[i].pass[k] = st.Passed
			if st.Codewords > 0 {
				rows[i].pct[k] = 100 * float64(st.Decoded) / float64(st.Codewords)
			}
		}
		if p.fitted {
			for k := range Inners {
				if rows[i].pass[k] != p.pass[k] {
					bad++
				}
			}
		}
	}
	return rows, bad
}

// fitTable formats rows as a table of real against simulated.
func fitTable(rows []fitRow) string {
	var b strings.Builder
	mode := map[uint8]string{ModeBW: "bw", ModeGray4: "gray4", ModeColor: "colour"}
	pf := func(p bool) string {
		if p {
			return "P"
		}
		return "F"
	}
	for _, r := range rows {
		p := r.real
		fit := " "
		if p.fitted {
			fit = "*"
		}
		fmt.Fprintf(&b, "%s %2d fps cell %2d %-6s s %5.2f seen %d/%d | real", fit, p.rate, p.cell, mode[p.mode], r.pixels, r.seen, r.frames)
		for k := range Inners {
			fmt.Fprintf(&b, " %s %3d%%", pf(p.pass[k]), p.pct[k])
		}
		b.WriteString(" | sim")
		for k := range Inners {
			mark := ""
			if p.fitted && p.pass[k] != r.pass[k] {
				mark = "!"
			}
			fmt.Fprintf(&b, " %s %5.1f%%%s", pf(r.pass[k]), r.pct[k], mark)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// The fit's sweep, run once (DESIGN.md section 15, "Fitted to one phone"): defocus blur, the
// brightness knob, and colour noise reduction, the colour knob, of the handheld preset (blur 1.5,
// colour noise reduction 0.5); everything else is handheld's. It chose blur 0.8 and colour noise
// reduction 0.5, handheld-g1.
var (
	sweepBlur     = []float64{1.5, 1.2, 1.0, 0.8, 0.6}
	sweepChromaNR = []float64{0.5, 1}
)

// TestHandheldFitSweep (long only, and only with QRVT_FIT_SWEEP=1: about 40 minutes) is the
// fit's one bounded sweep: every point of sweepBlur x sweepChromaNR films Phone A's plan, and the
// point chosen is the one with the fewest fitted steps differing from Phone A's; a tie goes to the
// point nearer the preset as it was, the larger blur first, then the smaller colour noise
// reduction. It logs every point and the choice, and asserts nothing.
func TestHandheldFitSweep(t *testing.T) {
	if os.Getenv("QRVT_LONG_TESTS") != "1" || os.Getenv("QRVT_FIT_SWEEP") != "1" {
		t.Skip("the fit's sweep, about 40 minutes: QRVT_LONG_TESTS=1 and QRVT_FIT_SWEEP=1")
	}
	c, err := channel.Preset("handheld")
	if err != nil {
		t.Fatal(err)
	}
	best, bestBlur, bestNR := -1, 0.0, 0.0
	for _, blur := range sweepBlur {
		for _, nr := range sweepChromaNR {
			p := c
			p.Optics.Blur, p.Sensor.ChromaNR = blur, nr
			t0 := time.Now()
			rows, bad := fitRun(t, p)
			t.Logf("blur %.1f, colour noise reduction %.1f: %d fitted steps differ (%.0f s)\n%s", blur, nr, bad,
				time.Since(t0).Seconds(), fitTable(rows))
			if best < 0 || bad < best {
				best, bestBlur, bestNR = bad, blur, nr
			}
		}
	}
	t.Logf("chosen: blur %.1f, colour noise reduction %.1f, %d fitted steps differ", bestBlur, bestNR, best)
}

// The colour diagnosis's sweep, run once (DESIGN.md section 15, "Fitted to one phone"): colour blur,
// the camera's colour resolution below its brightness resolution, on handheld-g1 as it was (0).
var sweepChromaBlur = []float64{0, 2, 3, 4}

// TestColourBlurSweep (long only, and only with QRVT_COLOUR_SWEEP=1: about 19 minutes) is the colour
// diagnosis's one bounded sweep: every point of sweepChromaBlur films Phone A's plan with
// handheld-g1 otherwise unchanged, and the point chosen is the one with the fewest fitted steps
// differing from Phone A's; a tie goes to the smaller blur, nearer the preset as it was. It logs
// every point and the choice, and asserts nothing.
func TestColourBlurSweep(t *testing.T) {
	if os.Getenv("QRVT_LONG_TESTS") != "1" || os.Getenv("QRVT_COLOUR_SWEEP") != "1" {
		t.Skip("the colour diagnosis's sweep, about 19 minutes: QRVT_LONG_TESTS=1 and QRVT_COLOUR_SWEEP=1")
	}
	c, err := channel.Preset("handheld-g1")
	if err != nil {
		t.Fatal(err)
	}
	best, bestBlur := -1, 0.0
	for _, b := range sweepChromaBlur {
		p := c
		p.Sensor.ChromaBlur = b
		t0 := time.Now()
		rows, bad := fitRun(t, p)
		t.Logf("colour blur %.0f: %d fitted steps differ (%.0f s)\n%s", b, bad, time.Since(t0).Seconds(), fitTable(rows))
		if best < 0 || bad < best {
			best, bestBlur = bad, b
		}
	}
	t.Logf("chosen: colour blur %.0f, %d fitted steps differ", bestBlur, best)
}

// TestHandheldFitsPhoneA (long only, about 4 minutes): the preset fitted to one phone,
// handheld-g1, reproduces Phone A's real per-step pass and fail within fitTolerance (DESIGN.md
// section 15, "Fitted to one phone").
func TestHandheldFitsPhoneA(t *testing.T) {
	if os.Getenv("QRVT_LONG_TESTS") != "1" {
		t.Skip("long test: QRVT_LONG_TESTS=1")
	}
	c, err := channel.Preset("handheld-g1")
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	rows, bad := fitRun(t, c)
	t.Logf("handheld-g1 against Phone A (%.0f s; * fitted, ! differs):\n%s", time.Since(t0).Seconds(), fitTable(rows))
	if bad > fitTolerance {
		t.Errorf("%d fitted steps differ from Phone A's, more than %d", bad, fitTolerance)
	}
}
