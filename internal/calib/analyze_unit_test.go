package calib

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/platten/qrvideotransfer/internal/pipeline"
	"github.com/platten/qrvideotransfer/internal/video"
)

// collect returns an analysis whose warnings are gathered in *got.
func collect(got *[]string) *analysis {
	return &analysis{pts: map[int]*ptsSpan{}, warn: func(code, _ string) { *got = append(*got, code) }}
}

// The recording-wide warnings: clipping over ClipWarn, and frames dropped over DropWarn of a
// recording's frames at the probe's rate; none at or below them.
func TestAnalyzeWarnings(t *testing.T) {
	var got []string
	a := collect(&got)
	a.located, a.clipped = 10, 0.6 // 6% of patches clip on average
	a.pts[0] = &ptsSpan{first: 0, last: 99 * time.Second / 30, n: 90}
	a.warnings([]video.ClipInfo{{FPSNum: 30, FPSDen: 1}, {FPSNum: 0}})
	if strings.Join(got, ",") != WarnClipping+","+WarnFramesDropped {
		t.Errorf("warnings %v", got)
	}
	got = nil
	a = collect(&got)
	a.located, a.clipped = 10, 0.5
	a.pts[0] = &ptsSpan{first: 0, last: 99 * time.Second / 30, n: 100}
	a.warnings([]video.ClipInfo{{FPSNum: 30, FPSDen: 1}})
	if len(got) != 0 {
		t.Errorf("warnings %v at the thresholds", got)
	}
}

// Downscaled: 4-pixel cells failing with every code where 8-pixel cells pass, at enough camera
// pixels per cell; not when the 4-pixel cells had too few pixels, or pass with some code.
func TestAnalyzeDownscaled(t *testing.T) {
	step := func(cell int, inner uint8, px float64, passed bool) Step {
		return Step{Measurement: Measurement{Setting: Setting{Rate: 12, Cell: cell, Mode: ModeBW, Inner: inner}, Pixels: px}, Passed: passed}
	}
	for _, c := range []struct {
		steps []Step
		want  bool
	}{
		{[]Step{step(4, Robust, 5, false), step(4, Normal, 5, false), step(8, Robust, 10, true)}, true},
		{[]Step{step(4, Robust, 3, false), step(8, Robust, 6, true)}, false},
		{[]Step{step(4, Robust, 5, false), step(4, Fast, 5, true), step(8, Robust, 10, true)}, false},
		{[]Step{step(4, Robust, 5, false), step(8, Robust, 10, false)}, false},
	} {
		var got []string
		collect(&got).downscaled(c.steps, FloorHandheld)
		if (len(got) == 1 && got[0] == WarnDownscaled) != c.want || len(got) > 1 {
			t.Errorf("%+v: %v", c.steps, got)
		}
	}
}

// The camera the recordings show: the lowest frame rate and bitrate, H.264 if any is, and HLG's
// floor if any is HLG.
func TestCamera(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	if err := os.WriteFile(a, make([]byte, 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, make([]byte, 500), 0o600); err != nil {
		t.Fatal(err)
	}
	c := camera([]string{a, b}, []video.ClipInfo{
		{Codec: "hevc", Width: 3840, FPSNum: 60, FPSDen: 1, Duration: time.Second, Transfer: "arib-std-b67"},
		{Codec: "h264", Width: 1920, FPSNum: 30000, FPSDen: 1001, Duration: time.Second},
	})
	if c.FPS < 29.9 || c.FPS > 30 || c.Bitrate != 4000 || !c.H264 || c.Floor != FloorHLG || c.Width != 3840 {
		t.Errorf("%+v", c)
	}
	if c := camera([]string{a}, []video.ClipInfo{{Codec: "hevc", FPSNum: 60, FPSDen: 1}}); c.Bitrate != 0 || c.H264 || c.Floor != FloorHandheld {
		t.Errorf("no duration: %+v", c)
	}
	rs := recordings([]string{a, b}, []video.ClipInfo{
		{Width: 3840, Height: 2160, FPSNum: 396150, FPSDen: 6607, Duration: time.Second},
		{Width: 1280, Height: 720, FPSNum: 30, FPSDen: 1},
	})
	if len(rs) != 2 || rs[0] != (Recording{Width: 3840, Height: 2160, FPS: 396150.0 / 6607, Bitrate: 8000}) ||
		rs[1] != (Recording{Width: 1280, Height: 720, FPS: 30}) {
		t.Errorf("recordings %+v", rs)
	}
}

// Recompressed: a recording below 1920x1080, either way round, may be a re-compressed copy, as
// may one whose bitrate is known and below 4 Mbit/s, half of section 11's lowest assumed recording
// bitrate (1080p30 at 8 Mbit/s HEVC); an unknown bitrate (0) does not count.
func TestAnalyzeRecompressed(t *testing.T) {
	for _, c := range []struct {
		r    Recording
		want bool
	}{
		{Recording{Width: 1280, Height: 720, FPS: 30, Bitrate: 4.5e6}, true},
		{Recording{Width: 1280, Height: 720, FPS: 30, Bitrate: 40e6}, true},
		{Recording{Width: 1280, Height: 720, FPS: 30}, true},
		{Recording{Width: 1920, Height: 1080, FPS: 30, Bitrate: 8e6}, false},
		{Recording{Width: 1920, Height: 1080, FPS: 30, Bitrate: 6e6}, false},
		{Recording{Width: 1920, Height: 1080, FPS: 30, Bitrate: 4e6}, false},
		{Recording{Width: 1920, Height: 1080, FPS: 30, Bitrate: 3e6}, true},
		{Recording{Width: 3840, Height: 2160, FPS: 59.96, Bitrate: 4.5e6}, false},
		{Recording{Width: 3840, Height: 2160, FPS: 59.96, Bitrate: 3e6}, true},
		{Recording{Width: 3840, Height: 2160, FPS: 59.96, Bitrate: 64e6}, false},
		{Recording{Width: 1080, Height: 1920, FPS: 30, Bitrate: 20e6}, false},
		{Recording{Width: 1080, Height: 1350, FPS: 30, Bitrate: 20e6}, true},
		{Recording{Width: 3840, Height: 2160, FPS: 30}, false},
	} {
		var got []string
		var text string
		a := &analysis{warn: func(code, t string) { got, text = append(got, code), t }}
		a.recompressed([]Recording{{Width: 3840, Height: 2160, FPS: 60, Bitrate: 50e6}, c.r})
		if (len(got) == 1 && got[0] == WarnRecompressed) != c.want || len(got) > 1 {
			t.Errorf("%+v: %v", c.r, got)
		}
		if c.want && (!strings.Contains(text, "this may be a re-compressed copy; if so, copy the original file from the phone") ||
			!strings.Contains(text, "Recording 2") || !strings.Contains(text, fmt.Sprintf("%dx%d", c.r.Width, c.r.Height))) {
			t.Errorf("%+v: %q", c.r, text)
		}
	}
}

// One Recompressed warning names every recording that may be a copy.
func TestAnalyzeRecompressedAll(t *testing.T) {
	var got []string
	var text string
	a := &analysis{warn: func(code, t string) { got, text = append(got, code), t }}
	a.recompressed([]Recording{{Width: 1280, Height: 720, FPS: 30, Bitrate: 4.5e6}, {Width: 3840, Height: 2160, FPS: 60, Bitrate: 50e6},
		{Width: 1920, Height: 1080, FPS: 30, Bitrate: 3e6}})
	want := "Recording 1 is 1280x720 at 4.5 Mbit/s; recording 3 is 1920x1080 at 3.0 Mbit/s: this may be a re-compressed copy; " +
		"if so, copy the original file from the phone."
	if len(got) != 1 || got[0] != WarnRecompressed || text != want {
		t.Errorf("%v %q", got, text)
	}
}

// ExposureTooLong: a capture showing no single code frame counts only in a step whose display
// rate the camera films (condition 1); at the camera's own rate every capture spans two frames.
func TestAnalyzeExposure(t *testing.T) {
	plan := &Plan{Segments: []Segment{{Slot: Slot{Rate: 12}}, {Slot: Slot{Rate: 30}}, {Slot: Slot{Rate: 60}}}}
	for _, c := range []struct {
		fps     float64
		unclean [3]int64
		want    string
	}{
		{59.96, [3]int64{0, 0, 9}, ""},
		{59.96, [3]int64{0, 2, 9}, "30 fps"},
		{59.96, [3]int64{1, 0, 0}, "12 fps"},
		{30, [3]int64{0, 5, 0}, ""},
		{30, [3]int64{3, 5, 0}, "12 fps"},
		{120, [3]int64{0, 0, 1}, "60 fps"},
	} {
		var got []string
		var text string
		a := &analysis{plan: plan, segs: make([]segStats, 3), warn: func(code, t string) { got, text = append(got, code), t }}
		for i, n := range c.unclean {
			a.segs[i].unclean = n
		}
		a.exposure(Camera{FPS: c.fps})
		if c.want == "" {
			if len(got) != 0 {
				t.Errorf("%v fps, %v: %v", c.fps, c.unclean, got)
			}
			continue
		}
		if len(got) != 1 || got[0] != pipeline.WarnExposureTooLong || !strings.Contains(text, "the "+c.want+" steps") {
			t.Errorf("%v fps, %v: %v %q", c.fps, c.unclean, got, text)
		}
	}
}

func TestErrorText(t *testing.T) {
	e := &Error{Reason: NoHeader, Located: 2, Captures: 3}
	if !strings.Contains(e.Error(), "found in 2 of 3 captures, but no frame header") || !errors.Is(e, ErrNoCalibration) {
		t.Errorf("%v", e)
	}
	if e := (&Error{Reason: NoCode, Captures: 3}); !strings.Contains(e.Error(), "no code in any of 3 captures") {
		t.Errorf("%v", e)
	}
	if neg(-128) != 127 || neg(5) != -5 {
		t.Error("neg")
	}
}

// Analyze passes on what Scan refuses.
func TestAnalyzeScanError(t *testing.T) {
	if _, err := Analyze(context.Background(), AnalyzeConfig{Backend: video.NewRaw()}); err == nil {
		t.Error("no recordings accepted")
	}
}
