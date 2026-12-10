package main

// Tests of the release's verify job tasks (RA's "release.yml runs no tests", M8): ci-result, which
// requires the tagged commit's `ci result` check run to have succeeded, check-pins, which refuses
// to release while a pin is still a placeholder, and check-dist.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const verifySHA = "0123456789abcdef0123456789abcdef01234567"

// checkRunsJSON is a REST check-runs response holding the given runs, each
// "name|head_sha|status|conclusion|started_at|id", optionally "|app slug" (github-actions if not).
func checkRunsJSON(runs ...string) []byte {
	var items []string
	for _, r := range runs {
		f := strings.Split(r, "|")
		conclusion := "null"
		if f[3] != "" {
			conclusion = `"` + f[3] + `"`
		}
		app := "github-actions"
		if len(f) > 6 {
			app = f[6]
		}
		items = append(items, fmt.Sprintf(`{"id":%s,"name":%q,"head_sha":%q,"status":%q,"conclusion":%s,"started_at":%q,"app":{"slug":%q}}`,
			f[5], f[0], f[1], f[2], conclusion, f[4], app))
	}
	return []byte(fmt.Sprintf(`{"total_count":%d,"check_runs":[%s]}`, len(runs), strings.Join(items, ",")))
}

func TestCIResultParse(t *testing.T) {
	const t1, t2, t3 = "2026-12-09T10:00:00Z", "2026-12-09T11:00:00Z", "2026-12-09T12:00:00Z"
	other := "0000000000000000000000000000000000000000"
	cases := []struct {
		name string
		body []byte
		want string // the conclusion; "" for an error
		err  string
	}{
		{"success", checkRunsJSON("ci result|" + verifySHA + "|completed|success|" + t1 + "|1"), "success", ""},
		{"failure", checkRunsJSON("ci result|" + verifySHA + "|completed|failure|" + t1 + "|1"), "failure", ""},
		{"missing", checkRunsJSON("check (ubuntu-24.04)|" + verifySHA + "|completed|success|" + t1 + "|1"), "", "no ci result check run"},
		{"empty", []byte(`{"total_count":0,"check_runs":[]}`), "", "no ci result check run"},
		{"other commit", checkRunsJSON("ci result|" + other + "|completed|success|" + t1 + "|1"), "", "no ci result check run"},
		{"rerun passed", checkRunsJSON(
			"ci result|"+verifySHA+"|completed|failure|"+t1+"|1",
			"ci result|"+verifySHA+"|completed|success|"+t2+"|2"), "success", ""},
		{"rerun failed", checkRunsJSON(
			"ci result|"+verifySHA+"|completed|success|"+t2+"|5",
			"ci result|"+verifySHA+"|completed|failure|"+t3+"|3"), "failure", ""},
		{"same start, higher id", checkRunsJSON(
			"ci result|"+verifySHA+"|completed|success|"+t1+"|7",
			"ci result|"+verifySHA+"|completed|cancelled|"+t1+"|8"), "cancelled", ""},
		{"latest running", checkRunsJSON(
			"ci result|"+verifySHA+"|completed|success|"+t1+"|1",
			"ci result|"+verifySHA+"|in_progress||"+t2+"|2"), "", "in_progress"},
		{"not json", []byte("<html>"), "", "check runs"},
		// L2: only GitHub Actions' own `ci result` counts; another app's run of that name, even a
		// later one, neither passes nor blocks.
		{"another app only", checkRunsJSON("ci result|" + verifySHA + "|completed|success|" + t1 + "|1|someone-elses-app"), "", "no ci result check run"},
		{"another app later", checkRunsJSON(
			"ci result|"+verifySHA+"|completed|failure|"+t1+"|1",
			"ci result|"+verifySHA+"|completed|success|"+t2+"|2|someone-elses-app"), "failure", ""},
		{"another app later, failing", checkRunsJSON(
			"ci result|"+verifySHA+"|completed|success|"+t1+"|1",
			"ci result|"+verifySHA+"|completed|failure|"+t2+"|2|someone-elses-app"), "success", ""},
		{"no app", []byte(`{"check_runs":[{"id":1,"name":"ci result","head_sha":"` + verifySHA +
			`","status":"completed","conclusion":"success","started_at":"` + t1 + `"}]}`), "", "no ci result check run"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ciResult(c.body, verifySHA)
			if c.err != "" {
				if err == nil || !strings.Contains(err.Error(), c.err) {
					t.Fatalf("ciResult = %q, %v; want an error containing %q", got, err, c.err)
				}
				return
			}
			if err != nil || got != c.want {
				t.Fatalf("ciResult = %q, %v; want %q", got, err, c.want)
			}
		})
	}
}

// TestCIResultWait: ci-result waits while the check run is missing or running (ci runs on the
// same push to main as release-please), passes on success, fails at once on any other conclusion,
// and fails when the wait runs out.
func TestCIResultWait(t *testing.T) {
	const t1 = "2026-12-09T10:00:00Z"
	missing := checkRunsJSON()
	running := checkRunsJSON("ci result|" + verifySHA + "|queued||" + t1 + "|1")
	success := checkRunsJSON("ci result|" + verifySHA + "|completed|success|" + t1 + "|1")
	failure := checkRunsJSON("ci result|" + verifySHA + "|completed|failure|" + t1 + "|1")
	run := func(responses ...[]byte) (int, error) {
		calls := 0
		fetch := func() ([]byte, error) {
			b := responses[min(calls, len(responses)-1)]
			calls++
			return b, nil
		}
		err := waitCIResult(fetch, verifySHA, 10*time.Minute, time.Minute, func(time.Duration) {})
		return calls, err
	}
	if calls, err := run(missing, running, success); err != nil || calls != 3 {
		t.Errorf("missing, running, success: %v after %d calls; want success after 3", err, calls)
	}
	if calls, err := run(running, failure, success); err == nil || !strings.Contains(err.Error(), "failure") || calls != 2 {
		t.Errorf("running, failure: %v after %d calls; want a failure at the second", err, calls)
	}
	if calls, err := run(running); err == nil || !strings.Contains(err.Error(), "in_progress") && !strings.Contains(err.Error(), "queued") || calls != 11 {
		t.Errorf("always running: %v after %d calls; want to give up after 11 (10 minutes, one a minute)", err, calls)
	}
	fetchErr := func() ([]byte, error) { return nil, errors.New("HTTP 401") }
	if err := waitCIResult(fetchErr, verifySHA, time.Minute, time.Minute, func(time.Duration) {}); err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("a failing request gave %v", err)
	}
}

// TestCIResultMessages: when ci-result refuses, its message names the commit, then the conclusion,
// or that no conclusion came within the wait, and says what to do next (designer's ruling on 2b).
func TestCIResultMessages(t *testing.T) {
	const t1 = "2026-12-09T10:00:00Z"
	once := func(body []byte) error {
		return waitCIResult(func() ([]byte, error) { return body, nil }, verifySHA, 10*time.Minute, time.Minute, func(time.Duration) {})
	}
	next := "re-run the release"
	cases := []struct {
		name string
		body []byte
		want []string
	}{
		{"failure", checkRunsJSON("ci result|" + verifySHA + "|completed|failure|" + t1 + "|1"),
			[]string{verifySHA, "concluded failure", "fix or re-run ci for " + verifySHA + " on main", next}},
		{"cancelled", checkRunsJSON("ci result|" + verifySHA + "|completed|cancelled|" + t1 + "|1"),
			[]string{verifySHA, "concluded cancelled", next}},
		{"not found", checkRunsJSON(),
			[]string{verifySHA, "not found within 10m0s", "check that ci ran on " + verifySHA, next}},
		{"still running", checkRunsJSON("ci result|" + verifySHA + "|in_progress||" + t1 + "|1"),
			[]string{verifySHA, "not concluded within 10m0s", "in_progress", next}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := once(c.body)
			if err == nil {
				t.Fatal("ci-result passed")
			}
			for _, w := range c.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("message %q lacks %q", err, w)
				}
			}
		})
	}
}

// TestCIResultSuccessOnly (M1): only the conclusion "success" passes. Every other one GitHub
// defines, and any it may add, is refused; a skipped required check passes branch protection,
// so this gate must not treat it so.
func TestCIResultSuccessOnly(t *testing.T) {
	const t1 = "2026-12-09T10:00:00Z"
	for _, c := range []string{"neutral", "skipped", "cancelled", "timed_out", "action_required", "stale", "failure", "startup_failure", "Success", "a-new-conclusion"} {
		t.Run(c, func(t *testing.T) {
			body := checkRunsJSON("ci result|" + verifySHA + "|completed|" + c + "|" + t1 + "|1")
			err := waitCIResult(func() ([]byte, error) { return body, nil }, verifySHA, time.Minute, time.Minute, func(time.Duration) {})
			if err == nil || !strings.Contains(err.Error(), "concluded "+c) {
				t.Errorf("conclusion %q gave %v, want a refusal naming it", c, err)
			}
		})
	}
}

// TestCheckTag (L3): the release refuses a tag that is not v<major>.<minor>.<patch>, with an
// optional pre-release suffix, naming the tag and the form it wants.
func TestCheckTag(t *testing.T) {
	for _, ok := range []string{"v1.2.3", "v0.1.0", "v10.20.30", "v1.2.3-rc.1", "v1.0.0-beta-2"} {
		if err := checkTag(ok); err != nil {
			t.Errorf("checkTag(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", "1.2.3", "v1.2", "v1", "qrvt-v1.2.3", "v1.2.3/x", "v1.2.3 ", " v1.2.3", "refs/tags/v1.2.3",
		"v1.2.3+build", "v1.2.3-", "V1.2.3", "v1.2.3\nv1.2.4", "vx.y.z"} {
		err := checkTag(bad)
		if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%q", bad)) || !strings.Contains(err.Error(), "v<major>.<minor>.<patch>") {
			t.Errorf("checkTag(%q) = %v, want a refusal naming the tag and the form", bad, err)
		}
	}
	if err := checkTagTask(nil); err == nil {
		t.Error("check-tag with no tag gave no error")
	}
	if err := checkTagTask([]string{"v1.2.3"}); err != nil {
		t.Errorf("check-tag v1.2.3: %v", err)
	}
}

func TestCIResultURL(t *testing.T) {
	got, err := ciResultURL("https://api.github.com", "platten/qrvideotransfer", verifySHA)
	want := "https://api.github.com/repos/platten/qrvideotransfer/commits/" + verifySHA + "/check-runs?check_name=ci+result&filter=all&per_page=100"
	if err != nil || got != want {
		t.Errorf("ciResultURL = %q, %v; want %q", got, err, want)
	}
	for _, bad := range [][2]string{{"platten/qrvideotransfer", "main"}, {"platten/qrvideotransfer/../x", verifySHA}, {"", verifySHA}} {
		if u, err := ciResultURL("https://api.github.com", bad[0], bad[1]); err == nil {
			t.Errorf("ciResultURL(%q, %q) = %q, want an error", bad[0], bad[1], u)
		}
	}
}

// TestCheckPins: check-pins refuses while tools/ffmpreg/pins (added by M8's next pull request)
// holds a TO-BE-PINNED, or a tool's checksum is one; it passes when the file is absent or
// complete and no tool pin is a placeholder.
func TestCheckPins(t *testing.T) {
	dir := t.TempDir()
	pins := filepath.Join(dir, "pins")
	pinned := []tool{{name: "a", sha256: map[string]string{"linux/amd64": strings.Repeat("0", 64)}}}
	if err := checkPins(pins, pinned); err != nil {
		t.Errorf("absent pins file: %v", err)
	}
	if err := os.WriteFile(pins, []byte("x264 1234 "+strings.Repeat("a", 64)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkPins(pins, pinned); err != nil {
		t.Errorf("complete pins file: %v", err)
	}
	if err := os.WriteFile(pins, []byte("x264 1234 "+strings.Repeat("a", 64)+"\nlibvpx v1.16.0 TO-BE-PINNED\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkPins(pins, pinned); err == nil || !strings.Contains(err.Error(), "line 2") || !strings.Contains(err.Error(), "libvpx") {
		t.Errorf("a placeholder in the pins file gave %v", err)
	}
	unpinned := []tool{{name: "cosign", sha256: map[string]string{"linux/amd64": toBePinned}}}
	if err := checkPins(filepath.Join(dir, "absent"), unpinned); err == nil || !strings.Contains(err.Error(), "cosign linux/amd64") {
		t.Errorf("a placeholder tool pin gave %v", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "adir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := checkPins(filepath.Join(dir, "adir"), pinned); err == nil {
		t.Error("a pins path that cannot be read passed")
	}
}

func TestCheckDistTask(t *testing.T) {
	if err := checkDistTask(nil); err == nil {
		t.Error("check-dist with no folder gave no error")
	}
	if err := checkDistTask([]string{t.TempDir()}); err == nil {
		t.Error("check-dist of an empty folder passed")
	}
}

// TestCheckReleaseNoBundle: check-dist's checks pass a complete dist that holds no ffmpeg source
// bundle; the written offer in NOTICE replaces the bundle (owner's answer, 2026-12-09).
func TestCheckReleaseNoBundle(t *testing.T) {
	if err := checkRelease(fakeDist(t, nil), repoGoreleaser, noBinCheck); err != nil {
		t.Errorf("a complete dist without a source bundle: %v", err)
	}
}

// repoGoreleaser is the repository's .goreleaser.yaml, from this package's directory.
var repoGoreleaser = filepath.Join("..", "..", ".goreleaser.yaml")

// TestCheckReleaseNotes: check-dist also requires the release notes' footer to carry the written
// offer, with mode append, in the .goreleaser.yaml the release ran with; an unreadable one fails.
func TestCheckReleaseNotes(t *testing.T) {
	b, err := os.ReadFile(repoGoreleaser)
	if err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(t.TempDir(), "keep.yaml")
	if err := os.WriteFile(keep, []byte(strings.Replace(string(b), "  mode: append\n", "  mode: keep-existing\n", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkRelease(fakeDist(t, nil), keep, noBinCheck); err == nil || !strings.Contains(err.Error(), "want append") {
		t.Errorf("keep-existing gave %v", err)
	}
	if err := checkRelease(fakeDist(t, nil), filepath.Join(t.TempDir(), "absent.yaml"), noBinCheck); err == nil {
		t.Error("an absent .goreleaser.yaml passed")
	}
}
