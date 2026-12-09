package video

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// jobLog is a runner that notes the program of every job before running it with r.
type jobLog struct {
	r     runner
	mu    sync.Mutex
	progs []string
}

func (l *jobLog) exec(ctx context.Context, j *job, m *meter) (int, error) {
	l.mu.Lock()
	l.progs = append(l.progs, j.prog)
	l.mu.Unlock()
	return l.r.exec(ctx, j, m)
}

// jobs returns the programs run so far and forgets them.
func (l *jobLog) jobs() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	p := l.progs
	l.progs = nil
	return p
}

// TestCodecWhitelistEnforced (M7 security review, R1 S3): the engine itself enforces the codec
// whitelist, not only the probe's check. A decoding job is given an MPEG-4 Part 2 clip with a forged
// probe that says H.264, as if the probe had been lied to; the job's -codec_whitelist h264,hevc makes
// the engine refuse to open the decoder, so no frame comes out and the decode fails. Without the
// whitelist the engine decodes the clip's 2 frames.
func TestCodecWhitelistEnforced(t *testing.T) {
	codecWhitelistEnforced(t, embedded(t))
}

// codecWhitelistEnforced is TestCodecWhitelistEnforced on backend b (TestCandidateEngine runs it on a
// rebuilt module too).
func codecWhitelistEnforced(t *testing.T, b *Embedded) {
	t.Helper()
	path := codecClip(t, b, "mpeg4", "")
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	forged := probeInfo{ClipInfo: ClipInfo{Codec: "h264", Width: 64, Height: 64, BitDepth: 8, FPSNum: 10, FPSDen: 1, Frames: 2},
		PixFmt: "yuv420p", Size: st.Size(), Container: "mov,mp4,m4a,3gp,3g2,mj2"}
	d := startDecoder(t.Context(), b.r, path, forged, DecodeConfig{}, "yuv420p")
	var f Frame
	n := 0
	for err == nil {
		if err = d.Next(&f); err == nil {
			n++
		}
	}
	_ = d.Close()
	// The engine is pinned (ffmpeg 5.1 in go-ffmpreg v0.6.22), so its message is stable; it is near
	// the end of the log, inside the error's kept tail.
	if n != 0 || !errors.Is(err, ErrEngine) || !strings.Contains(err.Error(), "Codec (mpeg4) not on whitelist 'h264,hevc'") {
		t.Errorf("an MPEG-4 Part 2 clip probed as H.264: %d frames, %v; want none and the engine's whitelist refusal", n, err)
	}
}

// TestUnsupportedCodecError (M7 security review, R1 S3, ruling (b)): a recording whose video is in a
// codec other than H.264 or HEVC is refused with an UnsupportedCodecError naming the codec, sanitised,
// which is also ErrUnsupported; through Probe and NewDecoder alike only the probe runs, no decoding job.
func TestUnsupportedCodecError(t *testing.T) {
	e := &UnsupportedCodecError{Codec: "vp9\x1b[2J"}
	if !errors.Is(e, ErrUnsupported) {
		t.Error("an UnsupportedCodecError is not ErrUnsupported")
	}
	if got, want := e.Error(), `video: unsupported: video codec "vp9 [2J" (qrvt reads H.264 and HEVC only)`; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	var ue *UnsupportedCodecError
	_, err := parseProbe([]byte(`{"streams":[{"codec_name":"x\u001b[31m","width":2,"height":2}],"format":{}}`))
	if !errors.As(err, &ue) || ue.Codec != "x [31m" {
		t.Errorf("a codec name with an escape sequence: %v, want an UnsupportedCodecError naming it sanitised", err)
	}
	b := embedded(t)
	path := codecClip(t, b, "mpeg4", "")
	jl := &jobLog{r: b.r}
	f := &ff{r: jl}
	_, err = f.Probe(t.Context(), path)
	if !errors.As(err, &ue) || ue.Codec != "mpeg4" || !errors.Is(err, ErrUnsupported) {
		t.Errorf("probe of an MPEG-4 Part 2 clip: %v, want an UnsupportedCodecError naming mpeg4", err)
	}
	if got := jl.jobs(); !slices.Equal(got, []string{"ffprobe"}) {
		t.Errorf("the probe ran %q, want the probe only", got)
	}
	d, err := f.NewDecoder(t.Context(), path, DecodeConfig{})
	if d != nil {
		_ = d.Close()
	}
	if !errors.As(err, &ue) || ue.Codec != "mpeg4" || !errors.Is(err, ErrUnsupported) {
		t.Errorf("decoder of an MPEG-4 Part 2 clip: %v, want an UnsupportedCodecError naming mpeg4", err)
	}
	if got := jl.jobs(); !slices.Equal(got, []string{"ffprobe"}) {
		t.Errorf("the decoder ran %q, want the probe only, no decoding job", got)
	}
}

// codecClip has the engine write a 64 x 64 clip of two frames in codec (an ffmpeg encoder name) to an
// MP4 file in a new temporary folder, with a fifth of a second of silence in audio (an encoder name)
// when audio is not empty, and returns its path.
func codecClip(t *testing.T, b *Embedded, codec, audio string) string {
	t.Helper()
	dir := t.TempDir()
	in := bytes.Repeat([]byte{128}, 2*(64*64+2*32*32))
	var a []string
	if audio != "" {
		if err := os.WriteFile(filepath.Join(dir, "a.raw"), make([]byte, 2*8000/5), 0o600); err != nil {
			t.Fatal(err)
		}
		a = []string{"-f", "s16le", "-ar", "8000", "-ac", "1", "-i", "/out/a.raw"}
	}
	err := run(t.Context(), b.r, job{prog: "ffmpeg", args: func(_, out string) []string {
		args := []string{"-nostdin", "-hide_banner", "-nostats", "-loglevel", "error", "-f", "rawvideo", "-pix_fmt", "yuv420p",
			"-s", "64x64", "-framerate", "10", "-i", "pipe:0"}
		args = append(args, a...)
		args = append(args, "-c:v", codec)
		if audio != "" {
			args = append(args, "-c:a", audio)
		}
		return append(args, "-f", "mp4", "-y", out+"/out.mp4")
	}, outDir: dir, stdin: bytes.NewReader(in), progress: progInput, trusted: true})
	if err != nil {
		t.Fatalf("writing a %s clip: %v", codec, err)
	}
	return filepath.Join(dir, "out.mp4")
}

// TestCodecWhitelistAudio: a recording's audio, which is never decoded, does not make it refused: an
// H.264 clip with AAC audio is probed and decoded.
func TestCodecWhitelistAudio(t *testing.T) {
	b := embedded(t)
	path := codecClip(t, b, "libx264", "aac")
	if _, err := b.Probe(t.Context(), path); err != nil {
		t.Fatalf("probe of an H.264 clip with AAC audio: %v", err)
	}
	d, err := b.NewDecoder(t.Context(), path, DecodeConfig{})
	if err != nil {
		t.Fatalf("decoder of an H.264 clip with AAC audio: %v", err)
	}
	if got := decodeAll(t, d); len(got) != 2 {
		t.Errorf("%d frames, want 2", len(got))
	}
}

// TestCodecWhitelist (M7 security review, R1 S3): only H.264 and HEVC are read. Every ffmpeg job that
// reads a recording passes -codec_whitelist h264,hevc (the probe does not: TestCodecWhitelistAudio),
// and a recording whose video is in another codec, here MPEG-4 Part 2 in an MP4 file (a whitelisted
// container), is refused from the probe with ErrUnsupported naming the codec, before any decoding
// starts.
func TestCodecWhitelist(t *testing.T) {
	dec := decodeArgs("in.mp4", probeInfo{}, DecodeConfig{}, "yuv420p")
	if i := slices.Index(dec, "-codec_whitelist"); i < 0 || dec[i+1] != "h264,hevc" || i > slices.Index(dec, "-i") {
		t.Fatalf("decoding arguments %q lack -codec_whitelist h264,hevc before the input", dec)
	}
	if slices.Contains(probeArgs("in.mp4"), "-codec_whitelist") {
		t.Fatal("the probe has the codec whitelist, which refuses a recording's audio")
	}
	b := embedded(t)
	path := codecClip(t, b, "mpeg4", "")
	if _, err := b.Probe(t.Context(), path); !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), `"mpeg4"`) {
		t.Errorf("probe of an MPEG-4 Part 2 clip: %v, want ErrUnsupported naming mpeg4", err)
	}
	d, err := b.NewDecoder(t.Context(), path, DecodeConfig{})
	if d != nil {
		_ = d.Close()
	}
	if !errors.Is(err, ErrUnsupported) {
		t.Errorf("decoder of an MPEG-4 Part 2 clip: %v, want ErrUnsupported", err)
	}
	// The probe's own refusal, for codecs the engine may not write.
	for _, c := range []string{"vp9", "av1", "prores", "mjpeg", ""} {
		_, err := parseProbe(fmt.Appendf(nil, `{"streams":[{"codec_name":%q,"width":1920,"height":1080,"pix_fmt":"yuv420p"}],"format":{}}`, c))
		if !errors.Is(err, ErrUnsupported) {
			t.Errorf("codec %q: %v, want ErrUnsupported", c, err)
		}
	}
}
