//go:build unsandboxedhevc

package video

import (
	"errors"
	"testing"

	"github.com/gen2brain/h265/hevc"
)

// TestFastPathFrameWork (M7 security review, M3): the fast path's check while decoding counts each
// picture as its pixels plus FrameWorkPixels, as the engine's does: 4 x 2 pictures from a 1,000-byte
// file are refused at the first picture past 10,000 x 1,000 / (8 + FrameWorkPixels), not after 1.25
// million.
func TestFastPathFrameWork(t *testing.T) {
	const size = 1000
	allowed := int(MaxDecodedPixelsPerInputByte * size / frameWork(4, 2))
	d := &fastDecoder{p: probeInfo{ClipInfo: ClipInfo{Codec: "hevc", Width: 4, Height: 2, BitDepth: 8, FPSNum: 10, FPSDen: 1},
		Size: size}, pts: make([]int64, allowed+2), tbN: 1, tbD: 10, last: -1}
	for i := range d.pts {
		d.pts[i] = int64(i)
	}
	var f Frame
	for i := range allowed + 1 {
		pic := &hevc.Picture{CropW: 4, CropH: 2, BitDepth: 8, ChromaFormat: 1, Tag: uint64(i), //nolint:gosec // small
			Y: make([]uint8, 8), StrideY: 4, Cb: make([]uint8, 2), Cr: make([]uint8, 2), StrideC: 2}
		_, err := d.emit(&f, pic)
		var le *LimitError
		switch {
		case i < allowed && err != nil:
			t.Fatalf("picture %d of %d allowed: %v", i+1, allowed, err)
		case i == allowed && (!errors.As(err, &le) || le.Limit != "MaxDecodedPixelsPerInputByte"):
			t.Fatalf("picture %d, one past the %d allowed: %v, want the MaxDecodedPixelsPerInputByte refusal", i+1, allowed, err)
		}
	}
}
