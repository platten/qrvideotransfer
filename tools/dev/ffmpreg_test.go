package main

// Tests of tools/ffmpreg, the rebuild of the embedded ffmpeg module from pinned sources (SECURITY.md
// section 8, DESIGN.md section 12), and of the workflow that runs it, ffmpreg-rebuild.yml.

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// unpinned is the placeholder for a pin not yet recorded.
const unpinned = "TO-BE-PINNED"

// ffmpregDir is tools/ffmpreg, from this package's directory.
var ffmpregDir = filepath.Join("..", "ffmpreg")

// ffmpregInputs are the inputs of go-ffmpreg v0.6.22's build, which tools/ffmpreg keeps whole: the
// base image, binaryen, and the libraries its build scripts build (DESIGN.md section 12).
var ffmpregInputs = []string{"aom", "binaryen", "ffmpeg", "lame", "opus", "opus-model", "png", "vpx", "wasi-sdk", "webp", "x264", "zlib"}

// pin is one entry of tools/ffmpreg/pins.
type pin = ffmpregPin

// readPins parses tools/ffmpreg/pins with parsePins, as the ffmpreg-pins task does.
func readPins(t *testing.T) []pin {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(ffmpregDir, "pins"))
	if err != nil {
		t.Fatal(err)
	}
	pins, err := parsePins(b)
	if err != nil {
		t.Fatal(err)
	}
	return pins
}

// TestParsePins: an entry is five fields and an optional note, the rest of the line; # starts a
// comment; fewer than five fields is an error.
func TestParsePins(t *testing.T) {
	got, err := parsePins([]byte("# head\n\na file 1 https://x/a.tgz " + unpinned + " first fetch, no upstream checksum\n" +
		"b git-tag v1 https://x/b " + unpinned + " # a comment\n"))
	want := []pin{
		{name: "a", kind: "file", version: "1", url: "https://x/a.tgz", pin: unpinned, note: "first fetch, no upstream checksum", line: 3},
		{name: "b", kind: "git-tag", version: "v1", url: "https://x/b", pin: unpinned, line: 4},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("parsePins = %+v, %v; want %+v", got, err, want)
	}
	if _, err := parsePins([]byte("a file 1 https://x/a.tgz\n")); err == nil {
		t.Error("a four-field entry was accepted")
	}
}

// TestFfmpregSourcesPinned: every source is pinned (recorded on 2026-12-09); only the base image's
// digest may still be the placeholder, while it waits on the owner's answer about container
// builds. A filled git-tag pin's note names its tag as a peeled commit, and a filled download's
// note gives its size, or says it is not yet fetched (a hash named by upstream, pinned before the
// first fetch). opus's autogen.sh downloads a model unless it is already in place: it is pinned as
// opus-model, at the hash opus names, and build_opus.sh puts it where download_model.sh looks for
// it before autogen.sh runs.
func TestFfmpregSourcesPinned(t *testing.T) {
	pins := readPins(t)
	for _, p := range pins {
		switch {
		case p.kind == "image":
		case strings.Contains(p.pin, unpinned):
			t.Errorf("pins line %d: %s is still %s", p.line, p.name, unpinned)
		case p.kind == "git-tag" && !strings.Contains(p.note, "tag "+p.version+", peeled commit"):
			t.Errorf("pins line %d: %s's note %q does not name tag %s as a peeled commit", p.line, p.name, p.note, p.version)
		case p.kind == "file" && !regexp.MustCompile(`\b\d+ bytes\b|not yet fetched`).MatchString(p.note):
			t.Errorf("pins line %d: %s's note %q gives no size", p.line, p.name, p.note)
		}
	}
	i := slices.IndexFunc(pins, func(p pin) bool { return p.name == "opus-model" })
	if i < 0 {
		t.Fatal("pins has no opus-model: opus's autogen.sh would download its model in the build")
	}
	m := pins[i]
	if m.kind != "file" || m.url != "https://media.xiph.org/opus/models/opus_data-"+m.pin+".tar.gz" ||
		!strings.Contains(m.note, "hash named by opus v1.6.1's autogen.sh:12") ||
		!strings.Contains(m.note, "fetched 2026-12-09, 134674421 bytes, matched") {
		t.Errorf("opus-model is %+v; want the file opus v1.6.1's autogen.sh names, at its hash", m)
	}
	b, err := os.ReadFile(filepath.Join(ffmpregDir, "build_opus.sh"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	cp := strings.Index(s, "cp /sources/opus-model.tar.gz /opus/opus_data-"+m.pin+".tar.gz\n")
	if gen := strings.Index(s, "./autogen.sh"); cp < 0 || gen < 0 || cp > gen {
		t.Errorf("build_opus.sh does not copy /sources/opus-model.tar.gz to /opus/opus_data-%s.tar.gz before ./autogen.sh", m.pin)
	}
}

// TestCheckPinsSkipsComments: check-pins reads tools/ffmpreg/pins' entries, not its comments: a
// comment naming the placeholder does not refuse a release, while an entry still holding it does.
func TestCheckPinsSkipsComments(t *testing.T) {
	p := filepath.Join(t.TempDir(), "pins")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("# A pin not yet recorded is the placeholder " + unpinned + ".\n" +
		"a file 1 https://x/a.tgz " + strings.Repeat("0", 64) + " note # " + unpinned + " in a trailing comment\n")
	if err := checkPins(p, nil); err != nil {
		t.Errorf("comments naming the placeholder refused: %v", err)
	}
	write("# head\nb git-tag v1 https://x/b " + unpinned + " tag v1\n")
	if err := checkPins(p, nil); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("an entry holding the placeholder gave %v, want a refusal naming line 2", err)
	}
}

// TestFfmpregPatchStepChecked: build_ffmpeg.sh applies ffmpeg.patch with patch, checks patch's exit
// status itself, and then checks that every file the patch creates exists, each failing the build
// with a message (designer's ruling, M8 PR 2c, when patch was unconfirmed; the first builds, on
// 2026-12-10, applied it).
func TestFfmpregPatchStepChecked(t *testing.T) {
	p, err := os.ReadFile(filepath.Join(ffmpregDir, "ffmpeg.patch"))
	if err != nil {
		t.Fatal(err)
	}
	var created []string
	ls := lines(p)
	for i, l := range ls {
		if strings.HasPrefix(l, "new file mode") && i > 0 {
			if f := strings.Fields(ls[i-1]); len(f) == 4 && f[0] == "diff" {
				created = append(created, strings.TrimPrefix(f[3], "b/"))
			}
		}
	}
	if len(created) != 2 {
		t.Fatalf("ffmpeg.patch creates %q, want its two new files", created)
	}
	b, err := os.ReadFile(filepath.Join(ffmpregDir, "build_ffmpeg.sh"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	// No fuzz and no backup files (review addendum A1): patch may not apply a hunk with fuzz, as git
	// apply would not have, and any reject or backup file left behind fails the build.
	if !regexp.MustCompile(`(?m)^patch -p1 --forward --fuzz=0 --no-backup-if-mismatch < /ffmpeg\.patch \|\| \{ echo '[^']+' >&2; exit 1; \}$`).MatchString(s) {
		t.Error("build_ffmpeg.sh does not apply the patch with --fuzz=0 --no-backup-if-mismatch, failing with a message when patch exits non-zero")
	}
	if !regexp.MustCompile(`(?m)^\[ -z "\$\(find \. -name '\*\.rej' -o -name '\*\.orig'\)" \] \|\| \{ echo '[^']+' >&2; exit 1; \}$`).MatchString(s) {
		t.Error("build_ffmpeg.sh does not fail on a *.rej or *.orig file left by patch")
	}
	for _, f := range created {
		re := `(?m)^\[ -f ` + regexp.QuoteMeta(f) + ` \] \|\| \{ echo '[^']+' >&2; exit 1; \}$`
		if !regexp.MustCompile(re).MatchString(s) {
			t.Errorf("build_ffmpeg.sh does not check that the patch created %s", f)
		}
	}
}

// runNetworkNone reports the Dockerfile's RUN instructions after the first (the package install)
// that lack --network=none.
func runNetworkNone(dockerfile []byte) []string {
	var bad []string
	first := true
	for i, l := range lines(dockerfile) {
		f := strings.Fields(l)
		if len(f) == 0 || !strings.EqualFold(f[0], "RUN") {
			continue
		}
		if first {
			first = false
			continue
		}
		if len(f) < 2 || f[1] != "--network=none" {
			bad = append(bad, fmt.Sprintf("line %d: %s", i+1, strings.TrimSpace(l)))
		}
	}
	return bad
}

// TestFfmpregRunNetworkNone: every RUN of the Dockerfile after the package install runs with
// --network=none, so nothing in the build can fetch.
func TestFfmpregRunNetworkNone(t *testing.T) {
	if bad := runNetworkNone([]byte("FROM x\nRUN apt-get install y\nRUN --network=none /a.sh\nRUN /b.sh\n")); len(bad) != 1 {
		t.Errorf("a RUN without --network=none gave %q, want one problem", bad)
	}
	b, err := os.ReadFile(filepath.Join(ffmpregDir, "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range runNetworkNone(b) {
		t.Errorf("Dockerfile %s lacks --network=none", l)
	}
}

// TestFfmpregBuildShRefusals: build.sh writes to dist/ffmpreg by default; refuses, before it creates
// anything or looks for a container tool, an output under internal/video (also through ..) and an
// output that is a symbolic link; and copies the module out under a temporary name, then renames
// it, so a planted link at the output file is replaced, not followed.
func TestFfmpregBuildShRefusals(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("build.sh is a POSIX shell script")
	}
	b, err := os.ReadFile(filepath.Join(ffmpregDir, "build.sh"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{`out=$root/dist/ffmpreg`, `*/internal/video/* | */internal/video)`, `[ ! -L "$out" ] || refuse`, `mv -f "$part" "$out/ffmpreg.wasm.gz"`} {
		if !strings.Contains(s, want) {
			t.Errorf("build.sh lacks %q", want)
		}
	}
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	linkErr := os.Symlink(real, link)
	// Failing stubs of every container and network tool come first on PATH, each leaving a marker:
	// a regression in the refusals then fails fast and offline, with no container started and
	// nothing fetched (review addendum, A5).
	stubs, markers := t.TempDir(), t.TempDir()
	for _, tool := range []string{"podman", "docker", "git", "curl", "wget"} {
		stub := "#!/bin/sh\n: >\"$QRVT_STUB_MARKERS/" + tool + "\"\nexit 97\n"
		if err := os.WriteFile(filepath.Join(stubs, tool), []byte(stub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cases := map[string]struct{ out, want string }{
		"internal/video": {filepath.Join(dir, "repo", "internal", "video", "x"), "internal/video"},
		"dotdot":         {filepath.Join(dir, "repo", "internal", "video", "a", "..", "b"), "internal/video"},
	}
	// The symbolic-link case skips, on the failure itself, where no link can be made.
	if linkErr == nil {
		cases["symlink"] = struct{ out, want string }{link, "symbolic link"}
	} else {
		t.Run("symlink", func(t *testing.T) { t.Skipf("no symbolic links here: %v", linkErr) })
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command("/bin/sh", filepath.Join(ffmpregDir, "build.sh"), "-o", c.out)
			cmd.Env = append(os.Environ(), "PATH="+stubs+string(os.PathListSeparator)+"/usr/bin:/bin", "QRVT_STUB_MARKERS="+markers)
			out, err := cmd.CombinedOutput()
			var ee *exec.ExitError
			if !errors.As(err, &ee) || ee.ExitCode() != 2 || !strings.Contains(string(out), c.want) {
				t.Errorf("build.sh -o %s gave %v:\n%s", c.out, err, out)
			}
		})
	}
	if es, _ := os.ReadDir(markers); len(es) != 0 {
		var ran []string
		for _, e := range es {
			ran = append(ran, e.Name())
		}
		t.Errorf("a refused build.sh ran %q", ran)
	}
	if _, err := os.Stat(filepath.Join(dir, "repo")); err == nil {
		t.Error("a refused build.sh created its output folder")
	}
}

// buildPlatformProblems returns the container build commands of a build script ("$docker" build)
// that do not pass --platform linux/amd64, and whether it has any build command at all.
func buildPlatformProblems(script []byte) (bad []string, builds int) {
	for i, l := range lines(script) {
		code := l
		if j := strings.Index(code, "#"); j >= 0 {
			code = code[:j]
		}
		f := strings.Fields(code)
		if len(f) < 2 || f[0] != `"$docker"` || f[1] != "build" {
			continue
		}
		builds++
		if !slices.Contains(f, "--platform=linux/amd64") && !strings.Contains(code, " --platform linux/amd64 ") {
			bad = append(bad, fmt.Sprintf("line %d: %s", i+1, strings.TrimSpace(l)))
		}
	}
	return bad, builds
}

// TestFfmpregBuildPlatform: build.sh builds for linux/amd64 on every host (designer's ruling, option
// ii): the base image is pinned by its linux/amd64 manifest, and binaryen is the x86_64 release, so
// every container build passes --platform linux/amd64; an arm64 host builds under emulation.
func TestFfmpregBuildPlatform(t *testing.T) {
	for s, want := range map[string]int{
		`"$docker" build --no-cache --tag=x ctx` + "\n":                               1,
		`"$docker" build --platform linux/amd64 --no-cache ctx` + "\n":                0,
		`"$docker" build --platform=linux/amd64 ctx` + "\n":                           0,
		`"$docker" build --platform linux/arm64 ctx # --platform linux/amd64 ` + "\n": 1,
	} {
		if bad, n := buildPlatformProblems([]byte(s)); len(bad) != want || n != 1 {
			t.Errorf("%q: problems %q of %d builds, want %d of 1", s, bad, n, want)
		}
	}
	b, err := os.ReadFile(filepath.Join(ffmpregDir, "build.sh"))
	if err != nil {
		t.Fatal(err)
	}
	bad, n := buildPlatformProblems(b)
	if n == 0 {
		t.Error("build.sh has no \"$docker\" build command")
	}
	for _, l := range bad {
		t.Errorf("build.sh %s lacks --platform linux/amd64", l)
	}
}

// networkTool is a call of a tool that reaches the network, in any form: a word wget, curl or git
// anywhere in a line's code, so that "git -c k=v clone" and "$(command -v curl)" are found too.
var networkTool = regexp.MustCompile(`(^|[^A-Za-z0-9_.-])(wget|curl|git)($|[^A-Za-z0-9_-])`)

// TestFfmpregBuildScriptsNoNetworkTools: no script that runs in the build container (build_*.sh,
// install_binaryen.sh, environ) calls wget, curl or git, in any form; every source is copied from
// /sources, fetched and checked before the build. The host-side build.sh and fetch-sources.sh are
// the only scripts that fetch.
func TestFfmpregBuildScriptsNoNetworkTools(t *testing.T) {
	for line, want := range map[string]bool{
		"git clone x":                    true,
		"    git -c k=v clone x":         true,
		"git apply /ffmpeg.patch":        true,
		"x=$(command -v curl) && $x u":   true,
		"wget -O f u":                    true,
		"/usr/bin/git fetch":             true,
		"REPO='https://github.com/a/b'":  false,
		"cp -R /sources/x264 /x264":      false,
		"echo digit gitlab .git legit":   false,
		"merge_archives /vendor/lib/x.a": false,
	} {
		if got := networkTool.MatchString(line); got != want {
			t.Errorf("%q: network tool %v, want %v", line, got, want)
		}
	}
	files, err := filepath.Glob(filepath.Join(ffmpregDir, "*.sh"))
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, filepath.Join(ffmpregDir, "environ"))
	for _, f := range files {
		if n := filepath.Base(f); n == "build.sh" || n == "fetch-sources.sh" {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, l := range lines(b) {
			code := l
			if j := strings.Index(code, "#"); j >= 0 && !strings.HasPrefix(strings.TrimSpace(code), "#!") {
				code = code[:j]
			}
			if networkTool.MatchString(code) {
				t.Errorf("%s line %d calls a network tool in the build: %s", filepath.Base(f), i+1, strings.TrimSpace(l))
			}
		}
	}
}

// TestFfmpregPinNotes: every download pin (kind file) carries a note saying where upstream publishes
// a checksum or signature and whether it matched, or "first fetch, no upstream checksum"; the base
// image's note says its digest waits on the owner's answer about container builds.
func TestFfmpregPinNotes(t *testing.T) {
	for _, p := range readPins(t) {
		switch p.kind {
		case "file":
			if !strings.Contains(p.note, "upstream") {
				t.Errorf("pins line %d: %s has no note on upstream's checksum: %q", p.line, p.name, p.note)
			}
			// binaryen's releases publish <archive>.sha256, which ffmpreg-pins compares.
			if p.name == "binaryen" && p.checksum != p.url+".sha256" {
				t.Errorf("pins line %d: binaryen names checksum %q, want %s.sha256", p.line, p.checksum, p.url)
			}
		case "image":
			if p.pin == "sha256:"+unpinned && !strings.Contains(p.note, "owner") {
				t.Errorf("pins line %d: %s's placeholder digest has no note that it waits on the owner: %q", p.line, p.name, p.note)
			}
			// A filled digest is the linux/amd64 manifest (designer's ruling, option ii): its note
			// names the platform and the multi-platform index it was resolved from, and the date.
			if p.pin != "sha256:"+unpinned && (!strings.Contains(p.note, "linux/amd64 manifest") ||
				!regexp.MustCompile(`\bindex sha256:[0-9a-f]{64}\b`).MatchString(p.note) ||
				!regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}\b`).MatchString(p.note)) {
				t.Errorf("pins line %d: %s's digest note %q does not name the linux/amd64 manifest, the index sha256:<digest> it came from and the date", p.line, p.name, p.note)
			}
		}
	}
}

var (
	commitPin = regexp.MustCompile(`^[0-9a-f]{40}$`)
	sha256Pin = regexp.MustCompile(`^[0-9a-f]{64}$`)
	imagePin  = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	// fromLine is a Dockerfile FROM instruction: its flags, image and optional stage name.
	fromLine = regexp.MustCompile(`(?i)^\s*FROM\s+((?:--\S+\s+)*)(\S+)(?:\s+AS\s+\S+)?\s*$`)
	// fromDigest is an image reference pinned by digest, or by the placeholder for one.
	fromDigest = regexp.MustCompile(`@sha256:(?:[0-9a-f]{64}|` + unpinned + `)$`)
)

// pinProblem returns what is wrong with an entry's pin for its kind, "" when it is well formed;
// the placeholder is well formed (TestFfmpregPinsComplete reports it).
func pinProblem(p pin) string {
	v := p.pin
	if p.kind == "image" {
		v = strings.TrimPrefix(v, "sha256:")
		if v == p.pin {
			return "an image pin is sha256:<digest>"
		}
	}
	if v == unpinned {
		return ""
	}
	switch p.kind {
	case "image":
		if !imagePin.MatchString(p.pin) {
			return "not sha256:<64 hex>"
		}
	case "git", "git-tag":
		if !commitPin.MatchString(v) {
			return "not a full 40-hex commit"
		}
	case "file":
		if !sha256Pin.MatchString(v) {
			return "not a 64-hex SHA-256"
		}
	default:
		return "unknown kind " + p.kind
	}
	return ""
}

// dockerfiles returns the Dockerfiles under dir: files named Dockerfile, Dockerfile.*, or *.dockerfile.
func dockerfiles(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		n := strings.ToLower(d.Name())
		if n == "dockerfile" || strings.HasPrefix(n, "dockerfile.") || strings.HasSuffix(n, ".dockerfile") {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// fromProblems returns the FROM lines of a Dockerfile whose image is not pinned by digest, and the
// images of its FROM lines.
func fromProblems(data []byte) (probs, images []string) {
	for i, l := range lines(data) {
		if !regexp.MustCompile(`(?i)^\s*FROM\b`).MatchString(l) {
			continue
		}
		m := fromLine.FindStringSubmatch(l)
		if m == nil {
			probs = append(probs, fmt.Sprintf("line %d: unreadable FROM: %s", i+1, strings.TrimSpace(l)))
			continue
		}
		images = append(images, m[2])
		if !fromDigest.MatchString(m[2]) {
			probs = append(probs, fmt.Sprintf("line %d: %s is not pinned by @sha256 digest", i+1, m[2]))
		}
	}
	return probs, images
}

// TestFfmpregDockerfilesPinned: every Dockerfile under tools/ffmpreg pulls its base image by
// @sha256 digest (SECURITY.md section 8), as the workflow policy requires of job containers; the
// placeholder digest passes here and TestFfmpregPinsComplete reports it.
func TestFfmpregDockerfilesPinned(t *testing.T) {
	for _, c := range []struct {
		from string
		ok   bool
	}{
		{"FROM ghcr.io/webassembly/wasi-sdk:wasi-sdk-33 as build", false},
		{"FROM alpine", false},
		{"FROM --platform=linux/amd64 alpine:3", false},
		{"FROM alpine@sha256:abc", false},
		{"FROM alpine:3@sha256:" + strings.Repeat("a", 64), true},
		{"from --platform=linux/amd64 alpine:3@sha256:" + strings.Repeat("0", 64) + " AS b", true},
		{"FROM x:1@sha256:" + unpinned + " AS build", true},
	} {
		probs, _ := fromProblems([]byte("# c\n" + c.from + "\nRUN true\n"))
		if (len(probs) == 0) != c.ok {
			t.Errorf("%q: problems %q, want ok %v", c.from, probs, c.ok)
		}
	}
	files := dockerfiles(t, ffmpregDir)
	if len(files) == 0 {
		t.Fatal("no Dockerfile under tools/ffmpreg")
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		probs, images := fromProblems(b)
		if len(images) == 0 {
			t.Errorf("%s has no FROM", f)
		}
		for _, p := range probs {
			t.Errorf("%s: %s", f, p)
		}
	}
}

// TestFfmpregPinsWellFormed: tools/ffmpreg/pins names exactly go-ffmpreg v0.6.22's inputs, each
// over https with a pin of its kind's form (or the placeholder); the Dockerfile's FROM is the pinned
// image; every source is taken from /sources by a build script; and ffmpeg is configured with the
// same libraries as upstream (DESIGN.md section 12: the library set is not shrunk).
func TestFfmpregPinsWellFormed(t *testing.T) {
	pins := readPins(t)
	var names []string
	scripts, err := filepath.Glob(filepath.Join(ffmpregDir, "*.sh"))
	if err != nil {
		t.Fatal(err)
	}
	var all strings.Builder
	for _, s := range scripts {
		b, err := os.ReadFile(s)
		if err != nil {
			t.Fatal(err)
		}
		all.Write(b)
	}
	dockerfile, err := os.ReadFile(filepath.Join(ffmpregDir, "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	_, images := fromProblems(dockerfile)
	for _, p := range pins {
		names = append(names, p.name)
		if p.kind != "image" && !strings.HasPrefix(p.url, "https://") {
			t.Errorf("pins line %d: %s is not https", p.line, p.url)
		}
		if why := pinProblem(p); why != "" {
			t.Errorf("pins line %d: %s pin %q: %s", p.line, p.name, p.pin, why)
		}
		switch p.kind {
		case "image":
			if want := p.url + ":" + p.version + "@" + p.pin; !slices.Equal(images, []string{want}) {
				t.Errorf("the Dockerfile's FROM %q is not the pinned image %s alone", images, want)
			}
		case "file":
			if !strings.Contains(all.String(), "/sources/"+p.name+".tar.gz") {
				t.Errorf("no build script takes %s from /sources/%s.tar.gz", p.name, p.name)
			}
		default:
			// A git input reaches the build as its archive, unpacked by its build script.
			if !strings.Contains(all.String(), "tar -xzf /sources/"+p.name+".tar.gz ") {
				t.Errorf("no build script unpacks %s from /sources/%s.tar.gz", p.name, p.name)
			}
			if !regexp.MustCompile(`^([0-9a-f]{64}|`+unpinned+`)$`).MatchString(p.archive) || p.gitVersion == "" {
				t.Errorf("pins line %d: %s has archive=%q git=%q; want the archive's SHA-256 (or %s) and the git version that made it",
					p.line, p.name, p.archive, p.gitVersion, unpinned)
			}
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, ffmpregInputs) {
		t.Errorf("pins names %v, want go-ffmpreg v0.6.22's inputs %v", names, ffmpregInputs)
	}
	ff, err := os.ReadFile(filepath.Join(ffmpregDir, "build_ffmpeg.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, lib := range []string{"libwebp", "libx264", "libmp3lame", "libopus", "libvpx", "libaom"} {
		if !strings.Contains(string(ff), "--enable-"+lib+" ") {
			t.Errorf("build_ffmpeg.sh does not configure --enable-%s, which upstream's build does", lib)
		}
	}
	// Nothing in the build clones or downloads: every source comes from /sources.
	for _, s := range scripts {
		if filepath.Base(s) == "fetch-sources.sh" {
			continue
		}
		b, _ := os.ReadFile(s)
		for i, l := range lines(b) {
			code := l
			if j := strings.Index(code, "#"); j >= 0 {
				code = code[:j]
			}
			if regexp.MustCompile(`\b(git\s+clone|git\s+fetch|curl|wget)\b`).MatchString(code) {
				t.Errorf("%s line %d fetches in the build: %s", filepath.Base(s), i+1, strings.TrimSpace(l))
			}
		}
	}
}

// TestFfmpregVendoredUnchanged: tools/ffmpreg's ffmpeg.patch and LICENSE are go-ffmpreg v0.6.22's,
// byte for byte (the SHA-256 of build/ffmpeg.patch and LICENSE in that module; the LICENSE is the
// GPL-3.0 text, the same as the repository's).
func TestFfmpregVendoredUnchanged(t *testing.T) {
	for name, want := range map[string]string{
		"ffmpeg.patch": "db46a5e9ec4bc7b89636c022e68360bd4bd58e0720bcd2c1f1ed15fe94d9b018",
		"LICENSE":      "3972dc9744f6499f0f9b2dbf76696f2ae7ad8af9b23dde66d6af86c9dfb36986",
	} {
		b, err := os.ReadFile(filepath.Join(ffmpregDir, name))
		if err != nil {
			t.Errorf("tools/ffmpreg/%s: %v", name, err)
			continue
		}
		if got := fmt.Sprintf("%x", sha256.Sum256(b)); got != want {
			t.Errorf("tools/ffmpreg/%s has SHA-256 %s, want go-ffmpreg v0.6.22's %s", name, got, want)
		}
	}
}

// TestFfmpregPinsComplete lists every pin of tools/ffmpreg/pins, and the Dockerfile's FROM digest,
// that is still the placeholder TO-BE-PINNED, and skips while any is (designer's ruling, M8 PR 2c):
// since 2026-12-09 only the base image's digest, waiting on the owner's answer about container
// builds. TestFfmpregPinsWellFormed, always on, refuses a pin
// that is neither well formed for its kind nor exactly the placeholder, and fetch-sources.sh refuses
// to run while any placeholder remains.
func TestFfmpregPinsComplete(t *testing.T) {
	var open []string
	for _, p := range readPins(t) {
		if strings.Contains(p.pin, unpinned) {
			open = append(open, fmt.Sprintf("pins line %d: %s %s (%s) is %s", p.line, p.name, p.version, p.url, unpinned))
		}
		if p.archive == unpinned || p.gitVersion == unpinned {
			open = append(open, fmt.Sprintf("pins line %d: %s's archive pin is %s", p.line, p.name, unpinned))
		}
	}
	for _, f := range dockerfiles(t, ffmpregDir) {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		_, images := fromProblems(b)
		for _, im := range images {
			if strings.Contains(im, unpinned) {
				open = append(open, fmt.Sprintf("%s: FROM %s has the placeholder digest", f, im))
			}
		}
	}
	for _, o := range open {
		t.Log(o)
	}
	if len(open) > 0 {
		t.Skipf("%d pins are still %s", len(open), unpinned)
	}
}

// TestFfmpregRebuildWorkflow: ffmpreg-rebuild.yml runs only when started by hand, reads the
// repository and nothing more, with no secrets and no OIDC token, on ubuntu-24.04 within 240
// minutes; it runs build.sh and then TestCandidateEngine against the module it built, and uploads
// only a workflow artifact, with the upload-artifact pin the other workflows use.
func TestFfmpregRebuildWorkflow(t *testing.T) {
	wfDir := filepath.Join("..", "..", ".github", "workflows")
	b, err := os.ReadFile(filepath.Join(wfDir, "ffmpreg-rebuild.yml"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{
		"\non:\n  workflow_dispatch:\n\n",
		"\npermissions:\n  contents: read\n\n",
		"    runs-on: ubuntu-24.04\n",
		"    timeout-minutes: 240\n",
		"tools/ffmpreg/build.sh -o ",
		"-run '^TestCandidateEngine$'",
		"QRVT_ENGINE_CANDIDATE: ",
		"persist-credentials: false",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("ffmpreg-rebuild.yml lacks %q", want)
		}
	}
	for _, l := range lines(b) {
		code := stripComment(l)
		for _, bad := range []string{"secrets.", "id-token", "contents: write", "packages:", "attestations:", "schedule", "push:", "pull_request", "release"} {
			if strings.Contains(code, bad) {
				t.Errorf("ffmpreg-rebuild.yml: %q in %q", bad, strings.TrimSpace(l))
			}
		}
	}
	// The upload-artifact pin is the one the other workflows use.
	pinOf := func(data []byte) []string {
		var refs []string
		for _, r := range pinnedRefs("", data) {
			if r.repo == "actions/upload-artifact" {
				refs = append(refs, r.sha+" "+r.version)
			}
		}
		return refs
	}
	got := pinOf(b)
	if len(got) != 1 {
		t.Fatalf("ffmpreg-rebuild.yml has %d upload-artifact steps, want 1", len(got))
	}
	others, err := filepath.Glob(filepath.Join(wfDir, "*.yml"))
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, o := range others {
		if filepath.Base(o) == "ffmpreg-rebuild.yml" {
			continue
		}
		ob, err := os.ReadFile(o)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range pinOf(ob) {
			seen = true
			if r != got[0] {
				t.Errorf("%s pins upload-artifact at %s, ffmpreg-rebuild.yml at %s", filepath.Base(o), r, got[0])
			}
		}
	}
	if !seen {
		t.Error("no other workflow uses upload-artifact to compare the pin with")
	}
}
