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
	"path/filepath"
	"regexp"
	"slices"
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
	// engineSourceSHA256 is the bundle's SHA-256, as fetch-sources.sh -b wrote it from tools/ffmpreg
	// at f601b85 (292,001,416 bytes; two clean runs gave the same bytes, 2026-12-10).
	engineSourceSHA256 = "4bc826430672d4a42a52074cb975b54395db3d0a3204c182a69051030c3c78b4"
	// engineSourceMadeWith names the tools that wrote the bundle (git made its archives).
	engineSourceMadeWith = "GNU tar 1.35, gzip 1.12, git 2.43.0"
	// engineSourceBytes is the bundle's size, and engineSourceUploaded the day the owner uploaded it
	// to the engine-source release, where the digest GitHub shows matched engineSourceSHA256. SECURITY.md
	// section 8 and REVIEW.md state both (TestSecurityFfmpegScript).
	engineSourceBytes    = 292001416
	engineSourceUploaded = "2026-12-10"
)

// engineSourceInputsSHA256 is bundleInputsDigest of tools/ffmpreg's files that the bundle copies,
// as they were when the bundle was made: a tripwire, since a change to any of them changes the
// bundle (TestEngineSourceInputsUnchanged).
const engineSourceInputsSHA256 = "9b7719f361e253dfd4d8033fc3017c0002836c1630865a5d5e5c7cda3d8c46e7"

var (
	// bundleCopyStart is the start of fetch-sources.sh's cp of tools/ffmpreg's files into the bundle.
	bundleCopyStart = regexp.MustCompile(`^\s*cp "\$here/`)
	// bundleCopied is one source of that cp: "$here/<file>" or "$here"/<glob>.
	bundleCopied = regexp.MustCompile(`"\$here/([^"$]+)"|"\$here"/(\S+)`)
)

// bundleInputs reads, from fetch-sources.sh's text, the files of tools/ffmpreg that -b copies into
// the bundle: the sources of its cp of "$here/..." files (a line and its continuations), with
// globs, and the pins file, which it copies as "$pins". It refuses a script whose copy it cannot
// find, so that the list cannot drift from the script unnoticed.
func bundleInputs(script []byte) (patterns []string, err error) {
	ls := lines(script)
	for i := 0; i < len(ls); i++ {
		if !bundleCopyStart.MatchString(ls[i]) {
			continue
		}
		cmd := ls[i]
		for strings.HasSuffix(strings.TrimSpace(cmd), `\`) && i+1 < len(ls) {
			i++
			cmd = strings.TrimSuffix(strings.TrimSpace(cmd), `\`) + " " + ls[i]
		}
		for _, m := range bundleCopied.FindAllStringSubmatch(cmd, -1) {
			patterns = append(patterns, m[1]+m[2])
		}
		if !strings.Contains(cmd, `"$out/ffmpreg/"`) {
			return nil, fmt.Errorf("fetch-sources.sh's copy %q does not end in \"$out/ffmpreg/\"", cmd)
		}
		if !slices.ContainsFunc(ls, func(l string) bool { return strings.TrimSpace(l) == `cp "$pins" "$out/ffmpreg/pins"` }) {
			return nil, errors.New(`fetch-sources.sh does not copy the pins as cp "$pins" "$out/ffmpreg/pins"`)
		}
		return append(patterns, "pins"), nil
	}
	return nil, errors.New("fetch-sources.sh has no cp of \"$here/...\" files into the bundle")
}

// bundleInputsDigest is the SHA-256, in hex, of the files of dir that patterns name (globs
// expanded), in sorted order of name: each as its name, a NUL, its length in decimal, a NUL and
// its content.
func bundleInputsDigest(dir string, patterns []string) (string, error) {
	var names []string
	for _, p := range patterns {
		m, err := filepath.Glob(filepath.Join(dir, p))
		if err != nil {
			return "", err
		}
		if len(m) == 0 {
			return "", fmt.Errorf("%s matches no file in %s", p, dir)
		}
		for _, f := range m {
			names = append(names, filepath.Base(f))
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)
	h := sha256.New()
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			return "", err
		}
		_, _ = fmt.Fprintf(h, "%s\x00%d\x00", n, len(b))
		_, _ = h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// engineSourcePlaceholders lists the engine source's pins that are still the placeholder, for
// check-pins.
func engineSourcePlaceholders(sum, madeWith, inputs string) []string {
	var left []string
	if inputs == toBePinned {
		left = append(left, "the digest of tools/ffmpreg's files in the engine source bundle (tools/dev's engineSourceInputsSHA256)")
	}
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
	api = strings.TrimSuffix(api, "/")
	if !strings.HasPrefix(api, "https://") {
		return fmt.Errorf("the API URL %q is not https", api)
	}
	// The token goes to the API's own URLs only (review addendum A1): every redirect must be https,
	// and one to another host (host and port) loses Authorization here, whatever the library's
	// default.
	cc := *c
	cc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return fmt.Errorf("redirect to %s refused: https only", req.URL.Redacted())
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		if req.URL.Host != via[0].URL.Host {
			req.Header.Del("Authorization")
		}
		return nil
	}
	c = &cc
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
	rel := api + "/repos/" + repo + "/releases/tags/" + url.PathEscape(tag)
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
	// The asset's URL comes from the API's answer: the token goes to it only when it is the API's own.
	if prefix := api + "/repos/" + repo + "/releases/assets/"; !strings.HasPrefix(assetURL, prefix) || strings.Contains(assetURL[len(prefix):], "/") {
		return fmt.Errorf("release %s's asset URL %s is not under %s; refusing to send the token there", tag, assetURL, prefix)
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
