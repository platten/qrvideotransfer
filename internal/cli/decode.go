package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	qrvt "github.com/platten/qrvideotransfer"
	"github.com/platten/qrvideotransfer/internal/cli/ui"
	"github.com/platten/qrvideotransfer/internal/payload"
	"github.com/spf13/cobra"
)

// decodeFlags are the flags of qrvt decode.
type decodeFlags struct {
	output, stateDir, report, maxSize, passFile string
	verifyKeys                                  []string
	maxEntries                                  int
	overwrite                                   bool
	engine
}

func (a *app) decodeCmd() *cobra.Command {
	var f decodeFlags
	cmd := &cobra.Command{
		Use:   "decode <recording>... -o dir",
		Short: "Recover the files from recordings of a code video",
		Long: "Read one or more recordings of a code video and write the files it carries into a folder. " +
			"Recordings of the same video can be combined: each fills in what the others missed. " +
			"A recording is an MP4, MOV, Matroska, WebM or MPEG-TS file, or an H.264 or HEVC elementary stream, " +
			"and its video must be H.264 or HEVC: other video codecs are refused.\n\n" +
			"Nothing is written unless every file is complete and its hash matches. Existing files are not replaced without --overwrite. " +
			"With --verify-key, the transfer must be signed by one of the keys given, or it is refused before anything is decrypted or unpacked.",
		Example: "qrvt decode IMG_0412.MOV -o received/\n" +
			"qrvt decode IMG_0412.MOV IMG_0413.MOV -o received/ --verify-key alice.pub\n" +
			"qrvt decode clip.mp4 -o out/ --state-dir .qrvt-state --report report.json",
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error { return a.decode(cmd, args, &f) },
	}
	fs := cmd.Flags()
	fs.StringVarP(&f.output, "output", "o", "", "The folder to write the files into (required); it is created if missing.\nExample: -o received/")
	fs.StringVar(&f.passFile, "passphrase-file", "", "Read the passphrase of an encrypted transfer from the first line of this file instead of asking. "+
		"Passphrases are never accepted on the command line.\nExample: --passphrase-file pass.txt")
	fs.StringArrayVar(&f.verifyKeys, "verify-key", nil, "A trusted public key: a file made by qrvt keygen, or the key line itself. May be repeated. "+
		"When given, the transfer must be signed by one of these keys.\nExample: --verify-key alice.pub --verify-key bob.pub")
	fs.StringVar(&f.maxSize, "max-size", "16GiB", "Largest total size that may be unpacked, with a unit: B, KiB, MiB, GiB, TiB "+
		"(K, M, G, T mean the same) or kB, MB, GB, TB.\nExample: --max-size 500MB")
	fs.IntVar(&f.maxEntries, "max-entries", 0, fmt.Sprintf("Largest number of files and folders that may be unpacked, 1 to %[1]d; "+
		"the manifest may then hold N x %[2]d MiB / %[1]d bytes, at most %[2]d MiB. "+
		"0 uses the default: %[3]d entries and %[4]d bytes of manifest.\nExample: --max-entries 500000",
		maxEntries, maxManifestMiB, qrvt.DefaultMaxEntries, qrvt.DefaultMaxManifestBytes))
	fs.BoolVar(&f.overwrite, "overwrite", false, "Allow existing files in the output folder to be replaced.\nExample: --overwrite")
	fs.StringVar(&f.stateDir, "state-dir", "", "Keep progress in this folder, to resume an interrupted decode or merge recordings over several runs.\n"+
		"Example: --state-dir .qrvt-state")
	fs.StringVar(&f.report, "report", "", "Write a JSON report of the decode to this file.\nExample: --report report.json")
	addEngineFlags(fs, &f.engine, true)
	return cmd
}

// decode validates the flags, builds the options and runs the decode.
func (a *app) decode(cmd *cobra.Command, args []string, f *decodeFlags) error {
	o, err := a.decodeOptions(args, f)
	if err != nil {
		return err
	}
	pass := ""
	if f.passFile != "" {
		if pass, err = readPassphraseFile(f.passFile); err != nil {
			return err
		}
	}
	info := ui.Info{Command: "decode", Sources: o.Recordings, Output: o.OutputDir, Signal: true,
		Stages: []qrvt.Stage{qrvt.StageDecodeVideo, qrvt.StageDemodulate, qrvt.StageRepair, qrvt.StageVerify, qrvt.StageUnpack}}
	return a.run(cmd, info, &o, func(ctx context.Context, r ui.Renderer, progress func(qrvt.Event)) (*ui.Summary, error) {
		o.Progress = progress
		o.Passphrase = a.decodePassphrase(pass, func() ui.Renderer { return r })
		rep, err := a.env.API.Decode(ctx, o)
		if err != nil {
			return nil, err
		}
		return decodeSummary(rep, o), nil
	})
}

// decodeOptions turns the flags into options.
func (a *app) decodeOptions(args []string, f *decodeFlags) (o qrvt.DecodeOptions, err error) {
	if len(args) == 0 {
		return o, usagef("decode needs at least one recording")
	}
	if f.output == "" {
		return o, usagef("--output is required")
	}
	if err := checkRecordings(args); err != nil {
		return o, err
	}
	if err := checkFolder("--output", f.output); err != nil {
		return o, err
	}
	o = qrvt.DecodeOptions{Recordings: args, OutputDir: f.output, StateDir: f.stateDir, Overwrite: f.overwrite, Report: f.report,
		Backend: f.backend, Workers: f.jobs, UnsandboxedHEVC: f.hevc}
	if f.maxEntries < 0 || f.maxEntries > maxEntries {
		return o, usagef("--max-entries %d: use 1 to %d, or 0 for the default", f.maxEntries, maxEntries)
	}
	o.MaxEntries = f.maxEntries
	if o.MaxSize, err = parseSize(f.maxSize); err != nil {
		return o, usagef("--max-size %q: %v", f.maxSize, err)
	}
	for _, v := range f.verifyKeys {
		k, err := readVerifyKey(v)
		if err != nil {
			return o, err
		}
		o.VerifyKeys = append(o.VerifyKeys, k)
	}
	if f.report != "" {
		if err := checkReport(f.report, f.output, f.overwrite); err != nil {
			return o, err
		}
	}
	if err := checkFolder("--state-dir", f.stateDir); err != nil {
		return o, err
	}
	return o, f.check()
}

// checkReport checks --report, resolved as the kernel will resolve it when the report is written
// (payload.ResolveBeside, the helper the root package uses): it names a file, its folder exists,
// it is not a folder, it is not inside the output folder, where it could replace a decoded file,
// and it is not an existing file unless --overwrite is given. The root package checks the same
// again when it writes the report.
func checkReport(report, output string, overwrite bool) error {
	resolved, folderExists, err := payload.ResolveBeside(report, output)
	inside := errors.Is(err, payload.ErrInsideFolder)
	switch {
	case errors.Is(err, payload.ErrNotAFileName):
		return usagef("--report %s: does not name a file", report)
	case err != nil && !inside:
		return usagef("--report %s: %v", report, err)
	case !folderExists:
		return usagef("--report %s: the folder %s does not exist", report, filepath.Dir(report))
	}
	st, statErr := os.Lstat(resolved)
	switch {
	case statErr == nil && st.IsDir():
		return usagef("--report %s: is a folder", report)
	case inside:
		return usagef("--report %s: inside the output folder %s, where it could replace a decoded file; write the report elsewhere",
			report, output)
	case statErr == nil && !overwrite:
		return usagef("--report %s: the file exists; use --overwrite to replace it", report)
	}
	return nil
}

// checkRecordings checks that every recording is an existing file.
func checkRecordings(paths []string) error {
	for _, p := range paths {
		if err := checkFile("recording", p); err != nil {
			return err
		}
	}
	return nil
}

// decodeSummary describes a finished decode, with the signature wording of SECURITY.md section 6.
func decodeSummary(rep *qrvt.DecodeReport, o qrvt.DecodeOptions) *ui.Summary {
	dir := rep.OutputDir
	if dir == "" {
		dir = o.OutputDir
	}
	s := &ui.Summary{Title: fmt.Sprintf("Decoded %d files (%s) into %s", rep.Files, ui.FormatBytes(rep.Bytes), dir), Warnings: rep.Warnings}
	add := func(k, v string) { s.Fields = append(s.Fields, ui.Field{Key: k, Value: v}) }
	add("Recordings", fmt.Sprintf("%d (%d captures)", len(o.Recordings), rep.Captures))
	add("Frames", fmt.Sprintf("%d of %d seen, %.1f%% clean", rep.FramesSeen, rep.FramesTotal, 100*rep.CleanFraction))
	if rep.Captures > 0 {
		add("Margin", marginText(rep, len(o.Recordings)))
	}
	add("Session", fmt.Sprintf("%016x", rep.Session))
	if rep.Encrypted {
		add("Encrypted", "yes, with a passphrase")
	} else {
		add("Encrypted", "no")
	}
	switch {
	case !rep.Signed:
		add("Signature", "unsigned")
	case len(o.VerifyKeys) > 0:
		add("Signature", "verified, signed by "+fingerprint(rep.SignerKey))
	default:
		add("Signature", "signed by "+fingerprint(rep.SignerKey)+"; not checked against a trusted key")
	}
	if o.Report != "" {
		add("Report", o.Report)
	}
	return s
}

// marginText says how much a decode of recs recordings had to spare: the captures it applied
// before it had enough, of those the recordings it opened hold (left out when not known, or when
// the probes announced fewer than were read), and the code frames seen of F.
func marginText(rep *qrvt.DecodeReport, recs int) string {
	enough := fmt.Sprintf("had enough after %d captures", rep.Captures)
	if rep.CapturesRecorded >= rep.Captures {
		of := fmt.Sprintf("%d captures", rep.CapturesRecorded)
		if recs > 1 {
			of = fmt.Sprintf("the %d captures in the recordings opened", rep.CapturesRecorded)
		}
		enough = fmt.Sprintf("had enough after %d of %s (%.1f%%)", rep.Captures, of,
			100*float64(rep.Captures)/float64(rep.CapturesRecorded))
	}
	if rep.FramesTotal <= 0 {
		return enough
	}
	return fmt.Sprintf("%s; %d of %d code frames seen (%.1f%%)", enough, rep.FramesSeen, rep.FramesTotal,
		100*float64(rep.FramesSeen)/float64(rep.FramesTotal))
}
