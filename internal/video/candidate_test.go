package video

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// candidateEnv names a rebuilt engine module, a gzipped ffmpreg.wasm.gz such as
// tools/ffmpreg/build.sh writes, for TestCandidateEngine to compare with the embedded one.
const candidateEnv = "QRVT_ENGINE_CANDIDATE"

// TestCandidateEngine compares a rebuilt engine module (QRVT_ENGINE_CANDIDATE) with the embedded
// one before it may replace it (DESIGN.md section 12, SECURITY.md section 8). It is skipped unless
// the variable is set; the ffmpreg-rebuild workflow sets it to the module it built, and pointing it
// at internal/video/ffmpreg.wasm.gz itself must pass.
//
// It reports the modules' compressed and decompressed sizes; requires the same imported and
// exported functions and memories, and the same -buildconf; reports differences in -version,
// -encoders, -decoders, -demuxers and -muxers; runs the behaviour tests on the candidate
// (encodeOutput, loopback, sandboxRead, sandboxWrite, hostileFiles, codecWhitelistEnforced);
// requires the committed test videos to decode to the same frames, byte for byte, at the same
// timestamps (the first candidateFrames of each, or with QRVT_ENGINE_CANDIDATE_ALL_FRAMES=1 every
// frame of every clip but those in candidateExcluded); and reports the x264 output of each, with
// its SHA-256.
func TestCandidateEngine(t *testing.T) {
	path := os.Getenv(candidateEnv)
	if path == "" {
		t.Skip(candidateEnv + " is not set: no rebuilt engine module to compare")
	}
	gz, err := os.ReadFile(path) //nolint:gosec // a path the tester gives
	if err != nil {
		t.Fatal(err)
	}
	mod, err := gunzip(gz)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	ours, err := engineWasm()
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(mod)
	t.Logf("embedded:  %d bytes gzipped, %d bytes, SHA-256 %s", len(engineGz), len(ours), EngineSHA256)
	t.Logf("candidate: %d bytes gzipped, %d bytes, SHA-256 %x", len(gz), len(mod), sum)

	cand, err := newEngineFrom(t.Context(), "", true, mod)
	if err != nil {
		t.Fatalf("compiling the candidate: %v", err)
	}
	t.Cleanup(func() { _ = cand.rt.Close(t.Context()) })
	emb := engineFor(t)

	t.Run("interface", func(t *testing.T) {
		for _, d := range interfaceDiff(emb.cm, cand.cm) {
			t.Error(d)
		}
	})

	t.Run("build", func(t *testing.T) {
		if want, have := engineOutput(t, emb, "-buildconf"), engineOutput(t, cand, "-buildconf"); want != have {
			t.Errorf("-buildconf differs:\nembedded:\n%s\ncandidate:\n%s", want, have)
		}
		// The version string: a rebuilt module's must name the pinned ffmpeg version (its archive
		// carries a VERSION file); the embedded module, told apart by its SHA-256, is only reported.
		want, have := engineOutput(t, emb, "-version"), engineOutput(t, cand, "-version")
		if fmt.Sprintf("%x", sum) == EngineSHA256 {
			t.Logf("-version (the embedded module; reported only):\n%s", have)
		} else {
			v, err := pinnedFFmpegVersion()
			if err != nil {
				t.Fatal(err)
			}
			if err := checkCandidateVersion(have, v); err != nil {
				t.Error(err)
			}
			if want != have {
				t.Logf("-version differs from the embedded module's (a known, intended difference):\nembedded:\n%s\ncandidate:\n%s", want, have)
			}
		}
		for _, list := range []string{"-encoders", "-decoders", "-demuxers", "-muxers"} {
			embList, candList := strings.Split(engineOutput(t, emb, list), "\n"), strings.Split(engineOutput(t, cand, list), "\n")
			extra, missing := diffSets(embList, candList)
			if bad := unlistedDiffs(embList, candList, candidateListAllowed[list]); len(bad) > 0 {
				t.Errorf("%s differ (the candidate adds %q and lacks %q); not allowed: %q", list, extra, missing, bad)
			} else if len(extra)+len(missing) > 0 {
				t.Logf("%s differ, as allowed: the candidate adds %q and lacks %q", list, extra, missing)
			} else {
				t.Logf("%s: the same", list)
			}
		}
	})

	b := &Embedded{ff{r: cand}}
	t.Run("behaviour", func(t *testing.T) {
		t.Run("EncodeOutput", func(t *testing.T) { encodeOutput(t, b) })
		t.Run("DigitalLoopback", func(t *testing.T) { loopback(t, b, b) })
		t.Run("SandboxRead", func(t *testing.T) { sandboxRead(t, cand) })
		t.Run("SandboxWrite", func(t *testing.T) { sandboxWrite(t, cand) })
		t.Run("HostileFiles", func(t *testing.T) { hostileFiles(t, b) })
		t.Run("CodecWhitelistEnforced", func(t *testing.T) { codecWhitelistEnforced(t, b) })
	})

	t.Run("decode", func(t *testing.T) {
		clips, frames, excluded := candidateClips(os.Getenv(candidateAllFramesEnv) == "1")
		if len(clips) == 0 {
			t.Fatal("no committed test videos")
		}
		if frames == 0 {
			t.Logf("comparing every frame of %d clips (%s=1)", len(clips), candidateAllFramesEnv)
		} else {
			t.Logf("comparing the first %d frames of %d clips (every frame: %s=1)", frames, len(clips), candidateAllFramesEnv)
		}
		for name, why := range excluded {
			t.Logf("%s not compared: %s", name, why)
		}
		for _, c := range clips {
			want, have := frameHashes(t, emb, c, frames), frameHashes(t, cand, c, frames)
			if want != have {
				t.Errorf("%s decodes differently:\nembedded:\n%s\ncandidate:\n%s", filepath.Base(c), want, have)
				continue
			}
			t.Logf("%s: %d frames, the same bytes at the same timestamps", filepath.Base(c), strings.Count(want, "\n")-strings.Count("\n"+want, "\n#"))
		}
	})

	t.Run("x264", func(t *testing.T) {
		for _, e := range []struct {
			name string
			b    *Embedded
		}{{"embedded", &Embedded{ff{r: emb}}}, {"candidate", b}} {
			p := filepath.Join(t.TempDir(), "code.mp4")
			encodeCode(t, e.b, p, 640, 480, 4, 12, 4)
			data, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			sei := "no x264 SEI"
			if i := bytes.Index(data, []byte("x264 - core")); i >= 0 {
				s := data[i:]
				if j := bytes.Index(s, []byte(" - options")); j >= 0 {
					s = s[:j]
				}
				sei = string(s[:min(len(s), 200)])
			}
			t.Logf("%s: %d bytes, SHA-256 %x; %s", e.name, len(data), sha256.Sum256(data), sei)
		}
	})
}

// TestCandidateClipSelection: TestCandidateEngine's decode comparison takes every committed test
// video and its first candidateFrames frames by default; with every frame asked for
// (QRVT_ENGINE_CANDIDATE_ALL_FRAMES=1), it takes every frame of every clip except those excluded,
// each excluded clip with its reason. It needs no engine.
func TestCandidateClipSelection(t *testing.T) {
	all, err := filepath.Glob(clip("*.m[kp][v4]"))
	if err != nil || len(all) == 0 {
		t.Fatalf("no committed test videos: %v", err)
	}
	clips, frames, excluded := candidateClips(false)
	if !slices.Equal(clips, all) || frames != candidateFrames || len(excluded) != 0 {
		t.Errorf("default: %q, %d frames, excluded %v; want every clip, %d frames, none excluded", clips, frames, excluded, candidateFrames)
	}
	clips, frames, excluded = candidateClips(true)
	if frames != 0 || slices.Contains(clips, clip("skip.mkv")) || len(clips) != len(all)-1 ||
		!strings.Contains(excluded["skip.mkv"], "ten minutes") {
		t.Errorf("all frames: %q, %d frames, excluded %v; want every clip but skip.mkv, all frames, skip.mkv's reason", clips, frames, excluded)
	}
}

// candidateListAllowed are the differences between the embedded module's and a candidate's
// -encoders, -decoders, -demuxers and -muxers lines that TestCandidateEngine accepts, each line
// with its reason. Any other difference fails: a candidate that adds a decoder or demuxer widens
// what a recording can reach. Empty: the rebuild keeps upstream's library set.
var candidateListAllowed = map[string]map[string]string{}

// unlistedDiffs returns the lines in only one of want and have that allow does not name, sorted.
func unlistedDiffs(want, have []string, allow map[string]string) []string {
	extra, missing := diffSets(want, have)
	var bad []string
	for _, l := range append(extra, missing...) {
		if _, ok := allow[l]; !ok {
			bad = append(bad, l)
		}
	}
	slices.Sort(bad)
	return bad
}

// interfaceDiff compares two compiled modules' imported and exported functions and memories, as
// sorted lists (a duplicate counts), and describes each difference.
func interfaceDiff(a, b wazero.CompiledModule) []string {
	var out []string
	for _, c := range []struct {
		what       string
		want, have []string
	}{
		{"imported functions", funcDefs(a.ImportedFunctions()), funcDefs(b.ImportedFunctions())},
		{"exported functions", funcDefs(mapValues(a.ExportedFunctions())), funcDefs(mapValues(b.ExportedFunctions()))},
		{"imported memories", memDefs(a.ImportedMemories()), memDefs(b.ImportedMemories())},
		{"exported memories", memDefs(mapValues(a.ExportedMemories())), memDefs(mapValues(b.ExportedMemories()))},
	} {
		slices.Sort(c.want)
		slices.Sort(c.have)
		if !slices.Equal(c.want, c.have) {
			extra, missing := diffSets(c.want, c.have)
			out = append(out, fmt.Sprintf("%s differ: %d against %d; the candidate adds %q and lacks %q",
				c.what, len(c.want), len(c.have), extra, missing))
		}
	}
	return out
}

// pinnedFFmpegVersion reads ffmpeg's pinned version (its tag) from tools/ffmpreg/pins.
func pinnedFFmpegVersion() (string, error) {
	b, err := os.ReadFile(filepath.Join("..", "..", "tools", "ffmpreg", "pins"))
	if err != nil {
		return "", err
	}
	for l := range strings.Lines(string(b)) {
		if f := strings.Fields(l); len(f) >= 3 && f[0] == "ffmpeg" {
			return f[2], nil
		}
	}
	return "", errors.New("tools/ffmpreg/pins has no ffmpeg entry")
}

// checkCandidateVersion requires a rebuilt module's -version output to name the pinned version:
// "ffmpeg version <pinned> " at its start.
func checkCandidateVersion(out, pinned string) error {
	if !strings.HasPrefix(out, "ffmpeg version "+pinned+" ") {
		first, _, _ := strings.Cut(out, "\n")
		return fmt.Errorf("the candidate's -version reads %q, want ffmpeg version %s", first, pinned)
	}
	return nil
}

// gunzip decompresses a gzipped module.
func gunzip(b []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(zr)
}

func mapValues[V any](m map[string]V) []V {
	var out []V
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// funcDefs describes functions by import, export names and signature.
func funcDefs(defs []api.FunctionDefinition) []string {
	var out []string
	for _, d := range defs {
		mod, name, imported := d.Import()
		out = append(out, fmt.Sprintf("import=%v %s.%s export=%q params=%v results=%v",
			imported, mod, name, d.ExportNames(), d.ParamTypes(), d.ResultTypes()))
	}
	return out
}

// memDefs describes memories by import, export names and limits.
func memDefs(defs []api.MemoryDefinition) []string {
	var out []string
	for _, d := range defs {
		mod, name, imported := d.Import()
		maxPages, hasMax := d.Max()
		out = append(out, fmt.Sprintf("import=%v %s.%s export=%q min=%d max=%d/%v",
			imported, mod, name, d.ExportNames(), d.Min(), maxPages, hasMax))
	}
	return out
}

// diffSets returns the lines of have not in want, and of want not in have, sorted; blank lines are
// ignored.
func diffSets(want, have []string) (extra, missing []string) {
	for _, h := range have {
		if strings.TrimSpace(h) != "" && !slices.Contains(want, h) {
			extra = append(extra, h)
		}
	}
	for _, w := range want {
		if strings.TrimSpace(w) != "" && !slices.Contains(have, w) {
			missing = append(missing, w)
		}
	}
	slices.Sort(extra)
	slices.Sort(missing)
	return extra, missing
}

// engineOutput runs the engine's ffmpeg with one informational option and returns what it prints.
func engineOutput(t *testing.T, e *engine, opt string) string {
	t.Helper()
	var out bytes.Buffer
	err := run(t.Context(), e, job{prog: "ffmpeg", stdout: &out, progress: progReads,
		args: func(string, string) []string { return []string{"-hide_banner", opt} }})
	if err != nil {
		t.Fatalf("ffmpeg %s: %v", opt, err)
	}
	return strings.TrimSpace(out.String())
}

// candidateFrames is how many frames of each committed test video TestCandidateEngine compares by
// default: every frame of the HEVC clips, and the first of the skip-picture clips, which qrvt
// refuses, and whose full decode in the engine had not finished after ten minutes when tried.
const candidateFrames = 48

// candidateAllFramesEnv, set to 1, has TestCandidateEngine compare every frame of every committed
// test video but those in candidateExcluded (designer's ruling, M8 PR 2c).
const candidateAllFramesEnv = "QRVT_ENGINE_CANDIDATE_ALL_FRAMES"

// candidateExcluded are the committed test videos not compared in full, by file name, each with its
// reason.
var candidateExcluded = map[string]string{
	"skip.mkv": "its full decode is the hostile case and does not finish in ten minutes",
}

// candidateClips returns the committed test videos TestCandidateEngine decodes, how many frames of
// each (0 for every frame), and the clips left out with their reasons.
func candidateClips(allFrames bool) (clips []string, frames int, excluded map[string]string) {
	all, _ := filepath.Glob(clip("*.m[kp][v4]"))
	if !allFrames {
		return all, candidateFrames, nil
	}
	excluded = map[string]string{}
	for _, c := range all {
		if why, ok := candidateExcluded[filepath.Base(c)]; ok {
			excluded[filepath.Base(c)] = why
			continue
		}
		clips = append(clips, c)
	}
	return clips, 0, excluded
}

// frameHashes decodes the first frames video frames of a file (every frame for 0) with engine e and
// returns ffmpeg's framehash listing: each frame's timestamp, duration, size and SHA-256, without
// the line naming the software version.
func frameHashes(t *testing.T, e *engine, path string, frames int) string {
	t.Helper()
	var out bytes.Buffer
	err := run(t.Context(), e, job{prog: "ffmpeg", input: path, stdout: &out, progress: progOutput,
		args: func(in, _ string) []string {
			args := []string{"-v", "error", "-i", in, "-map", "0:v:0"}
			if frames > 0 {
				args = append(args, "-frames:v", fmt.Sprint(frames))
			}
			return append(args, "-f", "framehash", "-hash", "sha256", "pipe:1")
		}})
	if err != nil {
		t.Fatalf("%s: %v", filepath.Base(path), err)
	}
	var keep []string
	for l := range strings.Lines(out.String()) {
		if !strings.HasPrefix(l, "#software") {
			keep = append(keep, l)
		}
	}
	return strings.Join(keep, "")
}
