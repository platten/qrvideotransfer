package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestPinnedToolsCoverTargets checks that every downloaded tool has a pinned checksum for each of
// the five development platforms, and none for another (macOS Intel is not supported), and that
// its URL names the version.
func TestPinnedToolsCoverTargets(t *testing.T) {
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
			if len(sum) != 64 {
				t.Errorf("%s: no SHA-256 for %s", tl.name, key)
			}
			if u := tl.asset(tg[0], tg[1]); !strings.HasPrefix(u, "https://github.com/") || !strings.Contains(u, tl.version) {
				t.Errorf("%s: URL %q is not a versioned GitHub release asset", tl.name, u)
			}
		}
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

// TestPinnedAssetHashes downloads, through install-tools' own download code (fetchVerified), the
// release asset of each of the five targets of every tool that QRVT_FETCH_PINNED_ASSETS names, and
// checks it against its pinned SHA-256. It neither extracts nor runs one, so it confirms the pins
// of platforms the machine running it cannot run. It is skipped unless the variable is set.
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
		seen := map[string]string{} // URL to SHA-256: one asset may serve two targets
		for _, tg := range targets {
			key := tg[0] + "/" + tg[1]
			url, sum := tl.asset(tg[0], tg[1]), tl.sha256[key]
			if prev, ok := seen[url]; ok {
				if prev != sum {
					t.Errorf("%s %s: %s is pinned to %s and to %s", tl.name, key, url, prev, sum)
				}
				continue
			}
			seen[url] = sum
			if _, err := fetchVerified(c, url, sum, 5*time.Second); err != nil {
				t.Errorf("%s %s: %v", tl.name, key, err)
			} else {
				t.Logf("ok %s %s %s sha256 %s", tl.name, key, url, sum)
			}
		}
	}
}

func TestSelectTools(t *testing.T) {
	got, err := selectTools("golangci-lint, actionlint")
	if err != nil || len(got) != 2 || got[0].name != "golangci-lint" || got[1].name != "actionlint" {
		t.Fatalf("selectTools = %v, %v", got, err)
	}
	if all, err := selectTools(""); err != nil || len(all) != len(tools) {
		t.Fatalf("selectTools(\"\") = %d tools, %v; want all %d", len(all), err, len(tools))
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
