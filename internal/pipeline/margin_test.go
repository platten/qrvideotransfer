package pipeline

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/platten/qrvideotransfer/internal/channel"
	"github.com/platten/qrvideotransfer/internal/payload"
	"github.com/platten/qrvideotransfer/internal/video"
)

// noFrames is a backend whose probe does not know the frame count.
type noFrames struct{ video.Backend }

func (b noFrames) Probe(ctx context.Context, path string) (video.ClipInfo, error) {
	info, err := b.Backend.Probe(ctx, path)
	info.Frames = 0
	return info, err
}

// probedFrames is the frame count the raw backend's probe announces for path.
func probedFrames(t *testing.T, path string) int64 {
	t.Helper()
	info, err := video.NewRaw().Probe(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Frames
}

// TestCapturesRecordedMargin: a decode reports the captures its recordings hold beside those it
// applied, so that how much it had to spare can be read (a real phone recording had enough after
// 1,859 of 2,131 captures). A simulated recording of two passes stops early, with captures to
// spare; two recordings, of which the first suffices, count the first only, since the second is
// never opened; and an unknown frame count reports 0. Simulator-filmed, so in the non-race step
// only; TestCapturesRecordedAddUp runs under the race detector.
func TestCapturesRecordedMargin(t *testing.T) {
	raceSkipStatistics(t)
	in, want := writeInputs(t, 71, 3000)
	path, res := encodeRaw(t, profile480(in))
	period := time.Duration(res.Frames) * time.Second / 12
	c := simCamera(t)
	rec := film(t, path, 4, c, channel.Run{Captures: int(2*period.Seconds()*float64(c.Timing.FPS)) + 2, Seed: 7})
	total := probedFrames(t, rec)
	out, dr, err := decodeTo(t, rec)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	checkOutput(t, out, want)
	if dr.CapturesRecorded != total || dr.Stats.Captures <= 0 || dr.Stats.Captures >= total {
		t.Errorf("enough after %d of %d captures, want of %d and fewer", dr.Stats.Captures, dr.CapturesRecorded, total)
	}
	t.Logf("enough after %d of %d captures, %d of %d frames seen", dr.Stats.Captures, dr.CapturesRecorded, dr.Stats.FramesSeen,
		dr.Stats.FramesTotal)

	t.Run("second recording never opened", func(t *testing.T) {
		_, dr2, err := decodeTo(t, rec, rec)
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		if dr2.CapturesRecorded != total || dr2.Stats != dr.Stats {
			t.Errorf("two recordings: %d of %d captures, want %d of %d", dr2.Stats.Captures, dr2.CapturesRecorded, dr.Stats.Captures, total)
		}
	})
	t.Run("frame count unknown", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "out")
		dr3, err := Decode(context.Background(), DecodeConfig{Recordings: []string{rec}, Backend: noFrames{video.NewRaw()},
			TempDir: t.TempDir(), Unpack: payload.UnpackOptions{OutputDir: out}})
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		if dr3.CapturesRecorded != 0 || dr3.Stats != dr.Stats {
			t.Errorf("unknown frame count: %d of %d captures, want %d of 0", dr3.Stats.Captures, dr3.CapturesRecorded, dr.Stats.Captures)
		}
	})
}

// TestCapturesRecordedAddUp: two recordings that each fall short alone are both opened, and the
// captures recorded are both recordings' (digital captures, one per code frame).
func TestCapturesRecordedAddUp(t *testing.T) {
	path, res, want := lossPlan(t, raceSize(20, 8))
	frames, info := readFrames(t, video.NewRaw(), path)
	cut := res.Frames * 6 / 10
	a := writeRaw(t, frames[:cut], info.FPSNum/info.FPSDen)
	b := writeRaw(t, frames[res.Frames-cut:], info.FPSNum/info.FPSDen)
	out, dr, err := decodeTo(t, a, b)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	checkOutput(t, out, want)
	if dr.CapturesRecorded != int64(2*cut) || dr.Stats.Captures > int64(2*cut) || dr.Stats.Captures <= int64(cut) {
		t.Errorf("enough after %d of %d captures, want after more than %d, of %d", dr.Stats.Captures, dr.CapturesRecorded, cut, 2*cut)
	}
}

// TestRecordedCount: the captures recorded are the probes' frame counts summed, and unknown (0)
// once any probe did not know its count, whichever recording that was.
func TestRecordedCount(t *testing.T) {
	for _, c := range []struct {
		frames []int64
		want   int64
	}{
		{[]int64{41, 0}, 0},
		{[]int64{0, 41}, 0},
		{[]int64{41, 41}, 82},
	} {
		var r recordedCount
		for _, f := range c.frames {
			r.add(f)
		}
		if got := r.total(); got != c.want {
			t.Errorf("frames %v: total %d, want %d", c.frames, got, c.want)
		}
	}
}
