package qrvt

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/platten/qrvideotransfer/internal/calib"
	"github.com/platten/qrvideotransfer/internal/channel"
	"github.com/platten/qrvideotransfer/internal/video"
)

// The M4 exit test (IMPLEMENTATION_PROMPT M4, DESIGN.md section 15): calibrate read on simulated
// devices recommends the setting the simulator favours, within one step.

// expectedSetting is a preset's expected recommendation at a 1920 x 1080 monitor: a literal,
// derived by hand from DESIGN.md section 11, never computed by internal/calib (the test would be
// circular).
type expectedSetting struct {
	fps, cell  int
	mod        Modulation
	protection Protection
}

// calExpected are the literals (designer's rulings, M4):
//   - handheld, iphone-hdr, tripod and ideal: 4K cameras at 60 fps. Condition 1 allows 30 fps
//     at most; at 4-pixel cells the 480 x 270 grid gives s = 0.80 x 3840 / 480 = 6.4 handheld
//     (0.90 x 3840 / 480 = 7.2 on a tripod), at least four greys `normal`'s 6, whose 16,000 bytes
//     per frame x 30 x 0.6 is about 281 KiB/s, section 11's 4K60 row. Colour and `fast` are not
//     established, so the established choice is 30 fps, cell 4, four greys, `normal`.
//   - budget-android: a 1080p camera at 30 fps allows 12 fps. On the native 1920 x 1080 ladder
//     4-pixel cells give s = 0.80 x 1920 / 480 = 3.2, below every established minimum with the
//     floor of 3.6; 8-pixel cells (240 x 135) give s = 6.4, so four greys `normal`: 3,947 bytes per
//     frame x 12 x 0.6 is about 27.8 KiB/s, above any established rung of 12-pixel cells (section
//     11, note b).
//   - harsh: logged only.
var calExpected = map[string]expectedSetting{
	"ideal":          {30, 4, Gray4, Normal},
	"tripod":         {30, 4, Gray4, Normal},
	"handheld":       {30, 4, Gray4, Normal},
	"iphone-hdr":     {30, 4, Gray4, Normal},
	"budget-android": {12, 8, Gray4, Normal},
}

// calX264 are the presets filmed with x264 at their recorder's bitrate instead of the stand-in.
var calX264 = map[string]bool{"budget-android": true}

// simBackend is a video backend whose one "file" is the calibration video filmed by a simulated
// camera, made capture by capture as the decode reads it, so that no recording of thousands of
// 4K captures is ever stored. Each segment of the video is filmed in turn as a loop of its own
// code frames, from its start, for its 4 seconds.
type simBackend struct {
	video string // the calibration video, decoded with the embedded engine
	cam   channel.Config
	info  video.ClipInfo
}

func (b *simBackend) Probe(context.Context, string) (video.ClipInfo, error) { return b.info, nil }

func (b *simBackend) NewEncoder(context.Context, string, video.EncodeConfig) (video.Encoder, error) {
	return nil, errors.New("simBackend: no encoder")
}

func (b *simBackend) NewDecoder(ctx context.Context, _ string, _ video.DecodeConfig) (video.Decoder, error) {
	ctx, cancel := context.WithCancel(ctx)
	d := &simDecoder{info: b.info, frames: make(chan *video.Frame, 4), cancel: cancel}
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		defer close(d.frames)
		d.err = filmCalibration(ctx, b.video, b.cam, nil, func(f *video.Frame) error {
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

type simDecoder struct {
	info   video.ClipInfo
	frames chan *video.Frame
	cancel func()
	wg     sync.WaitGroup
	err    error
}

func (d *simDecoder) Info() video.ClipInfo { return d.info }

func (d *simDecoder) Next(f *video.Frame) error {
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

func (d *simDecoder) Close() error {
	d.cancel()
	for range d.frames {
	}
	d.wg.Wait()
	return nil
}

// segmentSeconds is each segment's length.
const segmentSeconds = 4

// filmCalibration films the 1920 x 1080 calibration video at path with camera c, segment by
// segment, and calls emit with every capture in order, its presentation time counted across the
// segments; codec, when not nil, replaces the stand-in recorder.
func filmCalibration(ctx context.Context, path string, c channel.Config, codec channel.Codec, emit func(*video.Frame) error) error {
	be, err := video.NewEmbedded(video.Options{})
	if err != nil {
		return err
	}
	info, err := be.Probe(ctx, path)
	if err != nil {
		return err
	}
	dec, err := be.NewDecoder(ctx, path, video.DecodeConfig{BitDepth: info.BitDepth})
	if err != nil {
		return err
	}
	defer func() { _ = dec.Close() }()
	plan, err := calib.NewPlan(1920, 1080)
	if err != nil {
		return err
	}
	perSeg := segmentSeconds * c.Timing.FPS
	for si, s := range plan.Segments {
		repeat := calib.VideoFPS / s.Rate
		var code []*video.Frame
		for v := range s.CodeFrames * repeat {
			f := &video.Frame{}
			if err := dec.Next(f); err != nil {
				return fmt.Errorf("segment %d, video frame %d: %w", si, v, err)
			}
			if v%repeat == 0 {
				k := len(code)
				f.Index, f.PTS = k, time.Duration(k)*time.Second/time.Duration(s.Rate)
				code = append(code, f)
			}
		}
		in := channel.Input{Frames: code, Period: time.Duration(len(code)) * time.Second / time.Duration(s.Rate), Cell: s.Cell}
		offset := time.Duration(si) * segmentSeconds * time.Second
		err := channel.Simulate(ctx, in, c, channel.Run{Captures: perSeg, Seed: uint64(0xca1 + si), Workers: runtime.GOMAXPROCS(0), Codec: codec},
			func(f *video.Frame, _ *channel.Truth) error {
				f.PTS += offset
				return emit(f)
			})
		if err != nil {
			return err
		}
	}
	return nil
}

// analyzeFilmed films the calibration video with camera c, with x264 at the preset's bitrate or
// the stand-in recorder, and runs AnalyzeCalibration on the recording.
func analyzeFilmed(t *testing.T, video1 string, c channel.Config, x264 bool) (*Recommendation, error) {
	t.Helper()
	plan, _ := calib.NewPlan(1920, 1080)
	captures := len(plan.Segments) * segmentSeconds * c.Timing.FPS
	duration := time.Duration(len(plan.Segments)) * segmentSeconds * time.Second
	if x264 {
		eb, err := video.NewEmbedded(video.Options{})
		if err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(t.TempDir(), "rec.mp4")
		var e video.Encoder
		err = filmCalibration(context.Background(), video1, c, channel.Quantiser(0), func(f *video.Frame) error {
			if e == nil {
				var err error
				if e, err = eb.NewEncoder(context.Background(), out, video.EncodeConfig{Width: f.W, Height: f.H, FPS: c.Timing.FPS,
					BitDepth: int(f.Bits), Bitrate: int(c.Recorder.Bitrate * 1e6)}); err != nil {
					return err
				}
			}
			return e.WriteFrame(f)
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.Close(); err != nil {
			t.Fatal(err)
		}
		return AnalyzeCalibration(context.Background(), AnalyzeOptions{Recordings: []string{out}})
	}
	// The stand-in recorder emulates the preset's bitrate (lossless as 1 Gbit/s); the recording's
	// "file" is a sparse placeholder of that size, which calib reads the bitrate from.
	bitrate := c.Recorder.Bitrate * 1e6
	if bitrate == 0 {
		bitrate = video.MaxBitrate
	}
	path := filepath.Join(t.TempDir(), "rec.sim")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(int64(bitrate / 8 * duration.Seconds())); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	bits := 8
	transfer := "bt709"
	if c.Sensor.HLG {
		bits, transfer = 10, "arib-std-b67"
	}
	spec := "sim-" + c.Name
	testBackends[spec] = &simBackend{video: video1, cam: c, info: video.ClipInfo{Codec: "hevc", Width: c.Geometry.Width,
		Height: c.Geometry.Height, BitDepth: bits, FPSNum: c.Timing.FPS, FPSDen: 1, Frames: int64(captures), Duration: duration,
		Transfer: transfer}}
	defer delete(testBackends, spec)
	return AnalyzeCalibration(context.Background(), AnalyzeOptions{Recordings: []string{path}, Backend: spec})
}

// calSetting is a recommendation's setting on the ladder.
func calSetting(p Profile) calib.Setting {
	return calib.Setting{Rate: p.FPS, Cell: p.Cell, Mode: uint8(p.Modulation), Inner: uint8(p.Protection)}
}

// TestCalibrationRecommends (long only) films the 1920 x 1080 calibration video, made by
// CalibrationVideo with the embedded engine, with each preset's own camera through one whole
// loop, segment by segment (x264 at the preset's bitrate for budget-android, the stand-in
// recorder for the others), and asserts the M4 exit criterion of DESIGN.md section 13 per preset:
// the best established step that passed (Recommendation.BestEstablished) is within one step
// (calib.Distance) of the literal of calExpected; the primary recommendation, Measured or not,
// passed (with margin when Measured), and a transfer encoded at it and filmed for 2 passes decodes
// to identical files; and the preset degraded (sensor noise doubled) never gets a higher planning
// rate. For budget-android the expected step passes and no established, feasible step of higher
// planning rate does. harsh is logged only. The whole matrix runs only with QRVT_CAL_MATRIX=1
// besides QRVT_LONG_TESTS=1, at milestone exits and in M6's nightly job (about 30 to 60 minutes a
// preset; designer's ruling, M4), or one preset with QRVT_CAL_PRESET.
func TestCalibrationRecommends(t *testing.T) {
	if os.Getenv("QRVT_LONG_TESTS") != "1" {
		t.Skip("long test: QRVT_LONG_TESTS=1")
	}
	if raceEnabled {
		t.Skip("too slow under the race detector")
	}
	if os.Getenv("QRVT_CAL_MATRIX") != "1" && os.Getenv("QRVT_CAL_PRESET") == "" {
		t.Skip("about 30 to 60 minutes a preset: QRVT_CAL_MATRIX=1 (milestone exits, M6's nightly job) or QRVT_CAL_PRESET")
	}
	video1 := filepath.Join(t.TempDir(), "cal.mp4")
	t0 := time.Now()
	if err := CalibrationVideo(context.Background(), CalibrationOptions{Output: video1, Width: 1920, Height: 1080, TempDir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	t.Logf("calibration video made in %.0f s", time.Since(t0).Seconds())
	presets := []string{"ideal", "tripod", "handheld", "budget-android", "iphone-hdr", "harsh"}
	if only := os.Getenv("QRVT_CAL_PRESET"); only != "" {
		presets = []string{only}
	}
	for _, name := range presets {
		t.Run(name, func(t *testing.T) {
			c, err := channel.Preset(name)
			if err != nil {
				t.Fatal(err)
			}
			t0 := time.Now()
			rec, err := analyzeFilmed(t, video1, c, calX264[name])
			if err != nil {
				if _, logged := calExpected[name]; !logged {
					t.Logf("%s: no recommendation: %v", name, err)
					return
				}
				t.Fatalf("%s: %v", name, err)
			}
			got := calSetting(rec.Profile)
			t.Logf("%s: %s, %.0f B/s, measured %v (%.0f s)", name, rec.Command, rec.BytesPerSec, rec.Measured, time.Since(t0).Seconds())
			var step *CalibrationStep
			for i, s := range rec.Steps {
				t.Logf("  %d fps cell %d mode %d prot %d: %d/%d frames, %d/%d codewords, %.2f px, passed %v margin %v established %v, %.0f B/s",
					s.FPS, s.Cell, s.Modulation, s.Protection, s.FramesSeen, s.Frames, s.Decoded, s.Codewords, s.PixelsPerCell,
					s.Passed, s.Margin, s.Established, s.BytesPerSec)
				if calSetting(Profile{FPS: s.FPS, Cell: s.Cell, Modulation: s.Modulation, Protection: s.Protection}) == got {
					step = &rec.Steps[i]
				}
			}
			want, asserted := calExpected[name]
			if !asserted {
				return
			}
			w := calib.Setting{Rate: want.fps, Cell: want.cell, Mode: uint8(want.mod), Inner: uint8(want.protection)}
			e := rec.BestEstablished
			if e == nil || !e.Established || !e.Passed {
				t.Fatalf("%s: no established step passed (%+v)", name, e)
			}
			best := calSetting(Profile{FPS: e.FPS, Cell: e.Cell, Modulation: e.Modulation, Protection: e.Protection})
			d := calib.Distance(best, w)
			t.Logf("%s: best established %+v at %.0f B/s, expected %+v, distance %d; primary %+v (measured %v, distance %d)", name, best,
				e.BytesPerSec, w, d, got, rec.Measured, calib.Distance(got, w))
			if d < 0 || d > 1 {
				t.Errorf("%s: the best established step %+v is %d steps from %+v", name, best, d, w)
			}
			ok := step != nil && step.Passed && (step.Established || step.Margin && rec.Measured) && rec.Measured != step.Established &&
				calib.FastEnough(float64(c.Timing.FPS), rec.Profile.FPS) && rec.Profile.Width == 1920 && rec.Profile.Height == 1080
			if !ok {
				t.Errorf("%s: step %+v is not established and feasible, nor measured with margin (Measured %v)", name, step, rec.Measured)
			}
			if name == "budget-android" {
				budgetAgrees(t, rec, w, calib.Camera{FPS: float64(c.Timing.FPS), Bitrate: c.Recorder.Bitrate * 1e6, H264: true,
					Floor: calib.FloorHandheld})
			}
			r := matrixRow{preset: name, w: 1920, h: 1080, fps: rec.Profile.FPS, mod: rec.Profile.Modulation, protection: rec.Profile.Protection}
			if err := roundTripCell(t, r, rec.Profile.Cell, true, calX264[name]); err != nil {
				t.Errorf("%s: the recommended setting does not decode: %v", name, err)
			}
			worse := c
			worse.Sensor.Noise *= 2
			rec2, err := analyzeFilmed(t, video1, worse, calX264[name])
			switch {
			case err != nil:
				t.Logf("%s, noise doubled: no recommendation (%v)", name, err)
			case rec2.BytesPerSec > rec.BytesPerSec:
				t.Errorf("%s, noise doubled: %s at %.0f B/s, faster than %.0f", name, rec2.Command, rec2.BytesPerSec, rec.BytesPerSec)
			default:
				t.Logf("%s, noise doubled: %s at %.0f B/s", name, rec2.Command, rec2.BytesPerSec)
			}
		})
	}
}

// budgetAgrees: for budget-android the simulator agrees with the literal (designer's ruling, option
// a): its step passes, and no step that is established and feasible for the recording's camera
// cam (conditions 1, 3 and 4, calib.Camera.Check; condition 2 is Established) whose planning rate
// (calib.PlanningRate, unscaled) is higher passes. The other steps that decode are G1 evidence
// (DESIGN.md section 19).
func budgetAgrees(t *testing.T, rec *Recommendation, want calib.Setting, cam calib.Camera) {
	t.Helper()
	var base float64
	found := false
	for _, s := range rec.Steps {
		if (calib.Setting{Rate: s.FPS, Cell: s.Cell, Mode: uint8(s.Modulation), Inner: uint8(s.Protection)}) == want {
			found = true
			base = calib.PlanningRate(want, s.GridX, s.GridY, 1)
			if !s.Passed {
				t.Errorf("budget-android: the expected step %+v does not pass", s)
			}
		}
	}
	if !found {
		t.Fatal("budget-android: no expected step")
	}
	for _, s := range rec.Steps {
		st := calib.Setting{Rate: s.FPS, Cell: s.Cell, Mode: uint8(s.Modulation), Inner: uint8(s.Protection)}
		cond := cam.Check(st, s.GridX, s.GridY, s.PixelsPerCell)
		if calib.PlanningRate(st, s.GridX, s.GridY, 1) > base && s.Passed && s.Established && cond[0] && cond[2] && cond[3] {
			t.Errorf("budget-android: step %+v, of a higher planning rate, passes", s)
		}
	}
}
