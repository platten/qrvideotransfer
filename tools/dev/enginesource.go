package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// The hosted engine source (the owner's answer of 2026-12-10, M8's engine swap): the bundle that
// tools/ffmpreg/fetch-sources.sh -b writes for the embedded engine is published once for each
// engine version, as the one asset of this repository's release engine-source-<the first 8 hex
// digits of EngineSHA256>, and NOTICE and the written offer link it. Its identity is recorded here,
// outside tools/ffmpreg, because a pin inside the folder the bundle copies would change the bundle.
// The release workflow's verify job requires the asset with this SHA-256 (check-engine-source), and
// check-pins refuses while it is the placeholder.
const (
	// engineSourceTag is the engine-source release's tag. TestEngineSourceTagFollowsEngine ties it to
	// internal/video's EngineSHA256, so that a new engine cannot ship pointing at the old bundle.
	engineSourceTag = "engine-source-52c58d29"
	// engineSourceAsset is the release's one asset, the bundle.
	engineSourceAsset = "qrvt_" + engineSourceTag + "_ffmpreg-source.tar.gz"
	// engineSourceURL is where NOTICE and the offer say the bundle is.
	engineSourceURL = "https://github.com/platten/qrvideotransfer/releases/download/" + engineSourceTag + "/" + engineSourceAsset
	// engineSourceSHA256 is the bundle's SHA-256, as fetch-sources.sh -b wrote it.
	engineSourceSHA256 = toBePinned
	// engineSourceMadeWith names the GNU tar and gzip versions that wrote the bundle.
	engineSourceMadeWith = toBePinned
)

// engineSourcePlaceholders lists the engine source's pins that are still the placeholder, for
// check-pins.
func engineSourcePlaceholders(sum, madeWith string) []string {
	var left []string
	if sum == toBePinned {
		left = append(left, "the engine source bundle's SHA-256 ("+engineSourceAsset+", tools/dev's engineSourceSHA256)")
	}
	if madeWith == toBePinned {
		left = append(left, "the tar and gzip versions that wrote the engine source bundle (tools/dev's engineSourceMadeWith)")
	}
	return left
}

// maxEngineSource caps the bundle check-engine-source downloads.
const maxEngineSource = 4 << 30

// checkEngineSource requires the release tag of repo to exist, read through GitHub's REST API at
// api with token, with an asset named asset whose SHA-256, downloaded and hashed here, is want. A
// want that is the placeholder, or not 64 hex digits, is refused before any request.
func checkEngineSource(c *http.Client, api, repo, token, tag, asset, want string) error {
	if want == toBePinned || !isSHA256(want) {
		return fmt.Errorf("the engine source bundle's SHA-256 is %q, not recorded: refusing to release (record it in tools/dev's engineSourceSHA256)", want)
	}
	if !repoName.MatchString(repo) || strings.Contains(repo, "..") {
		return fmt.Errorf("repository %q is not owner/name", repo)
	}
	get := func(u, accept string) (*http.Response, error) {
		// u is the runner's GITHUB_API_URL with an owner/name checked above, or the asset URL the API returned.
		req, err := http.NewRequest(http.MethodGet, u, nil) //nolint:gosec // G704: see above
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", accept)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		return c.Do(req) //nolint:gosec // G704: the request above
	}
	rel := strings.TrimSuffix(api, "/") + "/repos/" + repo + "/releases/tags/" + url.PathEscape(tag)
	resp, err := get(rel, "application/vnd.github+json")
	if err != nil {
		return err
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	_ = resp.Body.Close()
	switch {
	case err != nil:
		return err
	case resp.StatusCode == http.StatusNotFound:
		return fmt.Errorf("no release %s in %s: the owner uploads the engine source bundle %s there first (DESIGN.md section 19, M8 exit checklist)", tag, repo, asset)
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("%s: %s", rel, resp.Status)
	}
	var r struct {
		Assets []struct {
			Name string `json:"name"`
			URL  string `json:"url"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return fmt.Errorf("release %s: %w", tag, err)
	}
	assetURL := ""
	for _, a := range r.Assets {
		if a.Name == asset {
			assetURL = a.URL
		}
	}
	if assetURL == "" {
		return fmt.Errorf("release %s has no asset %s", tag, asset)
	}
	resp, err = get(assetURL, "application/octet-stream")
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", assetURL, resp.Status)
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(resp.Body, maxEngineSource+1))
	if err != nil {
		return err
	}
	if n > maxEngineSource {
		return fmt.Errorf("%s is larger than %d bytes", asset, int64(maxEngineSource))
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("release %s's asset %s has SHA-256 %s, recorded %s: refusing to release", tag, asset, got, want)
	}
	fmt.Printf("check-engine-source: %s's %s has the recorded SHA-256 %s\n", tag, asset, want)
	return nil
}

// checkEngineSourceTask is the check-engine-source task, a verify-job step: checkEngineSource of the
// recorded tag, asset and SHA-256, in GITHUB_REPOSITORY with GITHUB_TOKEN (the job's token, which
// reads the repository's contents; no other permission).
func checkEngineSourceTask(args []string) error {
	_ = newFlags("check-engine-source").Parse(args) // ExitOnError: never returns an error
	token := os.Getenv("GITHUB_TOKEN")
	if token == "" {
		return errors.New("GITHUB_TOKEN is not set")
	}
	api := cmp.Or(os.Getenv("GITHUB_API_URL"), "https://api.github.com")
	c := &http.Client{Timeout: 30 * time.Minute}
	return checkEngineSource(c, api, os.Getenv("GITHUB_REPOSITORY"), token, engineSourceTag, engineSourceAsset, engineSourceSHA256)
}
