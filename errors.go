package qrvt

import (
	"errors"
	"fmt"
	"strings"

	"github.com/platten/qrvideotransfer/internal/video"
)

// Sentinel errors. Test with errors.Is.
var (
	// ErrNotImplemented: the options ask for a feature not in version 1, such as Profile.Modulation
	// Gray8 or a non-empty DecodeOptions.StateDir; the command line offers neither (M8).
	ErrNotImplemented = errors.New("qrvt: not implemented yet")
	// ErrNoCalibrationPlan: no step of the calibration video fits the monitor resolution given
	// (DESIGN.md section 13: no cell of 4, 8, 12 or 16 pixels divides it into a grid of at least
	// 120 x 90).
	ErrNoCalibrationPlan = errors.New("qrvt: no calibration video fits that resolution")
	ErrWrongPassphrase   = errors.New("qrvt: wrong passphrase")
	ErrBadSignature      = errors.New("qrvt: signature does not verify")
	ErrMissingSignature  = errors.New("qrvt: transfer is not signed by a trusted key")
	// ErrReportPath: DecodeOptions.Report names a path inside the output folder, or an existing
	// file or folder that Overwrite does not allow to be replaced (DESIGN.md section 14). Added in
	// M7.
	ErrReportPath = errors.New("qrvt: report path refused")
)

// Shortfall says how many shards a block lacks.
type Shortfall struct {
	Block      int
	Have, Need int
}

// NotEnoughDataError reports that some blocks cannot be reconstructed yet. Blocks is empty when no
// stream descriptor was read. The other fields say what the recordings showed, for the failure
// guidance of DESIGN.md section 13; they are zero when the error did not come from a decode.
type NotEnoughDataError struct {
	Blocks      []Shortfall // only the blocks that are short
	Captures    int64       // captures read
	Located     int64       // captures in which the code's finders were found (a header was tried, whether or not it was read)
	HeadersRead int64       // captures whose frame header was read, of any transfer
	Other       int64       // of those, captures of a transfer other than the one decoded (or, when none was decoded, the one read most often), which were ignored
	// Disagreed counts the captures not used because the copies of their frame header, on the grid
	// the detector confirmed, named different transfers (session, modulation, inner code or frame
	// count): a damaged or altered recording. They are not in HeadersRead. Added in M7; zero for
	// every capture whose copies agree, so it changes nothing for an ordinary recording.
	Disagreed   int64
	FramesSeen  int  // code frames of the decoded transfer seen
	FramesTotal int  // its code frames; 0 when no header was read
	Descriptor  bool // the stream descriptor was read
	// Calibration is set when the frame headers read are a calibration video's (qrvt calibrate
	// make, DESIGN.md section 13), all of one video size, and no stream descriptor was read: the
	// recordings are to be measured with AnalyzeCalibration, not decoded.
	Calibration bool
	// Reject names the header refusal the captures agree on, when no header was read: at least 3
	// captures, half of those whose finders were found, gave the same reason with the same value,
	// in headers naming at least two frame indices, such as "header reserved bits are not zero".
	// An unsupported version or registry id is an UnsupportedVersionError instead.
	Reject     string
	LockedRate bool // the clean fraction did not change from pass to pass: the camera is locked to the display rate
}

// Error implements the error interface.
func (e *NotEnoughDataError) Error() string {
	missing := 0
	for _, s := range e.Blocks {
		missing += s.Need - s.Have
	}
	return fmt.Sprintf("qrvt: not enough data: %d blocks short by %d shards in total", len(e.Blocks), missing)
}

// UnsafeArchiveError reports an archive entry that breaks a path rule; nothing was written.
type UnsafeArchiveError struct {
	Path   string
	Reason string
}

// Error implements the error interface.
func (e *UnsafeArchiveError) Error() string {
	return fmt.Sprintf("qrvt: unsafe archive entry %q: %s", e.Path, e.Reason)
}

// LimitError reports that a value exceeds a configured or built-in limit.
//
// A limit of the video engine (SECURITY.md section 5: MaxDecodedPixelsPerInputByte,
// MaxCaptureLongSide, MaxCaptureShortSide, MaxProbeReads, EngineProbeTime, EngineStallTimeout,
// EngineLoadLimit, FastPathCopySize, FastPathPictureTime) is a LimitError too, since M7: Limit is
// the limit's name, Value and Max are rounded up and down to whole numbers (seconds for a time),
// Flag is empty, as no flag raises them, and the error wraps the engine's own, whose message, with
// its advice, it keeps.
//
// LimitError gained an unexported field in M7, so it must be built with keyed fields
// (LimitError{Limit: ..., Value: ..., Max: ...}); a positional literal no longer compiles.
type LimitError struct {
	Limit      string
	Value, Max int64
	Flag       string // the command-line flag that raises the limit, such as "--max-size"; "" when none can, including a limit already at its ceiling

	cause error // the engine's error, for a limit of the video engine; nil otherwise
}

// Error implements the error interface.
func (e *LimitError) Error() string {
	if e.cause != nil {
		return "qrvt: " + strings.TrimPrefix(e.cause.Error(), "video: ")
	}
	return fmt.Sprintf("qrvt: %s %d exceeds the limit %d", e.Limit, e.Value, e.Max)
}

// Unwrap returns the engine's error for a limit of the video engine, and nil otherwise.
func (e *LimitError) Unwrap() error { return e.cause }

// UnsupportedVersionError reports an unknown version or registry id met in a video or stream.
type UnsupportedVersionError struct {
	What  string // for example "format version" or "modulation"
	Value int
}

// Error implements the error interface.
func (e *UnsupportedVersionError) Error() string {
	return fmt.Sprintf("qrvt: unsupported %s %d", e.What, e.Value)
}

// UnsupportedCodecError reports a recording whose video stream is in a codec qrvt does not read:
// anything but H.264 and HEVC. It is refused from the probe, before any decoding starts, as an
// unsupported version is (the command line's exit 5). Codec is the name the probe reported, as it
// came from the file; Error quotes it, cut to 32 bytes. The error wraps the video engine's own,
// which is video.ErrUnsupported. Added in M7 (security review, R1 S3); build it with keyed fields.
type UnsupportedCodecError struct {
	Codec string

	cause error // the engine's error
}

// Error implements the error interface.
func (e *UnsupportedCodecError) Error() string {
	return fmt.Sprintf("qrvt: unsupported video codec %s: qrvt reads H.264 and HEVC recordings only", quoteCodec(e.Codec))
}

// Unwrap returns the video engine's error.
func (e *UnsupportedCodecError) Unwrap() error { return e.cause }

// quoteCodec quotes a codec name taken from a recording for a message: Go-quoted, so control
// characters are escaped, and cut to 32 bytes on a character boundary (video.QuoteCodec, which the
// command line's guidance uses too).
func quoteCodec(codec string) string { return video.QuoteCodec(codec) }

// CalibrationReason says why [AnalyzeCalibration] found no calibration video it could measure.
type CalibrationReason uint8

// The reasons, in the order AnalyzeCalibration checks them.
const (
	// CalibrationNoCode: no capture showed a code's finders.
	CalibrationNoCode CalibrationReason = iota + 1
	// CalibrationNoHeader: finders, but no frame header was read.
	CalibrationNoHeader
	// CalibrationTransfer: frame headers were read, but none is a calibration frame's: the
	// recordings show a transfer.
	CalibrationTransfer
	// CalibrationMixedSizes: the frame headers recover to more than one video size, which no
	// calibration video does.
	CalibrationMixedSizes
	// CalibrationNothingPassed: the headers are the calibration video's, but no step passed: a poor
	// recording, or a transfer that happens to match the calibration's header pattern.
	CalibrationNothingPassed
)

// CalibrationError is returned by [AnalyzeCalibration] when it can recommend nothing.
type CalibrationError struct {
	Reason      CalibrationReason
	Captures    int64 // captures read
	Located     int64 // captures in which the code's finders were found
	HeadersRead int64 // captures whose frame header was read
	Calibration int64 // of those, captures whose header is a calibration frame's
	Sizes       int   // the video sizes the calibration headers recover to
	// Warnings are the analysis's warnings, which may explain why nothing passed (clipping, a
	// scaled video); set with CalibrationNothingPassed, when the recordings were analysed.
	Warnings []Warning
}

func (e *CalibrationError) Error() string {
	switch e.Reason {
	case CalibrationNoCode:
		return fmt.Sprintf("qrvt: no calibration video found: no code in any of the %d captures", e.Captures)
	case CalibrationNoHeader:
		return fmt.Sprintf("qrvt: no calibration video found: the code was found in %d of %d captures, but no frame header was read",
			e.Located, e.Captures)
	case CalibrationTransfer:
		return fmt.Sprintf("qrvt: no calibration video found: the %d captures with a frame header show a transfer", e.HeadersRead)
	case CalibrationMixedSizes:
		return fmt.Sprintf("qrvt: not a calibration video: its frame headers recover to %d video sizes", e.Sizes)
	}
	return fmt.Sprintf("qrvt: no step of the calibration video passed in its %d captures", e.Calibration)
}
