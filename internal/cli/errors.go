package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	qrvt "github.com/platten/qrvideotransfer"
	"github.com/platten/qrvideotransfer/internal/frame"
	"github.com/platten/qrvideotransfer/internal/video"
)

// Exit codes, returned by [ExitCode].
const (
	exitFailure     = 1   // any other failure
	exitUsage       = 2   // a bad command line
	exitShort       = 3   // not enough data yet: record more and try again
	exitAuth        = 4   // wrong or missing passphrase, or a bad or missing signature
	exitRefused     = 5   // unsafe archive, a limit exceeded, or an unsupported version
	exitInterrupted = 130 // stopped by the user
)

// usageError is a bad command line.
type usageError struct{ err error }

func (e *usageError) Error() string { return e.err.Error() }
func (e *usageError) Unwrap() error { return e.err }

// usagef returns a usage error with a formatted message.
func usagef(format string, a ...any) error { return &usageError{fmt.Errorf(format, a...)} }

// errNoPassphrase is the error of a decode's Passphrase callback when the transfer is encrypted, no
// --passphrase-file was given and there is no terminal to ask on. It exits 4, the passphrase and
// signature class, since M8 (designer's ruling; exit 1 before), and its guidance names
// --passphrase-file.
var errNoPassphrase = errors.New("the transfer is encrypted and no passphrase was given")

// guidedError is an error with advice on what to do about it.
type guidedError struct {
	err      error
	guidance string
}

func (e *guidedError) Error() string { return e.err.Error() + "\n" + e.guidance }
func (e *guidedError) Unwrap() error { return e.err }

// ExitCode maps an error returned by [Execute] to the process exit code: 0 for none, 2 for a bad
// command line, 3 when a decode lacks data (record more and try again), 4 for a wrong or missing
// passphrase or a bad or missing signature, 5 when the input was refused (unsafe archive, a limit, including
// a limit of the video engine, an unsupported version, a video codec qrvt does not read), 130 when
// stopped by the user and 1 otherwise.
func ExitCode(err error) int {
	var (
		usage  *usageError
		short  *qrvt.NotEnoughDataError
		unsafe *qrvt.UnsafeArchiveError
		limit  *qrvt.LimitError
		ver    *qrvt.UnsupportedVersionError
		cal    *qrvt.CalibrationError
		engine *video.LimitError
		codec  *video.UnsupportedCodecError
		qcodec *qrvt.UnsupportedCodecError
	)
	switch {
	case err == nil:
		return 0
	case errors.As(err, &usage), errors.Is(err, qrvt.ErrReportPath): // the report path, checked again when written
		return exitUsage
	case errors.Is(err, context.Canceled):
		return exitInterrupted
	case errors.As(err, &short):
		return exitShort
	case errors.As(err, &cal):
		if cal.Reason == qrvt.CalibrationTransfer || cal.Reason == qrvt.CalibrationMixedSizes {
			return exitFailure // not a calibration video: filming more does not help
		}
		return exitShort
	case errors.Is(err, qrvt.ErrWrongPassphrase), errors.Is(err, errNoPassphrase), errors.Is(err, qrvt.ErrBadSignature),
		errors.Is(err, qrvt.ErrMissingSignature):
		return exitAuth
	case errors.As(err, &unsafe), errors.As(err, &limit), errors.As(err, &ver), errors.As(err, &engine), errors.As(err, &codec),
		errors.As(err, &qcodec):
		return exitRefused
	}
	return exitFailure
}

// engineTimeLimits are the limits of the video engine on time, which a busy computer can reach as
// well as a hostile input.
var engineTimeLimits = map[string]bool{"EngineStallTimeout": true, "EngineProbeTime": true, "EngineLoadLimit": true}

// limitGuidance is the guidance of a limit named name that flag raises ("" when none does).
func limitGuidance(name, flag string) string {
	switch {
	case flag != "":
		return "If you expect a transfer this large, raise the limit with " + flag + "."
	case engineTimeLimits[name]:
		return "No flag raises it: the input is unusual, damaged or hostile, or the computer was too busy to run the video engine."
	}
	return "No flag raises it: the input is unusual, damaged or hostile."
}

// guide adds failure guidance (DESIGN.md section 13) to the typed errors of the root package, as
// for qrvt decode. last is the latest decoding statistics and o the decode options, both possibly
// nil.
func guide(err error, last *qrvt.Stats, o *qrvt.DecodeOptions) error {
	return guideFor("decode", err, last, o)
}

// guideFor is guide for the command named: a shortfall of qrvt inspect gets inspect's actions
// (shortGuidance).
func guideFor(command string, err error, last *qrvt.Stats, o *qrvt.DecodeOptions) error {
	if err == nil {
		return nil
	}
	var (
		short  *qrvt.NotEnoughDataError
		unsafe *qrvt.UnsafeArchiveError
		limit  *qrvt.LimitError
		ver    *qrvt.UnsupportedVersionError
		cal    *qrvt.CalibrationError
		engine *video.LimitError
		qcodec *qrvt.UnsupportedCodecError
		codec  *video.UnsupportedCodecError // one that did not pass through the root's conversion
		g      string
	)
	switch {
	case errors.As(err, &short):
		g = shortGuidance(short, last, o, command == "inspect")
	case errors.As(err, &cal):
		g = calibrationGuidance(cal)
		for _, w := range cal.Warnings {
			g += " " + w.Text
		}
	case errors.Is(err, qrvt.ErrWrongPassphrase):
		g = "Check the passphrase (and the --passphrase-file, if you used one) and try again."
	case errors.Is(err, errNoPassphrase):
		// The error line is the sentinel's own, without the unpacker's "payload: reading the
		// passphrase: " before it.
		return &guidedError{errNoPassphrase, "Give the passphrase with --passphrase-file, or run qrvt in a terminal to be asked."}
	case errors.Is(err, qrvt.ErrBadSignature):
		g = "The video was altered or damaged after it was signed. Nothing was decrypted or unpacked."
	case errors.Is(err, qrvt.ErrMissingSignature):
		g = "The transfer is not signed by any key given with --verify-key. Nothing was decrypted or unpacked. " +
			"Check that you have the sender's current public key."
	case errors.As(err, &unsafe):
		g = "Nothing was written. The archive tries to do something unsafe; do not trust its sender."
	case errors.As(err, &limit) && limit.Limit == "grid cells":
		g = fmt.Sprintf("The recording shows a code whose frame header claims a grid of %d cells, more than any qrvt encode "+
			"writes (%d): the recording is damaged or hostile. Nothing was written. No flag raises this limit.", limit.Value, limit.Max)
	case errors.As(err, &limit) && limit.Limit == "free disk space":
		g = fmt.Sprintf("The decode needs %s of free disk space where it writes, beyond the 1 GiB it leaves free, and %s is "+
			"available. Nothing was written. Free some space, or choose an output folder on a disk with more room.",
			sizeText(limit.Value), sizeText(limit.Max))
	case errors.As(err, &limit):
		g = limitGuidance(limit.Limit, limit.Flag)
	case errors.As(err, &engine): // an engine limit that did not pass through the root's conversion
		g = limitGuidance(engine.Limit, "")
	case errors.Is(err, frame.ErrDescriptor):
		// Codeword 0 decoded, but the stream descriptor it holds was refused (FORMAT.md section 10):
		// its CRC, or a field against the frame header. The error and exit 1 stay (designer's ruling,
		// M5); this says what it means and what to check.
		g = "The stream descriptor was read but is not one qrvt can read: the video was made by another program or a newer " +
			"qrvt, or was altered. Nothing was written. Check that the video playing is one qrvt encode wrote, and update " +
			"qrvt if a newer one made it."
	case errors.As(err, &qcodec):
		g = codecGuidance(qcodec.Codec)
	case errors.As(err, &codec):
		g = codecGuidance(codec.Codec)
	case errors.As(err, &ver):
		g = fmt.Sprintf("The video uses %s %d, which this qrvt cannot read: it was made by a newer qrvt or another program. "+
			"Update qrvt, or use the program that made the video.", ver.What, ver.Value)
	case errors.Is(err, video.ErrEngine) && strings.Contains(err.Error(), "not on whitelist"):
		// A native ffmpeg (--ffmpeg system or a path) without the built-in decoders that
		// -codec_whitelist names (SECURITY.md T1; designer's ruling Q3, M8). The embedded engine has
		// them, so only a native one fails so.
		g = "qrvt lets ffmpeg decode a recording only with its built-in h264 and hevc decoders, and the ffmpeg chosen with " +
			"--ffmpeg refused them. Use the embedded engine (leave out --ffmpeg), or an ffmpeg that has the built-in h264 and " +
			"hevc decoders."
	case errors.Is(err, qrvt.ErrNotImplemented):
		g = "This part of qrvt is not implemented yet in this build."
	case errors.Is(err, context.Canceled):
		g = "Stopped."
	default:
		return err
	}
	return &guidedError{err, g}
}

// codecGuidance is the guidance for a recording refused for its video codec (designer's ruling
// (b), M7): the codec found, quoted and cut to 32 bytes, as it comes from the file; that qrvt reads
// H.264 and HEVC only; and to record with a camera setting that gives one of them.
func codecGuidance(codec string) string {
	return fmt.Sprintf("The recording's video is in the codec %s; qrvt reads H.264 and HEVC recordings only. Nothing was written. "+
		"Change the camera's recording format to one that gives H.264 or HEVC video, and record again.", video.QuoteCodec(codec))
}

// sizeText writes a byte count for a person: the bytes, and in KiB, MiB or GiB from 1 KiB.
func sizeText(n int64) string {
	units := []string{"KiB", "MiB", "GiB"}
	v, u := float64(n), ""
	for _, next := range units {
		if v < 1024 {
			break
		}
		v, u = v/1024, next
	}
	if u == "" {
		return fmt.Sprintf("%d bytes", n)
	}
	return fmt.Sprintf("%d bytes (%.1f %s)", n, v, u)
}

// otherMin is the fewest captures of another transfer that make a shortfall's class "another
// transfer", as the decoder's agreement on a refusal needs 3 captures.
const otherMin = 3

// disagreedMajority reports whether the captures whose frame-header copies disagreed on the
// transfer are a majority of those read: the recording, not the filming, is then at fault.
func disagreedMajority(e *qrvt.NotEnoughDataError) bool {
	return e.Disagreed > 0 && 2*e.Disagreed > e.Captures
}

// shortGuidance says what a decode lacks, with its numbers, in one sentence, and what to do in
// another (DESIGN.md section 13), by failure class: no code found, finders but no header read,
// another transfer (when no blocks are known; beside a blocks shortfall it is a clause of the
// shortfall's sentence), headers but no stream descriptor, and blocks short, for example "2.1%
// short: 21 shards missing in 1 of 1 blocks (96 of 96 code frames seen). Record one more loop and
// pass both files to qrvt decode." When the camera is locked to the display rate, the last two
// ask for a faster camera instead. An error without diagnostics (no captures counted) gets the
// blocks it names, if any, and the generic action. For inspect (DESIGN.md section 13, "inspect"),
// which reads one recording and stops at the stream descriptor, the actions name qrvt inspect
// and a longer recording instead of qrvt decode.
func shortGuidance(e *qrvt.NotEnoughDataError, last *qrvt.Stats, o *qrvt.DecodeOptions, inspect bool) string {
	more, again := "Record one more loop and pass all the recordings to qrvt decode.", "qrvt decode"
	switch {
	case inspect:
		more, again = "Record at least one whole loop in one recording and run qrvt inspect on it.", "qrvt inspect"
	case o != nil && len(o.Recordings) == 1:
		more = "Record one more loop and pass both files to qrvt decode."
	}
	frames := ""
	if e.FramesTotal > 0 {
		frames = fmt.Sprintf(" (%d of %d code frames seen)", e.FramesSeen, e.FramesTotal)
	}
	var missing string
	switch {
	case disagreedMajority(e):
		// The video, not the filming, is at fault: no advice on framing, focus or glare.
		return fmt.Sprintf("The copies of the frame header disagree in %d of %d captures: the recording is damaged or altered. "+
			"Nothing was written. Filming again will not help if the video itself is at fault; check that the video playing "+
			"is one qrvt encode wrote.", e.Disagreed, e.Captures)
	case e.Calibration:
		return fmt.Sprintf("The frame headers read in %d of %d captures are those of the calibration video (qrvt calibrate make), "+
			"not of a transfer. Measure it with qrvt calibrate read.", e.HeadersRead, e.Captures)
	case e.Captures > 0 && e.Located == 0:
		return fmt.Sprintf("No code was found in any of the %d captures. "+
			"Film the whole code, in focus and filling most of the picture, and run %s again.", e.Captures, again)
	case e.Captures > 0 && e.HeadersRead == 0:
		why := ""
		if e.Reject != "" {
			why = " (" + e.Reject + ")"
		}
		return fmt.Sprintf("The code's corners were found in %d of %d captures, but no frame header could be read%s. "+
			"Film closer and steadier, with the screen sharp and evenly lit, and check that the video was made by qrvt.",
			e.Located, e.Captures, why)
	case e.Other >= otherMin && len(e.Blocks) == 0 && inspect:
		return fmt.Sprintf("%d of the %d captures with a frame header showed another transfer, which was ignored: "+
			"inspect follows the first transfer it reads. Film one transfer at a time.", e.Other, e.HeadersRead)
	case e.Other >= otherMin && len(e.Blocks) == 0:
		return fmt.Sprintf("%d of the %d captures with a frame header showed another transfer, which was ignored: "+
			"a decode follows the first transfer it reads. Decode each transfer's recordings separately.", e.Other, e.HeadersRead)
	case len(e.Blocks) > 0:
		shards, need := 0, 0
		for _, s := range e.Blocks {
			shards += max(s.Need-s.Have, 0)
			need = max(need, s.Need)
		}
		total := len(e.Blocks)
		if last != nil && last.BlocksTotal > total {
			total = last.BlocksTotal
		}
		pct := float64(shards) * 100 / float64(max(need*total, 1))
		missing = fmt.Sprintf("%.1f%% short: %d shards missing in %d of %d blocks%s", pct, shards, len(e.Blocks), total, frames)
		if e.Other >= otherMin {
			missing += fmt.Sprintf(", and %d of the %d captures with a frame header showed another transfer, which was ignored",
				e.Other, e.HeadersRead)
		}
	case e.Captures > 0:
		missing = fmt.Sprintf("Frame headers were read in %d of %d captures%s, but not the stream descriptor", e.HeadersRead,
			e.Captures, frames)
	default:
		return more
	}
	if e.LockedRate {
		clean := ""
		if last != nil && last.CleanFraction > 0 {
			clean = fmt.Sprintf(", %.0f%% of each capture clean on average", 100*last.CleanFraction)
		}
		return missing + ", and every pass repeated the same frame mixing" + clean +
			": the camera is locked to the display rate. Film again with a camera at least twice the display rate, " +
			"such as 60 fps for a 30 fps video: more passes at this rate repeat the same mixing."
	}
	return missing + ". " + more
}

// calibrationGuidance says what to do when qrvt calibrate read found nothing to measure, by
// reason (DESIGN.md section 13). When the headers are the calibration video's but no step passed,
// the recording may be poor or the input a transfer matching the calibration's header pattern, so
// the guidance names both.
func calibrationGuidance(e *qrvt.CalibrationError) string {
	switch e.Reason {
	case qrvt.CalibrationNoCode:
		return "Play the calibration video full screen and film the whole screen, in focus and filling most of the picture, " +
			"then run qrvt calibrate read again."
	case qrvt.CalibrationNoHeader:
		return "Film closer and steadier, with the screen sharp and evenly lit, and check that the video playing is the one " +
			"qrvt calibrate make wrote."
	case qrvt.CalibrationTransfer, qrvt.CalibrationMixedSizes:
		return "The recordings show a qrvt transfer, not the calibration video: decode them with qrvt decode, " +
			"or film the video qrvt calibrate make wrote."
	}
	return "Film the calibration video again, closer and steadier, for its whole length. If the recording is of a qrvt " +
		"transfer rather than the calibration video, decode it with qrvt decode instead."
}
