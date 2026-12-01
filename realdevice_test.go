package qrvt

// The real-device harness (DESIGN.md section 17, "The real-device harness"). It runs each
// recording a local manifest lists through Decode or AnalyzeCalibration, as `qrvt decode` and
// `qrvt calibrate read` do, and reports each against its expected outcome. It runs on the owner's
// machine only (go run ./tools/dev realdevice), never in CI: the manifest and the recordings stay
// in the git-ignored recordings/ folder, and nothing from them is committed. The unit tests
// (realdevice_unit_test.go) run the same code on simulator-made recordings with a temporary
// manifest.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// recordingsVar names the folder that holds the manifest. Unset, TestRealDevice skips; no CI
// workflow names it (tools/dev check-workflows).
const recordingsVar = "QRVT_RECORDINGS"

// realdeviceVar must be "1", as only go run ./tools/dev realdevice sets it, so that a long run
// with QRVT_RECORDINGS exported (the S2 pattern checks read it too) does not pick up the harness.
const realdeviceVar = "QRVT_REALDEVICE"

// rdManifestName is the manifest's file name in that folder.
const rdManifestName = "realdevice.json"

// rdManifest is the harness's manifest (version 1).
type rdManifest struct {
	Version int `json:"version"`
	// Backend is DecodeOptions.Backend for every entry; "": the embedded engine.
	Backend string    `json:"backend,omitempty"`
	Entries []rdEntry `json:"entries"`
}

// rdEntry is one run: a transfer, decoded and checked against the SHA-256 of its output, or a
// calibration, read and checked against its recommendation.
type rdEntry struct {
	// Name labels the entry in the results, generically ("Phone A, recording 2"); unique.
	Name string `json:"name"`
	Kind string `json:"kind"` // "transfer" or "calibration"
	// Recordings are given to one Decode or AnalyzeCalibration call, in order: paths relative to
	// the manifest's folder, or absolute.
	Recordings []string `json:"recordings"`
	// SHA256 is a transfer's expected output (rdOutputHash), 64 lower-case hex digits.
	SHA256 string `json:"sha256,omitempty"`
	// Recommendation and Established are a calibration's expected recommendation and best
	// established setting; Established may be left out, and is then not checked.
	Recommendation *rdSetting `json:"recommendation,omitempty"`
	Established    *rdSetting `json:"established,omitempty"`
}

// rdSetting is an expected calibration setting.
type rdSetting struct {
	FPS        int     `json:"fps"`
	Cell       int     `json:"cell"`
	Mode       string  `json:"mode"`        // bw, gray4 or color
	Protection string  `json:"protection"`  // fast, normal or robust
	KiBPerSec  float64 `json:"kib_per_sec"` // the planning rate, compared to 0.1 KiB/s
	Measured   bool    `json:"measured,omitempty"`
}

// agrees reports whether s is the setting want: every field equal, the planning rate within
// 0.05 KiB/s.
func (s rdSetting) agrees(want rdSetting) bool {
	a, b := s, want
	a.KiBPerSec, b.KiBPerSec = 0, 0
	return a == b && math.Abs(s.KiBPerSec-want.KiBPerSec) <= 0.05
}

// String is the setting as the results show it.
func (s rdSetting) String() string {
	out := fmt.Sprintf("%d fps, cell %d, %s %s, %.1f KiB/s", s.FPS, s.Cell, s.Mode, s.Protection, s.KiBPerSec)
	if s.Measured {
		out += ", measured"
	}
	return out
}

var rdHex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// rdLoad reads and checks the manifest in dir. Unknown fields are refused, so a misspelt
// expectation cannot pass unchecked.
func rdLoad(dir string) (*rdManifest, error) {
	b, err := os.ReadFile(filepath.Join(dir, rdManifestName))
	if err != nil {
		return nil, err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	var m rdManifest
	if err := d.Decode(&m); err != nil {
		return nil, fmt.Errorf("%s: %w", rdManifestName, err)
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: data after the manifest", rdManifestName)
	}
	if err := m.check(); err != nil {
		return nil, fmt.Errorf("%s: %w", rdManifestName, err)
	}
	return &m, nil
}

// check refuses a manifest the harness cannot run as written.
func (m *rdManifest) check() error {
	if m.Version != 1 {
		return fmt.Errorf("version %d, want 1", m.Version)
	}
	if len(m.Entries) == 0 {
		return errors.New("no entries")
	}
	names := map[string]bool{}
	for i, e := range m.Entries {
		if err := e.check(names); err != nil {
			return fmt.Errorf("entry %d: %w", i+1, err)
		}
	}
	return nil
}

func (e *rdEntry) check(names map[string]bool) error {
	switch {
	case e.Name == "":
		return errors.New("no name")
	case strings.Contains(e.Name, "/"):
		return fmt.Errorf("%q holds a /, which go test -run reads as a subtest level", e.Name)
	case names[strings.ReplaceAll(e.Name, " ", "_")]: // the subtest's name
		return fmt.Errorf("%q named twice, spaces counting as underscores", e.Name)
	case len(e.Recordings) == 0 || slices.Contains(e.Recordings, ""):
		return errors.New("no recording, or an empty path")
	}
	names[strings.ReplaceAll(e.Name, " ", "_")] = true
	switch e.Kind {
	case "transfer":
		if !rdHex.MatchString(e.SHA256) {
			return errors.New("a transfer's sha256 must be 64 lower-case hex digits")
		}
		if e.Recommendation != nil || e.Established != nil {
			return errors.New("a transfer has no recommendation")
		}
	case "calibration":
		if e.SHA256 != "" {
			return errors.New("a calibration has no sha256")
		}
		if e.Recommendation == nil {
			return errors.New("a calibration needs its recommendation")
		}
		if err := e.Recommendation.check(); err != nil {
			return fmt.Errorf("recommendation: %w", err)
		}
		if s := e.Established; s != nil {
			if s.Measured {
				return errors.New("established: an established setting is never measured")
			}
			if err := s.check(); err != nil {
				return fmt.Errorf("established: %w", err)
			}
		}
	default:
		return fmt.Errorf("kind %q, want transfer or calibration", e.Kind)
	}
	return nil
}

func (s *rdSetting) check() error {
	_, mode := rdModes[s.Mode]
	_, prot := rdProtections[s.Protection]
	if s.FPS <= 0 || s.Cell <= 0 || !mode || !prot || s.KiBPerSec <= 0 {
		return fmt.Errorf("%v is not a setting", *s)
	}
	return nil
}

var (
	rdModes       = map[string]Modulation{"bw": Gray2, "gray4": Gray4, "color": RGB8}
	rdProtections = map[string]Protection{"fast": Fast, "normal": Normal, "robust": Robust}
)

// rdResult is what one entry gave.
type rdResult struct {
	Name, Kind string
	Pass       bool
	Detail     string // what was found, or why the entry failed
	Wall       time.Duration
	// FramesSeen of Frames: a transfer's code frames seen of F; a calibration's, summed over the
	// steps of the video.
	FramesSeen, Frames int
	Clean              float64 // a transfer's clean fraction; -1 for a calibration
	// Used of Captures: the captures applied, of those the recordings' probes announced (the
	// recordings opened only). Ahead are the captures read and run through the vision chain
	// beyond the last one applied, which a decode that stops early drops.
	Used, Captures, Ahead int64
	// Tail is a transfer's time from its last capture applied, after which reading stopped, to
	// the start of the repair: the vision still running on captures read ahead, and closing the
	// video decoder. -1 when no repair started.
	Tail     time.Duration
	Warnings []WarningCode
}

// rdEvents gathers what the harness reports from a run's events.
type rdEvents struct {
	used, reads, totals []int64 // per recording opened: captures applied, read, announced
	lastRead            time.Time
	repair              time.Time
	stats               *Stats
	warnings            []WarningCode
}

func (v *rdEvents) see(e Event) {
	switch {
	case e.Stage == StageDecodeVideo && e.Kind == KindStarted:
		v.used, v.reads, v.totals = append(v.used, 0), append(v.reads, 0), append(v.totals, e.Total)
	case e.Stage == StageDecodeVideo && e.Kind == KindProgress && len(v.used) > 0:
		v.used[len(v.used)-1], v.reads[len(v.reads)-1], v.lastRead = e.Done, e.Done, e.Time
	case e.Stage == StageDecodeVideo && e.Kind == KindFinished && len(v.reads) > 0:
		v.reads[len(v.reads)-1] = e.Done // the read-ahead captures dropped are counted here
	case e.Stage == StageRepair && e.Kind == KindStarted:
		v.repair = e.Time
	case e.Kind == KindStats && e.Stats != nil:
		s := *e.Stats
		v.stats = &s
	case e.Kind == KindWarning && e.Warn != nil:
		v.warn(e.Warn.Code)
	}
}

// fill sets r's captures applied, read ahead and announced, and its tail when a repair started.
func (v *rdEvents) fill(r *rdResult) {
	for i := range v.reads {
		r.Used += v.used[i]
		r.Ahead += v.reads[i] - v.used[i]
		r.Captures += v.totals[i]
	}
	if !v.repair.IsZero() && !v.lastRead.IsZero() {
		r.Tail = v.repair.Sub(v.lastRead)
	}
}

func (v *rdEvents) warn(c WarningCode) {
	if !slices.Contains(v.warnings, c) {
		v.warnings = append(v.warnings, c)
	}
}

// rdRun runs entry e of a manifest in dir with the backend named, a transfer decoding into out.
func rdRun(ctx context.Context, dir, backend string, e rdEntry, out string) rdResult {
	r := rdResult{Name: e.Name, Kind: e.Kind, Clean: -1, Tail: -1}
	recs := make([]string, len(e.Recordings))
	for i, p := range e.Recordings {
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		recs[i] = p
	}
	var v rdEvents
	t0 := time.Now()
	var err error
	switch e.Kind {
	case "transfer":
		err = rdTransfer(ctx, &r, &v, e, recs, backend, out)
	default:
		err = rdCalibration(ctx, &r, &v, e, recs, backend)
	}
	r.Wall = time.Since(t0)
	v.fill(&r)
	r.Warnings = v.warnings
	if err != nil {
		r.Pass, r.Detail = false, err.Error()
	}
	return r
}

func rdTransfer(ctx context.Context, r *rdResult, v *rdEvents, e rdEntry, recs []string, backend, out string) error {
	rep, err := Decode(ctx, DecodeOptions{Recordings: recs, OutputDir: out, Backend: backend, Progress: v.see})
	if s := v.stats; s != nil {
		r.FramesSeen, r.Frames, r.Clean = s.FramesSeen, s.FramesTotal, s.CleanFraction
	}
	if err != nil {
		return fmt.Errorf("decode: %w", err)
	}
	r.FramesSeen, r.Frames, r.Clean = rep.FramesSeen, rep.FramesTotal, rep.CleanFraction
	for _, w := range rep.Warnings {
		v.warn(w.Code)
	}
	sum, err := rdOutputHash(out)
	if err != nil {
		return err
	}
	if sum != e.SHA256 {
		return fmt.Errorf("output SHA-256 %s, want %s", sum, e.SHA256)
	}
	r.Pass, r.Detail = true, fmt.Sprintf("%d files, %d bytes, SHA-256 as expected; the report: enough after %d of %d captures",
		rep.Files, rep.Bytes, rep.Captures, rep.CapturesRecorded)
	return nil
}

func rdCalibration(ctx context.Context, r *rdResult, v *rdEvents, e rdEntry, recs []string, backend string) error {
	rec, err := AnalyzeCalibration(ctx, AnalyzeOptions{Recordings: recs, Backend: backend, Progress: v.see})
	var ce *CalibrationError
	if errors.As(err, &ce) {
		for _, w := range ce.Warnings {
			v.warn(w.Code)
		}
	}
	if err != nil {
		return fmt.Errorf("calibrate read: %w", err)
	}
	for _, w := range rec.Warnings {
		v.warn(w.Code)
	}
	counted := map[[3]int]bool{}
	for _, s := range rec.Steps { // each step appears once per protection level
		if k := [3]int{s.FPS, s.Cell, int(s.Modulation)}; !counted[k] {
			counted[k] = true
			r.FramesSeen += s.FramesSeen
			r.Frames += s.Frames
		}
	}
	p := rec.Profile
	got := rdSettingOf(p.FPS, p.Cell, p.Modulation, p.Protection, rec.BytesPerSec, rec.Measured)
	var gotEst *rdSetting
	estText := "none"
	if b := rec.BestEstablished; b != nil {
		s := rdSettingOf(b.FPS, b.Cell, b.Modulation, b.Protection, b.BytesPerSec, false)
		gotEst, estText = &s, s.String()
	}
	r.Detail = got.String() + "; established " + estText
	var bad []string
	if want := *e.Recommendation; !got.agrees(want) {
		bad = append(bad, "recommended "+got.String()+", want "+want.String())
	}
	if want := e.Established; want != nil && (gotEst == nil || !gotEst.agrees(*want)) {
		bad = append(bad, "established "+estText+", want "+want.String())
	}
	if len(bad) > 0 {
		return errors.New(strings.Join(bad, "; "))
	}
	r.Pass = true
	return nil
}

// rdSettingOf is a recommended or established setting as the manifest writes it.
func rdSettingOf(fps, cell int, m Modulation, p Protection, bytesPerSec float64, measured bool) rdSetting {
	s := rdSetting{FPS: fps, Cell: cell, KiBPerSec: bytesPerSec / 1024, Measured: measured}
	for n, v := range rdModes {
		if v == m {
			s.Mode = n
		}
	}
	for n, v := range rdProtections {
		if v == p {
			s.Protection = n
		}
	}
	return s
}

// rdOutputHash is the SHA-256 a transfer entry names, in hex: of the one file decoded, as
// sha256sum prints it; or, when the transfer holds several files, of their sha256sum listing,
// "<hex>  <path>\n" for each file by slash-separated path relative to dir, in byte order.
func rdOutputHash(dir string) (string, error) {
	var list []string
	var only string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		sum, err := rdFileHash(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		only = sum
		list = append(list, sum+"  "+filepath.ToSlash(rel)+"\n")
		return nil
	})
	switch {
	case err != nil:
		return "", err
	case len(list) == 0:
		return "", errors.New("no file decoded")
	case len(list) == 1:
		return only, nil
	}
	slices.SortFunc(list, func(a, b string) int { return strings.Compare(a[66:], b[66:]) })
	h := sha256.Sum256([]byte(strings.Join(list, "")))
	return hex.EncodeToString(h[:]), nil
}

func rdFileHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// rdHeader heads the results' rows (rdResult.row).
const rdHeader = "entry | kind | result | wall | frames seen | clean | captures used | tail | warnings | detail"

// row is r as one line of the results.
func (r rdResult) row() string {
	result, clean, tail := "FAIL", "-", "-"
	if r.Pass {
		result = "PASS"
	}
	if r.Clean >= 0 {
		clean = fmt.Sprintf("%.1f%%", 100*r.Clean)
	}
	if r.Tail >= 0 {
		tail = fmt.Sprintf("%v, %d ahead", r.Tail.Round(time.Millisecond), r.Ahead)
	}
	warns := "none"
	if len(r.Warnings) > 0 {
		ws := make([]string, len(r.Warnings))
		for i, w := range r.Warnings {
			ws[i] = string(w)
		}
		warns = strings.Join(ws, ", ")
	}
	return fmt.Sprintf("%s | %s | %s | %s | %d of %d | %s | %d of %d | %s | %s | %s", r.Name, r.Kind, result,
		r.Wall.Round(100*time.Millisecond), r.FramesSeen, r.Frames, clean, r.Used, r.Captures, tail, warns, r.Detail)
}

// rdSkip returns the manifest's folder, or why TestRealDevice skips; long is whether the long
// tests are on.
func rdSkip(long bool) (dir, reason string) {
	const how = " (go run ./tools/dev realdevice sets what it needs)"
	dir = os.Getenv(recordingsVar)
	switch {
	case os.Getenv("GITHUB_ACTIONS") == "true":
		return "", "the real-device harness runs on the owner's machine only, never in CI"
	case os.Getenv(realdeviceVar) != "1":
		return "", "the real-device harness runs only with " + realdeviceVar + "=1" + how
	case dir == "":
		return "", "the real-device harness needs " + recordingsVar + ", the folder holding " + rdManifestName + how
	case !long:
		return "", "the real-device harness is long only" + how
	}
	if _, err := os.Stat(filepath.Join(dir, rdManifestName)); err != nil { //nolint:gosec // G703: the owner names the folder
		return "", "no " + rdManifestName + " in " + recordingsVar + "'s folder"
	}
	return dir, ""
}

// TestRealDevice runs every entry of the manifest in QRVT_RECORDINGS, each as a subtest named
// after the entry, and fails each entry that does not give its expected outcome. Long only, and
// on the owner's machine only: go run ./tools/dev realdevice.
func TestRealDevice(t *testing.T) {
	dir, reason := rdSkip(os.Getenv("QRVT_LONG_TESTS") == "1")
	if reason != "" {
		t.Skip(reason)
	}
	m, err := rdLoad(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range m.Entries {
		t.Run(e.Name, func(t *testing.T) {
			r := rdRun(t.Context(), dir, m.Backend, e, filepath.Join(t.TempDir(), "out"))
			t.Log(rdHeader)
			t.Log(r.row())
			if !r.Pass {
				t.Errorf("%s: %s", r.Name, r.Detail)
			}
		})
	}
}
