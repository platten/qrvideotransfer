package main

// Regression tests for the workflow policy (SECURITY.md section 8, DESIGN.md section 17) from the
// M7 security review of the CI and release surface. Each test states a control and a construct
// that once slipped past it.

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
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
		"jobs:\n  a:\n    runs-on: ubuntu-24.04\n    permissions:\n      issues: none\n      discussions: none\n" +
		"    steps:\n      - run: echo \"$C\"\n        env:\n          C: ${{ github.event.issue_comment }}\n"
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

// A step's if is evaluated before the step's own env exists, so an if that reads env.X, where X is
// defined only in that step's env, always sees it empty: release.yml's osslsigncode step read
// env.WINDOWS_SIGN_PFX_BASE64 that way and could never run (M8). The policy refuses it; an env.X
// that the job or workflow defines passes.
func TestWorkflowStepIfReadsOwnEnv(t *testing.T) {
	steps := func(s string) string {
		return policyHeader + "on: [push]\njobs:\n  a:\n    runs-on: ubuntu-24.04\n    env:\n      JOBVAR: x\n    steps:\n" + s
	}
	for name, step := range map[string]string{
		"bare":     "      - name: s\n        if: env.SECRET != ''\n        run: echo hi\n        env:\n          SECRET: ${{ secrets.S }}\n",
		"wrapped":  "      - run: echo hi\n        env:\n          OTHER: 1\n          SECRET: ${{ secrets.S }}\n        if: ${{ env.SECRET != '' }}\n",
		"quoted":   "      - if: \"env.SECRET != ''\"\n        env: {SECRET: '${{ secrets.S }}'}\n        run: echo hi\n",
		"index":    "      - if: env['SECRET'] != ''\n        env:\n          SECRET: ${{ secrets.S }}\n        run: echo hi\n",
		"folded":   "      - if: >-\n          github.ref == 'refs/heads/main' &&\n          env.SECRET != ''\n        env:\n          SECRET: ${{ secrets.S }}\n        run: echo hi\n",
		"2nd step": policyCheckout + "      - if: env.SECRET\n        env:\n          SECRET: ${{ secrets.S }}\n        run: echo hi\n",
	} {
		t.Run(name, func(t *testing.T) {
			expectProblem(t, steps(step), "env.SECRET")
		})
	}
	ok := steps("      - if: env.JOBVAR != '' && steps.x.outputs.y == 'on'\n        env:\n          SECRET: ${{ secrets.S }}\n        run: echo hi\n" +
		"      - name: next ${{ env.SECRET }}\n        env:\n          SECRET: 1\n        run: echo \"$SECRET\"\n" +
		"      - if: env.SECRET2 != ''\n        run: echo hi\n      - env:\n          SECRET2: 1\n        run: echo there\n")
	if got := workflowProblems("p.yml", []byte(ok), true); len(got) != 0 {
		t.Errorf("an if reading the job's env, or another step's, gave problems: %q", got)
	}
}

// L6 (designer's ruling on 2b): no run script holds a ${{ }} expression. GitHub writes the value
// into the script's text before the shell reads it, so a tag name, a branch or an input could be
// read as shell code; values reach scripts through env. A comment line of the script counts too,
// since GitHub substitutes there as well. Expressions elsewhere in a step (env, with, if) pass.
func TestWorkflowNoExpressionInRun(t *testing.T) {
	job := policyHeader + "on: [push]\njobs:\n  a:\n    runs-on: ubuntu-24.04\n    steps:\n"
	for name, step := range map[string]string{
		"inline":   "      - run: echo \"${{ github.ref_name }}\"\n",
		"block":    "      - name: s\n        run: |\n          set -e\n          echo \"releasing ${{ inputs.tag }}\"\n",
		"folded":   "      - run: >-\n          go run ./tools/dev ci-result\n          -sha ${{ github.sha }}\n",
		"comment":  "      - run: |\n          # ${{ github.event.head_commit.message }}\n          echo hi\n",
		"2nd step": policyCheckout + "      - name: x\n        env:\n          A: 1\n        run: |\n          echo ${{github.ref}}\n",
	} {
		t.Run(name, func(t *testing.T) {
			expectProblem(t, job+step, "${{ }} expression in a run script")
		})
	}
	ok := job + "      - name: s\n        if: ${{ github.ref_name != '' }}\n        run: |\n          echo \"$TAG\"\n        env:\n          TAG: ${{ github.ref_name }}\n" +
		"      - uses: owner/repo@3d3c42e5aac5ba805825da76410c181273ba90b1 # v1.2.3\n        with:\n          args: ${{ github.sha }}\n" +
		"      - run: echo done\n        timeout-minutes: ${{ 5 }}\n"
	if got := workflowProblems("p.yml", []byte(ok), true); len(got) != 0 {
		t.Errorf("expressions outside run scripts gave problems: %q", got)
	}
}

// releaseSteps returns release.yml's steps, each as its lines, comments removed.
func releaseSteps(t *testing.T) [][]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if probs := workflowProblems("release.yml", b, true); len(probs) != 0 {
		t.Errorf("release.yml breaks the workflow policy: %q", probs)
	}
	ls := lines(b)
	var steps [][]string
	for _, s := range workflowSteps(ls) {
		var step []string
		for _, i := range s {
			step = append(step, stripComment(ls[i]))
		}
		steps = append(steps, step)
	}
	return steps
}

// TestReleaseSigningMode: release.yml decides which signing is on in one step, id signing, that
// runs the signing-mode task with every signing secret in its env and no if; the steps after it
// read its outputs, never a secret: the osslsigncode install runs if windows is on, and GoReleaser
// gets SIGN_WINDOWS and SIGN_MACOS only when they are on.
func TestReleaseSigningMode(t *testing.T) {
	steps := releaseSteps(t)
	find := func(pred func(s string) bool) (int, string) {
		for i, st := range steps {
			if s := strings.Join(st, "\n"); pred(s) {
				return i, s
			}
		}
		return -1, ""
	}
	sig, s := find(func(s string) bool { return regexp.MustCompile(`(?m)^\s+id: signing$`).MatchString(s) })
	if sig < 0 {
		t.Fatal("release.yml has no step with id: signing")
	}
	if !strings.Contains(s, "run: go run ./tools/dev signing-mode") {
		t.Errorf("the signing step does not run the signing-mode task:\n%s", s)
	}
	if regexp.MustCompile(`(?m)^\s+(- )?if:`).MatchString(s) {
		t.Errorf("the signing step has an if:\n%s", s)
	}
	for _, secret := range append(append([]string{}, windowsSigningSecrets...), macosSigningSecrets...) {
		if !strings.Contains(s, "          "+secret+": ${{ secrets."+secret+" }}") {
			t.Errorf("the signing step's env lacks %s", secret)
		}
	}
	inst, s := find(func(s string) bool { return strings.Contains(s, "- name: Install osslsigncode") })
	if inst < 0 {
		t.Fatal("release.yml has no Install osslsigncode step")
	}
	if !strings.Contains(s, "        if: steps.signing.outputs.windows == 'on'") {
		t.Errorf("the osslsigncode step does not run on the signing step's windows output:\n%s", s)
	}
	if strings.Contains(s, "secrets.") {
		t.Errorf("the osslsigncode step receives a secret it does not use:\n%s", s)
	}
	gr, s := find(func(s string) bool { return strings.Contains(s, "run: go run ./tools/dev release\n") })
	if gr < 0 {
		t.Fatal("release.yml has no GoReleaser step")
	}
	for _, want := range []string{
		"SIGN_WINDOWS: ${{ steps.signing.outputs.windows == 'on' && '1' || '' }}",
		"SIGN_MACOS: ${{ steps.signing.outputs.macos == 'on' && '1' || '' }}",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("the GoReleaser step's env lacks %s", want)
		}
	}
	if sig > inst || sig > gr {
		t.Errorf("the signing step (%d) comes after the steps that read it (%d, %d)", sig, inst, gr)
	}
}

// A job's permissions may narrow the workflow's top-level permissions but not widen them, unless
// the widening is listed in jobPermissionWidenings with its reason: a job-level write (or any scope
// the top level does not grant) slipped past the policy before (M8 review of PR 2c, finding 6).
func TestWorkflowJobPermissionsWiden(t *testing.T) {
	job := func(perms string) string {
		return policyHeader + "on: [push]\njobs:\n  a:\n    runs-on: ubuntu-24.04\n" + perms + "    steps:\n" + policyCheckout
	}
	for name, perms := range map[string]string{
		"block": "    permissions:\n      contents: read\n      actions: write\n",
		"flow":  "    permissions: {contents: read, id-token: write}\n",
		"write": "    permissions:\n      contents: write\n",
		"new":   "    permissions:\n      packages: read\n",
	} {
		t.Run(name, func(t *testing.T) {
			expectProblem(t, job(perms), "widens")
		})
	}
	for name, perms := range map[string]string{
		"same":   "    permissions:\n      contents: read\n",
		"none":   "    permissions: {}\n",
		"narrow": "    permissions:\n      contents: none\n",
		"absent": "",
	} {
		if got := workflowProblems("p.yml", []byte(job(perms)), true); len(got) != 0 {
			t.Errorf("%s: %q", name, got)
		}
	}
	// A listed widening passes, for that file, job and scope only.
	jobPermissionWidenings["p.yml a actions"] = "a test's reason"
	defer delete(jobPermissionWidenings, "p.yml a actions")
	if got := workflowProblems("p.yml", []byte(job("    permissions:\n      contents: read\n      actions: write\n")), true); len(got) != 0 {
		t.Errorf("a listed widening gave %q", got)
	}
	expectProblem(t, job("    permissions:\n      actions: write\n      checks: write\n"), "checks")
	// A widening in the top-level permissions of a workflow with write-all is refused already.
	for k, why := range jobPermissionWidenings {
		if strings.TrimSpace(why) == "" {
			t.Errorf("jobPermissionWidenings[%q] has no reason", k)
		}
	}
}

// releasePrerequisite is the release prerequisite of the ffmpeg rebuild, as SECURITY.md section 8
// and REVIEW.md state it (designer's ruling, M8 PR 2c; the written offer replaced the source bundle
// in M8's engine swap).
const releasePrerequisite = "no `v*` tag is made before the script has run, its module has been compared, " +
	"and the written offer in NOTICE and the release notes covers the module the release embeds"

// releaseNoticeTexts is the release prerequisite on the licence notice texts NOTICE promises
// (designer's ruling on the engine-swap review, finding 3), as SECURITY.md section 8 states it.
const releaseNoticeTexts = "no `v*` tag is made before every archive and package carries the licence notice texts NOTICE " +
	"promises (BSD, MIT, Zlib and the rest), checked by a test"

// releaseHostedBundle is the release prerequisite on the hosted engine source (the owner's answer
// of 2026-12-10), as SECURITY.md section 8 and REVIEW.md state it.
const releaseHostedBundle = "no `v*` tag is made before the `engine-source-52c58d29` release holds the bundle with the " +
	"SHA-256 recorded in `tools/dev` (`check-engine-source`, in the verify job)"

// noticeTextsMet and hostedBundleMet are how SECURITY.md section 8 and REVIEW.md record that those
// two prerequisites are met (M8's licence-notices pull request; the owner's upload of 2026-12-10).
// hostedBundleMet's date and size are tools/dev's engineSourceUploaded and engineSourceBytes.
// noticeTextsMet says what each check covers: check-dist opens the archives only; the packages are
// covered by TestGoreleaserShipsEngineNotices (their configuration) and the release-snapshot run.
const noticeTextsMet = "Met: every archive and Linux package carries the licence notice texts; `check-dist` requires " +
	"them in every archive, `TestGoreleaserShipsEngineNotices` checks the packages' configuration and the " +
	"release-snapshot run builds them, and `TestEngineNotices` pins each file"

var hostedBundleMet = "Met on " + engineSourceUploaded + ": the `" + engineSourceTag + "` release holds the bundle (" +
	thousands(engineSourceBytes) + " bytes), and the digest GitHub shows for it is the SHA-256 recorded in `tools/dev`"

// hostedBundleRecorded is SECURITY.md section 8's earlier mention of the bundle's SHA-256 and size,
// built from engineSourceSHA256 and engineSourceBytes as hostedBundleMet is (M8).
var hostedBundleRecorded = "`tools/dev` records its SHA-256 (`" + engineSourceSHA256[:8] + "…" +
	engineSourceSHA256[len(engineSourceSHA256)-5:] + "`, " + thousands(engineSourceBytes) + " bytes, made by `fetch-sources.sh -b`"

// thousands writes n with a comma between each group of three digits.
func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// offerGate is how SECURITY.md section 8 states where the written offer is enforced (finding 4):
// check-dist runs after GoReleaser has published, so it can only fail the workflow; the gate before
// publication is the tag commit's CI.
const offerGate = "the gate before publication is `TestRepositoryOffer` and `TestReleaseOfferGuard`, " +
	"which run in the tag commit's CI, which the verify job's `ci-result` requires"

// SECURITY.md section 8 once said the repository contains the script that rebuilds the embedded
// ffmpeg from source, before it did (M7's review); M8 wrote it, in tools/ffmpreg. The section now
// says the script exists, what it pins and how a candidate module is compared, that the embedded
// module is now its build (M8's engine swap), and keeps the release prerequisite; it no longer
// says the script is missing or has not run.
func TestSecurityFfmpegScript(t *testing.T) {
	// REVIEW.md's deferred-to-M8 row states the same rule.
	rb, err := os.ReadFile(filepath.Join("..", "..", "docs", "security", "REVIEW.md"))
	if err != nil {
		t.Fatal(err)
	}
	review := strings.Join(strings.Fields(string(rb)), " ")
	for _, want := range []string{releasePrerequisite, releaseNoticeTexts, releaseHostedBundle, noticeTextsMet, hostedBundleMet} {
		if !strings.Contains(review, want) {
			t.Errorf("REVIEW.md lacks the release prerequisite %q", want)
		}
	}
	if strings.Contains(review, "named prerequisites remain open") {
		t.Error("REVIEW.md still says the named prerequisites remain open")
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
	for _, stale := range []string{"is not yet in the repository", "not yet run", "still go-ffmpreg's own build", "refuses a release", "Not yet met"} {
		if strings.Contains(sec, stale) {
			t.Errorf("SECURITY.md section 8 still says %q", stale)
		}
	}
	for _, want := range []string{
		"`tools/ffmpreg/build.sh`", "`tools/ffmpreg/pins`", "`fetch-sources.sh`", "`TestCandidateEngine`",
		"`ffmpreg-rebuild.yml`", "The embedded module is now this script's build", releasePrerequisite,
		releaseNoticeTexts, "fails the release workflow", offerGate, releaseHostedBundle, noticeTextsMet, hostedBundleMet,
		hostedBundleRecorded,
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
