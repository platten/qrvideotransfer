package qrvt

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/platten/qrvideotransfer/internal/video"
)

// codecTestSpec names codecBackend in testBackends.
const codecTestSpec = "codec-test"

// codecBackend is a video backend whose probe refuses every recording for its codec, as the
// embedded engine's does for a video stream other than H.264 or HEVC.
type codecBackend struct{}

func (codecBackend) Probe(context.Context, string) (video.ClipInfo, error) {
	return video.ClipInfo{}, &video.UnsupportedCodecError{Codec: "vp9"}
}

func (codecBackend) NewEncoder(context.Context, string, video.EncodeConfig) (video.Encoder, error) {
	return nil, errors.New("codecBackend: no encoder")
}

func (codecBackend) NewDecoder(context.Context, string, video.DecodeConfig) (video.Decoder, error) {
	return nil, errors.New("codecBackend: no decoder")
}

// TestUnsupportedCodecConverted (M7 security review, R1 S3, ruling (b)): a recording refused for
// its video codec reaches the root API's callers as a typed refusal of this package naming the
// codec, still the engine's video.UnsupportedCodecError and video.ErrUnsupported underneath, from
// Decode, Inspect and AnalyzeCalibration alike.
func TestUnsupportedCodecConverted(t *testing.T) {
	testBackends[codecTestSpec] = codecBackend{}
	t.Cleanup(func() { delete(testBackends, codecTestSpec) })
	rec := filepath.Join(t.TempDir(), "a.webm")
	if err := os.WriteFile(rec, []byte("not read"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	_, decErr := Decode(ctx, DecodeOptions{Recordings: []string{rec}, OutputDir: filepath.Join(t.TempDir(), "out"), Backend: codecTestSpec})
	_, insErr := Inspect(ctx, InspectOptions{Path: rec, Backend: codecTestSpec})
	_, anaErr := AnalyzeCalibration(ctx, AnalyzeOptions{Recordings: []string{rec}, Backend: codecTestSpec})
	for what, err := range map[string]error{"Decode": decErr, "Inspect": insErr, "AnalyzeCalibration": anaErr} {
		var ve *video.UnsupportedCodecError
		if !errors.As(err, &ve) || ve.Codec != "vp9" || !errors.Is(err, video.ErrUnsupported) {
			t.Errorf("%s: %v, want the engine's UnsupportedCodecError underneath", what, err)
		}
		if got := fmt.Sprintf("%T", err); got != "*qrvt.UnsupportedCodecError" {
			t.Errorf("%s: %s %v, want a *qrvt.UnsupportedCodecError", what, got, err)
		}
		var qe *UnsupportedCodecError
		if !errors.As(err, &qe) || qe.Codec != "vp9" ||
			err.Error() != `qrvt: unsupported video codec "vp9": qrvt reads H.264 and HEVC recordings only` {
			t.Errorf("%s: %v, want the codec named", what, err)
		}
	}
	if got := quoteCodec(strings.Repeat("é", 20)); got != strconv.Quote(strings.Repeat("é", 16)) {
		t.Errorf("quoteCodec cut %q, want 16 characters of two bytes", got)
	}
}
