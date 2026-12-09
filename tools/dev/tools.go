package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// tool is a pinned developer tool. A tool with an asset is downloaded from its GitHub release and
// checked against the pinned SHA-256 of that archive (from the release's checksum file, recorded
// on 2026-11-13); this takes seconds, where building golangci-lint and GoReleaser from source took
// minutes on CI runners. A tool without an asset is built with go install. install-tools records
// beside each tool it installs the pin and the installed binary's SHA-256 (writeStamp), and find
// uses only that copy, still unchanged: never a binary found on PATH.
type tool struct {
	name, version string
	// pkg is the go install path, used when no asset is pinned.
	pkg string
	// versionArgs prints a version containing version; nil reads the binary's Go build info.
	versionArgs []string
	asset       func(goos, goarch string) string
	sha256      map[string]string // by "goos/goarch"
	// raw: the release asset is the binary itself, not an archive holding it.
	raw bool
	// releaseOnly: used only by the release workflow, so install-tools and check-tools take it
	// only when -only names it, never by default.
	releaseOnly bool
	// checksums is the URL of the release's own checksums file, if it publishes one: the
	// pinned-asset check (TestPinnedAssetHashes) compares each download against it.
	checksums string
}

// toBePinned is the placeholder of a checksum not yet recorded (M8: a pin that has to be fetched
// and checked on a machine with the network). TestPinnedToolsCoverTargets accepts it in place of
// 64 hex digits; install-tools refuses to install under it, and the release's verify job refuses
// to release while one remains (check-pins).
const toBePinned = "TO-BE-PINNED"

// toolPlaceholders lists, as "tool goos/goarch", every checksum of ts still toBePinned, sorted.
func toolPlaceholders(ts []tool) []string {
	var left []string
	for _, t := range ts {
		for key, sum := range t.sha256 {
			if sum == toBePinned {
				left = append(left, t.name+" "+key)
			}
		}
	}
	slices.Sort(left)
	return left
}

func ghAsset(repo, tag, name string) string {
	return "https://github.com/" + repo + "/releases/download/" + tag + "/" + name
}

// archive returns the archive format of the release assets for goos.
func archive(goos string) string {
	if goos == "windows" {
		return "zip"
	}
	return "tar.gz"
}

// Pinned versions (IMPLEMENTATION_PROMPT.md section 3; syft, actionlint and go-licenses were
// looked up on 2026-11-13).
var tools = []tool{
	{
		name: "golangci-lint", version: "2.15.0", versionArgs: []string{"version"},
		asset: func(goos, goarch string) string {
			return ghAsset("golangci/golangci-lint", "v2.15.0", fmt.Sprintf("golangci-lint-2.15.0-%s-%s.%s", goos, goarch, archive(goos)))
		},
		sha256: map[string]string{
			"linux/amd64":   "9b7fe6a6bf6334b98decf8d86b11415ea7889afdabdd1959fdce23af2a9ebcea",
			"linux/arm64":   "b4d8f17068b35ee6060cc2f69a16fb48740d706fbba81661c318649c114a6998",
			"darwin/arm64":  "d1e409481a8ca846c4bc97e781eb5cb1bd5c23353a0b3977a1cbda1b1b6447d5",
			"windows/amd64": "cd7ea6063c95de245e17e5246e42bdc14bb221792c429dbd239ab3a6ade6ca6a",
			"windows/arm64": "4fb8988abf186158e30af1b8a0fb3671cf2cb02bc91d7e6ce6996f4c1e922e9a",
		},
	},
	{
		name: "goreleaser", version: "2.20.2", versionArgs: []string{"--version"},
		asset: func(goos, goarch string) string {
			o := map[string]string{"linux": "Linux", "darwin": "Darwin", "windows": "Windows"}[goos]
			a := map[string]string{"amd64": "x86_64", "arm64": "arm64"}[goarch]
			return ghAsset("goreleaser/goreleaser", "v2.20.2", fmt.Sprintf("goreleaser_%s_%s.%s", o, a, archive(goos)))
		},
		sha256: map[string]string{
			"linux/amd64":   "f3d24969a7389a46613875711d15a96d8f6ef1553d84c6ace09d69ac1e7d44c0",
			"linux/arm64":   "f0fa989c3531348e8f975aac647eb187a09046f8a34c54e0b79bed66c84b7f96",
			"darwin/arm64":  "4e68482f6bbdb2d3ce7f835be50a4eb7287ee999cefc563c49c5f42ad3778c78",
			"windows/amd64": "d230d6def8b6059b277d472a2790501516b429ffe83b91469daad8b7736b8a5d",
			"windows/arm64": "cf152a7d59e3d7d9cf278c7463e3f2b26cc28555e8fdea95c1dcfa773cb385f1",
		},
	},
	{
		// SBOM generator used by GoReleaser.
		name: "syft", version: "1.55.0", versionArgs: []string{"version"},
		asset: func(goos, goarch string) string {
			return ghAsset("anchore/syft", "v1.55.0", fmt.Sprintf("syft_1.55.0_%s_%s.%s", goos, goarch, archive(goos)))
		},
		sha256: map[string]string{
			"linux/amd64":   "bb65249542db5fedeeb4d3f9b018b75e7264dbfbbb10486f044581a92f90490d",
			"linux/arm64":   "929bd163db2d7cd2255d3bcb8967208079813d7b46b0c952f7b794d8e2c7d304",
			"darwin/arm64":  "1217c258bd5eb91ef3189cf22a82e02f9cac07e4ce934350f428e93aff674625",
			"windows/amd64": "ada4c9b93af575f479ce80fce6629897272a2d41f300a14bc49bace020767ca2",
			"windows/arm64": "f52f7796e41e4d1ae511c228c99239fd09887077336dcb7a8c2aa7046ed7c816",
		},
	},
	{
		// Keyless signer of the release's checksum file, which GoReleaser runs from PATH; only the
		// release workflow uses it (R6 F12, M8). Its release assets are the binaries themselves.
		// windows/arm64 uses the amd64 .exe, run under emulation; whether the release has a
		// windows-arm64 binary was not checked. The checksums match cosign's published
		// cosign_checksums.txt, fetched and compared on 2026-12-09 (TestPinnedAssetHashes).
		name: "cosign", version: "3.1.4", versionArgs: []string{"version"}, raw: true, releaseOnly: true,
		checksums: ghAsset("sigstore/cosign", "v3.1.4", "cosign_checksums.txt"),
		asset: func(goos, goarch string) string {
			name := fmt.Sprintf("cosign-%s-%s", goos, goarch)
			if goos == "windows" {
				name = "cosign-windows-amd64.exe"
			}
			return ghAsset("sigstore/cosign", "v3.1.4", name)
		},
		sha256: map[string]string{
			"linux/amd64":   "424e2c97d0b45fd7a6b608a87f090f35633f4c23ece5f092d48bba11aaf4bbfa",
			"linux/arm64":   "ade83b7aac62e131cacfe96d958948b2150cc9efec46a570a2649b8e27dedad2",
			"darwin/arm64":  "9f9b8cd557cf2e5b3df3373a00baa005a86b02391e3e06dd0ce37b3a1533d3a4",
			"windows/amd64": "cbe953787074611f1334cbf37dc1cf953995bb8c45398eb4fc7bb781d29c1f2a",
			"windows/arm64": "cbe953787074611f1334cbf37dc1cf953995bb8c45398eb4fc7bb781d29c1f2a",
		},
	},
	{
		name: "actionlint", version: "1.7.12", versionArgs: []string{"-version"},
		asset: func(goos, goarch string) string {
			return ghAsset("rhysd/actionlint", "v1.7.12", fmt.Sprintf("actionlint_1.7.12_%s_%s.%s", goos, goarch, archive(goos)))
		},
		sha256: map[string]string{
			"linux/amd64":   "8aca8db96f1b94770f1b0d72b6dddcb1ebb8123cb3712530b08cc387b349a3d8",
			"linux/arm64":   "325e971b6ba9bfa504672e29be93c24981eeb1c07576d730e9f7c8805afff0c6",
			"darwin/arm64":  "aba9ced2dee8d27fecca3dc7feb1a7f9a52caefa1eb46f3271ea66b6e0e6953f",
			"windows/amd64": "6e7241b51e6817ea6a047693d8e6fed13b31819c9a0dd6c5a726e1592d22f6e9",
			"windows/arm64": "cadcf7ea4efe3a68728893813643cebe1185e5b1d4be5b96245f65c9a4d5ea41",
		},
	},
	{
		// The shell checker actionlint runs over run: scripts (check-workflows passes its path), so
		// that the checks do not depend on whichever shellcheck a runner has on PATH. Its release
		// assets name the architecture x86_64 or aarch64; the one Windows zip is x86_64, which
		// windows/arm64 runs under emulation (looked up on 2026-12-08).
		name: "shellcheck", version: "0.12.0", versionArgs: []string{"--version"},
		asset: func(goos, goarch string) string {
			name := "shellcheck-v0.12.0.zip"
			if goos != "windows" {
				a := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[goarch]
				name = fmt.Sprintf("shellcheck-v0.12.0.%s.%s.tar.gz", goos, a)
			}
			return ghAsset("koalaman/shellcheck", "v0.12.0", name)
		},
		sha256: map[string]string{
			"linux/amd64":   "11b3672390576d2dc9d7172d52d51a90f917100b07e0f840a1a96bcc6bc9294e",
			"linux/arm64":   "67c620344c90f87fe229844d537bc45499c9e6bb93efeb136d0ccf05b6f51aed",
			"darwin/arm64":  "c014f7e5f766d68c9ce6f2cd322f8c2b7e531dc7ad7f008b30ec76b6d606a307",
			"windows/amd64": "42c9b96f4fe8a066c2895af28eb6ddfc95cc90ec17d0b7ddb8ced40237418507",
			"windows/arm64": "42c9b96f4fe8a066c2895af28eb6ddfc95cc90ec17d0b7ddb8ced40237418507",
		},
	},
	{
		// Licence-compatibility check. It publishes no binaries; building it takes seconds.
		name: "go-licenses", version: "2.0.1", pkg: "github.com/google/go-licenses/v2@v2.0.1",
	},
	{
		// Vulnerability scan of the release build (its tags) and of the default build (the check
		// job); no published binaries either.
		name: "govulncheck", version: "1.9.0", pkg: "golang.org/x/vuln/cmd/govulncheck@v1.9.0",
	},
}

// toolNamed returns the pinned tool with the given name; it panics on a name not in the table,
// which is a programming error.
func toolNamed(name string) tool {
	for _, t := range tools {
		if t.name == name {
			return t
		}
	}
	panic("no pinned tool " + name)
}

// selectTools returns the tools named in a comma-separated list, or for "" every tool but the
// release tools (releaseOnly), which only a list that names them selects.
func selectTools(list string) ([]tool, error) {
	if strings.TrimSpace(list) == "" {
		var dev []tool
		for _, t := range tools {
			if !t.releaseOnly {
				dev = append(dev, t)
			}
		}
		return dev, nil
	}
	var out []tool
	for _, n := range strings.Split(list, ",") {
		n = strings.TrimSpace(n)
		found := false
		for _, t := range tools {
			if t.name == n {
				out, found = append(out, t), true
			}
		}
		if !found {
			return nil, fmt.Errorf("unknown tool %q", n)
		}
	}
	return out, nil
}

// hasVersion reports whether the binary at p is the pinned version of t.
func hasVersion(t tool, p string) (bool, string) {
	if t.versionArgs == nil {
		info, err := buildinfo.ReadFile(p)
		if err != nil {
			return false, err.Error()
		}
		return info.Main.Version == "v"+t.version, info.Main.Path + " " + info.Main.Version
	}
	out, err := output(p, t.versionArgs...)
	if err != nil {
		return false, err.Error()
	}
	return hasVersionToken(out, t.version), strings.TrimSpace(strings.SplitN(out, "\n", 2)[0])
}

// hasVersionToken reports whether out contains version, optionally preceded by "v", as a whole
// whitespace-separated token: 2.15.0 matches "version 2.15.0" and "v2.15.0" but not "2.15.01",
// "12.15.0" or "2.15.0-rc.1".
func hasVersionToken(out, version string) bool {
	for _, f := range strings.Fields(out) {
		if f == version || f == "v"+version {
			return true
		}
	}
	return false
}

// pinOf returns what install-tools verified a tool against on this platform: the pinned SHA-256 of
// its release archive, or the go install path at its pinned version, which go checks against the
// checksum database.
func pinOf(t tool) string {
	if t.asset == nil {
		return "go install " + t.pkg
	}
	return "sha256 " + t.sha256[runtime.GOOS+"/"+runtime.GOARCH] // empty, so never matched, off the five platforms
}

// stampPath is the file beside an installed tool that records its pin and the SHA-256 of the
// binary that install-tools installed under that pin.
func stampPath(bin string) string { return bin + ".qrvt-pin" }

// writeStamp records, after install-tools has verified and installed a tool into dir, its pin and
// the installed binary's SHA-256.
func writeStamp(t tool, dir string) error {
	bin := filepath.Join(dir, exe(t.name))
	sum, err := fileSHA256(bin)
	if err != nil {
		return err
	}
	return os.WriteFile(stampPath(bin), []byte(pinOf(t)+"\n"+sum+"\n"), 0o644)
}

// verifiedTool returns the path of the copy of a pinned tool that install-tools installed into
// dir, if its stamp names the current pin and the binary still has the SHA-256 recorded then.
// Nothing on PATH is used: a binary that merely prints the pinned version was never hashed.
func verifiedTool(t tool, dir string) (string, error) {
	bin := filepath.Join(dir, exe(t.name))
	if _, err := os.Stat(bin); err != nil {
		return "", err
	}
	b, err := os.ReadFile(stampPath(bin))
	if err != nil {
		return "", fmt.Errorf("%s was not installed by install-tools (no %s)", bin, filepath.Base(stampPath(bin)))
	}
	pin, sum, _ := strings.Cut(strings.TrimSpace(string(b)), "\n")
	if pin != pinOf(t) || pinOf(t) == "sha256 " || pinOf(t) == "sha256 "+toBePinned {
		return "", fmt.Errorf("%s was installed for %q, not the current pin %q", bin, pin, pinOf(t))
	}
	got, err := fileSHA256(bin)
	if err != nil {
		return "", err
	}
	if got != strings.TrimSpace(sum) {
		return "", fmt.Errorf("%s has SHA-256 %s, not the %s recorded when it was installed", bin, got, strings.TrimSpace(sum))
	}
	return bin, nil
}

// find returns the path of a pinned tool at its pinned version: the copy that install-tools
// verified and installed into GOBIN, still unchanged, and reporting the pinned version.
func find(t tool) (string, error) {
	p, err := verifiedTool(t, gobin())
	if err == nil {
		if ok, got := hasVersion(t, p); !ok {
			err = fmt.Errorf("%s reports %q", p, got)
		}
	}
	if err != nil {
		return "", fmt.Errorf("%s %s not found: %w; run: go run ./tools/dev install-tools", t.name, t.version, err)
	}
	return p, nil
}

// Download caps: a release asset, and a release's checksums file.
const (
	maxAsset     = 512 << 20
	maxChecksums = 1 << 20
)

// fetchCapped downloads url, retrying transient failures, and refuses a body over limit bytes.
func fetchCapped(c *http.Client, url string, limit int64, delay time.Duration) ([]byte, error) {
	var lastErr error
	for attempt := range 4 {
		if attempt > 0 {
			time.Sleep(delay * time.Duration(attempt))
		}
		resp, err := c.Get(url)
		if err != nil {
			lastErr = err
			continue
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		_ = resp.Body.Close()
		if err == nil && resp.StatusCode != http.StatusOK {
			err = fmt.Errorf("%s: %s", url, resp.Status)
		}
		if err != nil {
			lastErr = err
			continue
		}
		if int64(len(b)) > limit {
			return nil, fmt.Errorf("%s: larger than %d bytes", url, limit)
		}
		return b, nil
	}
	return nil, lastErr
}

// fetchVerified downloads url (fetchCapped) and checks its SHA-256.
func fetchVerified(c *http.Client, url, sum string, delay time.Duration) ([]byte, error) {
	b, err := fetchCapped(c, url, maxAsset, delay)
	if err != nil {
		return nil, err
	}
	if got := sha256Hex(b); got != sum {
		return nil, fmt.Errorf("%s: SHA-256 is %s, want %s", url, got, sum)
	}
	return b, nil
}

// fetchHashedCap is fetchHashed's limit: a release asset's.
const fetchHashedCap = maxAsset

// fetchHashed downloads url (fetchCapped, at most fetchHashedCap bytes, refusing a larger body)
// and returns it with its SHA-256 instead of checking one: for recording a pin first
// (ffmpreg-pins).
func fetchHashed(c *http.Client, url string, delay time.Duration) ([]byte, string, error) {
	b, err := fetchCapped(c, url, fetchHashedCap, delay)
	if err != nil {
		return nil, "", err
	}
	return b, sha256Hex(b), nil
}

func sha256Hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// assetReport downloads, with fetchCapped, each distinct release asset of tl's five targets and
// reports, for each target, "<tool> <goos/goarch> <url> sha256=<actual> pin=<pin> match|MISMATCH";
// a mismatch, a TO-BE-PINNED pin among them, is a problem. When tl names its release's checksums
// file, it fetches that too and reports each asset once, by file name, as
// "<asset> upstream=<hex> match|MISMATCH|absent" against the downloaded bytes; a mismatch, an
// absent line or a file that cannot be fetched is a problem. It is the pinned-asset check's core,
// run by TestPinnedAssetHashes against the network and by TestAssetReport against a local server.
func assetReport(c *http.Client, tl tool, delay time.Duration) (report, problems []string) {
	got := map[string]string{} // URL to the actual SHA-256, or "" when the download failed
	var urls []string
	for _, tg := range targets {
		key := tg[0] + "/" + tg[1]
		url, pin := tl.asset(tg[0], tg[1]), tl.sha256[key]
		sum, seen := got[url]
		if !seen {
			b, err := fetchCapped(c, url, maxAsset, delay)
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s %s: %v", tl.name, key, err))
			} else {
				sum = sha256Hex(b)
			}
			got[url] = sum
			urls = append(urls, url)
		}
		if sum == "" {
			continue
		}
		status := "match"
		if sum != pin {
			status = "MISMATCH"
			problems = append(problems, fmt.Sprintf("%s %s: %s has SHA-256 %s, pinned %s", tl.name, key, url, sum, pin))
		}
		report = append(report, fmt.Sprintf("%s %s %s sha256=%s pin=%s %s", tl.name, key, url, sum, pin, status))
	}
	if tl.checksums == "" {
		return report, problems
	}
	b, err := fetchCapped(c, tl.checksums, maxChecksums, delay)
	if err != nil {
		return report, append(problems, fmt.Sprintf("%s checksums file: %v", tl.name, err))
	}
	upstream := map[string]string{}
	for _, l := range lines(b) {
		if f := strings.Fields(l); len(f) == 2 {
			upstream[strings.TrimPrefix(f[1], "*")] = f[0]
		}
	}
	for _, url := range urls {
		if got[url] == "" {
			continue
		}
		name := path.Base(url)
		up, ok := upstream[name]
		switch {
		case !ok:
			report = append(report, name+" upstream=- absent")
			problems = append(problems, fmt.Sprintf("%s: %s has no line for %s", tl.name, tl.checksums, name))
		case up == got[url]:
			report = append(report, name+" upstream="+up+" match")
		default:
			report = append(report, name+" upstream="+up+" MISMATCH")
			problems = append(problems, fmt.Sprintf("%s: %s lists %s for %s, downloaded %s", tl.name, tl.checksums, up, name, got[url]))
		}
	}
	return report, problems
}

// extractBinary writes the archive member whose base name is name to out, executable.
func extractBinary(data []byte, name string, zipped bool, out string) error {
	var r io.Reader
	if zipped {
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return err
		}
		for _, f := range zr.File {
			if path.Base(f.Name) == name && !f.FileInfo().IsDir() {
				rc, err := f.Open()
				if err != nil {
					return err
				}
				defer func() { _ = rc.Close() }()
				r = rc
				break
			}
		}
	} else {
		gz, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return err
		}
		tr := tar.NewReader(gz)
		for {
			h, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
			if path.Base(h.Name) == name && h.Typeflag == tar.TypeReg {
				r = tr
				break
			}
		}
	}
	if r == nil {
		return fmt.Errorf("archive has no %s", name)
	}
	return writeBinary(r, out)
}

// writeBinary writes r to out, executable, through a temporary file renamed into place.
func writeBinary(r io.Reader, out string) error {
	tmp := out + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, out)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// installTool installs one pinned tool into dir.
func installTool(c *http.Client, t tool, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if t.asset == nil {
		if err := run([]string{"CGO_ENABLED=0", "GOBIN=" + dir}, "go", "install", t.pkg); err != nil {
			return err
		}
		return writeStamp(t, dir)
	}
	key := runtime.GOOS + "/" + runtime.GOARCH
	sum, ok := t.sha256[key]
	if !ok {
		return fmt.Errorf("%s: no pinned release asset for %s", t.name, key)
	}
	if sum == toBePinned {
		return fmt.Errorf("%s: the checksum for %s is still %s; it is not installed until it is recorded", t.name, key, toBePinned)
	}
	url := t.asset(runtime.GOOS, runtime.GOARCH)
	fmt.Fprintf(os.Stderr, "+ download %s\n", url)
	data, err := fetchVerified(c, url, sum, 5*time.Second)
	if err != nil {
		return err
	}
	out := filepath.Join(dir, exe(t.name))
	if t.raw {
		err = writeBinary(bytes.NewReader(data), out)
	} else {
		err = extractBinary(data, exe(t.name), strings.HasSuffix(url, ".zip"), out)
	}
	if err != nil {
		return err
	}
	return writeStamp(t, dir)
}

func checkTools(args []string) error {
	fs := newFlags("check-tools")
	only := fs.String("only", "", "comma-separated tools to check (default all)")
	_ = fs.Parse(args) // ExitOnError: never returns an error
	sel, err := selectTools(*only)
	if err != nil {
		return err
	}
	var errs []error
	if err := checkGo(); err != nil {
		errs = append(errs, err)
	} else {
		fmt.Println("ok  go", goVersion)
	}
	if _, err := exec.LookPath("git"); err != nil {
		errs = append(errs, errors.New("git not found"))
	} else {
		fmt.Println("ok  git")
	}
	for _, t := range sel {
		if p, err := find(t); err != nil {
			errs = append(errs, err)
		} else {
			fmt.Printf("ok  %s %s (%s)\n", t.name, t.version, p)
		}
	}
	return errors.Join(errs...)
}

func installTools(args []string) error {
	fs := newFlags("install-tools")
	dry := fs.Bool("dry-run", false, "print what would be installed and stop")
	only := fs.String("only", "", "comma-separated tools to install (default all)")
	_ = fs.Parse(args) // ExitOnError: never returns an error
	if err := checkGo(); err != nil {
		return fmt.Errorf("%w; run scripts/setup.sh or scripts/setup.ps1 first", err)
	}
	sel, err := selectTools(*only)
	if err != nil {
		return err
	}
	var missing []tool
	for _, t := range sel {
		if _, err := find(t); err != nil {
			missing = append(missing, t)
		}
	}
	if len(missing) == 0 {
		fmt.Println("All pinned tools are installed.")
		return nil
	}
	dir := gobin()
	fmt.Printf("Will install into %s:\n", dir)
	for _, t := range missing {
		if t.asset != nil {
			fmt.Printf("  %s %s (release download, SHA-256 checked)\n", t.name, t.version)
		} else {
			fmt.Printf("  %s %s (go install %s)\n", t.name, t.version, t.pkg)
		}
	}
	if *dry {
		return nil
	}
	c := &http.Client{Timeout: 5 * time.Minute}
	for _, t := range missing {
		if err := installTool(c, t, dir); err != nil {
			return err
		}
	}
	return checkTools([]string{"-only", *only})
}
