package main

// The tasks of the release's verify job (RA's "release.yml runs no tests", M8; DESIGN.md section
// 17): ci-result, check-pins and check-dist. The workflow only calls them.

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

// ciCheckName is the one required check of ci.yml, its result job.
const ciCheckName = "ci result"

// errNoCIResult is ciResult's error when the commit has no `ci result` check run.
var errNoCIResult = errors.New("no " + ciCheckName + " check run")

// checkRun is the part of a REST check run that ciResult reads.
type checkRun struct {
	ID         int64     `json:"id"`
	Name       string    `json:"name"`
	HeadSHA    string    `json:"head_sha"`
	Status     string    `json:"status"`
	Conclusion *string   `json:"conclusion"`
	StartedAt  time.Time `json:"started_at"`
	App        struct {
		Slug string `json:"slug"`
	} `json:"app"`
}

// ciApp is the app whose check runs are GitHub Actions' jobs: only its `ci result` counts (L2), not
// one another app with checks write could create under the same name.
const ciApp = "github-actions"

// ciResult returns, from a REST check-runs response, the conclusion of the latest `ci result`
// check run of commit sha that GitHub Actions made: the one started last, a re-run's over the first attempt's, ties to the
// higher id. It is an error when there is none or the latest has not completed.
func ciResult(body []byte, sha string) (string, error) {
	var resp struct {
		CheckRuns []checkRun `json:"check_runs"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("check runs of %s: %w", sha, err)
	}
	var runs []checkRun
	for _, r := range resp.CheckRuns {
		if r.Name == ciCheckName && r.HeadSHA == sha && r.App.Slug == ciApp {
			runs = append(runs, r)
		}
	}
	if len(runs) == 0 {
		return "", fmt.Errorf("%w for %s yet", errNoCIResult, sha)
	}
	latest := slices.MaxFunc(runs, func(a, b checkRun) int {
		return cmp.Or(a.StartedAt.Compare(b.StartedAt), cmp.Compare(a.ID, b.ID))
	})
	if latest.Status != "completed" || latest.Conclusion == nil {
		return "", fmt.Errorf("the latest %s check run of %s (id %d) is %s", ciCheckName, sha, latest.ID, latest.Status)
	}
	return *latest.Conclusion, nil
}

// waitCIResult fetches the check runs every `every` until the latest `ci result` of sha has
// completed, for at most wait. ci runs on the same push to main as release-please, so the run may
// be missing or running when the verify job starts. A conclusion other than success, or a request
// that fails, ends it at once; success is the only pass.
func waitCIResult(fetch func() ([]byte, error), sha string, wait, every time.Duration, sleep func(time.Duration)) error {
	for waited := time.Duration(0); ; waited += every {
		body, err := fetch()
		if err != nil {
			return err
		}
		conclusion, err := ciResult(body, sha)
		const rerun = "then re-run the release (re-run this workflow run, or push the tag again)"
		switch {
		case err == nil && conclusion == "success": // nothing else passes: not neutral, not skipped
			fmt.Printf("ci-result: %s of %s is success\n", ciCheckName, sha)
			return nil
		case err == nil:
			return fmt.Errorf("refusing to release %s: its latest %s check run concluded %s; fix or re-run ci for %s on main, %s",
				sha, ciCheckName, conclusion, sha, rerun)
		case waited >= wait && errors.Is(err, errNoCIResult):
			return fmt.Errorf("refusing to release %s: its %s check run was not found within %s; check that ci ran on %s (a push to main), %s",
				sha, ciCheckName, wait, sha, rerun)
		case waited >= wait:
			return fmt.Errorf("refusing to release %s: its %s check run was not concluded within %s (%w); wait for ci to finish on main, %s",
				sha, ciCheckName, wait, err, rerun)
		}
		fmt.Printf("ci-result: %v; waiting\n", err)
		sleep(every)
	}
}

// releaseTagForm is a release tag: v<major>.<minor>.<patch>, with an optional pre-release suffix,
// as release-please makes them (include-v-in-tag, no component prefix).
var releaseTagForm = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]*[0-9A-Za-z])?$`)

// checkTag refuses a tag that is not of releaseTagForm (L3): the trigger's v* admits any tag that
// starts with v, and GoReleaser would release it under whatever version it read.
func checkTag(tag string) error {
	if !releaseTagForm.MatchString(tag) {
		return fmt.Errorf("refusing to release tag %q: a release tag is v<major>.<minor>.<patch>, with an optional "+
			"pre-release suffix (v1.2.3, v1.2.3-rc.1); delete it and push a tag of that form", tag)
	}
	return nil
}

// checkTagTask is the check-tag task, the verify job's first check: checkTag of its one argument.
func checkTagTask(args []string) error {
	fs := newFlags("check-tag")
	_ = fs.Parse(args) // ExitOnError: never returns an error
	if fs.NArg() != 1 {
		return errors.New("usage: check-tag <tag>")
	}
	if err := checkTag(fs.Arg(0)); err != nil {
		return err
	}
	fmt.Println("check-tag:", fs.Arg(0), "is a release tag")
	return nil
}

var (
	repoName  = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	commitSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// ciResultURL is the REST request for commit sha's `ci result` check runs, every attempt.
func ciResultURL(api, repo, sha string) (string, error) {
	if !repoName.MatchString(repo) || strings.Contains(repo, "..") {
		return "", fmt.Errorf("repository %q is not owner/name", repo)
	}
	if !commitSHA.MatchString(sha) {
		return "", fmt.Errorf("%q is not a full commit SHA", sha)
	}
	q := url.Values{"check_name": {ciCheckName}, "filter": {"all"}, "per_page": {"100"}}
	return strings.TrimSuffix(api, "/") + "/repos/" + repo + "/commits/" + sha + "/check-runs?" + q.Encode(), nil
}

// ciResultTask is the ci-result task: it requires the `ci result` check run of the commit -sha to
// have succeeded, read through GitHub's REST API with GITHUB_TOKEN (the job's token, checks read)
// in GITHUB_REPOSITORY, waiting up to -wait while it is missing or running.
func ciResultTask(args []string) error {
	fs := newFlags("ci-result")
	sha := fs.String("sha", "", "the full commit SHA whose ci result must have succeeded")
	wait := fs.Duration("wait", 0, "how long to wait while the check run is missing or running")
	every := fs.Duration("every", time.Minute, "how often to ask while waiting")
	_ = fs.Parse(args) // ExitOnError: never returns an error
	api := cmp.Or(os.Getenv("GITHUB_API_URL"), "https://api.github.com")
	u, err := ciResultURL(api, os.Getenv("GITHUB_REPOSITORY"), *sha)
	if err != nil {
		return err
	}
	token := os.Getenv("GITHUB_TOKEN")
	if token == "" {
		return errors.New("GITHUB_TOKEN is not set")
	}
	c := &http.Client{Timeout: time.Minute}
	fetch := func() ([]byte, error) {
		// u is the runner's GITHUB_API_URL with an owner/name and a commit SHA ciResultURL checked.
		req, err := http.NewRequest(http.MethodGet, u, nil) //nolint:gosec // G704: see above
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		resp, err := c.Do(req) //nolint:gosec // G704: the request above
		if err != nil {
			return nil, err
		}
		defer func() { _ = resp.Body.Close() }()
		b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		if err == nil && resp.StatusCode != http.StatusOK {
			err = fmt.Errorf("%s: %s", u, resp.Status)
		}
		return b, err
	}
	return waitCIResult(fetch, *sha, *wait, *every, time.Sleep)
}

// ffmpregPins is the file of the embedded ffmpeg's source pins (M8's PR 2c); without it check-pins
// reads only the tool pins.
const ffmpregPins = "tools/ffmpreg/pins"

// checkPins refuses while any pin is still the placeholder TO-BE-PINNED: an entry of the file
// pinsFile, when it exists (the part of a line before any # comment), or a checksum of ts. An
// absent file passes.
func checkPins(pinsFile string, ts []tool) error {
	left := toolPlaceholders(ts)
	f, err := os.Open(pinsFile)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return err
	default:
		defer func() { _ = f.Close() }()
		s := bufio.NewScanner(f)
		for n := 1; s.Scan(); n++ {
			entry, _, _ := strings.Cut(s.Text(), "#") // a comment may name the placeholder
			if strings.Contains(entry, toBePinned) {
				left = append(left, fmt.Sprintf("%s line %d: %s", pinsFile, n, strings.TrimSpace(s.Text())))
			}
		}
		if err := s.Err(); err != nil {
			return fmt.Errorf("%s: %w", pinsFile, err)
		}
	}
	if len(left) > 0 {
		return fmt.Errorf("%d pins are still %s; refusing to release:\n  %s", len(left), toBePinned, strings.Join(left, "\n  "))
	}
	return nil
}

// checkReleasePins is check-pins' check: checkPins over pinsFile and ts, and the hosted engine
// source's recorded SHA-256, tools and input digest (enginesource.go), each refused while it is the
// placeholder.
func checkReleasePins(pinsFile string, ts []tool, sum, madeWith, inputs string) error {
	err := checkPins(pinsFile, ts)
	if left := engineSourcePlaceholders(sum, madeWith, inputs); len(left) > 0 {
		err = errors.Join(err, fmt.Errorf("%d engine source pins are still %s; refusing to release:\n  %s",
			len(left), toBePinned, strings.Join(left, "\n  ")))
	}
	return err
}

// checkPinsTask is the check-pins task: checkReleasePins over tools/ffmpreg/pins, the tool table
// and the hosted engine source's recorded values.
func checkPinsTask(args []string) error {
	_ = newFlags("check-pins").Parse(args) // ExitOnError: never returns an error
	if err := checkReleasePins(ffmpregPins, tools, engineSourceSHA256, engineSourceMadeWith, engineSourceInputsSHA256); err != nil {
		return err
	}
	fmt.Println("check-pins: no pin is", toBePinned)
	return nil
}

// checkRelease is check-dist's checks of a dist folder: checkDist with checkBin, which requires the
// written offer of the engine's source in every archive's NOTICE, and checkReleaseNotesOffer over
// config, the .goreleaser.yaml the release ran with (mode append and the offer as the release
// notes' footer). A release carries no source bundle: the offer replaces it (owner's answer,
// 2026-12-09), and the owner fulfils a request with tools/ffmpreg/fetch-sources.sh -b.
func checkRelease(dist, config string, checkBin func(path, goos string) error) error {
	yaml, err := os.ReadFile(config)
	if err != nil {
		return err
	}
	return errors.Join(checkDist(dist, checkBin), checkReleaseNotesOffer(yaml))
}

// checkDistTask is the check-dist task: checkDist, with the static-binary check, over a dist
// folder GoReleaser wrote, as release-snapshot checks its own; the release workflow runs it on
// the real release's dist.
func checkDistTask(args []string) error {
	fs := newFlags("check-dist")
	_ = fs.Parse(args) // ExitOnError: never returns an error
	if fs.NArg() != 1 {
		return errors.New("usage: check-dist <dist folder>")
	}
	if err := checkRelease(fs.Arg(0), ".goreleaser.yaml", checkStatic); err != nil {
		return err
	}
	fmt.Println("check-dist: all five targets, deb, rpm, apk, SBOMs, checksums, Homebrew cask, Scoop and winget manifests")
	return nil
}
