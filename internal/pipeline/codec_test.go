package pipeline

import (
	"context"
	"errors"
	"testing"

	"github.com/platten/qrvideotransfer/internal/payload"
	"github.com/platten/qrvideotransfer/internal/video"
)

// codecBackend is a video backend whose probe refuses every recording for its codec, as the
// embedded engine's does for a video stream other than H.264 or HEVC; it counts the decoders asked
// for.
type codecBackend struct{ decoders int }

func (b *codecBackend) Probe(context.Context, string) (video.ClipInfo, error) {
	return video.ClipInfo{}, &video.UnsupportedCodecError{Codec: "vp9"}
}

func (b *codecBackend) NewEncoder(context.Context, string, video.EncodeConfig) (video.Encoder, error) {
	return nil, errors.New("codecBackend: no encoder")
}

func (b *codecBackend) NewDecoder(context.Context, string, video.DecodeConfig) (video.Decoder, error) {
	b.decoders++
	return nil, errors.New("codecBackend: no decoder")
}

// TestUnsupportedCodec (M7 security review, R1 S3, ruling (b)): the probe's refusal of a codec
// reaches the pipeline's callers whole, so the codec it names stays readable with errors.As, through
// the reading of a recording, Scan and Decode; no decoder is opened.
func TestUnsupportedCodec(t *testing.T) {
	check := func(what string, err error, b *codecBackend) {
		t.Helper()
		var ue *video.UnsupportedCodecError
		if !errors.As(err, &ue) || ue.Codec != "vp9" || !errors.Is(err, video.ErrUnsupported) {
			t.Errorf("%s: %v, want an UnsupportedCodecError naming vp9", what, err)
		}
		if b.decoders != 0 {
			t.Errorf("%s: %d decoders opened", what, b.decoders)
		}
	}
	b := &codecBackend{}
	s := &scanRun{backend: b, emit: emitter(nil), warn: func(Stage, string, string) {}}
	read, info, err := s.recording(t.Context(), "a.mp4", func(*captureResult, int64, int64) (bool, error) {
		t.Error("a capture was applied")
		return false, nil
	})
	if read != 0 || info != nil {
		t.Errorf("recording: %d read, probe %+v", read, info)
	}
	check("recording", err, b)

	b = &codecBackend{}
	_, err = Scan(t.Context(), ScanConfig{Recordings: []string{"a.mp4"}, Backend: b}, func(*Capture) (bool, error) {
		t.Error("a capture reached the sink")
		return false, nil
	})
	check("Scan", err, b)

	b = &codecBackend{}
	_, err = Decode(t.Context(), DecodeConfig{Recordings: []string{"a.mp4"}, Backend: b, TempDir: t.TempDir(),
		Unpack: payload.UnpackOptions{OutputDir: t.TempDir()}})
	check("Decode", err, b)
}
