package main

// Regression tests for the workflow policy (SECURITY.md section 8, DESIGN.md section 17) from the
// M7 security review of the CI and release surface. Each test states a control and a construct
// that once slipped past it.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// policyHeader is a policy-clean workflow header; each test appends the construct it probes.
const policyHeader = "name: p\n" +
	"permissions:\n" +
	"  contents: read\n"

const policyCheckout = "      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1\n"

// expectProblem fails unless the workflow policy reports at least one problem containing want.
func expectProblem(t *testing.T, wf, want string) {
	t.Helper()
	got := workflowProblems("p.yml", []byte(wf), true)
	for _, p := range got {
		if strings.Contains(p, want) {
			return
		}
	}
	t.Errorf("workflow policy accepted it (problems: %q); want a problem containing %q\nworkflow:\n%s", got, want, wf)
}

// Workflows never run on pull_request_target, also when the trigger is written as a YAML flow
// mapping, which GitHub accepts.
func TestWorkflowPRTargetFlowMapping(t *testing.T) {
	wf := policyHeader + "on: {pull_request_target: {branches: [main]}}\n" +
		"jobs:\n  a:\n    runs-on: ubuntu-24.04\n    steps:\n" + policyCheckout
	expectProblem(t, wf, "pull_request_target")
}

// Workflows never expose secrets to pull requests from forks: a workflow_run workflow runs in the
// base repository's privileged context with secrets, after a fork's pull_request run, and checking
// out the fork's head there exposes them. The same holds for the triggers that any user's comment,
// issue, discussion, fork or star starts. pull_request_review and pull_request_review_comment from
// a fork run like pull_request, without secrets, and stay allowed.
func TestWorkflowPrivilegedTriggers(t *testing.T) {
	wf := policyHeader + "on:\n  workflow_run:\n    workflows: [ci]\n    types: [completed]\n" +
		"jobs:\n  a:\n    runs-on: ubuntu-24.04\n    steps:\n" +
		"      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1\n" +
		"        with:\n          ref: ${{ github.event.workflow_run.head_sha }}\n" +
		"      - run: scripts/test.sh\n        env:\n          TOKEN: ${{ secrets.HOMEBREW_TAP_TOKEN }}\n"
	expectProblem(t, wf, "workflow_run")
	for _, trig := range []string{"issue_comment", "issues", "discussion", "discussion_comment", "fork", "watch"} {
		for name, on := range map[string]string{
			"block":  "on:\n  " + trig + ":\n    types: [created]\n",
			"list":   "on: [push, " + trig + "]\n",
			"scalar": "on: " + trig + "\n",
			"flow":   "on: {" + trig + ": {types: [created]}}\n",
			"dash":   "on:\n  - push\n  - " + trig + "\n",
		} {
			t.Run(trig+"/"+name, func(t *testing.T) {
				expectProblem(t, policyHeader+on+"jobs:\n  a:\n    runs-on: ubuntu-24.04\n    steps:\n"+policyCheckout, trig)
			})
		}
	}
	// The repository's triggers, and the words in permissions and expressions, are not triggers.
	ok := policyHeader + "on:\n  push:\n  pull_request:\n  schedule:\n    - cron: \"1 2 * * *\"\n  workflow_dispatch:\n" +
		"  release:\n    types: [published]\n  pull_request_review:\n  merge_group:\n" +
		"jobs:\n  a:\n    runs-on: ubuntu-24.04\n    permissions:\n      issues: write\n      discussions: write\n" +
		"    steps:\n      - run: echo \"${{ github.event.issue_comment }}\"\n"
	if got := workflowProblems("p.yml", []byte(ok), true); len(got) != 0 {
		t.Errorf("allowed triggers gave problems: %q", got)
	}
}

// Workflows declare the least token permissions they need: a job-level write-all or read-all is as
// blanket as a top-level one.
func TestWorkflowJobLevelBlanketPermissions(t *testing.T) {
	for _, v := range []string{"write-all", "read-all", `"write-all"`} {
		t.Run(v, func(t *testing.T) {
			wf := policyHeader + "on: [pull_request]\n" +
				"jobs:\n  a:\n    runs-on: ubuntu-24.04\n    permissions: " + v + "\n    steps:\n" + policyCheckout
			expectProblem(t, wf, strings.Trim(v, `"`))
		})
	}
}

// No run line uses go install, go run or go get at anything but an exact version, also when a
// shell line continuation or a folded scalar (as ci.yml's changes step uses) splits the command.
func TestWorkflowGoInstallContinuation(t *testing.T) {
	for name, run := range map[string]string{
		"backslash": "      - run: |\n          go install \\\n            example.com/tool@master\n",
		"folded":    "      - run: >-\n          go install\n          example.com/tool@master\n",
	} {
		t.Run(name, func(t *testing.T) {
			wf := policyHeader + "on: [push]\njobs:\n  a:\n    runs-on: ubuntu-24.04\n    steps:\n" + run
			expectProblem(t, wf, "not an exact version")
		})
	}
	// Joined lines are reported once, and an exact version split over lines passes.
	wf := policyHeader + "on: [push]\njobs:\n  a:\n    runs-on: ubuntu-24.04\n    steps:\n" +
		"      - run: >-\n          go install\n          example.com/a@v1.2.3\n          && go install example.com/b@main\n" +
		"      - run: |\n          go install \\\n            example.com/c@v1.0.0\n"
	got := workflowProblems("p.yml", []byte(wf), true)
	if len(got) != 1 || !strings.Contains(got[0], "example.com/b@main") {
		t.Errorf("got %q, want one problem for example.com/b@main", got)
	}
}

// CI actions are pinned by commit hash, also when the uses key is quoted, which is valid YAML that
// GitHub reads as uses.
func TestWorkflowQuotedUsesKey(t *testing.T) {
	for _, key := range []string{`"uses"`, `'uses'`} {
		t.Run(key, func(t *testing.T) {
			wf := policyHeader + "on: [push]\njobs:\n  a:\n    runs-on: ubuntu-24.04\n    steps:\n" +
				"      - " + key + ": actions/checkout@main\n"
			expectProblem(t, wf, "not pinned")
		})
	}
}

// No workflow installs a tool at @latest by an action known to do so: goreleaser-action installs
// the latest GoReleaser for `version: latest`, the newest match of a range, and the latest v2 when
// the input is left out. An exact version passes.
func TestWorkflowActionInputLatest(t *testing.T) {
	const uses = "      - uses: goreleaser/goreleaser-action@a4f02ab5355a589de60d917a659ce617ed19b3de # v7.3.0\n"
	for name, with := range map[string]string{
		"latest":  "        with:\n          version: latest\n          args: release --clean\n",
		"default": "        with:\n          args: release --clean\n",
		"none":    "        timeout-minutes: 5\n",
		"range":   "        with:\n          version: \"~> v2\"\n",
		"flow":    "        with: {version: latest}\n",
	} {
		t.Run(name, func(t *testing.T) {
			wf := policyHeader + "on: [push]\njobs:\n  a:\n    runs-on: ubuntu-24.04\n    steps:\n" + policyCheckout + uses + with
			expectProblem(t, wf, "goreleaser")
		})
	}
	for name, with := range map[string]string{
		"exact":       "        with:\n          distribution: goreleaser\n          version: v2.20.2\n",
		"exact-quote": "        with:\n          version: \"v2.20.2\" # pinned\n",
		"before-uses": "",
	} {
		t.Run(name, func(t *testing.T) {
			step := uses + with
			if name == "before-uses" {
				step = "      - name: release\n        with:\n          version: v2.20.2\n" +
					"        uses: goreleaser/goreleaser-action@a4f02ab5355a589de60d917a659ce617ed19b3de # v7.3.0\n"
			}
			wf := policyHeader + "on: [push]\njobs:\n  a:\n    runs-on: ubuntu-24.04\n    steps:\n" + step + policyCheckout
			if got := workflowProblems("p.yml", []byte(wf), true); len(got) != 0 {
				t.Errorf("an exact version gave problems: %q", got)
			}
		})
	}
}

// aptInstall matches an apt-get or apt install and captures its arguments.
var aptInstall = regexp.MustCompile(`\bapt(?:-get)?\s+(?:-\S+\s+)*install\s+(.*)$`)

// No workflow installs a package by apt without an exact version: release.yml's goreleaser job
// once installed osslsigncode, which receives the Authenticode certificate and signs the Windows
// binaries, as whatever version the runner's mirror served that day.
func TestWorkflowUnpinnedApt(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for i, l := range lines(b) {
		m := aptInstall.FindStringSubmatch(stripComment(l))
		if m == nil {
			continue
		}
		for _, pkg := range strings.Fields(m[1]) {
			if strings.HasPrefix(pkg, "-") || strings.ContainsAny(pkg, "&;|") {
				continue
			}
			if !strings.Contains(pkg, "=") {
				t.Errorf("release.yml line %d installs %s with no pinned version: %s", i+1, pkg, strings.TrimSpace(l))
			}
		}
	}
	// And the policy refuses such a line in any workflow; an exact version passes.
	wf := policyHeader + "on: [push]\njobs:\n  a:\n    runs-on: ubuntu-24.04\n    steps:\n" +
		"      - run: sudo apt-get update && sudo apt-get install -y osslsigncode\n"
	expectProblem(t, wf, "osslsigncode")
	wf = policyHeader + "on: [push]\njobs:\n  a:\n    runs-on: ubuntu-24.04\n    steps:\n" +
		"      - run: |\n          sudo apt-get install -y --no-install-recommends \\\n            jq=1.7.1-3build1 && echo done\n"
	if got := workflowProblems("p.yml", []byte(wf), true); len(got) != 0 {
		t.Errorf("an exact apt version gave problems: %q", got)
	}
}

// TestOsslsigncodeStepVerifiesTheHash: release.yml's "Install osslsigncode" step pins the package's
// SHA-256, checks the downloaded file against it with sha256sum -c before dpkg installs it, uses no
// apt, and runs under a shell that stops at a failed command, so a mismatch stops the install.
func TestOsslsigncodeStepVerifiesTheHash(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var step []string
scan:
	for _, l := range lines(b) {
		switch {
		case strings.HasPrefix(l, "      - name: Install osslsigncode"):
			step = []string{l}
		case step != nil && strings.HasPrefix(l, "      - "):
			break scan
		case step != nil:
			step = append(step, stripComment(l))
		}
	}
	if step == nil {
		t.Fatal("release.yml has no Install osslsigncode step")
	}
	s := strings.Join(step, "\n")
	if !regexp.MustCompile(`(?m)^\s+OSSLSIGNCODE_SHA256: [0-9a-f]{64}$`).MatchString(s) {
		t.Error("the step pins no 64-hex OSSLSIGNCODE_SHA256")
	}
	check, install := -1, -1
	for i, l := range step {
		if strings.Contains(l, "sha256sum -c") && strings.Contains(l, "$OSSLSIGNCODE_SHA256") && strings.Contains(l, "$deb") {
			check = i
		}
		if strings.Contains(l, "dpkg -i") && install < 0 {
			install = i
		}
		if regexp.MustCompile(`\bapt(-get)?\b`).MatchString(l) {
			t.Errorf("the step uses apt: %q", strings.TrimSpace(l))
		}
	}
	switch {
	case check < 0:
		t.Error("the step has no sha256sum -c of $deb against $OSSLSIGNCODE_SHA256")
	case install < 0:
		t.Error("the step has no dpkg -i")
	case check > install:
		t.Error("the step installs with dpkg -i before checking the hash")
	}
	if !regexp.MustCompile(`(?m)^\s+shell: bash\s*$`).MatchString(s) && !strings.Contains(s, "set -e") {
		t.Error("the step does not run under shell: bash (bash -eo pipefail) or set -e, so a failed check would not stop it")
	}
}

// releasePrerequisite is the release prerequisite of the ffmpeg rebuild, as SECURITY.md section 8
// and REVIEW.md state it (designer's ruling, M8 PR 2c).
const releasePrerequisite = "no `v*` tag is made before the script has run, its module has been compared, " +
	"and the source bundle a release carries corresponds exactly to the module it embeds"

// SECURITY.md section 8 once said the repository contains the script that rebuilds the embedded
// ffmpeg from source, before it did (M7's review); M8 wrote it, in tools/ffmpreg. The section now
// says the script exists, what it pins and how a candidate module is compared, that it has not yet
// been run, and keeps the release prerequisite; it no longer says the script is missing.
func TestSecurityFfmpegScript(t *testing.T) {
	// REVIEW.md's deferred-to-M8 row states the same rule.
	rb, err := os.ReadFile(filepath.Join("..", "..", "docs", "security", "REVIEW.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(strings.Fields(string(rb)), " "), releasePrerequisite) {
		t.Errorf("REVIEW.md lacks the release prerequisite %q", releasePrerequisite)
	}
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "SECURITY.md"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	i, j := strings.Index(s, "\n## 8. "), strings.Index(s, "\n## 9. ")
	if i < 0 || j < i {
		t.Fatal("SECURITY.md has no section 8 before section 9")
	}
	sec := strings.Join(strings.Fields(s[i:j]), " ")
	if strings.Contains(sec, "is not yet in the repository") {
		t.Error("SECURITY.md section 8 still says the ffmpeg rebuild script is not in the repository")
	}
	for _, want := range []string{
		"`tools/ffmpreg/build.sh`", "`tools/ffmpreg/pins`", "`fetch-sources.sh`", "`TestCandidateEngine`",
		"`ffmpreg-rebuild.yml`", "not yet run", releasePrerequisite,
	} {
		if !strings.Contains(sec, want) {
			t.Errorf("SECURITY.md section 8 lacks %q", want)
		}
	}
}

// A job container or service image is pulled like a docker:// step and is pinned by digest the same
// way.
func TestWorkflowContainerImagePinned(t *testing.T) {
	const digest = "@sha256:a7d72ba2745b100a3351087472e5ee7b2450af7cf331e7673007e3817612839c"
	for name, job := range map[string]string{
		"container": "    container: node:20\n",
		"image":     "    container:\n      image: alpine:3\n",
		"service":   "    services:\n      db:\n        image: postgres:latest\n",
		"flow":      "    container: {image: alpine:3, options: --cpus 1}\n",
		"expr":      "    container:\n      image: ${{ matrix.image }}\n",
	} {
		t.Run(name, func(t *testing.T) {
			wf := policyHeader + "on: [push]\njobs:\n  a:\n    runs-on: ubuntu-24.04\n" + job + "    steps:\n" + policyCheckout
			expectProblem(t, wf, "sha256")
		})
	}
	ok := policyHeader + "on: [push]\njobs:\n  a:\n    runs-on: ubuntu-24.04\n" +
		"    container: fedora:45" + digest + "\n" +
		"    services:\n      db:\n        image: \"postgres:17" + digest + "\"\n        ports: [5432]\n" +
		"    steps:\n" + policyCheckout +
		"  b:\n    strategy:\n      matrix:\n        image: [x]\n    runs-on: ubuntu-24.04\n    steps:\n" +
		"      - uses: owner/repo@3d3c42e5aac5ba805825da76410c181273ba90b1 # v1.2.3\n        with:\n          image: anything\n"
	if got := workflowProblems("p.yml", []byte(ok), true); len(got) != 0 {
		t.Errorf("digest-pinned images gave problems: %q", got)
	}
}
