package pipeline

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/platten/qrvideotransfer/internal/frame"
	"github.com/platten/qrvideotransfer/internal/payload"
	"github.com/platten/qrvideotransfer/internal/video"
	"github.com/platten/qrvideotransfer/internal/vision"
)

// TestMaxDecodeGridCells: the decode's grid-cell limit is vision's, 2,073,600, and it is the grid
// of the largest frame an encode can write, so that the two cannot drift apart: the encoder accepts
// the video frame cap, 7680 x 4320 in either orientation, at its smallest cell of 4 pixels, which
// gives exactly the limit; it refuses any smaller cell, and the video encoder refuses a larger
// frame.
func TestMaxDecodeGridCells(t *testing.T) {
	if got, want := MaxDecodeGridCells, vision.MaxGridCells; got != want || got != 2_073_600 {
		t.Fatalf("MaxDecodeGridCells %d, vision.MaxGridCells %d, want both 2,073,600", got, want)
	}
	dir := t.TempDir()
	for _, sz := range [][2]int{{video.MaxCaptureLongSide, video.MaxCaptureShortSide}, {video.MaxCaptureShortSide, video.MaxCaptureLongSide}} {
		c := EncodeConfig{Inputs: []string{"unused"}, Output: filepath.Join(dir, "out"), Backend: video.NewRaw(), Width: sz[0],
			Height: sz[1], Cell: 4, FPS: 12, Modulation: 1, Inner: 2, Parity: 20}
		if err := c.check(); err != nil {
			t.Fatalf("%d x %d at 4-pixel cells: %v", sz[0], sz[1], err)
		}
		if n := (c.Width / c.Cell) * (c.Height / c.Cell); n != MaxDecodeGridCells {
			t.Errorf("%d x %d at 4-pixel cells: %d grid cells, want the limit", sz[0], sz[1], n)
		}
		for cell := 1; cell < 4; cell++ {
			c.Cell = cell
			if c.check() == nil {
				t.Errorf("a %d-pixel cell accepted: a finer grid than the limit could be encoded", cell)
			}
		}
		e, err := video.NewRaw().NewEncoder(context.Background(), filepath.Join(dir, "big.raw"),
			video.EncodeConfig{Width: sz[0] + 2, Height: sz[1], FPS: 12})
		if err == nil {
			_ = e.Close()
			t.Errorf("a %d x %d frame accepted by the video encoder", sz[0]+2, sz[1])
		}
	}
}

// overLimit returns a capture whose finders were found and whose quad was refused for claiming a
// gx x gy grid, frame index idx.
func overLimit(key params, gx, gy uint16, idx uint32) captureResult {
	h := key.header()
	h.GridX, h.GridY, h.FrameIndex = gx, gy, idx
	return captureResult{finders: true, gridLimit: &h}
}

// TestGridLimitDiagnostics: captures refused for a grid over the limit are counted as a header
// refusal is, by the same agreement rule, with the claims of every grid counted as one kind: at
// least agreeCaptures, half of those whose finders were found, naming at least two frame indices,
// and no header read. The agreed refusal is the ShortError's GridLimit, never its Reject.
func TestGridLimitDiagnostics(t *testing.T) {
	key, _ := fixture(t)
	a, b, c := overLimit(key, 2047, 1393, 0), overLimit(key, 1921, 1080, 1), overLimit(key, 2047, 1393, 2)
	crc := captureResult{finders: true, reject: frame.HeaderError{Reason: frame.HeaderCRC}}
	for _, tc := range []struct {
		name   string
		rs     []captureResult
		agreed bool
	}{
		{"three agree", []captureResult{a, b, c, crc}, true},
		{"two agree", []captureResult{a, b, crc, crc}, false},
		{"one frame index", []captureResult{a, a, a}, false},
		{"under half", []captureResult{a, b, c, crc, crc, crc, crc}, false},
		{"a header was read", []captureResult{a, b, c, {finders: true, key: key}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := diagRun(t, tc.rs)
			if got.Reject != nil {
				t.Errorf("Reject %+v, want none", got.Reject)
			}
			if (got.GridLimit != nil) != tc.agreed || tc.agreed && *got.GridLimit != *a.gridLimit {
				t.Errorf("GridLimit %+v, want agreed %v (the first refused header)", got.GridLimit, tc.agreed)
			}
			if got.Located != int64(len(tc.rs)) {
				t.Errorf("Located %d, want every capture", got.Located)
			}
		})
	}
}

// TestDecodeGridLimit: a recording of a transfer whose every header copy claims a grid over the
// limit (2047 x 1393 and 1921 x 1080 in turn) is never located or locked onto, ends short with the
// refusal agreed (ShortError.GridLimit), and Inspect ends the same; Scan reports each capture's
// refusal. A recording of the same transfer with such captures before it and among its own decodes
// byte-identically, locked onto the true grid.
func TestDecodeGridLimit(t *testing.T) {
	forged, plain, l, want := forgedFrames(t, []int{0, 1, 2, 3}, [2]uint16{2047, 1393}, [2]uint16{1921, 1080})
	if len(forged) < 3 {
		t.Fatalf("%d frames, want at least 3", len(forged))
	}
	unpack := func() payload.UnpackOptions {
		return payload.UnpackOptions{OutputDir: filepath.Join(t.TempDir(), "out")}
	}
	rec := writeRaw(t, forged, 12)
	d, err := decodeWith(t, DecodeConfig{Recordings: []string{rec}, Backend: video.NewRaw(), TempDir: t.TempDir(),
		Unpack: unpack()})
	var short *ShortError
	if !errors.As(err, &short) || short.GridLimit == nil || short.Reject != nil || short.HeadersRead != 0 {
		t.Fatalf("decode: %v (%+v), want a ShortError with the grid limit agreed", err, short)
	}
	if g := short.GridLimit; g.GridX != 2047 || g.GridY != 1393 || short.Located != int64(len(forged)) || d.key != nil {
		t.Errorf("GridLimit %+v, located %d of %d, locked onto %v", g, short.Located, len(forged), d.key)
	}
	if _, err := Inspect(context.Background(), InspectConfig{Path: rec, Backend: video.NewRaw()}); !errors.As(err, &short) ||
		short.GridLimit == nil || short.Reject != nil {
		t.Errorf("inspect: %v, want a ShortError with the grid limit agreed", err)
	}
	n := 0
	var agree GridLimitAgreement // as calibrate read applies the rule to Scan's captures
	if _, err := Scan(context.Background(), ScanConfig{Recordings: []string{rec}, Backend: video.NewRaw()}, func(c *Capture) (bool, error) {
		if c.GridLimit == nil || c.Located || len(c.Headers) != 0 || !c.Finders {
			t.Errorf("scan, capture %d: GridLimit %v, located %v, headers %v", c.Index, c.GridLimit, c.Located, c.Headers)
		}
		agree.Note(c)
		n++
		return false, nil
	}); err != nil || n != len(forged) {
		t.Errorf("scan: %v, %d captures", err, n)
	}
	if h := agree.Agreed(); h == nil || h.GridX != 2047 || h.GridY != 1393 {
		t.Errorf("scan: the refusal agreed %+v, want the first header", h)
	}
	// A capture with a header read stops any agreement (no header may have been read).
	agree.Note(&Capture{Finders: true, Headers: []frame.Header{{Version: frame.Version, Session: 1, TotalFrames: 4, GridX: 212,
		GridY: 120, Modulation: 2, InnerCode: 2}}})
	if h := agree.Agreed(); h != nil {
		t.Errorf("scan, a header read: the refusal agreed %+v, want none", h)
	}

	mixed := append([]*video.Frame{forged[0], forged[1], forged[2]}, plain[:2]...)
	mixed = append(append(mixed, forged[1]), plain[2:]...)
	d, err = decodeWith(t, DecodeConfig{Recordings: []string{writeRaw(t, mixed, 12)}, Backend: video.NewRaw(), TempDir: t.TempDir(),
		Unpack: unpack()})
	if err != nil {
		t.Fatalf("mixed: %v", err)
	}
	checkOutput(t, d.c.Unpack.OutputDir, want)
	if d.key == nil || int(d.key.gridX) != l.GridX() || int(d.key.gridY) != l.GridY() {
		t.Errorf("mixed: locked onto %+v, want the %d x %d grid", d.key, l.GridX(), l.GridY())
	}
}
