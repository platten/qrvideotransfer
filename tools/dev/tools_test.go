package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestPinnedToolsCoverTargets checks that every downloaded tool has a pinned checksum for each of
// the five development platforms, and none for another (macOS Intel is not supported), and that
// its URL names the version. A checksum is well formed when it is 64 lowercase hex digits or,
// until it is recorded, exactly the placeholder TO-BE-PINNED (TestToolPinsComplete lists those).
func TestPinnedToolsCoverTargets(t *testing.T) {
	hex64 := regexp.MustCompile(`^[0-9a-f]{64}$`)
	for _, tl := range tools {
		if tl.asset == nil {
			if !strings.HasSuffix(tl.pkg, "@v"+tl.version) {
				t.Errorf("%s: go install path %q does not pin v%s", tl.name, tl.pkg, tl.version)
			}
			continue
		}
		if len(tl.sha256) != len(targets) {
			t.Errorf("%s: %d pinned platforms, want the %d targets", tl.name, len(tl.sha256), len(targets))
		}
		for _, tg := range targets {
			key := tg[0] + "/" + tg[1]
			sum := tl.sha256[key]
			if !hex64.MatchString(sum) && sum != toBePinned {
				t.Errorf("%s: SHA-256 for %s is %q, want 64 hex digits or exactly %s", tl.name, key, sum, toBePinned)
			}
			if u := tl.asset(tg[0], tg[1]); !strings.HasPrefix(u, "https://github.com/") || !strings.Contains(u, tl.version) {
				t.Errorf("%s: URL %q is not a versioned GitHub release asset", tl.name, u)
			}
		}
	}
}

// TestToolPinsComplete: every downloaded tool's checksums are recorded. It is skipped, listing them,
// while any is still the placeholder TO-BE-PINNED, and the release's verify job refuses to release
// until none is (check-pins).
func TestToolPinsComplete(t *testing.T) {
	if left := toolPlaceholders(tools); len(left) > 0 {
		t.Skipf("%d tool pins are still %s:\n  %s", len(left), toBePinned, strings.Join(left, "\n  "))
	}
}

// TestCosignPinned: cosign, which signs the release's checksum file, is pinned like the other
// downloaded tools (R6 F12): sigstore/cosign's v3.1.4 release, whose assets are the binaries
// themselves, not archives. There is no windows/arm64 binary; that platform runs the amd64 one
// under emulation, as with shellcheck. It is a release tool: install-tools installs it only when
// -only names it, so a developer's install never needs it.
func TestCosignPinned(t *testing.T) {
	tl := toolNamed("cosign")
	if tl.version != "3.1.4" || !slices.Equal(tl.versionArgs, []string{"version"}) || tl.pkg != "" || !tl.raw || !tl.releaseOnly {
		t.Fatalf("cosign %s, version args %q, pkg %q, raw %v, release only %v; want 3.1.4 from its release binaries, version, release only",
			tl.version, tl.versionArgs, tl.pkg, tl.raw, tl.releaseOnly)
	}
	const base = "https://github.com/sigstore/cosign/releases/download/v3.1.4/"
	want := map[string]string{
		"linux/amd64":   "cosign-linux-amd64",
		"linux/arm64":   "cosign-linux-arm64",
		"darwin/arm64":  "cosign-darwin-arm64",
		"windows/amd64": "cosign-windows-amd64.exe",
		"windows/arm64": "cosign-windows-amd64.exe",
	}
	for _, tg := range targets {
		key := tg[0] + "/" + tg[1]
		if got := tl.asset(tg[0], tg[1]); got != base+want[key] {
			t.Errorf("cosign asset for %s = %q, want %q", key, got, base+want[key])
		}
	}
	if want := base + "cosign_checksums.txt"; tl.checksums != want {
		t.Errorf("cosign's upstream checksums file is %q, want %q", tl.checksums, want)
	}
	if tl.sha256["windows/arm64"] != tl.sha256["windows/amd64"] {
		t.Error("windows/arm64 and windows/amd64 download the same cosign binary but pin different checksums")
	}
	// What cosign version prints.
	if out := "GitVersion:    v3.1.4\nGitCommit:     abc\n"; !hasVersionToken(out, tl.version) {
		t.Errorf("%q does not match version %s", out, tl.version)
	}
	for _, sel := range []string{"", "goreleaser,syft"} {
		got, err := selectTools(sel)
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range got {
			if g.name == "cosign" {
				t.Errorf("selectTools(%q) includes cosign, a release tool", sel)
			}
		}
	}
	if got, err := selectTools("goreleaser,syft,cosign"); err != nil || len(got) != 3 || got[2].name != "cosign" {
		t.Errorf("selectTools names cosign: %v, %v", got, err)
	}
}

// TestInstallRefusesPlaceholder: install-tools never downloads a tool whose checksum for this
// platform is still TO-BE-PINNED, nor accepts an installed copy stamped under it.
func TestInstallRefusesPlaceholder(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer srv.Close()
	tl := tool{
		name: "fake-tool", version: "1.0.0", raw: true,
		asset:  func(goos, goarch string) string { return srv.URL + "/fake-tool" },
		sha256: map[string]string{runtime.GOOS + "/" + runtime.GOARCH: toBePinned},
	}
	dir := t.TempDir()
	if err := installTool(srv.Client(), tl, dir); err == nil || !strings.Contains(err.Error(), toBePinned) {
		t.Fatalf("a placeholder checksum gave %v", err)
	}
	if calls.Load() != 0 {
		t.Errorf("install-tools downloaded a tool with no recorded checksum")
	}
	bin := filepath.Join(dir, exe("fake-tool"))
	if err := os.WriteFile(bin, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeStamp(tl, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := verifiedTool(tl, dir); err == nil {
		t.Error("verifiedTool accepted a copy stamped under a placeholder pin")
	}
}

// TestInstallRaw: a tool whose release asset is the binary itself is written as it was downloaded
// and checked, executable, and stamped.
func TestInstallRaw(t *testing.T) {
	data := []byte("#!/bin/sh\necho raw\n")
	h := sha256.Sum256(data)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(data) }))
	defer srv.Close()
	tl := tool{
		name: "raw-tool", version: "1.0.0", raw: true,
		asset:  func(goos, goarch string) string { return srv.URL + "/raw-tool-" + goos + "-" + goarch },
		sha256: map[string]string{runtime.GOOS + "/" + runtime.GOARCH: hex.EncodeToString(h[:])},
	}
	dir := t.TempDir()
	if err := installTool(srv.Client(), tl, dir); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, exe("raw-tool"))
	b, err := os.ReadFile(bin)
	if err != nil || !bytes.Equal(b, data) {
		t.Fatalf("installed %q, %v; want the downloaded bytes", b, err)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(bin); fi.Mode().Perm()&0o100 == 0 {
			t.Errorf("the raw binary is not executable: %v", fi.Mode())
		}
	}
	if p, err := verifiedTool(tl, dir); err != nil || p != bin {
		t.Errorf("verifiedTool = %q, %v", p, err)
	}
}

// TestShellcheckPinned: shellcheck 0.12.0 is pinned like actionlint, to koalaman/shellcheck's v0.12.0
// release assets and their SHA-256 as GitHub publishes them. Its assets name the architecture
// x86_64 or aarch64, and its one Windows zip is x86_64, which windows/arm64 runs under emulation.
func TestShellcheckPinned(t *testing.T) {
	tl := toolNamed("shellcheck")
	if tl.version != "0.12.0" || !slices.Equal(tl.versionArgs, []string{"--version"}) || tl.pkg != "" {
		t.Fatalf("shellcheck %s, version args %q, pkg %q; want 0.12.0 from its release, --version", tl.version, tl.versionArgs, tl.pkg)
	}
	const base = "https://github.com/koalaman/shellcheck/releases/download/v0.12.0/"
	want := map[string][2]string{
		"linux/amd64":   {"shellcheck-v0.12.0.linux.x86_64.tar.gz", "11b3672390576d2dc9d7172d52d51a90f917100b07e0f840a1a96bcc6bc9294e"},
		"linux/arm64":   {"shellcheck-v0.12.0.linux.aarch64.tar.gz", "67c620344c90f87fe229844d537bc45499c9e6bb93efeb136d0ccf05b6f51aed"},
		"darwin/arm64":  {"shellcheck-v0.12.0.darwin.aarch64.tar.gz", "c014f7e5f766d68c9ce6f2cd322f8c2b7e531dc7ad7f008b30ec76b6d606a307"},
		"windows/amd64": {"shellcheck-v0.12.0.zip", "42c9b96f4fe8a066c2895af28eb6ddfc95cc90ec17d0b7ddb8ced40237418507"},
		"windows/arm64": {"shellcheck-v0.12.0.zip", "42c9b96f4fe8a066c2895af28eb6ddfc95cc90ec17d0b7ddb8ced40237418507"},
	}
	for _, tg := range targets {
		key := tg[0] + "/" + tg[1]
		if got := tl.asset(tg[0], tg[1]); got != base+want[key][0] {
			t.Errorf("shellcheck asset for %s = %q, want %q", key, got, base+want[key][0])
		}
		if got := tl.sha256[key]; got != want[key][1] {
			t.Errorf("shellcheck SHA-256 for %s = %q, want %q", key, got, want[key][1])
		}
	}
	// What shellcheck 0.12.0 --version prints.
	if out := "ShellCheck - shell script analysis tool\nversion: 0.12.0\nlicense: GNU General Public License, version 3\n"; !hasVersionToken(out, tl.version) {
		t.Errorf("%q does not match version %s", out, tl.version)
	}
}

// pinnedAssetsVar names, comma-separated, the pinned tools whose release assets
// TestPinnedAssetHashes downloads. No workflow sets it, so CI never downloads them.
const pinnedAssetsVar = "QRVT_FETCH_PINNED_ASSETS"

// TestPinnedAssetHashes downloads, through install-tools' own download code (fetchCapped), the
// release asset of each of the five targets of every tool that QRVT_FETCH_PINNED_ASSETS names, and
// logs each one's actual SHA-256 against its pin, failing on a mismatch (a TO-BE-PINNED pin among
// them, whose line shows the digest to record). For a tool that names its release's checksums
// file, it also fetches that file and logs each asset's upstream line (assetReport). It neither
// extracts nor runs one, so it confirms the pins of platforms the machine running it cannot run.
// It is skipped unless the variable is set.
func TestPinnedAssetHashes(t *testing.T) {
	list := os.Getenv(pinnedAssetsVar)
	if list == "" {
		t.Skipf("set %s=<tool,...> to download and check those tools' pinned release assets", pinnedAssetsVar)
	}
	sel, err := selectTools(list)
	if err != nil {
		t.Fatal(err)
	}
	c := &http.Client{Timeout: 5 * time.Minute}
	for _, tl := range sel {
		if tl.asset == nil {
			t.Errorf("%s has no release asset; go install checks it", tl.name)
			continue
		}
		report, problems := assetReport(c, tl, 5*time.Second)
		for _, l := range report {
			t.Log(l)
		}
		for _, p := range problems {
			t.Error(p)
		}
	}
}

// TestAssetReport: the report TestPinnedAssetHashes logs for one tool, against a local server:
// each distinct asset downloaded once, its actual SHA-256 against the pin (match or MISMATCH, a
// placeholder pin a MISMATCH that shows the digest to record), and, for a tool that names its
// release's checksums file, each asset's upstream line by file name (match, MISMATCH or absent).
func TestAssetReport(t *testing.T) {
	files := map[string][]byte{"/v1/t-linux": []byte("linux binary"), "/v1/t-win.exe": []byte("windows binary"), "/v1/t-darwin": []byte("darwin binary")}
	sum := func(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
	linux, win, darwin := sum(files["/v1/t-linux"]), sum(files["/v1/t-win.exe"]), sum(files["/v1/t-darwin"])
	wrong := strings.Repeat("e", 64)
	files["/v1/sums.txt"] = []byte(linux + "  t-linux\n" + wrong + "  t-win.exe\n" + strings.Repeat("f", 64) + "  t-other\n")
	var gets atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gets.Add(1)
		b, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
	defer srv.Close()
	tl := tool{
		name: "t", version: "1.0.0", raw: true, checksums: srv.URL + "/v1/sums.txt",
		asset: func(goos, goarch string) string {
			return map[string]string{"linux": srv.URL + "/v1/t-linux", "darwin": srv.URL + "/v1/t-darwin", "windows": srv.URL + "/v1/t-win.exe"}[goos]
		},
		sha256: map[string]string{
			"linux/amd64": linux, "linux/arm64": linux, "darwin/arm64": toBePinned,
			"windows/amd64": win, "windows/arm64": strings.Repeat("0", 64),
		},
	}
	report, problems := assetReport(srv.Client(), tl, 0)
	text := strings.Join(report, "\n")
	for _, want := range []string{
		"t linux/amd64 " + srv.URL + "/v1/t-linux sha256=" + linux + " pin=" + linux + " match",
		"t darwin/arm64 " + srv.URL + "/v1/t-darwin sha256=" + darwin + " pin=" + toBePinned + " MISMATCH",
		"t windows/amd64 " + srv.URL + "/v1/t-win.exe sha256=" + win + " pin=" + win + " match",
		"t windows/arm64 " + srv.URL + "/v1/t-win.exe sha256=" + win + " pin=" + strings.Repeat("0", 64) + " MISMATCH",
		"t-linux upstream=" + linux + " match",
		"t-win.exe upstream=" + wrong + " MISMATCH",
		"t-darwin upstream=- absent",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the report lacks %q:\n%s", want, text)
		}
	}
	// Pins: darwin and windows/arm64; upstream: t-win.exe and t-darwin.
	if len(problems) != 4 {
		t.Errorf("%d problems, want 4: %q", len(problems), problems)
	}
	// Three assets and the checksums file, each fetched once.
	if n := gets.Load(); n != 4 {
		t.Errorf("%d requests, want 4", n)
	}
	// Without a checksums file, only the pins are reported.
	tl.checksums = ""
	if report, _ := assetReport(srv.Client(), tl, 0); strings.Contains(strings.Join(report, "\n"), "upstream=") {
		t.Errorf("a tool without a checksums file gave upstream lines: %q", report)
	}
	// A checksums file that cannot be fetched is a problem, not a pass.
	tl.checksums = srv.URL + "/v1/absent.txt"
	if _, problems := assetReport(srv.Client(), tl, 0); !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, "absent.txt") }) {
		t.Errorf("an unfetchable checksums file gave %q", problems)
	}
}

// TestFetchCapped: a download larger than its cap is refused, not cut short.
func TestFetchCapped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(make([]byte, 100)) }))
	defer srv.Close()
	if b, err := fetchCapped(srv.Client(), srv.URL, 100, 0); err != nil || len(b) != 100 {
		t.Errorf("at the cap: %d bytes, %v", len(b), err)
	}
	if _, err := fetchCapped(srv.Client(), srv.URL, 99, 0); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("over the cap: %v", err)
	}
}

func TestSelectTools(t *testing.T) {
	got, err := selectTools("golangci-lint, actionlint")
	if err != nil || len(got) != 2 || got[0].name != "golangci-lint" || got[1].name != "actionlint" {
		t.Fatalf("selectTools = %v, %v", got, err)
	}
	// "" is every tool but the release tools, which -only must name.
	dev := 0
	for _, tl := range tools {
		if !tl.releaseOnly {
			dev++
		}
	}
	if all, err := selectTools(""); err != nil || len(all) != dev || dev == len(tools) {
		t.Fatalf("selectTools(\"\") = %d tools, %v; want the %d of %d that are not release tools", len(all), err, dev, len(tools))
	}
	if _, err := selectTools("nonesuch"); err == nil {
		t.Fatal("an unknown tool name gave no error")
	}
}

func archiveOf(t *testing.T, zipped bool, names ...string) []byte {
	t.Helper()
	p := filepath.Join(t.TempDir(), "a")
	if zipped {
		writeZip(t, p, names)
	} else {
		writeTarGz(t, p, names)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestExtractBinary(t *testing.T) {
	for _, zipped := range []bool{false, true} {
		data := archiveOf(t, zipped, "dir/README.md", "dir/mytool", "dir/mytool-other")
		out := filepath.Join(t.TempDir(), "mytool")
		if err := extractBinary(data, "mytool", zipped, out); err != nil {
			t.Fatalf("zipped=%v: %v", zipped, err)
		}
		b, err := os.ReadFile(out)
		if err != nil || string(b) != "x" {
			t.Fatalf("zipped=%v: extracted %q, %v", zipped, b, err)
		}
		if runtime.GOOS != "windows" {
			if fi, _ := os.Stat(out); fi.Mode().Perm()&0o100 == 0 {
				t.Fatalf("zipped=%v: extracted binary is not executable: %v", zipped, fi.Mode())
			}
		}
		if err := extractBinary(data, "absent", zipped, out); err == nil {
			t.Fatalf("zipped=%v: a missing member gave no error", zipped)
		}
	}
	if err := extractBinary([]byte("not an archive"), "x", false, filepath.Join(t.TempDir(), "x")); err == nil {
		t.Fatal("garbage gave no error")
	}
	if err := extractBinary([]byte("not an archive"), "x", true, filepath.Join(t.TempDir(), "x")); err == nil {
		t.Fatal("garbage zip gave no error")
	}
}

func TestFetchVerified(t *testing.T) {
	body := []byte("release asset")
	h := sha256.Sum256(body)
	sum := hex.EncodeToString(h[:])
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The first request fails, to exercise the retry.
		if calls.Add(1) == 1 {
			http.Error(w, "busy", http.StatusBadGateway)
			return
		}
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	got, err := fetchVerified(srv.Client(), srv.URL, sum, 0)
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("fetchVerified = %q, %v", got, err)
	}
	if _, err := fetchVerified(srv.Client(), srv.URL, strings.Repeat("0", 64), 0); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("a wrong checksum gave %v", err)
	}
	srv.Close()
	if _, err := fetchVerified(srv.Client(), srv.URL, sum, 0); err == nil {
		t.Fatal("an unreachable server gave no error")
	}
}

func TestInstallDownloaded(t *testing.T) {
	data := archiveOf(t, false, exe("fake-tool"))
	h := sha256.Sum256(data)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(data) }))
	defer srv.Close()
	tl := tool{
		name: "fake-tool", version: "1.0.0",
		asset:  func(goos, goarch string) string { return srv.URL + "/fake-tool.tar.gz" },
		sha256: map[string]string{runtime.GOOS + "/" + runtime.GOARCH: hex.EncodeToString(h[:])},
	}
	dir := t.TempDir()
	if err := installTool(srv.Client(), tl, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, exe("fake-tool"))); err != nil {
		t.Fatal(err)
	}
	tl.sha256 = map[string]string{}
	if err := installTool(srv.Client(), tl, dir); err == nil || !strings.Contains(err.Error(), "no pinned") {
		t.Fatalf("a platform without a checksum gave %v", err)
	}
}

func TestVersionToken(t *testing.T) {
	cases := []struct {
		out, version string
		want         bool
	}{
		{"golangci-lint has version 2.15.0 built with go1.27.4", "2.15.0", true},
		{"GitVersion:    v2.20.2\nGitCommit: abc", "2.20.2", true},
		{"Version:       1.55.0", "1.55.0", true},
		{"v1.7.12\ninstalled by downloading", "1.7.12", true},
		{"golangci-lint has version 2.15.01 built", "2.15.0", false},
		{"version 12.15.0", "2.15.0", false},
		{"version 2.15.0-rc.1", "2.15.0", false},
		{"version 2.15.0.1", "2.15.0", false},
		{"", "2.15.0", false},
	}
	for _, c := range cases {
		if got := hasVersionToken(c.out, c.version); got != c.want {
			t.Errorf("hasVersionToken(%q, %q) = %v, want %v", c.out, c.version, got, c.want)
		}
	}
}

// TestFindRefusesUnverifiedPATH: a pinned tool is one install-tools downloaded and checked against
// the pinned SHA-256 (or built with go install at its pinned version); an executable on PATH whose
// version output merely names the pinned version is not it.
func TestFindRefusesUnverifiedPATH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as the fake tool")
	}
	fake := t.TempDir()
	script := "#!/bin/sh\necho 'actionlint 1.7.12 (not the pinned release archive)'\n"
	if err := os.WriteFile(filepath.Join(fake, "actionlint"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOBIN", t.TempDir()) // the verified install location is empty
	t.Setenv("PATH", fake+string(os.PathListSeparator)+os.Getenv("PATH"))
	p, err := find(toolNamed("actionlint"))
	if err == nil {
		t.Errorf("find accepted the fake %q, an unhashed binary on PATH, as the pinned actionlint 1.7.12", filepath.Base(p))
	}
}

// TestFindChecksTheStamp: find itself, not only verifiedTool, refuses a GOBIN copy that prints the
// pinned version but was not installed by install-tools (no stamp), whose stamp records another
// SHA-256, or that was rewritten after its stamp was written; it accepts a correctly stamped copy.
func TestFindChecksTheStamp(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as the fake tool")
	}
	dir := t.TempDir()
	t.Setenv("GOBIN", dir)
	tl := toolNamed("actionlint")
	bin := filepath.Join(dir, exe("actionlint"))
	script := "#!/bin/sh\necho 'actionlint 1.7.12'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	// No stamp.
	if p, err := find(tl); err == nil {
		t.Errorf("find accepted %q with no stamp", p)
	}
	// A stamp with the current pin and a wrong SHA-256.
	if err := os.WriteFile(stampPath(bin), []byte(pinOf(tl)+"\n"+strings.Repeat("0", 64)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if p, err := find(tl); err == nil {
		t.Errorf("find accepted %q under a stamp with a wrong SHA-256", p)
	}
	// A correct stamp.
	if err := writeStamp(tl, dir); err != nil {
		t.Fatal(err)
	}
	if p, err := find(tl); err != nil || p != bin {
		t.Fatalf("find = %q, %v; want the stamped %q", p, err, bin)
	}
	// The binary rewritten under the valid stamp, still printing the pinned version.
	if err := os.WriteFile(bin, []byte(script+"# rewritten\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if p, err := find(tl); err == nil {
		t.Errorf("find accepted %q, rewritten after its stamp", p)
	}
}

// TestVerifiedTool: the copy install-tools installed is accepted while its stamp names the current
// pin and the binary is unchanged, and refused when the binary changes, the pin changes, or there
// is no stamp.
func TestVerifiedTool(t *testing.T) {
	data := archiveOf(t, false, exe("fake-tool"))
	h := sha256.Sum256(data)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(data) }))
	defer srv.Close()
	tl := tool{
		name: "fake-tool", version: "1.0.0",
		asset:  func(goos, goarch string) string { return srv.URL + "/fake-tool.tar.gz" },
		sha256: map[string]string{runtime.GOOS + "/" + runtime.GOARCH: hex.EncodeToString(h[:])},
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, exe("fake-tool"))
	if _, err := verifiedTool(tl, dir); err == nil {
		t.Fatal("an absent tool was accepted")
	}
	if err := installTool(srv.Client(), tl, dir); err != nil {
		t.Fatal(err)
	}
	if p, err := verifiedTool(tl, dir); err != nil || p != bin {
		t.Fatalf("verifiedTool = %q, %v; want the installed %q", p, err, bin)
	}
	// A pin change (a new archive checksum) makes the installed copy stale.
	other := tl
	other.sha256 = map[string]string{runtime.GOOS + "/" + runtime.GOARCH: strings.Repeat("0", 64)}
	if _, err := verifiedTool(other, dir); err == nil || !strings.Contains(err.Error(), "not the current pin") {
		t.Fatalf("a changed pin gave %v", err)
	}
	// A go-installed tool's pin is its path at its version.
	if pinOf(tool{pkg: "example.com/x@v1.2.3"}) != "go install example.com/x@v1.2.3" {
		t.Fatalf("pinOf = %q", pinOf(tool{pkg: "example.com/x@v1.2.3"}))
	}
	// A binary replaced after the install.
	if err := os.WriteFile(bin, []byte("replaced"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := verifiedTool(tl, dir); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("a replaced binary gave %v", err)
	}
	// No stamp: put there by something other than install-tools.
	if err := os.Remove(stampPath(bin)); err != nil {
		t.Fatal(err)
	}
	if _, err := verifiedTool(tl, dir); err == nil || !strings.Contains(err.Error(), "not installed by install-tools") {
		t.Fatalf("a binary without a stamp gave %v", err)
	}
}
