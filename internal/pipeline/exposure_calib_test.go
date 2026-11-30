package pipeline_test

import (
	"testing"

	"github.com/platten/qrvideotransfer/internal/calib"
	"github.com/platten/qrvideotransfer/internal/pipeline"
)

// TestExposureMatchesCalibrate: decode's ExposureTooLong criterion is calibrate's (DESIGN.md
// section 13): condition 1 within its tolerance (calib.FastEnough), fewer than calib.PassFrames of
// the code frames seen, and more than half the captures unclean, at and around every edge.
func TestExposureMatchesCalibrate(t *testing.T) {
	for _, rate := range []int{12, 15, 24, 30, 60} {
		for _, fps := range []float64{float64(rate), 1.97 * float64(rate), 1.98 * float64(rate), 1.981 * float64(rate),
			2 * float64(rate), 2.5 * float64(rate), 59.94, 59.96, 29.97, 120} {
			for _, seen := range []int{0, 89, 90, 91, 100} {
				for _, unclean := range []int64{0, 50, 51, 100} {
					want := calib.FastEnough(fps, rate) && float64(seen) < calib.PassFrames*100 && 2*unclean > 100
					if got := pipeline.ExposureBlends(fps, rate, seen, 100, 100, unclean); got != want {
						t.Errorf("%v fps against %d, %d of 100 seen, %d of 100 unclean: %v, calibrate %v", fps, rate, seen, unclean,
							got, want)
					}
				}
			}
		}
	}
}
