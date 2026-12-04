package qrvt

import (
	"errors"
	"testing"

	"github.com/platten/qrvideotransfer/internal/calib"
	"github.com/platten/qrvideotransfer/internal/frame"
	"github.com/platten/qrvideotransfer/internal/pipeline"
)

// TestGridLimitError: a decode or an inspect that ends short with the captures agreeing that the
// header claims a grid over the decode's limit (pipeline.ShortError.GridLimit), and a calibrate
// read that finds no header with that refusal agreed (calib.Error.GridLimit), return a LimitError
// "grid cells" naming the grid cells claimed and the limit, with no flag: the existing type,
// meaning and fields, a new Limit value.
func TestGridLimitError(t *testing.T) {
	h := frame.Header{Version: frame.Version, Session: 7, FrameIndex: 1, TotalFrames: 8, GridX: 2047, GridY: 1393, Modulation: 2, InnerCode: 2}
	want := LimitError{Limit: "grid cells", Value: 2047 * 1393, Max: 2_073_600}
	if pipeline.MaxDecodeGridCells != want.Max {
		t.Fatalf("pipeline.MaxDecodeGridCells %d", pipeline.MaxDecodeGridCells)
	}
	for _, c := range []struct {
		name string
		err  error
	}{
		{"decode", convertError(&pipeline.ShortError{Captures: 3, Located: 3, GridLimit: &h})},
		{"calibrate read", convertCalibration(&calib.Error{Reason: calib.NoHeader, Captures: 3, Located: 3, GridLimit: &h}, nil)},
	} {
		var l *LimitError
		if !errors.As(c.err, &l) || *l != want {
			t.Errorf("%s: %v, want %+v", c.name, c.err, want)
		}
	}
	// Without the refusal agreed, calibrate read's error is unchanged.
	var ce *CalibrationError
	if err := convertCalibration(&calib.Error{Reason: calib.NoHeader, Captures: 3, Located: 3}, nil); !errors.As(err, &ce) ||
		ce.Reason != CalibrationNoHeader {
		t.Errorf("no refusal agreed: %v", err)
	}
}
