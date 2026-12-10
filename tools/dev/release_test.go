package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// TestGoreleaserSkipsMacOSIntel: the release builds the five targets; darwin/amd64 is left out.
func TestGoreleaserSkipsMacOSIntel(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", ".goreleaser.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "    ignore:\n      - goos: darwin\n        goarch: amd64\n"; !strings.Contains(string(b), want) {
		t.Errorf(".goreleaser.yaml lacks %q", want)
	}
}

func TestReleaseTagsFrom(t *testing.T) {
	cases := []struct {
		yaml, want string
		ok         bool
	}{
		{"env:\n  - RELEASE_TAGS=\n", "", true},
		{"env:\n  - RELEASE_TAGS=noasm\n", "noasm", true},
		{"env:\r\n  - RELEASE_TAGS=noasm,purego\r\n", "noasm,purego", true},
		{"env:\n  - OTHER=1\n", "", false},
		{"env:\n  - RELEASE_TAGS=a\n  - RELEASE_TAGS=b\n", "", false},
		{"env:\n  - RELEASE_TAGS=a b\n", "", false},
	}
	for _, c := range cases {
		got, err := releaseTagsFrom([]byte(c.yaml))
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("releaseTagsFrom(%q) = %q, %v; want %q, ok=%v", c.yaml, got, err, c.want, c.ok)
		}
	}
}

// TestRepositoryReleaseTags checks that the repository's .goreleaser.yaml defines the tag set once.
func TestRepositoryReleaseTags(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", ".goreleaser.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := releaseTagsFrom(b); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "-tags={{ .Env.RELEASE_TAGS }}") {
		t.Fatal(".goreleaser.yaml does not pass RELEASE_TAGS to the build")
	}
}

// fakeArtifact is an entry of a fake dist/artifacts.json.
type fakeArtifact struct {
	Name   string         `json:"name"`
	Path   string         `json:"path"`
	Goos   string         `json:"goos,omitempty"`
	Goarch string         `json:"goarch,omitempty"`
	Type   string         `json:"type"`
	Extra  map[string]any `json:"extra,omitempty"`
}

// fakeNotice is a fake archive's NOTICE: the written offer, wrapped at other places than in the
// constant, so that checkDist must compare it with white space normalised.
var fakeNotice = "qrvt\n\n" + strings.ReplaceAll(sourceOffer, " the ", "\n  the ") + "\n\nother notices\n"

// memberContent is what writeTarGz and writeZip write for an archive member: fakeNotice for a
// NOTICE, the repository's own copy for an engine licence notice (which fakeDist also writes into
// the fake repository), else one byte.
func memberContent(name string) []byte {
	if path.Base(name) == "NOTICE" {
		return []byte(fakeNotice)
	}
	if strings.HasPrefix(name, engineNoticeDir+"/") {
		b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(name)))
		if err != nil {
			panic(err)
		}
		return b
	}
	return []byte("x")
}

// fakeNoticeFiles returns the repository paths of every engine licence notice.
func fakeNoticeFiles() []string {
	var fs []string
	for _, n := range engineNotices {
		fs = append(fs, n.file())
	}
	return fs
}

func writeTarGz(t *testing.T, path string, names []string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, n := range names {
		c := memberContent(n)
		if err := tw.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(c)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(c); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeZip(t *testing.T, path string, names []string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, n := range names {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(memberContent(n)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fakeDist builds a dist directory that satisfies checkDist; mutate may edit the artefact list
// before it is written.
func fakeDist(t *testing.T, mutate func([]fakeArtifact) []fakeArtifact) string {
	t.Helper()
	root := t.TempDir()
	dist := filepath.Join(root, "dist")
	if err := os.MkdirAll(dist, 0o755); err != nil {
		t.Fatal(err)
	}
	// The repository's copies of the engine licence notices, which checkDist compares with the
	// archives'.
	for _, f := range fakeNoticeFiles() {
		full := filepath.Join(root, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, memberContent(f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var arts []fakeArtifact
	var sums strings.Builder
	add := func(a fakeArtifact, content []byte) {
		a.Path = "dist/" + a.Name
		full := filepath.Join(root, filepath.FromSlash(a.Path))
		if content != nil {
			if err := os.WriteFile(full, content, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		b, err := os.ReadFile(full)
		if err != nil {
			t.Fatal(err)
		}
		h := sha256.Sum256(b)
		if a.Type != "Binary" {
			fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(h[:]), a.Name)
		}
		arts = append(arts, a)
	}
	for _, tg := range targets {
		goos, goarch := tg[0], tg[1]
		bin := "qrvt"
		if goos == "windows" {
			bin += ".exe"
		}
		add(fakeArtifact{Name: "bin_" + goos + "_" + goarch, Goos: goos, Goarch: goarch, Type: "Binary"}, []byte("binary"))
		files := append([]string{"LICENSE", "NOTICE", "README.md", bin}, fakeNoticeFiles()...)
		name := "qrvt_1.0.0_" + goos + "_" + goarch
		if goos == "windows" {
			name += ".zip"
			writeZip(t, filepath.Join(dist, name), files)
			add(fakeArtifact{Name: name, Goos: goos, Goarch: goarch, Type: "Archive", Extra: map[string]any{"Format": "zip"}}, nil)
		} else {
			name += ".tar.gz"
			writeTarGz(t, filepath.Join(dist, name), files)
			add(fakeArtifact{Name: name, Goos: goos, Goarch: goarch, Type: "Archive", Extra: map[string]any{"Format": "tar.gz"}}, nil)
		}
		add(fakeArtifact{Name: name + ".sbom.json", Type: "SBOM"}, []byte("{}"))
		if goos == "linux" {
			for _, f := range []string{"deb", "rpm", "apk"} {
				add(fakeArtifact{Name: "qrvt_" + goarch + "." + f, Goos: goos, Goarch: goarch, Type: "Linux Package", Extra: map[string]any{"Format": f}}, []byte(f))
			}
		}
	}
	add(fakeArtifact{Name: "qrvt.rb", Type: "Homebrew Cask"}, []byte("cask"))
	add(fakeArtifact{Name: "qrvt.json", Type: "Scoop Manifest"}, []byte("{}"))
	add(fakeArtifact{Name: "platten.qrvt.yaml", Type: "Winget Manifest"}, []byte("w"))
	if err := os.WriteFile(filepath.Join(dist, "checksums.txt"), []byte(sums.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	arts = append(arts, fakeArtifact{Name: "checksums.txt", Path: "dist/checksums.txt", Type: "Checksum"})
	if mutate != nil {
		arts = mutate(arts)
	}
	b, err := json.Marshal(arts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "artifacts.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	return dist
}

func noBinCheck(string, string) error { return nil }

func TestCheckDistComplete(t *testing.T) {
	dist := fakeDist(t, nil)
	if err := checkDist(dist, noBinCheck); err != nil {
		t.Fatal(err)
	}
	// The binary check is applied to every binary.
	var seen []string
	_ = checkDist(dist, func(p, goos string) error { seen = append(seen, goos); return nil })
	if len(seen) != 5 {
		t.Fatalf("binary check ran %d times, want 5", len(seen))
	}
	if err := checkDist(dist, func(string, string) error { return errors.New("dynamic") }); err == nil || !strings.Contains(err.Error(), "dynamic") {
		t.Fatalf("a failing binary check gave %v", err)
	}
}

func without(pred func(a fakeArtifact) bool) func([]fakeArtifact) []fakeArtifact {
	return func(as []fakeArtifact) []fakeArtifact {
		var out []fakeArtifact
		for _, a := range as {
			if !pred(a) {
				out = append(out, a)
			}
		}
		return out
	}
}

func TestCheckDistMissing(t *testing.T) {
	cases := []struct {
		name   string
		mutate func([]fakeArtifact) []fakeArtifact
		want   string
	}{
		{"archive", without(func(a fakeArtifact) bool { return a.Type == "Archive" && a.Goos == "darwin" && a.Goarch == "arm64" }), "no archive for darwin/arm64"},
		{"binary", without(func(a fakeArtifact) bool { return a.Type == "Binary" && a.Goos == "windows" && a.Goarch == "arm64" }), "no binary for windows/arm64"},
		{"rpm", without(func(a fakeArtifact) bool {
			return a.Type == "Linux Package" && a.Goarch == "arm64" && a.Extra["Format"] == "rpm"
		}), "no rpm package for linux/arm64"},
		{"sbom", without(func(a fakeArtifact) bool { return a.Type == "SBOM" && strings.Contains(a.Name, "linux_amd64") }), "4 SBOMs for 5 archives"},
		{"cask", without(func(a fakeArtifact) bool { return a.Type == "Homebrew Cask" }), "no Homebrew Cask"},
		{"scoop", without(func(a fakeArtifact) bool { return a.Type == "Scoop Manifest" }), "no Scoop Manifest"},
		{"winget", without(func(a fakeArtifact) bool { return a.Type == "Winget Manifest" }), "no Winget Manifest"},
		{"checksum", without(func(a fakeArtifact) bool { return a.Type == "Checksum" }), "no Checksum"},
		{"wrong format", func(as []fakeArtifact) []fakeArtifact {
			for i := range as {
				if as[i].Type == "Archive" && as[i].Goos == "windows" {
					as[i].Extra["Format"] = "tar.gz"
				}
			}
			return as
		}, "windows/amd64 archive is tar.gz, want zip"},
		{"missing file", func(as []fakeArtifact) []fakeArtifact {
			as[0].Path = "dist/absent"
			return as
		}, "absent"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkDist(fakeDist(t, c.mutate), noBinCheck)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("checkDist = %v, want an error containing %q", err, c.want)
			}
		})
	}
}

// TestCheckDistCaskIntel: a Homebrew cask that names a darwin_amd64 archive is an error; macOS
// Intel is not supported.
func TestCheckDistCaskIntel(t *testing.T) {
	dist := fakeDist(t, nil)
	cask := "cask \"qrvt\" do\n  on_macos do\n    on_intel do\n      url \"https://example.invalid/qrvt_1.0.0_darwin_amd64.tar.gz\"\n    end\n  end\nend\n"
	if err := os.WriteFile(filepath.Join(dist, "qrvt.rb"), []byte(cask), 0o644); err != nil {
		t.Fatal(err)
	}
	const want = "Homebrew Cask qrvt.rb names darwin_amd64 (macOS Intel is not supported)"
	if err := checkDist(dist, noBinCheck); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("checkDist = %v, want an error containing %q", err, want)
	}
}

// TestCheckDistStray: macOS Intel is not a target, so a darwin/amd64 binary or archive listed in
// artifacts.json, as GoReleaser would build if the configuration's ignore entry were lost, is an
// error that names the stray file and says to remove it.
func TestCheckDistStray(t *testing.T) {
	for _, c := range []struct{ typ, name, format string }{
		{"Binary", "bin_darwin_amd64", ""},
		{"Archive", "qrvt_1.0.0_darwin_amd64.tar.gz", "tar.gz"},
	} {
		t.Run(c.typ, func(t *testing.T) {
			dist := fakeDist(t, func(as []fakeArtifact) []fakeArtifact {
				return append(as, fakeArtifact{Name: c.name, Path: "dist/" + c.name, Goos: "darwin", Goarch: "amd64",
					Type: c.typ, Extra: map[string]any{"Format": c.format}})
			})
			if err := os.WriteFile(filepath.Join(dist, c.name), []byte("stale"), 0o644); err != nil {
				t.Fatal(err)
			}
			want := "stray " + c.typ + " dist/" + c.name + ": darwin/amd64 is not a release target (macOS Intel is not supported); remove it"
			if err := checkDist(dist, noBinCheck); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("checkDist = %v, want an error containing %q", err, want)
			}
		})
	}
}

func TestCheckDistArchiveContents(t *testing.T) {
	dist := fakeDist(t, nil)
	writeTarGz(t, filepath.Join(dist, "qrvt_1.0.0_linux_amd64.tar.gz"), []string{"LICENSE", "qrvt"})
	err := checkDist(dist, noBinCheck)
	if err == nil || !strings.Contains(err.Error(), "lacks NOTICE") {
		t.Fatalf("checkDist = %v, want an archive lacking NOTICE (and a checksum mismatch)", err)
	}
	if !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("checkDist = %v, want a checksum mismatch too", err)
	}
	dist = fakeDist(t, nil)
	writeZip(t, filepath.Join(dist, "qrvt_1.0.0_windows_arm64.zip"), []string{"LICENSE", "NOTICE", "README.md", "qrvt"})
	if err := checkDist(dist, noBinCheck); err == nil || !strings.Contains(err.Error(), "lacks qrvt.exe") {
		t.Fatalf("checkDist = %v, want an archive lacking qrvt.exe", err)
	}
	if err := checkDist(t.TempDir(), noBinCheck); err == nil {
		t.Fatal("an empty directory passed")
	}
}

// TestCheckDistOffer: every archive's NOTICE must hold the written offer of the engine's source
// (sourceOffer), however it is wrapped; an archive whose NOTICE lacks it, a tar.gz or a zip, is
// refused by name.
func TestCheckDistOffer(t *testing.T) {
	if !holdsOffer([]byte(fakeNotice)) || holdsOffer([]byte("qrvt\n")) {
		t.Fatal("holdsOffer does not tell fakeNotice from a NOTICE without the offer")
	}
	for _, name := range []string{"qrvt_1.0.0_linux_arm64.tar.gz", "qrvt_1.0.0_windows_amd64.zip"} {
		t.Run(name, func(t *testing.T) {
			dist := fakeDist(t, nil)
			var buf bytes.Buffer
			files := map[string]string{"LICENSE": "x", "NOTICE": "qrvt\n\nno offer here\n", "README.md": "x", "qrvt": "x", "qrvt.exe": "x"}
			if strings.HasSuffix(name, ".zip") {
				zw := zip.NewWriter(&buf)
				for n, c := range files {
					w, _ := zw.Create(n)
					_, _ = w.Write([]byte(c))
				}
				_ = zw.Close()
			} else {
				gz := gzip.NewWriter(&buf)
				tw := tar.NewWriter(gz)
				for n, c := range files {
					_ = tw.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(c)), Typeflag: tar.TypeReg})
					_, _ = tw.Write([]byte(c))
				}
				_ = tw.Close()
				_ = gz.Close()
			}
			if err := os.WriteFile(filepath.Join(dist, name), buf.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
			want := name + "'s NOTICE lacks the written offer of the engine's source"
			if err := checkDist(dist, noBinCheck); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("checkDist = %v, want an error containing %q", err, want)
			}
		})
	}
}

// TestCheckDistEngineNotices: every archive must carry every engine licence notice at its repository
// path, the same bytes as the repository's copy; an archive, a tar.gz or a zip, that lacks one or
// whose copy differs is refused by name.
func TestCheckDistEngineNotices(t *testing.T) {
	last := engineNotices[len(engineNotices)-1].file()
	for _, c := range []struct{ archive, bin string }{
		{"qrvt_1.0.0_linux_arm64.tar.gz", "qrvt"},
		{"qrvt_1.0.0_windows_amd64.zip", "qrvt.exe"},
	} {
		write := writeTarGz
		if strings.HasSuffix(c.archive, ".zip") {
			write = writeZip
		}
		t.Run(c.archive+" lacks", func(t *testing.T) {
			dist := fakeDist(t, nil)
			files := []string{"LICENSE", "NOTICE", "README.md", c.bin}
			for _, f := range fakeNoticeFiles() {
				if f != last {
					files = append(files, f)
				}
			}
			write(t, filepath.Join(dist, c.archive), files)
			want := c.archive + " lacks " + last
			if err := checkDist(dist, noBinCheck); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("checkDist = %v, want an error containing %q", err, want)
			}
		})
		t.Run(c.archive+" differs", func(t *testing.T) {
			dist := fakeDist(t, nil)
			// The repository's copy changes; the archive's stays as fakeDist wrote it.
			if err := os.WriteFile(filepath.Join(filepath.Dir(dist), filepath.FromSlash(last)), []byte("retyped\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			want := c.archive + "'s " + last + " differs from the repository's"
			if err := checkDist(dist, noBinCheck); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("checkDist = %v, want an error containing %q", err, want)
			}
		})
		// The archive's copy and the checkout's agree, but not with engineNotices: refused, so that a
		// step that changed the checkout before GoReleaser ran is caught (review L3).
		t.Run(c.archive+" not the table's", func(t *testing.T) {
			dist := fakeDist(t, nil)
			retyped := []byte("retyped\n")
			if err := os.WriteFile(filepath.Join(filepath.Dir(dist), filepath.FromSlash(last)), retyped, 0o644); err != nil {
				t.Fatal(err)
			}
			files := []string{"LICENSE", "NOTICE", "README.md", c.bin}
			files = append(files, fakeNoticeFiles()...)
			if strings.HasSuffix(c.archive, ".zip") {
				writeZipWith(t, filepath.Join(dist, c.archive), files, last, retyped)
			} else {
				writeTarGzWith(t, filepath.Join(dist, c.archive), files, last, retyped)
			}
			want := c.archive + "'s " + last + " has SHA-256 " + sha256Hex(retyped) + ", engineNotices records "
			err := checkDist(dist, noBinCheck)
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("checkDist = %v, want an error containing %q", err, want)
			}
			if strings.Contains(err.Error(), c.archive+"'s "+last+" differs from the repository's") {
				t.Fatalf("checkDist = %v; the archive's copy is the checkout's", err)
			}
		})
	}
}

// writeTarGzWith is writeTarGz with the member override given content.
func writeTarGzWith(t *testing.T, p string, names []string, override string, content []byte) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, n := range names {
		c := memberContent(n)
		if n == override {
			c = content
		}
		if err := tw.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(c)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(c); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeZipWith is writeZip with the member override given content.
func writeZipWith(t *testing.T, p string, names []string, override string, content []byte) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, n := range names {
		c := memberContent(n)
		if n == override {
			c = content
		}
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(c); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSignWindowsNoop(t *testing.T) {
	t.Setenv("WINDOWS_SIGN_PFX_BASE64", "")
	if err := signWindows([]string{"some.exe"}); err != nil {
		t.Fatalf("without a certificate signWindows = %v, want a no-op", err)
	}
	t.Setenv("WINDOWS_SIGN_PFX_BASE64", "not base64!")
	if err := signWindows([]string{filepath.Join(t.TempDir(), "x.exe")}); err == nil {
		t.Fatal("a malformed certificate gave no error")
	}
	if err := signWindows(nil); err == nil {
		t.Fatal("no binary named gave no error")
	}
}

// TestSigningMode runs signingMode over every combination of the seven signing secrets: a channel
// is on with all of its secrets, off with none, and any other set is an error naming the missing
// secrets, never a value.
func TestSigningMode(t *testing.T) {
	all := append(append([]string{}, windowsSigningSecrets...), macosSigningSecrets...)
	if len(windowsSigningSecrets) != 2 || len(macosSigningSecrets) != 5 {
		t.Fatalf("secrets %q and %q, want 2 and 5", windowsSigningSecrets, macosSigningSecrets)
	}
	value := func(name string) string { return "value-of-" + strings.ToLower(name) }
	for mask := range 1 << len(all) {
		env := map[string]string{"UNRELATED": "x"}
		for i, name := range all {
			if mask&(1<<i) != 0 {
				env[name] = value(name)
			}
		}
		mode := func(secrets []string) (string, []string) {
			var missing []string
			for _, s := range secrets {
				if env[s] == "" {
					missing = append(missing, s)
				}
			}
			switch len(missing) {
			case 0:
				return "on", nil
			case len(secrets):
				return "off", nil
			}
			return "", missing
		}
		wantW, missW := mode(windowsSigningSecrets)
		wantM, missM := mode(macosSigningSecrets)
		w, m, err := signingMode(env)
		if missW == nil && missM == nil {
			if err != nil || w != wantW || m != wantM {
				t.Errorf("%v: signingMode = %q, %q, %v; want %q, %q", env, w, m, err, wantW, wantM)
			}
			continue
		}
		if err == nil || w != "" || m != "" {
			t.Errorf("%v: signingMode = %q, %q, %v; want an error", env, w, m, err)
			continue
		}
		for _, s := range append(missW, missM...) {
			if !strings.Contains(err.Error(), s) {
				t.Errorf("%v: error %q does not name the missing %s", env, err, s)
			}
		}
		for _, s := range all {
			if strings.Contains(err.Error(), value(s)) {
				t.Errorf("error %q shows the value of %s", err, s)
			}
		}
	}
	// An empty value is not set: GitHub passes an absent secret as "".
	if w, m, err := signingMode(map[string]string{"WINDOWS_SIGN_PFX_BASE64": "", "MACOS_SIGN_P12": ""}); err != nil || w != "off" || m != "off" {
		t.Errorf("empty values: %q, %q, %v; want off, off", w, m, err)
	}
	// The map signingModeTask builds: all seven names present, each empty when its secret is absent.
	empty := map[string]string{}
	for _, s := range all {
		empty[s] = ""
	}
	if w, m, err := signingMode(empty); err != nil || w != "off" || m != "off" {
		t.Errorf("all seven names present and empty: %q, %q, %v; want off, off", w, m, err)
	}
}

// TestSigningModeOutput: the signing-mode task prints both modes and appends windows=on|off and
// macos=on|off to $GITHUB_OUTPUT when it is set; on a partial set it prints a workflow ::error::
// line, writes no output and fails.
func TestSigningModeOutput(t *testing.T) {
	full := map[string]string{"WINDOWS_SIGN_PFX_BASE64": "p", "WINDOWS_SIGN_PASSWORD": "q"}
	out := filepath.Join(t.TempDir(), "github_output")
	if err := os.WriteFile(out, []byte("earlier=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout strings.Builder
	if err := writeSigningMode(full, &stdout, out); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(out); string(b) != "earlier=1\nwindows=on\nmacos=off\n" {
		t.Errorf("GITHUB_OUTPUT holds %q", b)
	}
	if !strings.Contains(stdout.String(), "windows=on") || !strings.Contains(stdout.String(), "macos=off") {
		t.Errorf("printed %q", stdout.String())
	}
	stdout.Reset()
	if err := writeSigningMode(map[string]string{}, &stdout, ""); err != nil || !strings.Contains(stdout.String(), "windows=off") {
		t.Errorf("no secrets, no GITHUB_OUTPUT: %v, printed %q", err, stdout.String())
	}
	stdout.Reset()
	partial := map[string]string{"MACOS_SIGN_P12": "secret-p12", "MACOS_NOTARY_KEY": "secret-key"}
	err := writeSigningMode(partial, &stdout, out)
	if err == nil || !strings.Contains(stdout.String(), "::error::") || !strings.Contains(stdout.String(), "MACOS_SIGN_PASSWORD") ||
		strings.Contains(stdout.String(), "secret-") {
		t.Errorf("partial set: %v, printed %q", err, stdout.String())
	}
	if b, _ := os.ReadFile(out); string(b) != "earlier=1\nwindows=on\nmacos=off\n" {
		t.Errorf("a partial set wrote GITHUB_OUTPUT: %q", b)
	}
}

// TestGoreleaserSigningConditions: .goreleaser.yaml signs Windows binaries and notarises macOS ones
// on SIGN_WINDOWS and SIGN_MACOS, which the release workflow sets from the signing-mode step, not
// on a secret's name; and release-snapshot, which has no secrets, clears both.
func TestGoreleaserSigningConditions(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", ".goreleaser.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{`(isEnvSet "SIGN_WINDOWS")`, `enabled: '{{ isEnvSet "SIGN_MACOS" }}'`} {
		if !strings.Contains(s, want) {
			t.Errorf(".goreleaser.yaml lacks %s", want)
		}
	}
	for _, secret := range append(append([]string{}, windowsSigningSecrets...), macosSigningSecrets...) {
		if strings.Contains(s, `isEnvSet "`+secret+`"`) {
			t.Errorf(".goreleaser.yaml conditions on the secret %s", secret)
		}
	}
	env := releaseSnapshotEnv("/tools")
	for _, want := range []string{"SIGN_WINDOWS=", "SIGN_MACOS="} {
		if !slices.Contains(env, want) {
			t.Errorf("release-snapshot environment %q lacks %s", env, want)
		}
	}
	if !strings.HasPrefix(env[0], "PATH=/tools"+string(os.PathListSeparator)) {
		t.Errorf("release-snapshot PATH %q does not start with syft's folder", env[0])
	}
}

// noticeLibraries are the libraries NOTICE must name, each on a line of its own with its version
// and SPDX licence: the codec libraries go-ffmpreg's build configures ffmpeg with, and the
// wasi-sdk runtime libraries on its link line. A version of "" is not checked (musl's comes with
// wasi-libc's). go-ffmpreg's own row takes its version from go.mod, and x264's its pinned commit
// from tools/ffmpreg/pins.
var noticeLibraries = []struct{ name, version, licence string }{
	{"ffmpeg", "n5.1.10", "GPL-3.0-or-later"},
	{"x264", "", "GPL-2.0-or-later"},
	{"libvpx", "v1.16.0", "BSD-3-Clause"},
	{"libaom", "v3.14.1", "BSD-2-Clause"},
	{"opus", "v1.6.1", "BSD-3-Clause"},
	{"libwebp", "v1.6.0", "BSD-3-Clause"},
	{"LAME", "4.0", "LGPL-2.0-or-later"},
	{"zlib", "v1.3.2", "Zlib"},
	{"wasi-libc", "wasi-sdk-33", "Apache-2.0 WITH LLVM-exception OR Apache-2.0 OR MIT"},
	{"musl", "", "MIT"},
	{"compiler-rt", "wasi-sdk-33", "Apache-2.0 WITH LLVM-exception"},
	{"libc++", "wasi-sdk-33", "Apache-2.0 WITH LLVM-exception"},
}

// TestNoticeNamesFfmpegLibraries: NOTICE names the go-ffmpreg version go.mod requires, so that an
// upgrade fails here until NOTICE is reviewed, and a row for each of noticeLibraries. It reads
// only the repository, never the module cache.
func TestNoticeNamesFfmpegLibraries(t *testing.T) {
	mod, err := os.ReadFile(filepath.Join("..", "..", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	const path = "codeberg.org/gruf/go-ffmpreg"
	version := ""
	for _, l := range lines(mod) {
		f := strings.Fields(l)
		if i := slices.Index(f, path); i >= 0 && i+1 < len(f) {
			version = f[i+1]
		}
	}
	if version == "" {
		t.Fatalf("go.mod does not require %s", path)
	}
	b, err := os.ReadFile(filepath.Join("..", "..", "NOTICE"))
	if err != nil {
		t.Fatal(err)
	}
	notice := lines(b)
	rows := append(slices.Clone(noticeLibraries), struct{ name, version, licence string }{"go-ffmpreg", version, "GPL-3.0-only"})
	// x264 is pinned by commit (the head of its stable branch): its row names that commit.
	pins := readPins(t)
	i := slices.IndexFunc(pins, func(p pin) bool { return p.name == "x264" })
	if i < 0 {
		t.Fatal("tools/ffmpreg/pins has no x264 entry")
	}
	for j := range rows {
		if rows[j].name == "x264" {
			rows[j].version = pins[i].pin
		}
	}
	for _, r := range rows {
		found := false
		for _, l := range notice {
			f := strings.Fields(l)
			if len(f) > 0 && f[0] == r.name && strings.Contains(l, " "+r.licence) && (r.version == "" || slices.Contains(f, r.version)) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("NOTICE has no line naming %s %s under %s", r.name, r.version, r.licence)
		}
	}
	if !strings.Contains(string(b), path+" "+version) && !strings.Contains(string(b), path+"\n"+version) {
		t.Errorf("NOTICE does not name %s %s, the version go.mod requires", path, version)
	}
	// The prose names x264's commit too (engine-swap review, finding 6), and the commits of wasi-libc
	// and llvm-project that the wasi-sdk-33 runtime's notices come from; every full commit id in
	// NOTICE is one of those three.
	if !strings.Contains(normalSpace(string(b)), "x264 is the commit "+pins[i].pin+",") {
		t.Errorf("NOTICE's prose does not say \"x264 is the commit %s,\"", pins[i].pin)
	}
	for _, s := range []string{"wasi-libc " + wasiLibcCommit, "llvm-project " + llvmCommit} {
		if !strings.Contains(normalSpace(string(b)), s) {
			t.Errorf("NOTICE does not name %q, where the wasi-sdk-33 runtime's notices come from", s)
		}
	}
	for _, c := range regexp.MustCompile(`\b[0-9a-f]{40}\b`).FindAllString(string(b), -1) {
		if c != pins[i].pin && c != wasiLibcCommit && c != llvmCommit {
			t.Errorf("NOTICE names the commit %s, not x264's pin %s nor a wasi-sdk-33 submodule's", c, pins[i].pin)
		}
	}
}

// TestReleaseTaskChecksTheStamp: the release task runs only the GoReleaser that install-tools
// verified (R6 F12), found as check-workflows finds actionlint: it refuses a GOBIN copy that
// prints the pinned version but has no stamp, or was rewritten after it, and then runs nothing;
// with a correctly stamped copy it runs `goreleaser release --clean` with syft's and cosign's
// folders first on PATH.
func TestReleaseTaskChecksTheStamp(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell scripts as the fake tools")
	}
	dir := t.TempDir()
	t.Setenv("GOBIN", dir)
	fake := func(name, version string) string {
		bin := filepath.Join(dir, exe(name))
		if err := os.WriteFile(bin, []byte("#!/bin/sh\necho 'GitVersion: v"+version+"'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return bin
	}
	gr := fake("goreleaser", toolNamed("goreleaser").version)
	fake("syft", toolNamed("syft").version)
	if err := writeStamp(toolNamed("syft"), dir); err != nil {
		t.Fatal(err)
	}
	// cosign's pins may still be placeholders, which find refuses; the test stands in for it.
	cosignDir := t.TempDir()
	findWithCosign := func(tl tool) (string, error) {
		if tl.name == "cosign" {
			return filepath.Join(cosignDir, exe("cosign")), nil
		}
		return find(tl)
	}
	var ran [][]string
	record := func(env []string, name string, args ...string) error {
		ran = append(ran, append(append([]string{name}, args...), env...))
		return nil
	}
	if err := runRelease(findWithCosign, record); err == nil {
		t.Error("the release task accepted a GoReleaser with no stamp")
	}
	if err := writeStamp(toolNamed("goreleaser"), dir); err != nil {
		t.Fatal(err)
	}
	if err := runRelease(findWithCosign, record); err != nil {
		t.Fatalf("with a stamped GoReleaser: %v", err)
	}
	if len(ran) != 1 || ran[0][0] != gr || !slices.Equal(ran[0][1:3], []string{"release", "--clean"}) {
		t.Fatalf("ran %q, want %s release --clean", ran, gr)
	}
	path := ""
	for _, e := range ran[0][3:] {
		if p, ok := strings.CutPrefix(e, "PATH="); ok {
			path = p
		}
	}
	if want := dir + string(os.PathListSeparator) + cosignDir + string(os.PathListSeparator); !strings.HasPrefix(path, want) {
		t.Errorf("PATH %q does not start with syft's and cosign's folders %q", path, want)
	}
	if err := os.WriteFile(gr, []byte("#!/bin/sh\necho 'GitVersion: v2.20.2'\n# rewritten\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ran = nil
	if err := runRelease(findWithCosign, record); err == nil || len(ran) != 0 {
		t.Errorf("a GoReleaser rewritten after its stamp: %v, ran %q", err, ran)
	}
	// And the real task finds cosign itself: with GoReleaser stamped again but no stamped cosign,
	// it refuses.
	if err := writeStamp(toolNamed("goreleaser"), dir); err != nil {
		t.Fatal(err)
	}
	if err := runRelease(find, record); err == nil || !strings.Contains(err.Error(), "cosign") || len(ran) != 0 {
		t.Errorf("with no installed cosign the release task gave %v", err)
	}
}

// TestReleaseTaskUsesFind (N1): the release task itself, not only runRelease, uses the verifying
// find: with unstamped GoReleaser, syft and cosign in GOBIN, each printing its pinned version, it
// refuses and runs none of them (a find that skipped the stamp would run the fake GoReleaser,
// which exits 0).
func TestReleaseTaskUsesFind(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell scripts as the fake tools")
	}
	dir := t.TempDir()
	t.Setenv("GOBIN", dir)
	ran := filepath.Join(t.TempDir(), "ran")
	for _, name := range []string{"goreleaser", "syft", "cosign"} {
		script := "#!/bin/sh\necho 'GitVersion: v" + toolNamed(name).version + "'\ntouch '" + ran + "'\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	err := releaseTask(nil)
	if err == nil || !strings.Contains(err.Error(), "not installed by install-tools") {
		t.Errorf("the release task with unstamped tools gave %v", err)
	}
	if _, serr := os.Stat(ran); serr == nil {
		t.Error("the release task ran an unstamped tool")
	}
}

func TestOsslsigncodeArgs(t *testing.T) {
	got := strings.Join(osslsigncodeArgs("c.pfx", "p.txt", "http://ts", "in.exe", "out.exe"), " ")
	want := "sign -pkcs12 c.pfx -readpass p.txt -n qrvt -i https://github.com/platten/qrvideotransfer -h sha256 -ts http://ts -in in.exe -out out.exe"
	if got != want {
		t.Fatalf("args = %q\nwant %q", got, want)
	}
}
