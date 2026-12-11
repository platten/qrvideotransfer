// Package qrvt is the public API of qrvt, which turns files into a looping video of on-screen codes
// and turns a camera recording of that video back into the files.
//
// The package is named qrvt although the module path ends in qrvideotransfer. It does no terminal
// I/O and never exits the process: progress is reported through typed [Event] values delivered to a
// callback, and cancellation is by context. See docs/DESIGN.md section 14.
package qrvt

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/platten/qrvideotransfer/internal/payload"
	"github.com/platten/qrvideotransfer/internal/pipeline"
)

// Profile defaults: a zero field of EncodeOptions.Profile takes these (DESIGN.md section 13).
const (
	defaultWidth, defaultHeight = 1920, 1080
	defaultCell                 = 4
	defaultFPS                  = 12
	defaultParity               = 20
)

// withDefaults fills the zero fields of p.
func (p Profile) withDefaults() Profile {
	if p.Width == 0 && p.Height == 0 {
		p.Width, p.Height = defaultWidth, defaultHeight
	}
	if p.Cell == 0 {
		p.Cell = defaultCell
	}
	if p.FPS == 0 {
		p.FPS = defaultFPS
	}
	if p.Modulation == 0 {
		p.Modulation = Gray4
	}
	if p.Protection == 0 {
		p.Protection = Normal
	}
	if p.ParityPercent == 0 {
		p.ParityPercent = defaultParity
	}
	return p
}

// Encode packs the inputs named in o and writes the code video. With DryRun it packs and plans
// only, writes no video, and reports the video's length, an estimate of its size and the loop's
// duration. Eight greys in a 10-bit video (Profile.Modulation Gray8) are not in version 1: refused
// with ErrNotImplemented. Encode does not refuse a portrait frame (taller than wide) or a grid below
// the 120 x 67 cells the decoder is known to locate, as qrvt encode does (DESIGN.md section 19,
// "Portrait grids"); a caller must keep to those itself.
func Encode(ctx context.Context, o EncodeOptions) (*EncodeReport, error) {
	p := o.Profile.withDefaults()
	if p.Modulation == Gray8 {
		return nil, fmt.Errorf("%w: eight greys in a 10-bit video (Gray8)", ErrNotImplemented)
	}
	var key ed25519.PrivateKey
	if o.SignKey != nil {
		k, err := payload.ParsePrivateKey(o.SignKey)
		if err != nil {
			return nil, err
		}
		key = k
	}
	be, err := backend(o.Backend, false)
	if err != nil {
		return nil, err
	}
	r, err := pipeline.Encode(ctx, pipeline.EncodeConfig{Inputs: o.Inputs, Output: o.Output, Width: p.Width, Height: p.Height,
		Cell: p.Cell, FPS: p.FPS, Modulation: uint8(p.Modulation), Inner: uint8(p.Protection), Parity: p.ParityPercent,
		Compression: payload.Compression(o.Compression), Passphrase: o.Passphrase, SignKey: key, DryRun: o.DryRun,
		Backend: be, Workers: o.Workers, TempDir: o.TempDir, Progress: progress(o.Progress), Random: testRandom})
	if err != nil {
		return nil, convertError(err)
	}
	rep := &EncodeReport{Output: o.Output, Profile: p, Session: r.Session, Files: r.Files, ArchiveLen: r.ArchiveLen,
		StreamLen: r.StreamLen, Blocks: r.Blocks, K: r.K, M: r.M, Frames: r.Frames,
		Duration: time.Duration(int64(r.Frames) * int64(time.Second) / int64(p.FPS)), VideoBytes: r.VideoBytes,
		Warnings: convertWarnings(r.Warnings)}
	if o.DryRun {
		rep.Output = ""
	}
	return rep, nil
}

// Decode recovers the files carried by one or more recordings of a code video. Recordings add up:
// soft bits and recovered shards are keyed by session and frame index. A decode that lacks data
// returns a *NotEnoughDataError naming the short blocks (none when not even the stream descriptor
// could be read), with what the recordings showed, and writes nothing. When no header was read and
// at least 3 captures, half of those whose finders were found, agree that the header names an
// unsupported format version, modulation or inner code, in headers naming at least two frame
// indices, it returns an *UnsupportedVersionError naming the value instead. When, by the same
// rule, they agree that the header claims a grid of more cells than any encode writes (1920 x 1080,
// 2,073,600; such captures are refused before any layout is built), it returns a *LimitError
// "grid cells" naming the cells claimed, which no flag raises.
//
// Since M7, a Report path inside OutputDir, or naming an existing file without Overwrite, or an
// existing folder, or in a folder that does not exist, is refused with an error wrapping
// ErrReportPath: before any work, and again
// when the report is written, which creates the file exclusively, or, with Overwrite, renames a
// new file over the old. A refusal at that point comes after the files were placed; they stay.
// Since M8 the refusal of a path that names no file (a base name of "." or "..", or a trailing
// separator) wraps the internal path resolver's error besides ErrReportPath, which errors.Is
// still matches; its text is unchanged.
//
// Resuming with a state folder (DecodeOptions.StateDir) is not in version 1: refused with
// ErrNotImplemented.
func Decode(ctx context.Context, o DecodeOptions) (*DecodeReport, error) {
	if o.StateDir != "" {
		return nil, fmt.Errorf("%w: resuming with a state folder (StateDir)", ErrNotImplemented)
	}
	if o.OutputDir == "" {
		return nil, errors.New("qrvt: no output folder")
	}
	if o.Report != "" {
		if _, err := checkReport(o.Report, o.OutputDir, o.Overwrite); err != nil {
			return nil, err
		}
	}
	var keys []ed25519.PublicKey
	for _, b := range o.VerifyKeys {
		k, err := payload.ParsePublicKey(b)
		if err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	be, err := backend(o.Backend, o.UnsandboxedHEVC)
	if err != nil {
		return nil, err
	}
	r, err := pipeline.Decode(ctx, pipeline.DecodeConfig{Recordings: o.Recordings, Backend: be, Workers: o.Workers,
		Unpack: payload.UnpackOptions{OutputDir: o.OutputDir, Passphrase: o.Passphrase, VerifyKeys: keys, MaxSize: o.MaxSize,
			Overwrite: o.Overwrite, MaxEntries: int64(o.MaxEntries)},
		Progress: progress(o.Progress)})
	if err != nil {
		return nil, convertError(err)
	}
	u := r.Unpacked
	rep := &DecodeReport{OutputDir: o.OutputDir, Session: r.Session, Files: u.Files, Bytes: u.Bytes, Captures: r.Stats.Captures,
		FramesSeen: r.Stats.FramesSeen, FramesTotal: r.Stats.FramesTotal, CleanFraction: r.Stats.CleanFraction,
		Encrypted: u.Header.Encrypted, Signed: u.Header.Signed, Warnings: convertWarnings(r.Warnings),
		CapturesRecorded: r.CapturesRecorded}
	if u.Signer != nil {
		rep.SignerKey = []byte(u.Signer)
	}
	if o.Report != "" {
		b, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return nil, err
		}
		if err := writeReport(o.Report, o.OutputDir, o.Overwrite, append(b, '\n')); err != nil {
			return nil, err
		}
	}
	return rep, nil
}

// checkReport resolves the report path as the kernel will (payload.ResolveBeside: its folder with
// symbolic links followed, then made absolute) and refuses it inside the output folder out, an
// existing file there unless overwrite, an existing folder, or a base name that names no file
// (ErrReportPath), or one whose folder does not exist, as the command line does. It returns the
// resolved path, which is the one to write. ResolveBeside's only other error is ErrNotAFileName,
// whose text the refusal ends with; any error but ErrInsideFolder is refused that way, wrapping it,
// so that no error of the resolver can let a path through (M8: a third case, for an error no input
// reached, is gone).
func checkReport(report, out string, overwrite bool) (string, error) {
	resolved, folderExists, err := payload.ResolveBeside(report, out)
	switch {
	case errors.Is(err, payload.ErrInsideFolder):
		return "", fmt.Errorf("%w: %s is inside the output folder %s; write the report elsewhere", ErrReportPath, report, out)
	case err != nil:
		return "", fmt.Errorf("%w: %s %w", ErrReportPath, report, err)
	case !folderExists:
		return "", fmt.Errorf("%w: %s: the folder %s does not exist", ErrReportPath, report, filepath.Dir(report))
	}
	st, err := os.Lstat(resolved)
	switch {
	case err != nil:
		return resolved, nil
	case st.IsDir():
		return "", fmt.Errorf("%w: %s is a folder", ErrReportPath, report)
	case !overwrite:
		return "", fmt.Errorf("%w: %s exists; allow it to be replaced with Overwrite (--overwrite)", ErrReportPath, report)
	}
	return resolved, nil
}

// testBeforeReportCreate, when a test sets it, runs between writeReport's check and its create,
// with the path to be created; nil in a program.
var testBeforeReportCreate func(path string)

// writeReport checks the report path again and writes b to the path it resolved, readable by its
// owner only: a new file created exclusively, or, with overwrite, a new file beside it renamed over
// it, so a file that appeared, or a link put there, since the check is never written through.
func writeReport(report, out string, overwrite bool, b []byte) error {
	path, err := checkReport(report, out, overwrite)
	if err != nil {
		return err
	}
	if testBeforeReportCreate != nil {
		testBeforeReportCreate(path)
	}
	if !overwrite {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // the caller names the report
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%w: %s exists; allow it to be replaced with Overwrite (--overwrite)", ErrReportPath, report)
		}
		if err != nil {
			return err
		}
		_, err = f.Write(b)
		if err = errors.Join(err, f.Close()); err != nil {
			return errors.Join(err, os.Remove(path))
		}
		return nil
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".qrvt-report-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(b)
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		return errors.Join(err, os.Remove(tmp))
	}
	return nil
}

// Inspect reports what a code video or a recording of one carries, without unpacking it. It reads
// the recording as Decode does, stops as soon as the stream descriptor decodes, and writes
// nothing. When the recording ends first, it returns a *NotEnoughDataError with what the
// recording showed, as Decode's, and, if a frame header was read, the partial StreamInfo of that
// header (Descriptor false) beside it; when the captures agree on an unsupported format version,
// modulation or inner code, it returns an *UnsupportedVersionError, and on a grid over the decode's
// limit a *LimitError, as Decode does.
func Inspect(ctx context.Context, o InspectOptions) (*StreamInfo, error) {
	if o.Path == "" {
		return nil, errors.New("qrvt: no video or recording")
	}
	be, err := backend(o.Backend, o.UnsandboxedHEVC)
	if err != nil {
		return nil, err
	}
	r, err := pipeline.Inspect(ctx, pipeline.InspectConfig{Path: o.Path, Backend: be, Workers: o.Workers,
		Progress: progress(o.Progress)})
	if r == nil || !r.HeaderRead {
		return nil, convertError(err)
	}
	h := r.Header
	si := &StreamInfo{Width: r.Probe.Width, Height: r.Probe.Height, GridX: int(h.GridX), GridY: int(h.GridY),
		Modulation: Modulation(h.Modulation), Protection: Protection(h.InnerCode), Frames: int(h.TotalFrames)}
	if d := r.Descriptor; d != nil {
		si.Descriptor = true
		si.Session, si.FPS, si.StreamLen, si.ShardSize = d.Session, int(d.DisplayFPS), d.StreamLen, d.ShardSize
		si.Blocks, si.K, si.M, si.StreamHash = d.Blocks, d.K, d.M, d.StreamHash
	}
	return si, convertError(err)
}

// GenerateKey returns a new Ed25519 signing key pair in qrvt's key-file encoding (SECURITY.md
// section 6): each the contents of a key file, one line and its line ending. The private key, as
// it is or without its line ending, is what EncodeOptions.SignKey takes, and the public key what
// DecodeOptions.VerifyKeys takes.
func GenerateKey() (public, private []byte, err error) {
	pub, priv, err := payload.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	return payload.MarshalPublicKey(pub), payload.MarshalPrivateKey(priv), nil
}
