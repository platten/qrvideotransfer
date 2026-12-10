package main

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var releaseTagsLine = regexp.MustCompile(`^\s*-\s*RELEASE_TAGS=(.*)$`)

// releaseTagsFrom returns the release build's tag set from the text of .goreleaser.yaml, where it
// is defined exactly once as `- RELEASE_TAGS=<comma-separated tags>`.
func releaseTagsFrom(b []byte) (string, error) {
	var found []string
	for _, l := range lines(b) {
		if m := releaseTagsLine.FindStringSubmatch(l); m != nil {
			found = append(found, strings.TrimSpace(m[1]))
		}
	}
	if len(found) != 1 {
		return "", fmt.Errorf(".goreleaser.yaml defines RELEASE_TAGS %d times, want once", len(found))
	}
	if !regexp.MustCompile(`^[A-Za-z0-9_.,]*$`).MatchString(found[0]) {
		return "", fmt.Errorf("RELEASE_TAGS=%q is not a comma-separated list of build tags", found[0])
	}
	return found[0], nil
}

// releaseTags returns the release build's tag set from the repository's .goreleaser.yaml.
func releaseTags() (string, error) {
	b, err := os.ReadFile(".goreleaser.yaml")
	if err != nil {
		return "", err
	}
	return releaseTagsFrom(b)
}

// releaseSnapshot runs the whole release locally without publishing anything, then checks that
// every target and package format was produced.
func releaseSnapshot(args []string) error {
	_ = newFlags("release-snapshot").Parse(args) // ExitOnError: never returns an error
	gr, err := find(toolNamed("goreleaser"))
	if err != nil {
		return err
	}
	syft, err := find(toolNamed("syft"))
	if err != nil {
		return err
	}
	env := releaseSnapshotEnv(filepath.Dir(syft))
	if err := run(env, gr, "check"); err != nil {
		return err
	}
	// Signing needs the release workflow's OIDC identity, so the snapshot skips it.
	if err := run(env, gr, "release", "--snapshot", "--clean", "--skip=sign"); err != nil {
		return err
	}
	if err := checkRelease("dist", ".goreleaser.yaml", checkStatic); err != nil {
		return err
	}
	fmt.Println("release snapshot: all five targets, deb, rpm, apk, SBOMs, checksums, Homebrew cask, Scoop and winget manifests")
	return nil
}

// releaseTask is the release task, the release workflow's GoReleaser step (R6 F12, M8): it runs
// `goreleaser release --clean` with the copies of GoReleaser, syft and cosign that install-tools
// verified (runRelease). The workflow's environment carries the tag, the tokens and the signing
// switches through to GoReleaser.
func releaseTask(args []string) error {
	_ = newFlags("release").Parse(args) // ExitOnError: never returns an error
	return runRelease(find, run)
}

// runRelease finds GoReleaser, syft and cosign with find, as check-workflows finds actionlint,
// and runs GoReleaser's release with run, syft's and cosign's folders first on PATH, since
// GoReleaser runs both from PATH. A tool find refuses stops it before anything runs.
func runRelease(find func(tool) (string, error), run func(env []string, name string, args ...string) error) error {
	gr, err := find(toolNamed("goreleaser"))
	if err != nil {
		return err
	}
	var dirs []string
	for _, name := range []string{"syft", "cosign"} {
		p, err := find(toolNamed(name))
		if err != nil {
			return err
		}
		if d := filepath.Dir(p); !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	path := "PATH=" + strings.Join(append(dirs, os.Getenv("PATH")), string(os.PathListSeparator))
	return run([]string{path}, gr, "release", "--clean")
}

// releaseSnapshotEnv is the environment release-snapshot adds for GoReleaser: syft's folder first on
// PATH, since GoReleaser runs syft from PATH, and SIGN_WINDOWS and SIGN_MACOS empty, so that a
// snapshot never signs, whatever the caller's environment holds.
func releaseSnapshotEnv(syftDir string) []string {
	return []string{"PATH=" + syftDir + string(os.PathListSeparator) + os.Getenv("PATH"), "SIGN_WINDOWS=", "SIGN_MACOS="}
}

// The signing secrets of each channel, as the release workflow passes them (DESIGN.md section 17).
// Windows signs with an Authenticode PKCS#12 certificate and its password; macOS signs with a
// certificate and its password and notarises with an App Store Connect API key.
var (
	windowsSigningSecrets = []string{"WINDOWS_SIGN_PFX_BASE64", "WINDOWS_SIGN_PASSWORD"}
	macosSigningSecrets   = []string{"MACOS_SIGN_P12", "MACOS_SIGN_PASSWORD", "MACOS_NOTARY_ISSUER_ID", "MACOS_NOTARY_KEY_ID", "MACOS_NOTARY_KEY"}
)

// channelMode is one channel's signing mode: "on" when every secret is set (not empty), "off" when
// none is, and otherwise an error naming the secrets set and those missing, never a value.
func channelMode(channel string, env map[string]string, secrets []string) (string, error) {
	var set, missing []string
	for _, s := range secrets {
		if env[s] != "" {
			set = append(set, s)
		} else {
			missing = append(missing, s)
		}
	}
	switch {
	case len(missing) == 0:
		return "on", nil
	case len(set) == 0:
		return "off", nil
	}
	return "", fmt.Errorf("%s signing is partly configured: %s set, %s missing; set all of its secrets or none",
		channel, strings.Join(set, ", "), strings.Join(missing, ", "))
}

// signingMode decides, from the environment env, whether the release signs for Windows and for
// macOS: each "on" or "off". Windows is on only when WINDOWS_SIGN_PFX_BASE64 and
// WINDOWS_SIGN_PASSWORD are both set, macOS only when all five MACOS_* secrets are. A partial set
// of either is an error naming the missing secrets, and both modes are then "".
func signingMode(env map[string]string) (windows, macos string, err error) {
	windows, werr := channelMode("Windows", env, windowsSigningSecrets)
	macos, merr := channelMode("macOS", env, macosSigningSecrets)
	if err = errors.Join(werr, merr); err != nil {
		return "", "", err
	}
	return windows, macos, nil
}

// writeSigningMode prints the signing modes of env to w and, when output (the workflow's
// $GITHUB_OUTPUT) is not empty, appends windows=on|off and macos=on|off to it. On a partial set
// it prints each error as a workflow ::error:: line, writes no output, and returns the error.
func writeSigningMode(env map[string]string, w io.Writer, output string) error {
	windows, macos, err := signingMode(env)
	if err != nil {
		for _, l := range strings.Split(err.Error(), "\n") {
			_, _ = fmt.Fprintf(w, "::error::%s\n", l)
		}
		return err
	}
	_, _ = fmt.Fprintf(w, "signing-mode: windows=%s macos=%s\n", windows, macos)
	if output == "" {
		return nil
	}
	f, err := os.OpenFile(output, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(f, "windows=%s\nmacos=%s\n", windows, macos)
	return errors.Join(err, f.Close())
}

// signingModeTask is the signing-mode task, the release workflow's first signing step: it reads
// the seven signing secrets from the environment and reports the two modes (writeSigningMode).
func signingModeTask(args []string) error {
	_ = newFlags("signing-mode").Parse(args) // ExitOnError: never returns an error
	env := map[string]string{}
	for _, s := range slices.Concat(windowsSigningSecrets, macosSigningSecrets) {
		env[s] = os.Getenv(s)
	}
	return writeSigningMode(env, os.Stdout, os.Getenv("GITHUB_OUTPUT"))
}

// distArtifact is the part of an entry of GoReleaser's dist/artifacts.json that checkDist reads.
type distArtifact struct {
	Name   string         `json:"name"`
	Path   string         `json:"path"`
	Goos   string         `json:"goos"`
	Goarch string         `json:"goarch"`
	Type   string         `json:"type"`
	Extra  map[string]any `json:"extra"`
}

// archiveMembers returns the base names of the regular files in a tar.gz or zip archive.
func archiveMembers(p string, zipped bool) ([]string, error) {
	var names []string
	if zipped {
		zr, err := zip.OpenReader(p)
		if err != nil {
			return nil, err
		}
		defer func() { _ = zr.Close() }()
		for _, f := range zr.File {
			if !f.FileInfo().IsDir() {
				names = append(names, path.Base(f.Name))
			}
		}
		return names, nil
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return names, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeReg {
			names = append(names, path.Base(h.Name))
		}
	}
}

// archiveMemberLimit is how much of an archive member archiveMember and archiveFiles read.
const archiveMemberLimit = 1 << 20

// walkArchive calls fn with the name and a reader of each regular file in a tar.gz or zip archive,
// in order, until fn returns true or an error.
func walkArchive(p string, zipped bool, fn func(name string, r io.Reader) (bool, error)) error {
	if zipped {
		zr, err := zip.OpenReader(p)
		if err != nil {
			return err
		}
		defer func() { _ = zr.Close() }()
		for _, f := range zr.File {
			if f.FileInfo().IsDir() {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				return err
			}
			stop, err := fn(f.Name, rc)
			_ = rc.Close()
			if stop || err != nil {
				return err
			}
		}
		return nil
	}
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		if stop, err := fn(h.Name, tr); stop || err != nil {
			return err
		}
	}
}

// archiveMember returns the content, up to 1 MiB, of the first regular file whose base name is base
// in a tar.gz or zip archive.
func archiveMember(p string, zipped bool, base string) ([]byte, error) {
	var content []byte
	found := false
	err := walkArchive(p, zipped, func(name string, r io.Reader) (bool, error) {
		if path.Base(name) != base {
			return false, nil
		}
		found = true
		var err error
		content, err = io.ReadAll(io.LimitReader(r, archiveMemberLimit))
		return true, err
	})
	if err == nil && !found {
		err = fmt.Errorf("%s has no %s", p, base)
	}
	return content, err
}

// archiveFiles returns the content, up to 1 MiB each, of the regular files of a tar.gz or zip
// archive whose names (full paths in the archive) are in names, by name.
func archiveFiles(p string, zipped bool, names []string) (map[string][]byte, error) {
	files := map[string][]byte{}
	err := walkArchive(p, zipped, func(name string, r io.Reader) (bool, error) {
		if !slices.Contains(names, name) {
			return false, nil
		}
		b, err := io.ReadAll(io.LimitReader(r, archiveMemberLimit))
		files[name] = b
		return false, err
	})
	return files, err
}

func fileSHA256(p string) (string, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}

// checkDist checks a GoReleaser dist directory: a static binary and an archive (zip on Windows,
// tar.gz elsewhere, holding the binary, LICENSE, NOTICE with the written offer of the engine's
// source, README.md, and every engine licence notice of engineNotices at its repository path, with
// the SHA-256 the table records and the same bytes as the repository's copy beside dir) for each of the five targets, and none for another (macOS Intel is not supported); deb, rpm and apk packages for
// both Linux targets; an SBOM per archive; a checksum file that covers them; the Homebrew cask
// and the Scoop and winget manifests.
func checkDist(dir string, checkBin func(path, goos string) error) error {
	b, err := os.ReadFile(filepath.Join(dir, "artifacts.json"))
	if err != nil {
		return err
	}
	var arts []distArtifact
	if err := json.Unmarshal(b, &arts); err != nil {
		return fmt.Errorf("artifacts.json: %w", err)
	}
	root := filepath.Dir(dir)
	resolve := func(p string) string {
		if filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(root, filepath.FromSlash(p))
	}
	var errs []error
	fail := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	byType := map[string][]distArtifact{}
	for _, a := range arts {
		if _, err := os.Stat(resolve(a.Path)); err != nil {
			fail("%s %s: %v", a.Type, a.Name, err)
			continue
		}
		byType[a.Type] = append(byType[a.Type], a)
	}
	pick := func(typ, goos, goarch string, extra func(distArtifact) bool) []distArtifact {
		var out []distArtifact
		for _, a := range byType[typ] {
			if a.Goos == goos && a.Goarch == goarch && (extra == nil || extra(a)) {
				out = append(out, a)
			}
		}
		return out
	}
	// A binary or archive that GoReleaser built for a platform that is not a target (darwin/amd64,
	// for example, if the configuration's ignore entry were lost) is an error. Only artifacts.json,
	// which `--clean` regenerates, is read, so files left in a local dist are not seen.
	for _, typ := range []string{"Binary", "Archive"} {
		for _, a := range byType[typ] {
			if !slices.Contains(targets, [2]string{a.Goos, a.Goarch}) {
				why := ""
				if a.Goos == "darwin" && a.Goarch == "amd64" {
					why = " (macOS Intel is not supported)"
				}
				fail("stray %s %s: %s/%s is not a release target%s; remove it", typ, a.Path, a.Goos, a.Goarch, why)
			}
		}
	}
	for _, t := range targets {
		goos, goarch := t[0], t[1]
		bin := "qrvt"
		if goos == "windows" {
			bin += ".exe"
		}
		bins := pick("Binary", goos, goarch, nil)
		if len(bins) == 0 {
			fail("no binary for %s/%s", goos, goarch)
		}
		for _, a := range bins {
			if err := checkBin(resolve(a.Path), goos); err != nil {
				fail("binary for %s/%s: %v", goos, goarch, err)
			}
		}
		archives := pick("Archive", goos, goarch, nil)
		if len(archives) == 0 {
			fail("no archive for %s/%s", goos, goarch)
		}
		for _, a := range archives {
			want := archive(goos)
			if got, _ := a.Extra["Format"].(string); got != want {
				fail("%s/%s archive is %s, want %s", goos, goarch, got, want)
				continue
			}
			members, err := archiveMembers(resolve(a.Path), want == "zip")
			if err != nil {
				fail("%s: %v", a.Name, err)
				continue
			}
			for _, m := range []string{bin, "LICENSE", "NOTICE", "README.md"} {
				if !slices.Contains(members, m) {
					fail("%s lacks %s", a.Name, m)
				}
			}
			// The written offer of the engine's source travels in NOTICE (sourceOffer).
			if slices.Contains(members, "NOTICE") {
				if notice, err := archiveMember(resolve(a.Path), want == "zip", "NOTICE"); err != nil {
					fail("%s: %v", a.Name, err)
				} else if !holdsOffer(notice) {
					fail("%s's NOTICE lacks the written offer of the engine's source", a.Name)
				}
			}
			// The engine's licence notices travel at their repository paths, as the repository holds
			// them (engineNotices; TestEngineNotices ties those to their pinned sources).
			var names []string
			for _, n := range engineNotices {
				names = append(names, n.file())
			}
			got, err := archiveFiles(resolve(a.Path), want == "zip", names)
			if err != nil {
				fail("%s: %v", a.Name, err)
				continue
			}
			for _, n := range engineNotices {
				name := n.file()
				b, ok := got[name]
				if !ok {
					fail("%s lacks %s", a.Name, name)
					continue
				}
				// The table's SHA-256 too, so that check-dist stands on its own even if a step changed
				// the checkout before GoReleaser ran.
				if sum := sha256Hex(b); sum != n.sha256 {
					fail("%s's %s has SHA-256 %s, engineNotices records %s", a.Name, name, sum, n.sha256)
				}
				if repo, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name))); err != nil {
					fail("%s: %v", a.Name, err)
				} else if !bytes.Equal(b, repo) {
					fail("%s's %s differs from the repository's", a.Name, name)
				}
			}
		}
		if goos == "linux" {
			for _, f := range []string{"deb", "rpm", "apk"} {
				if len(pick("Linux Package", goos, goarch, func(a distArtifact) bool { return a.Extra["Format"] == f })) == 0 {
					fail("no %s package for %s/%s", f, goos, goarch)
				}
			}
		}
	}
	if s, a := len(byType["SBOM"]), len(byType["Archive"]); s != a {
		fail("%d SBOMs for %d archives", s, a)
	}
	for _, typ := range []string{"Checksum", "Homebrew Cask", "Scoop Manifest", "Winget Manifest"} {
		if len(byType[typ]) == 0 {
			fail("no %s", typ)
		}
	}
	// The cask must not point at a macOS Intel archive, whose name holds darwin_amd64.
	for _, a := range byType["Homebrew Cask"] {
		if b, err := os.ReadFile(resolve(a.Path)); err != nil {
			fail("%s %s: %v", a.Type, a.Name, err)
		} else if strings.Contains(string(b), "darwin_amd64") {
			fail("%s %s names darwin_amd64 (macOS Intel is not supported)", a.Type, a.Name)
		}
	}
	if sums := byType["Checksum"]; len(sums) > 0 {
		errs = append(errs, checkSums(resolve(sums[0].Path), slices.Concat(byType["Archive"], byType["Linux Package"], byType["SBOM"]), resolve)...)
	}
	return errors.Join(errs...)
}

// checkSums checks that a checksum file lists each artifact with its current SHA-256.
func checkSums(file string, arts []distArtifact, resolve func(string) string) []error {
	f, err := os.Open(file)
	if err != nil {
		return []error{err}
	}
	defer func() { _ = f.Close() }()
	listed := map[string]string{}
	s := bufio.NewScanner(f)
	for s.Scan() {
		if fl := strings.Fields(s.Text()); len(fl) == 2 {
			listed[fl[1]] = fl[0]
		}
	}
	var errs []error
	for _, a := range arts {
		got, err := fileSHA256(resolve(a.Path))
		switch want, ok := listed[a.Name]; {
		case err != nil:
			errs = append(errs, err)
		case !ok:
			errs = append(errs, fmt.Errorf("checksum file does not list %s", a.Name))
		case got != want:
			errs = append(errs, fmt.Errorf("checksum of %s is %s, file lists %s", a.Name, got, want))
		}
	}
	return errs
}

// osslsigncodeArgs returns the arguments that Authenticode-sign in with the PKCS#12 certificate
// pfx (password in the file pass) and an RFC 3161 timestamp from ts, writing out.
func osslsigncodeArgs(pfx, pass, ts, in, out string) []string {
	return []string{"sign", "-pkcs12", pfx, "-readpass", pass, "-n", "qrvt", "-i", "https://github.com/platten/qrvideotransfer",
		"-h", "sha256", "-ts", ts, "-in", in, "-out", out}
}

// signWindows is the sign-windows task, run by GoReleaser after each Windows build. It signs the
// binary in place with osslsigncode when WINDOWS_SIGN_PFX_BASE64 (a base64 PKCS#12 certificate)
// is set, with WINDOWS_SIGN_PASSWORD and optionally WINDOWS_SIGN_TIMESTAMP_URL; otherwise it does
// nothing.
func signWindows(args []string) error {
	fs := newFlags("sign-windows")
	_ = fs.Parse(args) // ExitOnError: never returns an error
	if fs.NArg() != 1 {
		return errors.New("usage: sign-windows <binary.exe>")
	}
	bin := fs.Arg(0)
	enc := os.Getenv("WINDOWS_SIGN_PFX_BASE64")
	if enc == "" {
		fmt.Println("sign-windows: no certificate configured; not signing", bin)
		return nil
	}
	pfx, err := base64.StdEncoding.DecodeString(strings.TrimSpace(enc))
	if err != nil {
		return fmt.Errorf("WINDOWS_SIGN_PFX_BASE64: %w", err)
	}
	tool, err := exec.LookPath("osslsigncode")
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "qrvt-sign-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	cert, pass := filepath.Join(tmp, "cert.pfx"), filepath.Join(tmp, "pass")
	if err := os.WriteFile(cert, pfx, 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(pass, []byte(os.Getenv("WINDOWS_SIGN_PASSWORD")), 0o600); err != nil {
		return err
	}
	ts := os.Getenv("WINDOWS_SIGN_TIMESTAMP_URL")
	if ts == "" {
		ts = "http://timestamp.digicert.com"
	}
	signed := filepath.Join(tmp, filepath.Base(bin))
	if err := run(nil, tool, osslsigncodeArgs(cert, pass, ts, bin, signed)...); err != nil {
		return err
	}
	b, err := os.ReadFile(signed)
	if err != nil {
		return err
	}
	return os.WriteFile(bin, b, 0o755)
}
