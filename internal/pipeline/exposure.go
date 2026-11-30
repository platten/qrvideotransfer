package pipeline

import (
	"github.com/platten/qrvideotransfer/internal/frame"
	"github.com/platten/qrvideotransfer/internal/video"
)

// The thresholds of calibrate's ExposureTooLong criterion (internal/calib, which imports this
// package): condition 1's ratio within its tolerance (CameraRateTolerance x MinCameraRatio) and the
// pass's share of code frames seen (PassFrames). TestExposureMatchesCalibrate checks they agree.
const (
	exposureCameraRatio = 0.99 * 2
	exposureFrames      = 0.90
)

// exposureText is the ExposureTooLong warning's text.
const exposureText = "No part of a capture shows a single code frame: the exposure is too long for the display rate. " +
	"Lower the display rate or brighten the screen."

// ExposureBlends is calibrate's ExposureTooLong criterion (DESIGN.md section 13), as decode and
// inspect judge it per recording: a camera at fps films display rate rate (condition 1, within
// 1%), fewer than 90% of the transfer's total code frames were seen, and more than half of the
// captures, unclean of them, show no single code frame. A capture that straddles a frame change is
// normal, so a recording whose frames were all seen never warns. A rate, display rate or total of
// 0 is unknown and never warns: the warning is advice, and without condition 1 a camera at the
// display rate, every capture of which spans two code frames, would be told its exposure is too
// long.
func ExposureBlends(fps float64, rate, seen, total int, captures, unclean int64) bool {
	if fps <= 0 || rate <= 0 || total <= 0 {
		return false
	}
	return fps >= exposureCameraRatio*float64(rate) && float64(seen) < exposureFrames*float64(total) && 2*unclean > captures
}

// exposureCount counts one recording's captures of the transfer for ExposureBlends.
type exposureCount struct {
	captures int64 // located captures of the transfer
	unclean  int64 // of those, captures with data cells none of which is credited to one frame
}

// see counts capture r, a located capture of the transfer.
func (e *exposureCount) see(r *captureResult) {
	e.captures++
	if r.cells > 0 && r.clean == 0 {
		e.unclean++
	}
}

// exposureWarn raises ExposureTooLong through warn when the recording probed as info, with n
// counted from its captures, meets ExposureBlends: the camera's rate is the probe's, the display
// rate the descriptor's (unknown while desc is nil), and seen and total the transfer's code frames
// seen so far, by any recording, and in all.
func exposureWarn(warn func(Stage, string, string), info *video.ClipInfo, desc *frame.Descriptor, seen, total int, n exposureCount) {
	if desc == nil || info.FPSDen <= 0 {
		return
	}
	if ExposureBlends(float64(info.FPSNum)/float64(info.FPSDen), int(desc.DisplayFPS), seen, total, n.captures, n.unclean) {
		warn(StageDemodulate, WarnExposureTooLong, exposureText)
	}
}
