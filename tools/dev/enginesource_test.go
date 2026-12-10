package main

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// TestCheckEngineSource: check-engine-source requires the engine-source release, its asset, and
// the asset's SHA-256 to equal the recorded one, through a local server standing in for GitHub's
// REST API; a placeholder or malformed recorded SHA-256 is refused before any request.
func TestCheckEngineSource(t *testing.T) {
	const tag, asset = "engine-source-0123abcd", "qrvt_engine-source-0123abcd_ffmpreg-source.tar.gz"
	body := []byte("the bundle")
	sum := fmt.Sprintf("%x", sha256.Sum256(body))
	var requests atomic.Int64
	mode := ""
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "no token", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/repos/o/r/releases/tags/" + tag:
			name := asset
			switch mode {
			case "absent":
				http.NotFound(w, r)
				return
			case "no asset":
				name = "other.tar.gz"
			}
			_, _ = fmt.Fprintf(w, `{"tag_name":%q,"assets":[{"name":%q,"url":%q}]}`, tag, name, srv.URL+"/assets/7")
		case "/assets/7":
			if r.Header.Get("Accept") != "application/octet-stream" {
				http.Error(w, "want octet-stream", http.StatusBadRequest)
				return
			}
			_, _ = w.Write(body)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	for _, c := range []struct {
		name, mode, want, err string
	}{
		{"absent release", "absent", sum, "no release " + tag},
		{"absent asset", "no asset", sum, "has no asset " + asset},
		{"wrong hash", "", strings.Repeat("0", 64), "has SHA-256 " + sum},
		{"right hash", "", sum, ""},
	} {
		mode = c.mode
		err := checkEngineSource(srv.Client(), srv.URL, "o/r", "tok", tag, asset, c.want)
		if c.err == "" && err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		if c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
			t.Errorf("%s: %v, want an error containing %q", c.name, err, c.err)
		}
	}
	before := requests.Load()
	for _, want := range []string{toBePinned, "", "abc"} {
		if err := checkEngineSource(srv.Client(), srv.URL, "o/r", "tok", tag, asset, want); err == nil || !strings.Contains(err.Error(), "not recorded") {
			t.Errorf("recorded SHA-256 %q: %v, want a refusal", want, err)
		}
	}
	if err := checkEngineSource(srv.Client(), srv.URL, "o/../r", "tok", tag, asset, sum); err == nil {
		t.Error("a malformed repository passed")
	}
	if n := requests.Load(); n != before {
		t.Errorf("refused checks made %d requests", n-before)
	}
}

// TestEngineSourceInputsUnchanged is the tripwire of the hosted bundle's input: the digest of the
// files of tools/ffmpreg that fetch-sources.sh -b copies into the bundle, read from the script's own
// copy, must be the one recorded when the bundle was made.
func TestEngineSourceInputsUnchanged(t *testing.T) {
	script, err := os.ReadFile(filepath.Join(ffmpregDir, "fetch-sources.sh"))
	if err != nil {
		t.Fatal(err)
	}
	patterns, err := bundleInputs(script)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"README.md", "Dockerfile", "LICENSE", "environ", "ffmpeg.patch", "install_binaryen.sh", "build.sh",
		"fetch-sources.sh", "build_*.sh", "pins"}
	if !slices.Equal(patterns, want) {
		t.Errorf("fetch-sources.sh -b copies %q, want %q", patterns, want)
	}
	got, err := bundleInputsDigest(ffmpregDir, patterns)
	if err != nil {
		t.Fatal(err)
	}
	if got != engineSourceInputsSHA256 {
		t.Errorf("tools/ffmpreg's files in the engine source bundle have digest %s, recorded %s (tools/dev's engineSourceInputsSHA256).\n"+
			"They changed since the bundle %s was made, so it no longer holds them. Redo: regenerate the bundle with "+
			"tools/ffmpreg/fetch-sources.sh -b, record its new SHA-256 (engineSourceSHA256), the tar and gzip versions "+
			"(engineSourceMadeWith) and this digest; and if the pins changed the engine (EngineSHA256), make a new "+
			"engine-source tag and update the offer's URL (engineSourceTag).", got, engineSourceInputsSHA256, engineSourceAsset)
	}
	// The copy is read from the script: one without it is refused.
	if _, err := bundleInputs([]byte("#!/bin/sh\necho no copy\n")); err == nil {
		t.Error("a script without the copy gave no error")
	}
}

// TestEngineSourcePinsRefused: check-pins refuses while the bundle's SHA-256 or the tar and gzip
// versions are the placeholder, and lists nothing once both are recorded.
func TestEngineSourcePinsRefused(t *testing.T) {
	if got := engineSourcePlaceholders(toBePinned, toBePinned, toBePinned); len(got) != 3 {
		t.Errorf("three placeholders gave %q, want three entries", got)
	}
	if got := engineSourcePlaceholders(strings.Repeat("a", 64), "GNU tar 1.35, GNU gzip 1.12", strings.Repeat("b", 64)); len(got) != 0 {
		t.Errorf("recorded pins gave %q", got)
	}
	if engineSourceSHA256 == toBePinned {
		if err := checkPinsTask(nil); err == nil || !strings.Contains(err.Error(), "engine source bundle") {
			t.Errorf("check-pins with the bundle's SHA-256 unrecorded gave %v", err)
		}
	}
}

// engineSHA256 reads internal/video's EngineSHA256 from engine.go, without importing the package.
func engineSHA256(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "internal", "video", "engine.go"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^const EngineSHA256 = "([0-9a-f]{64})"$`).FindSubmatch(b)
	if m == nil {
		t.Fatal("internal/video/engine.go has no const EngineSHA256 = \"<64 hex>\"")
	}
	return string(m[1])
}

// engineSourceTagFor is the engine-source release tag of an engine whose decompressed module has
// the SHA-256 sum.
func engineSourceTagFor(sum string) string { return "engine-source-" + sum[:8] }

// TestEngineSourceTagFollowsEngine: the hosted bundle's tag is engine-source-<the first 8 hex of
// EngineSHA256>, its asset and URL name that tag, and the offer (so NOTICE and the release notes)
// names that URL: a new engine cannot ship pointing at the old bundle.
func TestEngineSourceTagFollowsEngine(t *testing.T) {
	sum := engineSHA256(t)
	if want := engineSourceTagFor(sum); engineSourceTag != want {
		t.Errorf("engineSourceTag is %s, but EngineSHA256 %s… makes it %s: the bundle is the old engine's", engineSourceTag, sum[:8], want)
	}
	if !strings.Contains(engineSourceAsset, engineSourceTag) || !strings.Contains(engineSourceURL, "/download/"+engineSourceTag+"/"+engineSourceAsset) {
		t.Errorf("the asset %s or the URL %s does not name the tag %s", engineSourceAsset, engineSourceURL, engineSourceTag)
	}
	if !strings.Contains(sourceOffer, engineSourceURL) {
		t.Errorf("the offer does not name %s", engineSourceURL)
	}
}
