package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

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
