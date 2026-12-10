package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// fetchSources runs tools/ffmpreg/fetch-sources.sh with args under sh, allowing file:// URLs (test
// only) and with git isolated from the user's configuration, and returns its output.
func fetchSources(t *testing.T, path string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("sh", append([]string{filepath.Join(ffmpregDir, "fetch-sources.sh")}, args...)...)
	cmd.Env = append(os.Environ(), "QRVT_FFMPREG_ALLOW_FILE_URLS=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	if path != "" {
		cmd.Env = append(cmd.Env, "PATH="+path)
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// tarEntries reads a gzipped tar: its headers and each regular file's content.
func tarEntries(t *testing.T, b []byte) ([]*tar.Header, map[string][]byte) {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if zr.ModTime.Unix() > 0 || zr.Name != "" {
		t.Errorf("the gzip header holds a time %v or a name %q", zr.ModTime, zr.Name)
	}
	tr := tar.NewReader(zr)
	var hs []*tar.Header
	files := map[string][]byte{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		hs = append(hs, h)
		if h.Typeflag == tar.TypeReg {
			c, err := io.ReadAll(tr)
			if err != nil {
				t.Fatal(err)
			}
			files[h.Name] = c
		}
	}
	return hs, files
}

// TestFetchSourcesBundle: fetch-sources.sh turns each git input into a plain archive, git archive of
// the pinned commit through gzip -n, with the project's own version file written in (opus's
// package_version, ffmpeg's VERSION), and no .git; -r prints each archive's SHA-256 and the git
// version that made it, for the pins. With the archives pinned, two bundles of the same pins are the
// same bytes, hold the pins file, no .git, no user or host name and no time but the fixed one;
// re-checking a sources folder verifies the archives' hashes only, never running git, and a changed
// archive fails, naming the git version.
func TestFetchSourcesBundle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fetch-sources.sh is a POSIX shell script")
	}
	bare, c0, c1 := localRepo(t)
	url := "file://" + filepath.ToSlash(bare)
	dir := t.TempDir()
	pinsFile := func(file string, archives map[string]string) string {
		var b strings.Builder
		b.WriteString("# a comment naming " + unpinned + "\n")
		for _, n := range []string{"ffmpeg", "opus", "zz"} {
			v, c, kind := "v1", c1, "git-tag"
			switch n {
			case "opus":
				v, c = "v0", c0
			case "zz":
				v, c, kind = "main", c0, "git"
			}
			b.WriteString(n + " " + kind + " " + v + " " + url + " " + c + " archive=" + archives[n] + " git=x\n")
		}
		p := filepath.Join(dir, file)
		if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	placeholders := map[string]string{"ffmpeg": unpinned, "opus": unpinned, "zz": unpinned}
	p0 := pinsFile("pins0", placeholders)
	if out, err := fetchSources(t, "", "-p", p0, "-o", filepath.Join(dir, "s0")); err == nil {
		t.Errorf("fetch-sources.sh ran with placeholder archive pins:\n%s", out)
	}
	out, err := fetchSources(t, "", "-r", "-p", p0, "-o", filepath.Join(dir, "rec"))
	if err != nil {
		t.Fatalf("-r: %v\n%s", err, out)
	}
	archives := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) == 3 && strings.HasPrefix(f[1], "archive=") && strings.HasPrefix(f[2], "git=") {
			archives[f[0]] = strings.TrimPrefix(f[1], "archive=")
		}
	}
	if len(archives) != 3 {
		t.Fatalf("-r printed %d archive hashes, want 3:\n%s", len(archives), out)
	}
	p1 := pinsFile("pins", archives)
	// The sources, fetched and checked without -b, which needs no GNU tar.
	if out, err := fetchSources(t, "", "-p", p1, "-o", filepath.Join(dir, "src-a")); err != nil {
		t.Fatalf("fetching the sources: %v\n%s", err, out)
	}
	files := map[string][]byte{}
	for _, n := range []string{"opus", "ffmpeg", "zz"} {
		b, err := os.ReadFile(filepath.Join(dir, "src-a", n+".tar.gz"))
		if err != nil {
			t.Fatal(err)
		}
		files["./"+n+".tar.gz"] = b
	}
	who := []string{}
	if u, err := user.Current(); err == nil && len(u.Username) >= 4 {
		who = append(who, u.Username)
	}
	if h, err := os.Hostname(); err == nil && len(h) >= 4 {
		who = append(who, h)
	}
	// The bundle: two of the same pins, compared. It needs GNU tar; where the script reports none
	// (macOS's bsdtar, and no gtar), this part is skipped with the reason logged, and the rest runs.
	t.Run("bundle", func(t *testing.T) {
		var bundles [][]byte
		for _, n := range []string{"a", "b"} {
			b := filepath.Join(dir, n+".tar.gz")
			out, err := fetchSources(t, "", "-p", p1, "-o", filepath.Join(dir, "src-"+n), "-b", b)
			if err != nil && strings.Contains(out, noGNUTar) {
				t.Skipf("no GNU tar here, so no bundle: %s", strings.TrimSpace(out))
			}
			if err != nil {
				t.Fatalf("bundle %s: %v\n%s", n, err, out)
			}
			data, err := os.ReadFile(b)
			if err != nil {
				t.Fatal(err)
			}
			bundles = append(bundles, data)
		}
		if !bytes.Equal(bundles[0], bundles[1]) {
			t.Fatal("two bundles of the same pins differ")
		}
		hs, bfiles := tarEntries(t, bundles[0])
		var names []string
		for _, h := range hs {
			names = append(names, h.Name)
			if strings.Contains(h.Name, ".git") || strings.HasSuffix(h.Name, ".part") {
				t.Errorf("the bundle holds %s", h.Name)
			}
			if h.ModTime.Unix() != 0 || h.Uid != 0 || h.Gid != 0 || h.Uname != "" || h.Gname != "" {
				t.Errorf("%s: time %v, owner %d:%d %q:%q; want time 0 and owner 0, unnamed", h.Name, h.ModTime, h.Uid, h.Gid, h.Uname, h.Gname)
			}
			// The pins file names this test's local repository path, so entries are checked by header.
			for _, w := range who {
				if strings.Contains(h.Name, w) || strings.Contains(h.Linkname, w) {
					t.Errorf("the bundle's entry %s holds %q", h.Name, w)
				}
			}
		}
		pinsData, _ := os.ReadFile(p1)
		if !bytes.Equal(bfiles["./ffmpreg/pins"], pinsData) {
			t.Errorf("the bundle's ffmpreg/pins is not the pins file used; entries %q", names)
		}
		for name, a := range files {
			if !bytes.Equal(bfiles[name], a) {
				t.Errorf("the bundle's %s is not the checked archive", name)
			}
		}
		if !slices.Contains(names, "./ffmpreg/fetch-sources.sh") {
			t.Errorf("the bundle lacks the scripts: %q", names)
		}
	})
	_, opus := tarEntries(t, files["./opus.tar.gz"])
	if got := string(opus["opus/package_version"]); got != "AUTO_UPDATE=no\nPACKAGE_VERSION=\"0\"\n" {
		t.Errorf("opus/package_version is %q", got)
	}
	if _, ok := opus["opus/autogen.sh"]; !ok {
		t.Error("the opus archive lacks the commit's autogen.sh")
	}
	_, ff := tarEntries(t, files["./ffmpeg.tar.gz"])
	if got := string(ff["ffmpeg/VERSION"]); got != "v1\n" {
		t.Errorf("ffmpeg/VERSION is %q", got)
	}
	_, zz := tarEntries(t, files["./zz.tar.gz"])
	if len(zz) != 1 {
		t.Errorf("zz's archive holds %d files, want the commit's one", len(zz))
	}
	// The archives are checked whole for the user and host names.
	for _, f := range [][]byte{files["./opus.tar.gz"], files["./ffmpeg.tar.gz"], files["./zz.tar.gz"]} {
		zr, err := gzip.NewReader(bytes.NewReader(f))
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(zr)
		for _, w := range who {
			if bytes.Contains(raw, []byte(w)) {
				t.Errorf("a bundle or archive holds %q", w)
			}
		}
	}
	// The archives' entries have git's tar.umask 0022 modes, 0644 and 0755, whatever this machine's
	// umask and git default (0002) are: the archive pins were recorded with them (addendum A3).
	for name, f := range map[string][]byte{"opus": files["./opus.tar.gz"], "zz": files["./zz.tar.gz"]} {
		ahs, _ := tarEntries(t, f)
		for _, h := range ahs {
			if h.Typeflag != tar.TypeReg {
				continue
			}
			want := int64(0o644)
			if strings.HasSuffix(h.Name, "autogen.sh") {
				want = 0o755
			}
			if h.Mode&0o7777 != want {
				t.Errorf("%s archive: %s has mode %o, want %o", name, h.Name, h.Mode&0o7777, want)
			}
		}
	}
	// Re-checking a sources folder runs no git: a git first on PATH, which fails and leaves a
	// marker, is never called, not even masked by || true (addendum A2).
	fake, marker := t.TempDir(), filepath.Join(t.TempDir(), "git-ran")
	if err := os.WriteFile(filepath.Join(fake, "git"), []byte("#!/bin/sh\n: >'"+marker+"'\necho git was run >&2\nexit 99\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := fake + string(os.PathListSeparator) + os.Getenv("PATH")
	if out, err := fetchSources(t, path, "-p", p1, "-o", filepath.Join(dir, "src-a")); err != nil {
		t.Errorf("re-checking the sources: %v\n%s", err, out)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("re-checking the sources ran git")
	}
	var changed bytes.Buffer
	zw := gzip.NewWriter(&changed)
	_, _ = zw.Write([]byte("changed"))
	_ = zw.Close()
	if err := os.WriteFile(filepath.Join(dir, "src-a", "zz.tar.gz"), changed.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err = fetchSources(t, path, "-p", p1, "-o", filepath.Join(dir, "src-a"))
	if err == nil || !strings.Contains(out, "git version x") || !strings.Contains(out, "re-derive") || strings.Contains(out, "git was run") {
		t.Errorf("a changed archive gave %v:\n%s", err, out)
	}
}

// noGNUTar is the part of fetch-sources.sh's refusal of -b without GNU tar that the tests look for.
const noGNUTar = "-b needs GNU tar"

// TestFetchSourcesNeedsGNUTar: with a tar that is not GNU tar first on PATH and no gtar, -b refuses
// with a clear message before it creates anything in -o or writes the bundle (macOS ships bsdtar,
// which lacks --sort, --mtime and --owner).
func TestFetchSourcesNeedsGNUTar(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fetch-sources.sh is a POSIX shell script")
	}
	if p, err := exec.LookPath("gtar"); err == nil {
		t.Skipf("this host has a gtar (%s) that a fake tar cannot hide", p)
	}
	fake, dir := t.TempDir(), t.TempDir()
	bsd := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo 'bsdtar 3.5.3 - libarchive 3.5.3'; exit 0; fi\n" +
		": >'" + filepath.Join(dir, "tar-ran") + "'\nexit 1\n"
	if err := os.WriteFile(filepath.Join(fake, "tar"), []byte(bsd), 0o755); err != nil {
		t.Fatal(err)
	}
	pins := filepath.Join(dir, "pins")
	if err := os.WriteFile(pins, []byte("# no entries\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, bundle := filepath.Join(dir, "out"), filepath.Join(dir, "b.tar.gz")
	got, err := fetchSources(t, fake+string(os.PathListSeparator)+os.Getenv("PATH"), "-p", pins, "-o", out, "-b", bundle)
	if err == nil || !strings.Contains(got, noGNUTar) {
		t.Errorf("-b with a bsdtar gave %v, want the refusal %q:\n%s", err, noGNUTar, got)
	}
	for _, p := range []string{out, bundle, filepath.Join(dir, "tar-ran")} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("a refused -b left %s", p)
		}
	}
	// Without -b, the same tar is not needed.
	if got, err := fetchSources(t, fake+string(os.PathListSeparator)+os.Getenv("PATH"), "-p", pins, "-o", out); err != nil {
		t.Errorf("fetching without -b needed GNU tar: %v\n%s", err, got)
	}
}

// TestFetchSourcesAppleGitVersion: -r records git=<version> as one word, also from Apple's git,
// whose --version ends " (Apple Git-NNN)" (macOS's own git).
func TestFetchSourcesAppleGitVersion(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fetch-sources.sh is a POSIX shell script")
	}
	bare, c0, _ := localRepo(t)
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip(err)
	}
	fake, dir := t.TempDir(), t.TempDir()
	apple := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo 'git version 2.39.5 (Apple Git-154)'; exit 0; fi\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(fake, "git"), []byte(apple), 0o755); err != nil {
		t.Fatal(err)
	}
	pins := filepath.Join(dir, "pins")
	if err := os.WriteFile(pins, []byte("zz git main file://"+filepath.ToSlash(bare)+" "+c0+" archive="+unpinned+" git="+unpinned+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := fetchSources(t, fake+string(os.PathListSeparator)+os.Getenv("PATH"), "-r", "-p", pins, "-o", filepath.Join(dir, "rec"))
	if err != nil {
		t.Fatalf("-r: %v\n%s", err, out)
	}
	if !regexp.MustCompile(`(?m)^zz archive=[0-9a-f]{64} git=2\.39\.5$`).MatchString(out) {
		t.Errorf("-r with Apple's git printed:\n%s\nwant zz archive=<sha256> git=2.39.5", out)
	}
}

// TestFetchSourcesEmptyOut: fetch-sources.sh refuses an empty -o, which would make its clean-ups act
// on / (review addendum nit).
func TestFetchSourcesEmptyOut(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fetch-sources.sh is a POSIX shell script")
	}
	p := filepath.Join(t.TempDir(), "pins")
	if err := os.WriteFile(p, []byte("# empty\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := fetchSources(t, "", "-p", p, "-o", "")
	if err == nil || !strings.Contains(out, "-o") {
		t.Errorf("an empty -o gave %v:\n%s", err, out)
	}
}

// releaseOfferGuard is the tripwire of the written offer (M8's engine swap; it replaces PR 2c's
// source-bundle guard): once the wasi-sdk digest is filled, the engine can be rebuilt and released,
// so NOTICE must hold the written offer of its source (sourceOffer). That check-dist checks each
// archive's NOTICE for it is TestReleaseOfferGuard's second half.
func releaseOfferGuard(pins, notice []byte) error {
	ps, err := parsePins(pins)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(ps, func(p pin) bool { return p.kind == "image" })
	if i < 0 {
		return errors.New("pins has no image entry")
	}
	if ps[i].pin == "sha256:"+unpinned || holdsOffer(notice) {
		return nil
	}
	return fmt.Errorf("the wasi-sdk digest is filled (%s) but NOTICE lacks the written offer of the engine's source "+
		"(tools/dev's sourceOffer), which check-dist requires in every archive: the digest and the offer land together (the engine swap)", ps[i].pin)
}

// TestReleaseOfferGuard: the repository's pins and NOTICE pass the guard; a filled digest with a
// NOTICE that lacks the offer fails it, and passes with the offer. check-dist refuses a dist whose
// archives' NOTICE lacks the offer.
func TestReleaseOfferGuard(t *testing.T) {
	pins, err := os.ReadFile(filepath.Join(ffmpregDir, "pins"))
	if err != nil {
		t.Fatal(err)
	}
	notice, err := os.ReadFile(filepath.Join("..", "..", "NOTICE"))
	if err != nil {
		t.Fatal(err)
	}
	if err := releaseOfferGuard(pins, notice); err != nil {
		t.Error(err)
	}
	filled := []byte(strings.Replace(string(pins), "sha256:"+unpinned, "sha256:"+strings.Repeat("ab", 32), 1))
	if err := releaseOfferGuard(filled, []byte("qrvt\n\nno offer\n")); err == nil {
		t.Error("a filled digest with no offer in NOTICE passed")
	}
	if err := releaseOfferGuard(filled, []byte(fakeNotice)); err != nil {
		t.Errorf("a filled digest with the offer in NOTICE: %v", err)
	}
	if err := releaseOfferGuard([]byte("# no image\n"), []byte(fakeNotice)); err == nil {
		t.Error("pins with no image entry passed")
	}
	// check-dist checks it: an archive whose NOTICE lacks the offer is refused.
	dist := fakeDist(t, nil)
	writeTarGz(t, filepath.Join(dist, "qrvt_1.0.0_linux_amd64.tar.gz"), []string{"LICENSE", "README.md", "qrvt"})
	if err := checkRelease(dist, repoGoreleaser, noBinCheck); err == nil {
		t.Error("check-dist passed an archive without NOTICE")
	}
	dist = fakeDist(t, nil)
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for n, c := range map[string]string{"LICENSE": "x", "NOTICE": "qrvt\n", "README.md": "x", "qrvt": "x"} {
		_ = tw.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(c)), Typeflag: tar.TypeReg})
		_, _ = tw.Write([]byte(c))
	}
	_ = tw.Close()
	_ = zw.Close()
	if err := os.WriteFile(filepath.Join(dist, "qrvt_1.0.0_linux_amd64.tar.gz"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkRelease(dist, repoGoreleaser, noBinCheck); err == nil || !strings.Contains(err.Error(), "lacks the written offer") {
		t.Errorf("check-dist of an archive whose NOTICE lacks the offer gave %v", err)
	}
}

// TestFetchSourcesTarHash: an archive pin is the SHA-256 of the uncompressed tar stream, so the
// same archive compressed at another gzip level (gzip -n -1, gzip -n -9) still matches its pin; a
// changed tar stream fails, naming both git versions and -r.
func TestFetchSourcesTarHash(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fetch-sources.sh is a POSIX shell script")
	}
	bare, c0, _ := localRepo(t)
	dir := t.TempDir()
	write := func(name, archive, gitv string) string {
		p := filepath.Join(dir, name)
		l := "zz git main file://" + filepath.ToSlash(bare) + " " + c0 + " archive=" + archive + " git=" + gitv + "\n"
		if err := os.WriteFile(p, []byte(l), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	out, err := fetchSources(t, "", "-r", "-p", write("pins0", unpinned, unpinned), "-o", filepath.Join(dir, "rec"))
	if err != nil {
		t.Fatalf("-r: %v\n%s", err, out)
	}
	f := strings.Fields(strings.TrimSpace(out[strings.Index(out, "zz archive="):]))
	pin := strings.TrimPrefix(f[1], "archive=")
	gz, err := os.ReadFile(filepath.Join(dir, "rec", "zz.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	if got := sha256Hex(raw); got != pin {
		t.Fatalf("-r printed archive=%s; the uncompressed tar's SHA-256 is %s", pin, got)
	}
	pins := write("pins", pin, "9.9.9")
	for _, level := range []int{gzip.BestSpeed, gzip.BestCompression} {
		var b bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&b, level)
		_, _ = zw.Write(raw)
		_ = zw.Close()
		src := filepath.Join(dir, "lvl")
		if err := os.MkdirAll(src, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "zz.tar.gz"), b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := fetchSources(t, "", "-p", pins, "-o", src); err != nil {
			t.Errorf("gzip level %d: %v\n%s", level, err, out)
		}
	}
	// A different tar stream for the same commit fails closed, naming both git versions and -r.
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	_, _ = zw.Write(append(raw, 0))
	_ = zw.Close()
	if err := os.WriteFile(filepath.Join(dir, "lvl", "zz.tar.gz"), b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err = fetchSources(t, "", "-p", pins, "-o", filepath.Join(dir, "lvl"))
	if err == nil || !strings.Contains(out, "9.9.9") || !strings.Contains(out, "-r") {
		t.Errorf("a different tar stream gave %v:\n%s", err, out)
	}
	// A fresh fetch whose tar stream differs from the pin names this git and the pinned one.
	out, err = fetchSources(t, "", "-p", write("pins2", strings.Repeat("0", 64), "9.9.9"), "-o", filepath.Join(dir, "fresh"))
	if err == nil || !strings.Contains(out, "9.9.9") || !strings.Contains(out, "git version 2.") || !strings.Contains(out, "-r") {
		t.Errorf("a fresh fetch whose tar differs from the pin gave %v:\n%s", err, out)
	}
}
