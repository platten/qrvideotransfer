package qrvt

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/platten/qrvideotransfer/internal/calib"
	"github.com/platten/qrvideotransfer/internal/channel"
	"github.com/platten/qrvideotransfer/internal/pipeline"
	"github.com/platten/qrvideotransfer/internal/prng"
	"github.com/platten/qrvideotransfer/internal/video"
)

// writeManifest writes m as the manifest of a new folder and returns the folder.
func writeManifest(t *testing.T, m string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, rdManifestName), []byte(m), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestRealDeviceManifest: the harness refuses a manifest it cannot run as written, and reads one
// it can.
func TestRealDeviceManifest(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	rec := `"recommendation": {"fps": 30, "cell": 8, "mode": "gray4", "protection": "fast", "kib_per_sec": 262.4, "measured": true}`
	est := `"established": {"fps": 30, "cell": 8, "mode": "gray4", "protection": "normal", "kib_per_sec": 215.6}`
	transfer := `{"name": "A", "kind": "transfer", "recordings": ["a.mov"], "sha256": "` + sum + `"}`
	cal := `{"name": "B", "kind": "calibration", "recordings": ["b.mov"], ` + rec + `, ` + est + `}`
	for _, c := range []struct{ manifest, err string }{
		{`{"version": 1, "entries": [` + transfer + `, ` + cal + `]}`, ""},
		{`{"version": 1, "backend": "system", "entries": [` + transfer + `]}`, ""},
		{`{"version": 2, "entries": [` + transfer + `]}`, "version 2"},
		{`{"version": 1, "entries": []}`, "no entries"},
		{`{"version": 1, "entries": [` + transfer + `], "extra": 1}`, "unknown field"},
		{`{"version": 1, "entries": [{"name": "A", "kind": "transfer", "recordings": ["a"], "sha": "x"}]}`, "unknown field"},
		{`{"version": 1, "entries": [` + transfer + `, ` + transfer + `]}`, `entry 2: "A" named twice`},
		{`{"version": 1, "entries": [{"kind": "transfer", "recordings": ["a"], "sha256": "` + sum + `"}]}`, "no name"},
		{`{"version": 1, "entries": [{"name": "A", "kind": "transfer", "sha256": "` + sum + `"}]}`, "no recording"},
		{`{"version": 1, "entries": [{"name": "A", "kind": "transfer", "recordings": [""], "sha256": "` + sum + `"}]}`, "no recording"},
		{`{"version": 1, "entries": [{"name": "A", "kind": "transfer", "recordings": ["a"], "sha256": "` + strings.ToUpper(sum) + `"}]}`, "hex"},
		{`{"version": 1, "entries": [{"name": "A", "kind": "transfer", "recordings": ["a"], "sha256": "abc"}]}`, "hex"},
		{`{"version": 1, "entries": [{"name": "A", "kind": "transfer", "recordings": ["a"], "sha256": "` + sum + `", ` + rec + `}]}`, "no recommendation"},
		{`{"version": 1, "entries": [{"name": "A", "kind": "calibration", "recordings": ["a"], "sha256": "` + sum + `", ` + rec + `}]}`, "no sha256"},
		{`{"version": 1, "entries": [{"name": "A", "kind": "calibration", "recordings": ["a"]}]}`, "needs its recommendation"},
		{`{"version": 1, "entries": [{"name": "A", "kind": "calibration", "recordings": ["a"], "recommendation": {"fps": 30, "cell": 8, "mode": "grey4", "protection": "fast", "kib_per_sec": 1}}]}`, "recommendation:"},
		{`{"version": 1, "entries": [{"name": "A", "kind": "calibration", "recordings": ["a"], "recommendation": {"fps": 30, "cell": 8, "mode": "gray4", "protection": "fastest", "kib_per_sec": 1}}]}`, "recommendation:"},
		{`{"version": 1, "entries": [{"name": "A", "kind": "calibration", "recordings": ["a"], "recommendation": {"cell": 8, "mode": "gray4", "protection": "fast", "kib_per_sec": 1}}]}`, "recommendation:"},
		{`{"version": 1, "entries": [{"name": "A", "kind": "calibration", "recordings": ["a"], ` + rec + `, "established": {"fps": 30, "cell": 8, "mode": "gray4", "protection": "normal", "kib_per_sec": 0}}]}`, "established:"},
		{`{"version": 1, "entries": [{"name": "A", "kind": "calibration", "recordings": ["a"], ` + rec + `, "established": {"fps": 30, "cell": 8, "mode": "gray4", "protection": "normal", "kib_per_sec": 1, "measured": true}}]}`, "never measured"},
		{`{"version": 1, "entries": [{"name": "A", "kind": "decode", "recordings": ["a"]}]}`, `kind "decode"`},
		{`not json`, rdManifestName},
		{`{"version": 1, "entries": [` + transfer + `]} {}`, "after the manifest"},
		{`{"version": 1, "entries": [` + transfer + `]} x`, "after the manifest"},
		{`{"version": 1, "entries": [{"name": "A/B", "kind": "transfer", "recordings": ["a"], "sha256": "` + sum + `"}]}`, `"A/B" holds a /`},
		{`{"version": 1, "entries": [{"name": "A B", "kind": "transfer", "recordings": ["a"], "sha256": "` + sum + `"}, ` +
			`{"name": "A_B", "kind": "transfer", "recordings": ["b"], "sha256": "` + sum + `"}]}`, `entry 2: "A_B" named twice`},
	} {
		m, err := rdLoad(writeManifest(t, c.manifest))
		switch {
		case c.err == "" && (err != nil || m == nil):
			t.Errorf("%s: %v", c.manifest, err)
		case c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)):
			t.Errorf("%s: got %v, want an error with %q", c.manifest, err, c.err)
		}
	}
	m, _ := rdLoad(writeManifest(t, `{"version": 1, "entries": [`+cal+`]}`))
	if e := m.Entries[0]; e.Recommendation.String() != "30 fps, cell 8, gray4 fast, 262.4 KiB/s, measured" ||
		e.Established.String() != "30 fps, cell 8, gray4 normal, 215.6 KiB/s" {
		t.Errorf("settings %v and %v", e.Recommendation, e.Established)
	}
	if _, err := rdLoad(t.TempDir()); err == nil {
		t.Error("a folder without a manifest accepted")
	}
}

// TestRealDeviceOutputHash: one file decoded is named by its own SHA-256; several by the SHA-256
// of their sha256sum listing in path order.
func TestRealDeviceOutputHash(t *testing.T) {
	dir := t.TempDir()
	if _, err := rdOutputHash(dir); err == nil {
		t.Error("an empty output accepted")
	}
	write := func(name, data string) string {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		h := sha256.Sum256([]byte(data))
		return hex.EncodeToString(h[:])
	}
	one := write("z/b", "second")
	if got, err := rdOutputHash(dir); err != nil || got != one {
		t.Errorf("one file: %s, %v; want %s", got, err, one)
	}
	two := write("a", "first")
	h := sha256.Sum256([]byte(two + "  a\n" + one + "  z/b\n"))
	if got, err := rdOutputHash(dir); err != nil || got != hex.EncodeToString(h[:]) {
		t.Errorf("two files: %s, %v", got, err)
	}
	// The walk visits m/x before m-n; byte order puts m-n first ('-' before '/').
	x, mn := write("m/x", "third"), write("m-n", "fourth")
	h = sha256.Sum256([]byte(two + "  a\n" + mn + "  m-n\n" + x + "  m/x\n" + one + "  z/b\n"))
	if got, err := rdOutputHash(dir); err != nil || got != hex.EncodeToString(h[:]) {
		t.Errorf("four files: %s, %v", got, err)
	}
	if _, err := rdOutputHash(filepath.Join(dir, "missing")); err == nil {
		t.Error("a missing output accepted")
	}
}

// TestRealDeviceTransfer runs the harness's transfer path on simulator-made recordings: a
// 500-byte transfer (F = 4) at 848 x 480 and 30 fps, filmed for three passes by `tripod` at 1600 x
// 900, decodes with the expected SHA-256 and stops before the recording's end; the same with a
// wrong SHA-256 fails, and so does a noise recording.
func TestRealDeviceTransfer(t *testing.T) {
	defer func() { testRandom = nil }()
	testRandom = &prngReader{prng.SplitMix64{State: 0x7ea1}}
	in, want := payloadDir(t, 43, 500)
	p := profile480
	p.FPS = 30
	path, rep := encodeTest(t, EncodeOptions{Inputs: []string{in}, Profile: p})
	c, err := channel.Preset("tripod")
	if err != nil {
		t.Fatal(err)
	}
	c = c.Resize(1600, 900)
	rec := film(t, readRaw(t, path), 30, c, channel.Run{Captures: 6 * rep.Frames, Seed: 0x5eed}, false)
	g := prng.SplitMix64{State: 5}
	var noise []*video.Frame
	for range 2 {
		f := &video.Frame{W: 320, H: 240, Bits: 8, Y: make([]uint16, 320*240), Cb: make([]uint16, 160*120), Cr: make([]uint16, 160*120)}
		for _, pl := range [][]uint16{f.Y, f.Cb, f.Cr} {
			for i := range pl {
				pl[i] = uint16(g.Next() & 0xff)
			}
		}
		noise = append(noise, f)
	}
	var sum string
	for _, h := range want {
		sum = hex.EncodeToString(h[:])
	}
	entry := func(name, file, sum string) string {
		b, _ := json.Marshal(rdEntry{Name: name, Kind: "transfer", Recordings: []string{file}, SHA256: sum})
		return string(b)
	}
	dir := t.TempDir() // the first entry names its recording relative to the manifest's folder
	if err := os.Rename(rec, filepath.Join(dir, "rec.raw")); err != nil {
		t.Fatal(err)
	}
	rec = filepath.Join(dir, "rec.raw")
	manifest := `{"version": 1, "backend": "` + testSpec + `", "entries": [` + entry("Simulated, recording 1", "rec.raw", sum) + ", " +
		entry("Simulated, recording 1, wrong hash", rec, strings.Repeat("0", 64)) + ", " +
		entry("Noise", writeRawFrames(t, noise, 30), sum) + "]}"
	if err := os.WriteFile(filepath.Join(dir, rdManifestName), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := rdLoad(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []rdResult
	for _, e := range m.Entries {
		got = append(got, rdRun(context.Background(), dir, m.Backend, e, filepath.Join(t.TempDir(), "out")))
	}
	for _, r := range got {
		t.Log(r.row())
	}
	r := got[0]
	if !r.Pass || !strings.Contains(r.Detail, "SHA-256 as expected") || r.Wall <= 0 || r.Frames != rep.Frames || r.FramesSeen == 0 ||
		r.FramesSeen > r.Frames || r.Clean <= 0 || r.Clean > 1 || r.Used == 0 || r.Used >= r.Captures || r.Captures != int64(6*rep.Frames) ||
		r.Ahead <= 0 || r.Used+r.Ahead > r.Captures || r.Tail < 0 || r.Tail > time.Minute {
		t.Errorf("simulated recording: %+v", r)
	}
	// The report's margin agrees with the events': captures applied, of those recorded.
	if want := fmt.Sprintf("; the report: enough after %d of %d captures", r.Used, r.Captures); !strings.HasSuffix(r.Detail, want) {
		t.Errorf("detail %q, want it to end %q", r.Detail, want)
	}
	if row := r.row(); !strings.HasPrefix(row, "Simulated, recording 1 | transfer | PASS | ") ||
		!strings.Contains(row, " | none | ") || strings.Count(row, " | ") != strings.Count(rdHeader, " | ") {
		t.Errorf("row %q", row)
	}
	if r := got[1]; r.Pass || !strings.Contains(r.Detail, "want "+strings.Repeat("0", 64)) || r.Used == 0 {
		t.Errorf("wrong hash: %+v", r)
	}
	if r := got[2]; r.Pass || !strings.HasPrefix(r.Detail, "decode: ") || r.Used != 2 || r.Captures != 2 || r.Tail != -1 ||
		!strings.Contains(r.row(), " | FAIL | ") || !strings.Contains(r.row(), " | - | ") {
		t.Errorf("noise: %+v", r)
	}
}

// TestRealDeviceCalibration runs the harness's calibration path on a canned analysis: the
// expected recommendation and best established setting pass, and each one that differs is named;
// a calibration error fails with its warnings. The frames seen are counted once per step, not
// once per protection level.
func TestRealDeviceCalibration(t *testing.T) {
	step := func(inner uint8, seen int) calib.Step {
		return calib.Step{Measurement: calib.Measurement{Setting: calib.Setting{Rate: 30, Cell: 8, Mode: calib.ModeGray4, Inner: inner},
			Frames: 120, Seen: seen}, Passed: true}
	}
	fast := calib.Measurement{Setting: calib.Setting{Rate: 30, Cell: 8, Mode: calib.ModeGray4, Inner: calib.Fast}}
	normal := calib.Measurement{Setting: calib.Setting{Rate: 30, Cell: 8, Mode: calib.ModeGray4, Inner: calib.Normal}}
	a := &calib.Analysis{Plan: calib.Plan{Width: 3200, Height: 2000},
		Steps: []calib.Step{step(calib.Fast, 110), step(calib.Normal, 110), step(calib.Robust, 110),
			{Measurement: calib.Measurement{Setting: calib.Setting{Rate: 12, Cell: 8, Mode: calib.ModeGray4, Inner: calib.Fast}, Frames: 48, Seen: 48}}},
		Recommendation: calib.Recommendation{Measurement: fast, BytesPerSec: 262.4 * 1024, Measured: true},
		Established:    &calib.Recommendation{Measurement: normal, BytesPerSec: 215.6 * 1024, Standing: calib.EstablishedAt},
		Warnings:       []pipeline.Warning{{Code: calib.WarnClipping, Text: "clipped"}}}
	defer func(f func(context.Context, calib.AnalyzeConfig) (*calib.Analysis, error)) { analyze = f }(analyze)
	analyze = func(context.Context, calib.AnalyzeConfig) (*calib.Analysis, error) { return a, nil }
	want := &rdSetting{FPS: 30, Cell: 8, Mode: "gray4", Protection: "fast", KiBPerSec: 262.4, Measured: true}
	est := &rdSetting{FPS: 30, Cell: 8, Mode: "gray4", Protection: "normal", KiBPerSec: 215.6}
	e := rdEntry{Name: "Calibration", Kind: "calibration", Recordings: []string{"x"}, Recommendation: want, Established: est}
	r := rdRun(context.Background(), t.TempDir(), testSpec, e, "")
	if !r.Pass || r.Detail != "30 fps, cell 8, gray4 fast, 262.4 KiB/s, measured; established 30 fps, cell 8, gray4 normal, 215.6 KiB/s" ||
		r.FramesSeen != 158 || r.Frames != 168 || r.Clean != -1 || r.Tail != -1 || len(r.Warnings) != 1 || r.Warnings[0] != WarnClipping {
		t.Errorf("expected: %+v", r)
	}
	if row := r.row(); !strings.Contains(row, " | PASS | ") || !strings.Contains(row, " | 158 of 168 | - | ") || !strings.Contains(row, "Clipping") {
		t.Errorf("row %q", row)
	}
	e.Recommendation = &rdSetting{FPS: 30, Cell: 8, Mode: "gray4", Protection: "fast", KiBPerSec: 262.4} // not measured
	e.Established = &rdSetting{FPS: 30, Cell: 8, Mode: "gray4", Protection: "normal", KiBPerSec: 215.7}
	r = rdRun(context.Background(), t.TempDir(), testSpec, e, "")
	if r.Pass || !strings.Contains(r.Detail, "recommended 30 fps, cell 8, gray4 fast, 262.4 KiB/s, measured, want 30 fps, cell 8, gray4 fast, 262.4 KiB/s;") ||
		!strings.Contains(r.Detail, "established 30 fps, cell 8, gray4 normal, 215.6 KiB/s, want 30 fps, cell 8, gray4 normal, 215.7 KiB/s") {
		t.Errorf("differing: %+v", r)
	}
	for _, c := range []struct {
		kib  float64
		pass bool
	}{{262.44, true}, {262.36, true}, {262.46, false}, {262.34, false}} { // within 0.05 KiB/s
		e.Recommendation = &rdSetting{FPS: 30, Cell: 8, Mode: "gray4", Protection: "fast", KiBPerSec: c.kib, Measured: true}
		e.Established = est
		if r = rdRun(context.Background(), t.TempDir(), testSpec, e, ""); r.Pass != c.pass {
			t.Errorf("expected %.2f KiB/s against 262.4: %+v", c.kib, r)
		}
	}
	a.Established = nil
	e.Recommendation, e.Established = want, nil // the best established setting is not checked
	if r = rdRun(context.Background(), t.TempDir(), testSpec, e, ""); !r.Pass || !strings.HasSuffix(r.Detail, "; established none") {
		t.Errorf("unchecked established: %+v", r)
	}
	e.Established = est
	if r = rdRun(context.Background(), t.TempDir(), testSpec, e, ""); r.Pass || !strings.Contains(r.Detail, "established none, want") {
		t.Errorf("no established: %+v", r)
	}
	analyze = func(context.Context, calib.AnalyzeConfig) (*calib.Analysis, error) {
		return a, &calib.Error{Reason: calib.NothingPassed}
	}
	if r = rdRun(context.Background(), t.TempDir(), testSpec, e, ""); r.Pass || !strings.HasPrefix(r.Detail, "calibrate read: ") ||
		len(r.Warnings) != 1 || r.Warnings[0] != WarnClipping {
		t.Errorf("calibration error: %+v", r)
	}
}

// TestRealDeviceEvents: the harness's counts and tail from canned events, one recording and two:
// the captures applied are the last progress event's, those read ahead the finished event's
// beyond them, and the tail runs from the last progress event to the repair's start.
func TestRealDeviceEvents(t *testing.T) {
	t0 := time.Unix(1000, 0)
	ms := time.Millisecond
	for _, c := range []struct {
		name                  string
		events                []Event
		used, ahead, captures int64
		tail                  time.Duration
	}{
		{"one recording", []Event{
			{Stage: StageDecodeVideo, Kind: KindStarted, Total: 10},
			{Stage: StageDecodeVideo, Kind: KindProgress, Done: 4, Time: t0.Add(-time.Second)},
			{Stage: StageDecodeVideo, Kind: KindProgress, Done: 5, Time: t0},
			{Stage: StageDecodeVideo, Kind: KindFinished, Done: 7, Total: 10, Time: t0.Add(100 * ms)},
			{Stage: StageRepair, Kind: KindStarted, Time: t0.Add(300 * ms)},
		}, 5, 2, 10, 300 * ms},
		{"two recordings", []Event{
			{Stage: StageDecodeVideo, Kind: KindStarted, Total: 8},
			{Stage: StageDecodeVideo, Kind: KindProgress, Done: 8, Time: t0.Add(-time.Second)},
			{Stage: StageDecodeVideo, Kind: KindFinished, Done: 8, Total: 8, Time: t0.Add(-time.Second)},
			{Stage: StageDecodeVideo, Kind: KindStarted, Total: 10},
			{Stage: StageDecodeVideo, Kind: KindProgress, Done: 3, Time: t0},
			{Stage: StageDecodeVideo, Kind: KindFinished, Done: 6, Total: 10, Time: t0.Add(10 * ms)},
			{Stage: StageRepair, Kind: KindStarted, Time: t0.Add(50 * ms)},
		}, 11, 3, 18, 50 * ms},
		{"no repair", []Event{
			{Stage: StageDecodeVideo, Kind: KindStarted, Total: 4},
			{Stage: StageDecodeVideo, Kind: KindProgress, Done: 4, Time: t0},
			{Stage: StageDecodeVideo, Kind: KindFinished, Done: 4, Total: 4, Time: t0},
		}, 4, 0, 4, -1},
	} {
		var v rdEvents
		for _, e := range c.events {
			v.see(e)
		}
		r := rdResult{Tail: -1}
		v.fill(&r)
		if r.Used != c.used || r.Ahead != c.ahead || r.Captures != c.captures || r.Tail != c.tail {
			t.Errorf("%s: used %d, ahead %d, captures %d, tail %v; want %d, %d, %d, %v", c.name, r.Used, r.Ahead, r.Captures, r.Tail,
				c.used, c.ahead, c.captures, c.tail)
		}
	}
}

// TestRealDeviceSkips: TestRealDevice runs only when the realdevice task's QRVT_REALDEVICE=1,
// QRVT_RECORDINGS and the long tests are all set, outside GitHub Actions, and the folder holds a
// manifest; otherwise it skips, saying why. An exported QRVT_RECORDINGS alone, as the S2 pattern
// checks use it, does not pull it into a long run.
func TestRealDeviceSkips(t *testing.T) {
	dir := writeManifest(t, "{}")
	for _, c := range []struct {
		ci, realdevice, recordings string
		long                       bool
		reason                     string
	}{
		{"", "1", dir, true, ""},
		{"true", "1", dir, true, "never in CI"},
		{"", "", dir, true, realdeviceVar},
		{"", "0", dir, true, realdeviceVar},
		{"", "1", "", true, recordingsVar},
		{"", "1", dir, false, "long only"},
		{"", "1", t.TempDir(), true, rdManifestName},
	} {
		t.Setenv("GITHUB_ACTIONS", c.ci)
		t.Setenv(realdeviceVar, c.realdevice)
		t.Setenv(recordingsVar, c.recordings)
		got, reason := rdSkip(c.long)
		switch {
		case c.reason == "" && (reason != "" || got != dir):
			t.Errorf("%+v: %q, skipped: %s", c, got, reason)
		case c.reason != "" && !strings.Contains(reason, c.reason):
			t.Errorf("%+v: skipped %q, want a reason naming %q", c, reason, c.reason)
		}
	}
}
