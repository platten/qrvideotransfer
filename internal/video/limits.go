package video

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"
)

// Limits of docs/SECURITY.md section 5. None of them can be raised by a flag.
const (
	// EngineStallTimeout is how long an engine instance may go without progress before it is
	// cancelled: no complete, timestamped output frame when decoding, no input read when probing, no
	// growth of the output file when copying a stream for the HEVC fast path. It does not stop an
	// encoding or Concat instance, which runs in qrvt's own process with no forced stop.
	EngineStallTimeout = 30 * time.Second

	// EngineProbeTime bounds a probe's running time, not counting time spent waiting for a slot or
	// for the engine to load. It is a backstop behind the format whitelist, MaxProbeReads and the
	// stall watchdog. Probes take 0.05-0.3 s unloaded (at most 1.2 s on the S1 and S2 recordings),
	// but one took 13 s of active time under the full test load on a CI runner, so the bound is about
	// four times that (docs/SECURITY.md section 5).
	EngineProbeTime = 60 * time.Second
	// MaxProbeReads bounds the bytes a probe reads from its input: at most probeReadsPerByte times
	// the file's size plus MaxProbeReads (three times ffprobe's default probe size of 5 MB). The
	// same probes read at most 1.07 times the file's size (an MPEG-TS file).
	MaxProbeReads = 16 << 20

	// MaxDecodedPixelsPerInputByte bounds the work a file can demand: decoded luma samples over the
	// file's size in bytes. It is checked from the probe before decoding and again while decoding.
	MaxDecodedPixelsPerInputByte = 10_000
	// FrameWorkPixels is what each decoded frame adds to that work besides its pixels: a frame costs
	// a fixed part whatever its size (about 57 us through a worker, against 44-47 ns a pixel at 1080p,
	// M7's measurement), so a file of tiny frames would otherwise demand far more time per byte than
	// the limit states (M7 security review, M3). The value is the designer's ruling, about 13 times
	// the measured fixed part of about 1,250 pixels.
	FrameWorkPixels = 16384

	// MaxCaptureLongSide bounds the longer side of a picture accepted from a video file, whatever its
	// orientation: with MaxCaptureShortSide, 8K UHD, landscape or portrait-coded (some cameras code
	// portrait recordings as 4320 x 7680 instead of tagging a rotation).
	MaxCaptureLongSide = 7680
	// MaxCaptureShortSide bounds the shorter side of a picture accepted from a video file.
	MaxCaptureShortSide = 4320

	// EngineMemoryLimit is each engine instance's linear memory, reserved up front; it is also the
	// instance's ceiling.
	EngineMemoryLimit = 512 << 20
)

// Sentinel errors. Test with errors.Is.
var (
	// ErrInvalidVideo reports a file that is not a readable video: empty, truncated, of an unknown
	// container or structurally corrupt.
	ErrInvalidVideo = errors.New("video: not a readable video file")
	// ErrUnsupported reports a valid video that qrvt does not read or write, such as a 12-bit or a
	// 4:2:2 source, or an option this backend or build lacks.
	ErrUnsupported = errors.New("video: unsupported")
	// ErrOddRun reports an elementary-stream run with an odd number of frames (DESIGN.md section 12:
	// consecutive runs must alternate idr_pic_id, so each run has an even length).
	ErrOddRun = errors.New("video: an elementary-stream run must have an even number of frames")
	// ErrFrame reports a frame passed to an encoder that does not match its configuration.
	ErrFrame = errors.New("video: frame does not match the encoder")
)

// LimitError reports that a video exceeds one of the limits above. Limit is the constant's name.
type LimitError struct {
	Limit      string
	Value, Max float64
	Hint       string // what to do about it; may be empty
	// Detail, for a limit on time, says where the instance's time went (wall time, start to ready,
	// ready to first read, reads, time since the last progress, instances running); may be empty.
	Detail string
}

// Error implements the error interface.
func (e *LimitError) Error() string {
	s := fmt.Sprintf("video: %s exceeded: %s, limit %s", e.Limit, num(e.Value), num(e.Max))
	if e.Hint != "" {
		s += "; " + e.Hint
	}
	if e.Detail != "" {
		s += " (" + sanitise(e.Detail, 400) + ")"
	}
	return s
}

// UnsupportedCodecError reports a recording whose video stream is in a codec qrvt does not read:
// anything but H.264 and HEVC (M7 security review, R1 S3). The probe returns it before any decoding
// starts. It is [ErrUnsupported] (errors.Is); Codec is the name ffprobe reported.
type UnsupportedCodecError struct {
	Codec string
}

// Error implements the error interface; the codec name is sanitised.
func (e *UnsupportedCodecError) Error() string {
	return fmt.Sprintf("%v: video codec %q (qrvt reads H.264 and HEVC only)", ErrUnsupported, sanitise(e.Codec, 32))
}

// Unwrap returns ErrUnsupported.
func (e *UnsupportedCodecError) Unwrap() error { return ErrUnsupported }

func num(v float64) string {
	if math.IsInf(v, 1) {
		return "unbounded" // a file stating a frame count or duration too large to use (promisedFrames)
	}
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d", int64(v))
	}
	return fmt.Sprintf("%.1f", v)
}

// probeReadsPerByte is the part of the probe's read bound proportional to the file's size.
const probeReadsPerByte = 4

// stallError is the cancellation cause the watchdog uses after a stall of d.
func stallError(d time.Duration) *LimitError {
	return &LimitError{Limit: "EngineStallTimeout", Value: d.Seconds(), Max: d.Seconds(),
		Hint: "the video engine made no progress for that many seconds and was stopped"}
}

// loadError is the error of an instance that has not loaded the engine and reserved its memory within
// EngineLoadLimit.
func loadError() *LimitError {
	return &LimitError{Limit: "EngineLoadLimit", Value: loadLimit.Seconds(), Max: loadLimit.Seconds(),
		Hint: "the video engine did not load and reserve its memory in that time and was stopped"}
}

// probeLimits returns the probe's bounds for a file of size bytes, for the watchdog's check: at most
// probeReadsPerByte x size + MaxProbeReads bytes read, and maxTime running (EngineProbeTime).
func probeLimits(size int64, maxTime time.Duration) func(*meter, time.Duration) error {
	maxReads := probeReadsPerByte*size + MaxProbeReads
	return func(m *meter, active time.Duration) error {
		if r := m.reads.Load(); r > maxReads {
			return &LimitError{Limit: "MaxProbeReads", Value: float64(r), Max: float64(maxReads),
				Hint: "the video engine reread the file far more than probing needs and was stopped"}
		}
		if active >= maxTime {
			return &LimitError{Limit: "EngineProbeTime", Value: active.Seconds(), Max: maxTime.Seconds(),
				Hint: "probing the file took far longer than a video file needs and was stopped"}
		}
		return nil
	}
}

// ratioHint is the advice given with MaxDecodedPixelsPerInputByte.
const ratioHint = "the file demands far more decoding work than its size suggests; " +
	"for a legitimate recording, trim it to the part that shows the code"

// frameWork is the work one decoded frame of w x h counts: its pixels plus FrameWorkPixels.
func frameWork(w, h int) float64 { return float64(w)*float64(h) + FrameWorkPixels }

// checkWork applies MaxDecodedPixelsPerInputByte to the work decoded (or promised) from a file of
// size bytes: frameWork summed over its frames.
func checkWork(pixels float64, size int64) error {
	if size <= 0 {
		return fmt.Errorf("%w: empty file", ErrInvalidVideo)
	}
	if r := pixels / float64(size); r > MaxDecodedPixelsPerInputByte {
		return &LimitError{Limit: "MaxDecodedPixelsPerInputByte", Value: r, Max: MaxDecodedPixelsPerInputByte, Hint: ratioHint}
	}
	return nil
}

// checkSize applies the capture size limit.
func checkSize(w, h int) error {
	if w <= 0 || h <= 0 {
		return fmt.Errorf("%w: picture size %dx%d", ErrInvalidVideo, w, h)
	}
	long, short := max(w, h), min(w, h)
	if long > MaxCaptureLongSide {
		return &LimitError{Limit: "MaxCaptureLongSide", Value: float64(long), Max: MaxCaptureLongSide}
	}
	if short > MaxCaptureShortSide {
		return &LimitError{Limit: "MaxCaptureShortSide", Value: float64(short), Max: MaxCaptureShortSide}
	}
	return nil
}

// sanitise makes text that came from a video file or an engine safe to put in an error message:
// control characters become spaces, invalid UTF-8 becomes U+FFFD, and the result is the last n bytes
// at most, cut on a character boundary (a cut inside a character would leave a stray byte, which
// may be a C1 control such as 0x9b).
func sanitise(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return ' '
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if len(s) > n {
		s = s[len(s)-n:]
		for len(s) > 0 && !utf8.RuneStart(s[0]) {
			s = s[1:]
		}
	}
	return s
}
