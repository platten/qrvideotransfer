package video

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
// requires every committed test video to decode to the same frames, byte for byte, at the same
// timestamps; and reports the x264 output of each, with its SHA-256.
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
		for _, c := range []struct {
			what       string
			want, have []string
		}{
			{"imported functions", funcDefs(emb.cm.ImportedFunctions()), funcDefs(cand.cm.ImportedFunctions())},
			{"exported functions", funcDefs(mapValues(emb.cm.ExportedFunctions())), funcDefs(mapValues(cand.cm.ExportedFunctions()))},
			{"imported memories", memDefs(emb.cm.ImportedMemories()), memDefs(cand.cm.ImportedMemories())},
			{"exported memories", memDefs(mapValues(emb.cm.ExportedMemories())), memDefs(mapValues(cand.cm.ExportedMemories()))},
		} {
			if extra, missing := diffSets(c.want, c.have); len(extra)+len(missing) > 0 {
				t.Errorf("%s differ: the candidate adds %q and lacks %q", c.what, extra, missing)
			}
		}
	})

	t.Run("build", func(t *testing.T) {
		if want, have := engineOutput(t, emb, "-buildconf"), engineOutput(t, cand, "-buildconf"); want != have {
			t.Errorf("-buildconf differs:\nembedded:\n%s\ncandidate:\n%s", want, have)
		}
		if want, have := engineOutput(t, emb, "-version"), engineOutput(t, cand, "-version"); want != have {
			t.Logf("-version differs (reported only):\nembedded:\n%s\ncandidate:\n%s", want, have)
		}
		for _, list := range []string{"-encoders", "-decoders", "-demuxers", "-muxers"} {
			extra, missing := diffSets(strings.Split(engineOutput(t, emb, list), "\n"), strings.Split(engineOutput(t, cand, list), "\n"))
			if len(extra)+len(missing) > 0 {
				t.Logf("%s differ (reported only): the candidate adds %q and lacks %q", list, extra, missing)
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
		clips, err := filepath.Glob(clip("*.m[kp][v4]"))
		if err != nil || len(clips) == 0 {
			t.Fatalf("no committed test videos: %v", err)
		}
		for _, c := range clips {
			want, have := frameHashes(t, emb, c), frameHashes(t, cand, c)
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
			data, err := os.ReadFile(p) //nolint:gosec // test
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

// candidateFrames is how many frames of each committed test video TestCandidateEngine compares: every
// frame of the HEVC clips, and the first of the skip-picture clips, which qrvt refuses, and whose
// full decode in the engine had not finished after ten minutes when tried.
const candidateFrames = 48

// frameHashes decodes up to candidateFrames video frames of a file with engine e and returns
// ffmpeg's framehash listing: each frame's timestamp, duration, size and SHA-256, without the line
// naming the software version.
func frameHashes(t *testing.T, e *engine, path string) string {
	t.Helper()
	var out bytes.Buffer
	err := run(t.Context(), e, job{prog: "ffmpeg", input: path, stdout: &out, progress: progOutput,
		args: func(in, _ string) []string {
			return []string{"-v", "error", "-i", in, "-map", "0:v:0", "-frames:v", fmt.Sprint(candidateFrames),
				"-f", "framehash", "-hash", "sha256", "pipe:1"}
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
