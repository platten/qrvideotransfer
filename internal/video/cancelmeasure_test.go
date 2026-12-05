package video

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// firstWriter records when its first byte arrived.
type firstWriter struct{ at atomic.Int64 }

func (w *firstWriter) Write(b []byte) (int, error) {
	w.at.CompareAndSwap(0, meterStamp(time.Now()))
	return len(b), nil
}

// firstReader records its first Read call, then reads from r.
type firstReader struct {
	r  io.Reader
	at atomic.Int64
}

func (f *firstReader) Read(b []byte) (int, error) {
	f.at.CompareAndSwap(0, meterStamp(time.Now()))
	return f.r.Read(b)
}

// TestMeasureCancelBeforeFrames (measurement, QRVT_CANCEL_MEASURE=1): the time from a cancellation to
// run's return, for cancellations spread over an instance's start-up, before and around its first
// frame, for a worker, a guarded in-process instance and a trusted in-process instance whose input
// cancellation closes (as Concat's and an encoder's). QRVT_CANCEL_N sets the runs per mode (20);
// QRVT_CANCEL_BURN sets goroutines that allocate and touch 64 MiB buffers alongside (0).
func TestMeasureCancelBeforeFrames(t *testing.T) {
	if os.Getenv("QRVT_CANCEL_MEASURE") != "1" {
		t.Skip("measurement: QRVT_CANCEL_MEASURE=1")
	}
	n := 20
	if v, err := strconv.Atoi(os.Getenv("QRVT_CANCEL_N")); err == nil && v > 0 {
		n = v
	}
	burn, _ := strconv.Atoi(os.Getenv("QRVT_CANCEL_BURN"))
	b := embedded(t)
	dir := t.TempDir()
	clip := filepath.Join(dir, "clip.mp4")
	encodeCode(t, b, clip, 640, 360, 8, 10, 20)
	guarded := engineFor(t)
	trusted, err := loadEngine(t.Context(), defaultCacheDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	w, werr := currentWorkers()
	if w == nil {
		t.Fatal(werr)
	}
	stop := make(chan struct{})
	var burners sync.WaitGroup
	for range burn {
		burners.Add(1)
		go func() {
			defer burners.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				buf := make([]byte, 64<<20)
				for i := 0; i < len(buf); i += 4096 {
					buf[i] = 1
				}
			}
		}()
	}
	defer func() { close(stop); burners.Wait() }()

	decode := func(r runner) func(ctx context.Context) (*meter, *firstWriter, *firstReader, error) {
		return func(ctx context.Context) (*meter, *firstWriter, *firstReader, error) {
			m, fw := &meter{}, &firstWriter{}
			err := run(ctx, r, job{prog: "ffmpeg", input: clip, stdout: fw, progress: progOutput, meter: m,
				args: func(in, _ string) []string {
					return []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-i", in,
						"-f", "rawvideo", "-pix_fmt", "gray", "pipe:1"}
				}})
			return m, fw, nil, err
		}
	}
	concat := func(ctx context.Context) (*meter, *firstWriter, *firstReader, error) {
		m := &meter{}
		pr, pw := io.Pipe()
		defer func() { _ = pw.Close() }()
		fr := &firstReader{r: pr}
		stopIn := context.AfterFunc(ctx, func() { _ = pr.CloseWithError(ctx.Err()) })
		defer stopIn()
		out := t.TempDir()
		err := run(ctx, trusted, job{prog: "ffmpeg", outDir: out, stdin: fr, progress: progInput, trusted: true, meter: m,
			args: func(_, o string) []string {
				return []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-f", "h264", "-framerate", "10",
					"-i", "pipe:0", "-c", "copy", "-f", "mp4", "-y", o + "/out.mp4"}
			}})
		return m, nil, fr, err
	}
	modes := []struct {
		name string
		do   func(context.Context) (*meter, *firstWriter, *firstReader, error)
	}{{"worker", decode(workerRunner{w})}, {"guarded", decode(guarded)}, {"trusted", concat}}
	for _, md := range modes {
		// Start-up: from run's start to the first frame's bytes (decoders) or the first read of the
		// input (trusted), uncancelled; the median of three.
		var ups []time.Duration
		for range 3 {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			start := meterStamp(time.Now())
			if md.name == "trusted" {
				go func() {
					time.Sleep(2 * time.Second)
					cancel()
				}()
			}
			_, fw, fr, err := md.do(ctx)
			cancel()
			var at int64
			if fw != nil {
				at = fw.at.Load()
			} else {
				at = fr.at.Load()
			}
			if at == 0 {
				t.Fatalf("%s: no first frame or read: %v", md.name, err)
			}
			ups = append(ups, time.Duration(at-start))
		}
		slices.Sort(ups)
		up := ups[1]
		t.Logf("%s: start to first %s: %v (of %v)", md.name, map[bool]string{true: "read", false: "frame"}[md.name == "trusted"], up, ups)
		var worst = map[string]time.Duration{}
		var all []time.Duration
		for i := range n {
			off := up * time.Duration(13*i) / time.Duration(10*n)
			ctx, cancel := context.WithCancel(t.Context())
			type res struct {
				m   *meter
				fw  *firstWriter
				fr  *firstReader
				err error
				at  int64
			}
			c := make(chan res, 1)
			go func() {
				m, fw, fr, err := md.do(ctx)
				c <- res{m, fw, fr, err, meterStamp(time.Now())}
			}()
			time.Sleep(off)
			cancelAt := meterStamp(time.Now())
			cancel()
			var r res
			select {
			case r = <-c:
			case <-time.After(2 * time.Minute):
				t.Fatalf("%s: run %d still running 2 min after its cancellation", md.name, i)
			}
			d := time.Duration(r.at - cancelAt)
			phase := "before ready"
			switch {
			case r.fw != nil && r.fw.at.Load() != 0 && r.fw.at.Load() < cancelAt:
				phase = "after first frame"
			case r.fr != nil && r.fr.at.Load() != 0 && r.fr.at.Load() < cancelAt:
				phase = "after first read"
			case r.m.firstIn.Load() != 0 && r.m.firstIn.Load() < cancelAt:
				phase = "after first input read"
			case r.m.openAt.Load() != 0 && r.m.openAt.Load() < cancelAt:
				phase = "after input opened"
			case r.m.memAt.Load() != 0 && r.m.memAt.Load() < cancelAt:
				phase = "after reservation"
			case r.m.readyAt.Load() != 0 && r.m.readyAt.Load() < cancelAt:
				phase = "ready, reserving"
			}
			if r.err != nil && !errors.Is(r.err, context.Canceled) {
				t.Logf("%s: run %d (%v, %s): %v", md.name, i, off, phase, r.err)
			}
			worst[phase] = max(worst[phase], d)
			if phase != "after first frame" {
				all = append(all, d)
			}
		}
		slices.Sort(all)
		if len(all) > 0 {
			t.Logf("%s: %d cancellations before the first frame: median %v, worst %v", md.name, len(all), all[len(all)/2], all[len(all)-1])
		}
		for p, d := range worst {
			t.Logf("%s: worst cancel to return, %s: %v", md.name, p, d)
		}
	}
}
