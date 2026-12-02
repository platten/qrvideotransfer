package qrvt

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/platten/qrvideotransfer/internal/channel"
	"github.com/platten/qrvideotransfer/internal/prng"
	"github.com/platten/qrvideotransfer/internal/video"
)

var (
	updateTestVideos = flag.Bool("update-testvideos", false,
		"regenerate the committed clips of testdata/testvideos and their manifest (go run ./tools/dev testvideos)")
	testVideosOut = flag.String("testvideos-out", "",
		"also write every synthetic clip, committed or generated at test time, to this folder (go run ./tools/dev testvideos -o)")
)

// The synthetic "as filmed" clips of DESIGN.md section 15 (test videos): where the committed ones
// and their manifest live, and the size budget the committed set must fit (designer's ruling,
// 2026-11-30): 300 KB a clip and 2 MB in all, in decimal units.
const (
	testVideosDir      = "testdata/testvideos"
	testVideosManifest = testVideosDir + "/manifest.json"
	clipBudget         = 300_000
	clipsBudget        = 2_000_000
)

// The fixed inputs every clip films: one 500-byte file of pseudo-random bytes, with a fixed
// modification time and mode (payloadDir), encoded from a fixed session and outer order seed,
// shown as a 480 x 480 code of 4-pixel cells (120 x 120, the smallest grid the always-on filmed
// tests use).
const (
	clipPayloadSeed  = 0x7e57
	clipPayloadBytes = 500
	clipRandomSeed   = 0xc11b
	clipVideo        = 480
	clipCell         = 4
)

// clipSpec is one synthetic clip: a preset of the simulated camera, or `ideal` with one
// impairment, filmed from a fixed start for a whole number of passes of the loop, and recorded by
// x264 through the embedded engine.
type clipSpec struct {
	Name       string `json:"name"`
	Preset     string `json:"preset"`               // the simulator preset filmed with
	Impairment string `json:"impairment,omitempty"` // for `ideal` with one impairment: what it sets
	Modulation string `json:"modulation"`
	Protection string `json:"protection"`
	FPS        int    `json:"fps"`          // the display video's frame rate
	Camera     int    `json:"camera"`       // the camera's width and height, pixels
	Passes     int    `json:"passes"`       // passes of the loop filmed, plus 2 captures
	Bitrate    int    `json:"bitrate"`      // the recorder's bits per second
	Committed  bool   `json:"committed"`    // the clip is in testdata/testvideos; else generated at test time
	Always     bool   `json:"alwaysOnTest"` // the always-on test decodes it (committed clips only)

	impair func(*channel.Config)
}

// clipStart is where every clip starts filming: mid-loop, 0.6 of a display frame into code frame
// 1, so that each clip also starts mid-loop and off a frame boundary.
func clipStart(fps int) time.Duration { return 16 * time.Second / time.Duration(10*fps) }

// clipSeed is the simulator's seed for every clip.
const clipSeed = 0x5eed

// clipMods and clipProts name the modulations and protections the clips use.
var (
	clipMods  = map[string]Modulation{"bw": Gray2, "gray4": Gray4, "color": RGB8}
	clipProts = map[string]Protection{"fast": Fast, "normal": Normal, "robust": Robust}
)

// presetClip is one clip per simulator preset, on the preset's own camera settings but a camera of
// camera x camera pixels, at the preset's bits per camera pixel and frame (channel.Config.Resize).
func presetClip(name, preset, mod, prot string, fps, camera, passes int) clipSpec {
	return clipSpec{Name: name, Preset: preset, Modulation: mod, Protection: prot, FPS: fps, Camera: camera, Passes: passes}
}

// impairmentClip is `ideal` with one impairment: four greys `normal` at 30 fps filmed at 60 by a
// 908 x 908 camera (6.8 camera pixels per cell), recorded at tripod's bits per camera pixel and
// frame, since ideal's own recorder is lossless.
func impairmentClip(name, what string, f func(*channel.Config)) clipSpec {
	return clipSpec{Name: name, Preset: "ideal", Impairment: what, Modulation: "gray4", Protection: "normal", FPS: 30,
		Camera: 908, Passes: 1, impair: f}
}

// clipSpecs lists every synthetic clip, in the manifest's order: one per simulator preset, then
// one per single impairment, each at harsh's value except three (DESIGN.md section 15): the glare
// patch at the 5% section 15 asserts, blur at handheld's 1.5 (at harsh's 2.0 the clip falls short),
// and 10% dropped captures, so that the clip's 10 slots lose one.
func clipSpecs() []clipSpec {
	ms := func(v float64) time.Duration { return time.Duration(v * float64(time.Millisecond)) }
	specs := []clipSpec{
		presetClip("preset-ideal", "ideal", "gray4", "normal", 30, 908, 1),
		presetClip("preset-tripod", "tripod", "gray4", "normal", 30, 908, 1),
		presetClip("preset-handheld", "handheld", "gray4", "normal", 30, 1020, 1),
		presetClip("preset-handheld-g1", "handheld-g1", "gray4", "normal", 30, 1020, 1),
		presetClip("preset-budget-android", "budget-android", "bw", "normal", 12, 1020, 1),
		presetClip("preset-iphone-hdr", "iphone-hdr", "gray4", "normal", 30, 1020, 1),
		presetClip("preset-harsh", "harsh", "bw", "robust", 12, 1168, 3),
		impairmentClip("tilt", "tilt up to 25 degrees", func(c *channel.Config) { c.Geometry.Tilt = 25 }),
		impairmentClip("lens", "lens distortion k1 0.08", func(c *channel.Config) { c.Geometry.K1 = 0.08 }),
		impairmentClip("mirror", "mirrored left to right (a front camera)", func(c *channel.Config) { c.Geometry.Mirror = true }),
		impairmentClip("shake", "shake 8 pixels RMS", func(c *channel.Config) { c.Geometry.Shake = 8 }),
		impairmentClip("readout", "rolling readout 25 ms", func(c *channel.Config) { c.Timing.Readout = ms(25) }),
		impairmentClip("exposure", "exposure 16 ms", func(c *channel.Config) { c.Timing.Exposure = ms(16) }),
		impairmentClip("drops", "dropped captures 10%", func(c *channel.Config) { c.Timing.Drop = 0.10 }),
		impairmentClip("blur", "blur sigma 1.5 camera pixels", func(c *channel.Config) { c.Optics.Blur = 1.5 }),
		impairmentClip("noise", "noise sigma 8 code values", func(c *channel.Config) { c.Sensor.Noise = 8 }),
		impairmentClip("gamma", "gamma error 0.3", func(c *channel.Config) { c.Display.GammaError = 0.3 }),
		impairmentClip("white-balance", "white-balance shift 10%", func(c *channel.Config) { c.Sensor.WhiteBalance = 0.10 }),
		impairmentClip("vignette", "corner vignetting 25%", func(c *channel.Config) { c.Optics.Vignette = 0.25 }),
		impairmentClip("veil", "veiling glare 3% of white", func(c *channel.Config) { c.Optics.Veil = 0.03 }),
		impairmentClip("glare", "glare patch over 5% of the code", func(c *channel.Config) { c.Optics.Glare = 0.05 }),
		impairmentClip("fringe", "interference fringes 6 code values", func(c *channel.Config) { c.Sensor.Fringe = 6 }),
		impairmentClip("flicker", "backlight flicker 6%", func(c *channel.Config) { c.Display.FlickerAmp = 0.06 }),
	}
	for i := range specs {
		s := &specs[i]
		c := s.config()
		s.Bitrate = int(math.Round(c.Recorder.Bitrate * 1e6))
		s.Committed = committedClips[s.Name]
		s.Always = s.Name == alwaysClip
	}
	return specs
}

// committedClips are the clips committed to testdata/testvideos; every other clip is generated at
// test time. Every clip fits 300 KB but budget-android's (about 675 KB: black and white at its
// recorder's 17 Mbit/s for 1080p30) and harsh's (over 1 MB: three passes of a longer loop), and
// the whole set does not fit 2 MB, so the set is chosen: the four 8-bit presets that film at 60
// fps (ideal, tripod, handheld and the fitted handheld-g1), and the impairments that exercise the
// decoder's own paths rather than the soft bits alone: a mirrored capture (M5, simulated only),
// tilt, a long exposure's frame mixing, dropped captures and a glare patch. iphone-hdr's 10-bit
// HLG clip is generated: 10-bit recordings are outside version 1.
var committedClips = map[string]bool{
	"preset-ideal": true, "preset-tripod": true, "preset-handheld": true, "preset-handheld-g1": true,
	"mirror": true, "tilt": true, "exposure": true, "drops": true, "glare": true,
}

// alwaysClip is the committed clip the always-on test decodes: the preset fitted to a real phone.
const alwaysClip = "preset-handheld-g1"

// config returns the clip's simulated camera.
func (s clipSpec) config() channel.Config {
	c, err := channel.Preset(s.Preset)
	if err != nil {
		panic(err)
	}
	if c.Recorder.Bitrate == 0 { // ideal's recorder is lossless: record at tripod's bits per pixel
		tripod, _ := channel.Preset("tripod")
		c.Recorder.Bitrate = tripod.Recorder.Bitrate * float64(c.Geometry.Width*c.Geometry.Height) /
			float64(tripod.Geometry.Width*tripod.Geometry.Height)
	}
	if s.impair != nil {
		s.impair(&c)
	}
	return c.Resize(s.Camera, s.Camera)
}

// clipEntry is one clip's line in the manifest: its settings and what it is.
type clipEntry struct {
	clipSpec
	Captures int    `json:"captures"`
	Bytes    int64  `json:"bytes"`
	SHA256   string `json:"sha256"`
}

// clipManifest is testdata/testvideos/manifest.json.
type clipManifest struct {
	Comment    string      `json:"comment"`
	Payload    string      `json:"payload"`
	PayloadSHA string      `json:"payloadSha256"`
	Budget     [2]int      `json:"budgetBytes"` // per clip, and the committed set's total
	Committed  int64       `json:"committedBytes"`
	Clips      []clipEntry `json:"clips"`
}

const clipsComment = "Synthetic \"as filmed\" clips (DESIGN.md section 15, test videos): a fixed transfer, " +
	"filmed by the simulated camera and recorded by x264 through the embedded engine, all from fixed inputs and " +
	"seeds (go run ./tools/dev testvideos). Committed clips are in this folder; the others are generated at test " +
	"time. Every clip decodes to the payload named. A regeneration must give the same bytes " +
	"(TestTestVideosRegenerate, long only)."

// clipPayload writes the clips' payload and returns its folder and its file's SHA-256 by path.
func clipPayload(t testing.TB) (string, map[string][32]byte) {
	t.Helper()
	return payloadDir(t, clipPayloadSeed, clipPayloadBytes)
}

// codeFrames encodes the fixed payload at a clip's settings through the public API and the
// embedded engine, with one worker, and returns the display video's frames.
func codeFrames(t testing.TB, s clipSpec) []*video.Frame {
	t.Helper()
	in, _ := clipPayload(t)
	testRandom = &prngReader{prng.SplitMix64{State: clipRandomSeed}}
	defer func() { testRandom = nil }()
	out := filepath.Join(t.TempDir(), "code.mp4")
	p := Profile{Width: clipVideo, Height: clipVideo, Cell: clipCell, FPS: s.FPS, Modulation: clipMods[s.Modulation],
		Protection: clipProts[s.Protection], ParityPercent: 20}
	if _, err := Encode(context.Background(), EncodeOptions{Inputs: []string{in}, Output: out, Profile: p,
		Compression: CompressNone, Workers: 1, TempDir: t.TempDir()}); err != nil {
		t.Fatalf("%s: encode: %v", s.Name, err)
	}
	be, err := video.NewEmbedded(video.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return readFrames(t, be, out)
}

// makeClip films a clip to path and returns the number of captures recorded.
func makeClip(t testing.TB, s clipSpec, path string) int {
	t.Helper()
	frames := codeFrames(t, s)
	period := time.Second / time.Duration(s.FPS)
	for i, f := range frames {
		f.Index, f.PTS = i, time.Duration(i)*period
	}
	c := s.config()
	in := channel.Input{Frames: frames, Period: time.Duration(len(frames)) * period, Cell: clipCell}
	slots := s.Passes*len(frames)*c.Timing.FPS/s.FPS + 2
	be, err := video.NewEmbedded(video.Options{})
	if err != nil {
		t.Fatal(err)
	}
	cfg := video.EncodeConfig{FPS: c.Timing.FPS, Bitrate: s.Bitrate}
	r := channel.Run{Start: clipStart(s.FPS), Captures: slots, Seed: clipSeed, Workers: runtime.GOMAXPROCS(0),
		Codec: channel.Quantiser(0)} // x264 records instead of the stand-in
	var e video.Encoder
	n := 0
	err = channel.Simulate(context.Background(), in, c, r, func(f *video.Frame, _ *channel.Truth) error {
		if e == nil {
			cfg.Width, cfg.Height, cfg.BitDepth = f.W, f.H, int(f.Bits)
			var err error
			if e, err = be.NewEncoder(context.Background(), path, cfg); err != nil {
				return err
			}
		}
		n++
		return e.WriteFrame(f)
	})
	if err != nil {
		t.Fatalf("%s: %v", s.Name, err)
	}
	if e == nil {
		t.Fatalf("%s: no capture", s.Name)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	return n
}

// fileSHA returns a file's size and SHA-256.
func fileSHA(t testing.TB, path string) (int64, string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	return int64(len(b)), hex.EncodeToString(sum[:])
}

// readClipManifest reads testdata/testvideos/manifest.json.
func readClipManifest(t testing.TB) clipManifest {
	t.Helper()
	var m clipManifest
	b, err := os.ReadFile(testVideosManifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// clipPath is where a committed clip lives.
func clipPath(name string) string { return filepath.FromSlash(testVideosDir + "/" + name + ".mp4") }

// TestTestVideosManifest is the always-on check of the committed clips: the manifest lists exactly
// the clips clipSpecs defines, with the same settings; every committed clip is in the folder with
// the size and SHA-256 the manifest pins, and nothing else is; each is within 300 KB and the
// committed set within 2 MB.
func TestTestVideosManifest(t *testing.T) {
	m := readClipManifest(t)
	specs := clipSpecs()
	if len(m.Clips) != len(specs) {
		t.Fatalf("manifest lists %d clips, clipSpecs %d", len(m.Clips), len(specs))
	}
	_, payload := clipPayload(t)
	if len(payload) != 1 || m.Payload == "" || m.Budget != [2]int{clipBudget, clipsBudget} {
		t.Errorf("manifest payload %q, budget %v", m.Payload, m.Budget)
	}
	for p, h := range payload {
		if p != m.Payload || hex.EncodeToString(h[:]) != m.PayloadSHA {
			t.Errorf("payload %s %x, manifest %s %s", p, h, m.Payload, m.PayloadSHA)
		}
	}
	want := map[string]bool{"manifest.json": true}
	var total int64
	always := 0
	for i, s := range specs {
		e := m.Clips[i]
		if !sameJSON(e.clipSpec, s) {
			t.Errorf("clip %d: manifest %+v, clipSpecs %+v", i, e.clipSpec, s.withoutImpair())
		}
		if len(e.SHA256) != 64 || e.Bytes <= 0 || e.Captures <= 0 {
			t.Errorf("%s: %d captures, %d bytes, SHA-256 %q", e.Name, e.Captures, e.Bytes, e.SHA256)
		}
		if e.Bytes > clipBudget && e.Committed {
			t.Errorf("%s: %d bytes, over the %d-byte budget of a committed clip", e.Name, e.Bytes, clipBudget)
		}
		if e.Always && !e.Committed {
			t.Errorf("%s: the always-on test decodes committed clips only", e.Name)
		}
		if !e.Committed {
			continue
		}
		if e.Always {
			always++
		}
		want[e.Name+".mp4"] = true
		n, h := fileSHA(t, clipPath(e.Name))
		if n != e.Bytes || h != e.SHA256 {
			t.Errorf("%s: %d bytes, SHA-256 %s; manifest %d, %s", e.Name, n, h, e.Bytes, e.SHA256)
		}
		total += n
	}
	if total > clipsBudget || total != m.Committed {
		t.Errorf("committed clips: %d bytes (manifest %d), budget %d", total, m.Committed, clipsBudget)
	}
	if always < 1 {
		t.Error("no committed clip is decoded by the always-on test")
	}
	ents, err := os.ReadDir(filepath.FromSlash(testVideosDir))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range ents {
		if !want[d.Name()] {
			t.Errorf("%s/%s: not a committed clip of the manifest", testVideosDir, d.Name())
		}
		delete(want, d.Name())
	}
	for name := range want {
		t.Errorf("%s/%s: missing", testVideosDir, name)
	}
}

// withoutImpair returns s without its function, which the manifest cannot hold.
func (s clipSpec) withoutImpair() clipSpec {
	s.impair = nil
	return s
}

// sameJSON reports whether a and b have the same JSON encoding: the manifest's view of them.
func sameJSON(a, b any) bool {
	x, errX := json.Marshal(a)
	y, errY := json.Marshal(b)
	return errX == nil && errY == nil && string(x) == string(y)
}

// TestClipBudget: the budget check itself refuses a clip over 300 KB and a set over 2 MB.
func TestClipBudget(t *testing.T) {
	for _, c := range []struct {
		sizes []int64
		ok    bool
	}{
		{[]int64{clipBudget}, true},
		{[]int64{clipBudget + 1}, false},
		{[]int64{clipBudget, clipBudget, clipBudget, clipBudget, clipBudget, clipBudget, 200_000}, true},
		{[]int64{clipBudget, clipBudget, clipBudget, clipBudget, clipBudget, clipBudget, 200_001}, false},
	} {
		if got := withinBudget(c.sizes); got != c.ok {
			t.Errorf("%v: within budget %v, want %v", c.sizes, got, c.ok)
		}
	}
}

// withinBudget reports whether committed clips of the given sizes fit the budget.
func withinBudget(sizes []int64) bool {
	var total int64
	for _, n := range sizes {
		if n > clipBudget {
			return false
		}
		total += n
	}
	return total <= clipsBudget
}

// TestTestVideosRegenerate regenerates every clip, committed or generated at test time, from its
// fixed inputs and compares its size and SHA-256 with the manifest's (long only). With
// -update-testvideos it writes the committed clips and the manifest instead, committing in the
// order of clipSpecs every clip marked committed; with -testvideos-out it also writes every clip
// to that folder.
func TestTestVideosRegenerate(t *testing.T) {
	if !*updateTestVideos && *testVideosOut == "" && os.Getenv("QRVT_LONG_TESTS") != "1" {
		t.Skip("long test: QRVT_LONG_TESTS=1")
	}
	if raceEnabled {
		t.Skip("too slow under the race detector")
	}
	_, payload := clipPayload(t)
	var m clipManifest
	if !*updateTestVideos {
		m = readClipManifest(t)
	}
	dir := t.TempDir()
	var entries []clipEntry
	var committed int64
	var sizes []int64
	for i, s := range clipSpecs() {
		path := filepath.Join(dir, s.Name+".mp4")
		t0 := time.Now()
		n := makeClip(t, s, path)
		size, sum := fileSHA(t, path)
		t.Logf("%s: %d captures, %d bytes, SHA-256 %s, %.1f s", s.Name, n, size, sum, time.Since(t0).Seconds())
		e := clipEntry{clipSpec: s.withoutImpair(), Captures: n, Bytes: size, SHA256: sum}
		entries = append(entries, e)
		if *testVideosOut != "" {
			copyFile(t, path, filepath.Join(*testVideosOut, s.Name+".mp4"))
		}
		if s.Committed {
			committed += size
			sizes = append(sizes, size)
			if *updateTestVideos {
				copyFile(t, path, clipPath(s.Name))
			}
		}
		if *updateTestVideos {
			continue
		}
		if i >= len(m.Clips) {
			t.Errorf("%s: not in the manifest", s.Name)
		} else if !sameJSON(m.Clips[i], e) {
			t.Errorf("%s: regenerated %+v; manifest %+v", s.Name, e, m.Clips[i])
		}
	}
	if !withinBudget(sizes) {
		t.Errorf("the committed clips %v do not fit the budget", sizes)
	}
	if !*updateTestVideos {
		return
	}
	m = clipManifest{Comment: clipsComment, Budget: [2]int{clipBudget, clipsBudget}, Committed: committed, Clips: entries}
	for p, h := range payload {
		m.Payload, m.PayloadSHA = p, hex.EncodeToString(h[:])
	}
	b, err := json.MarshalIndent(m, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.FromSlash(testVideosDir), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.FromSlash(testVideosManifest), append(b, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

// copyFile copies src to dst, creating dst's folder.
func copyFile(t testing.TB, src, dst string) {
	t.Helper()
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, b, 0o600); err != nil { //nolint:gosec // G703: the developer names the folder (-testvideos-out)
		t.Fatal(err)
	}
}

// TestTestVideosDecode decodes clips through the public Decode, with the default backend, and
// checks the file each gives against the payload's SHA-256: always on, the committed clips marked
// for it; long only, every committed clip and every clip generated at test time. It checks no
// generated clip's own bytes: only TestTestVideosRegenerate does. Skipped under the race detector.
func TestTestVideosDecode(t *testing.T) {
	if raceEnabled {
		// 13.5 s under the race detector locally, against 1.9 s without; the decode path's
		// concurrency is covered by the pipeline's own race tests.
		t.Skip("asserted in the non-race test step")
	}
	long := os.Getenv("QRVT_LONG_TESTS") == "1"
	m := readClipManifest(t)
	_, want := clipPayload(t)
	for _, e := range m.Clips {
		t.Run(e.Name, func(t *testing.T) {
			if !e.Always && !long {
				t.Skip("long test: QRVT_LONG_TESTS=1")
			}
			path := clipPath(e.Name)
			if !e.Committed {
				s := specByName(t, e.Name)
				path = filepath.Join(t.TempDir(), e.Name+".mp4")
				makeClip(t, s, path)
			}
			out := filepath.Join(t.TempDir(), "out")
			rep, err := Decode(context.Background(), DecodeOptions{Recordings: []string{path}, OutputDir: out})
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			sameFiles(t, out, want)
			t.Logf("%d captures read of %d, clean %.3f, %d of %d frames seen", rep.Captures, e.Captures,
				rep.CleanFraction, rep.FramesSeen, rep.FramesTotal)
		})
	}
}

// specByName returns the clip clipSpecs names name.
func specByName(t testing.TB, name string) clipSpec {
	t.Helper()
	specs := clipSpecs()
	i := slices.IndexFunc(specs, func(s clipSpec) bool { return s.Name == name })
	if i < 0 {
		t.Fatalf("no clip %q", name)
	}
	return specs[i]
}

// TestClipSpecs: the clips are one per simulator preset, then one per impairment, with distinct
// names, and each is a setting the encoder accepts.
func TestClipSpecs(t *testing.T) {
	specs := clipSpecs()
	var presets []string
	names := map[string]bool{}
	for _, s := range specs {
		if names[s.Name] || strings.ContainsAny(s.Name, `/\ .`) {
			t.Errorf("clip name %q repeated or not a plain file name", s.Name)
		}
		names[s.Name] = true
		if s.Impairment == "" {
			presets = append(presets, s.Preset)
		} else if s.Preset != "ideal" || s.impair == nil {
			t.Errorf("%s: an impairment clip is ideal with one change", s.Name)
		}
		if _, ok := clipMods[s.Modulation]; !ok {
			t.Errorf("%s: modulation %q", s.Name, s.Modulation)
		}
		if _, ok := clipProts[s.Protection]; !ok {
			t.Errorf("%s: protection %q", s.Name, s.Protection)
		}
		if c := s.config(); c.Timing.FPS < 2*s.FPS || s.Bitrate <= 0 {
			t.Errorf("%s: camera at %d fps against a %d fps display, bitrate %d", s.Name, c.Timing.FPS, s.FPS, s.Bitrate)
		}
	}
	if !slices.Equal(presets, channel.Presets()) {
		t.Errorf("preset clips %v, want one per preset %v", presets, channel.Presets())
	}
	ideal, _ := channel.Preset("ideal")
	for _, s := range specs {
		if s.impair == nil {
			continue
		}
		c := ideal
		s.impair(&c)
		if fmt.Sprint(c) == fmt.Sprint(ideal) {
			t.Errorf("%s: the impairment changes nothing", s.Name)
		}
	}
}
