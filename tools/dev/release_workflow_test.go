package main

// Tests of the release workflows' shape (M8, SECURITY.md section 8, DESIGN.md section 17): the
// release-please token (R6 F11), how the release tools are installed (R6 F12), the identity that
// signs releases (R6 F13) and the verify job that runs before anything is published (RA).

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// workflowLines returns a workflow's lines, comments removed, after checking that it passes the
// workflow policy.
func workflowLines(t *testing.T, name string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", name))
	if err != nil {
		t.Fatal(err)
	}
	if probs := workflowProblems(name, b, true); len(probs) != 0 {
		t.Errorf("%s breaks the workflow policy: %q", name, probs)
	}
	var out []string
	for _, l := range lines(b) {
		out = append(out, stripComment(l))
	}
	return out
}

// jobOf returns the lines of one job of a workflow's jobs block (the job key at column 2 and every
// line up to the next job), or nil.
func jobOf(ls []string, job string) []string {
	var out []string
	in := false
	for _, l := range ls {
		switch {
		case l == "  "+job+":":
			in = true
			out = append(out, l)
		case in && strings.TrimSpace(l) != "" && indentOf(l) <= 2:
			return out
		case in:
			out = append(out, l)
		}
	}
	return out
}

// stepsOf splits a job's lines into its steps, each as its lines.
func stepsOf(job []string) [][]string {
	var steps [][]string
	for _, s := range workflowSteps(job) {
		var step []string
		for _, i := range s {
			step = append(step, job[i])
		}
		steps = append(steps, step)
	}
	return steps
}

// stepWith returns the index and text of the first step whose text contains want, or -1.
func stepWith(steps [][]string, want string) (int, string) {
	for i, st := range steps {
		if s := strings.Join(st, "\n"); strings.Contains(s, want) {
			return i, s
		}
	}
	return -1, ""
}

// releaseTagRef is the ref every checkout of release.yml names: the tag release-please passes when
// it calls the workflow, or the pushed tag.
const releaseTagRef = "ref: refs/tags/${{ inputs.tag || github.ref_name }}"

// R6 F11: release-please's action never falls back to the default token. A tag that token
// creates starts no workflow, so the fallback made a release with no files; release-please now
// calls release.yml itself.
func TestReleasePleaseNoTokenFallback(t *testing.T) {
	ls := workflowLines(t, "release-please.yml")
	tokens := 0
	for i, l := range ls {
		if m := regexp.MustCompile(`^\s*token\s*:\s*(.*)$`).FindStringSubmatch(l); m != nil {
			tokens++
			if regexp.MustCompile(`\|\|\s*github\.token`).MatchString(m[1]) || strings.Contains(m[1], "secrets.GITHUB_TOKEN") {
				t.Errorf("release-please.yml line %d falls back to the default token: %s", i+1, strings.TrimSpace(l))
			}
		}
	}
	if tokens == 0 {
		t.Error("release-please.yml gives release-please no token input")
	}
	// The policy test is on the text, so a refusal of the form itself is checked too.
	if !regexp.MustCompile(`\|\|\s*github\.token`).MatchString("${{ secrets.X || github.token }}") {
		t.Fatal("the fallback pattern does not match its own example")
	}
}

// R6 F11: release-please calls release.yml as a reusable workflow, only when it reports a release
// created, with the tag it created, the permissions release.yml's jobs need and the repository's
// secrets; the owner's RELEASE_PLEASE_ENABLED gate stays on the release-please job.
func TestReleasePleaseCallsRelease(t *testing.T) {
	ls := workflowLines(t, "release-please.yml")
	rp := strings.Join(jobOf(ls, "release-please"), "\n")
	if rp == "" {
		t.Fatal("release-please.yml has no release-please job")
	}
	for _, want := range []string{
		"vars.RELEASE_PLEASE_ENABLED == 'true'",
		"      release_created: ${{ steps.release.outputs.release_created }}",
		"      tag_name: ${{ steps.release.outputs.tag_name }}",
		"        id: release",
	} {
		if !strings.Contains(rp, want) {
			t.Errorf("the release-please job lacks %q", want)
		}
	}
	call := strings.Join(jobOf(ls, "release"), "\n")
	if call == "" {
		t.Fatal("release-please.yml has no release job calling release.yml")
	}
	for _, want := range []string{
		"    needs: release-please",
		"    if: needs.release-please.outputs.release_created == 'true'",
		"    uses: ./.github/workflows/release.yml",
		"      tag: ${{ needs.release-please.outputs.tag_name }}",
		"      contents: write",
		"      id-token: write",
		"      attestations: write",
		"      checks: read",
	} {
		if !strings.Contains(call, want) {
			t.Errorf("the release job lacks %q:\n%s", want, call)
		}
	}
	// Only that job calls it, and nothing else in the file does.
	if n := strings.Count(strings.Join(ls, "\n"), "uses: ./.github/workflows/release.yml"); n != 1 {
		t.Errorf("release-please.yml calls release.yml %d times, want once", n)
	}
	if !slices.Contains(ls, "    branches: [main]") {
		t.Error("release-please.yml does not run on pushes to main only")
	}
}

// R6 F11 (designer's ruling on 2b): release-please's call passes release.yml exactly the secrets
// release.yml reads, each by name, never `secrets: inherit`, which would hand it every repository
// secret, RELEASE_PLEASE_TOKEN among them; release.yml's workflow_call declares each, not required,
// since every one is optional (signing and publishing are skipped without them).
func TestReleaseCallSecretsNamed(t *testing.T) {
	rel := workflowLines(t, "release.yml")
	used := map[string]bool{}
	for _, l := range rel {
		for _, m := range regexp.MustCompile(`secrets\.([A-Za-z_][A-Za-z0-9_]*)`).FindAllStringSubmatch(l, -1) {
			if m[1] != "GITHUB_TOKEN" { // always given to a called workflow
				used[m[1]] = true
			}
		}
	}
	if len(used) == 0 {
		t.Fatal("release.yml reads no secret")
	}
	// release.yml's declarations: on.workflow_call.secrets.<NAME>.required: false.
	declared := map[string]bool{}
	in := false
	for i, l := range rel {
		switch {
		case l == "    secrets:" && i > 0 && strings.Contains(strings.Join(rel[:i], "\n"), "\n  workflow_call:"):
			in = true
		case in && indentOf(l) <= 4 && strings.TrimSpace(l) != "":
			in = false
		case in:
			if m := regexp.MustCompile(`^      ([A-Za-z_][A-Za-z0-9_]*):$`).FindStringSubmatch(l); m != nil {
				if i+1 >= len(rel) || rel[i+1] != "        required: false" {
					t.Errorf("release.yml's workflow_call declares %s without required: false on the next line", m[1])
				}
				declared[m[1]] = true
			}
		}
	}
	// release-please.yml's call: secrets.<NAME> passed under the same name.
	call := jobOf(workflowLines(t, "release-please.yml"), "release")
	passed := map[string]bool{}
	in = false
	for _, l := range call {
		switch {
		case strings.HasPrefix(l, "    secrets:"):
			if strings.TrimSpace(strings.TrimPrefix(l, "    secrets:")) != "" {
				t.Errorf("release-please.yml's call passes secrets as %q; name each one", strings.TrimSpace(l))
			}
			in = true
		case in && indentOf(l) <= 4:
			in = false
		case in:
			m := regexp.MustCompile(`^      ([A-Za-z_][A-Za-z0-9_]*): \$\{\{ secrets\.([A-Za-z_][A-Za-z0-9_]*) \}\}$`).FindStringSubmatch(l)
			if m == nil || m[1] != m[2] {
				t.Errorf("release-please.yml's call passes %q, not NAME: ${{ secrets.NAME }}", strings.TrimSpace(l))
				continue
			}
			passed[m[1]] = true
		}
	}
	if strings.Contains(strings.Join(call, "\n"), "inherit") {
		t.Error("release-please.yml's call inherits the secrets")
	}
	keys := func(m map[string]bool) []string {
		var k []string
		for n := range m {
			k = append(k, n)
		}
		slices.Sort(k)
		return k
	}
	if !slices.Equal(keys(passed), keys(used)) {
		t.Errorf("release-please.yml passes %q; release.yml reads %q", keys(passed), keys(used))
	}
	if !slices.Equal(keys(declared), keys(used)) {
		t.Errorf("release.yml's workflow_call declares %q; it reads %q", keys(declared), keys(used))
	}
}

// R6 F12: release.yml installs GoReleaser, syft and cosign with install-tools, each checked against
// its pinned SHA-256, never with goreleaser-action or cosign-installer, whose downloads nothing
// here checks; and runs GoReleaser through the release task, which uses only those copies.
func TestReleaseInstallsPinnedTools(t *testing.T) {
	ls := workflowLines(t, "release.yml")
	s := strings.Join(ls, "\n")
	for _, action := range []string{"goreleaser/goreleaser-action", "sigstore/cosign-installer"} {
		if strings.Contains(s, action) {
			t.Errorf("release.yml uses %s", action)
		}
	}
	steps := stepsOf(jobOf(ls, "goreleaser"))
	inst, text := stepWith(steps, "go run ./tools/dev install-tools -only ")
	if inst < 0 {
		t.Fatal("the goreleaser job runs no install-tools -only")
	}
	m := regexp.MustCompile(`install-tools -only (\S+)`).FindStringSubmatch(text)
	names := strings.Split(m[1], ",")
	slices.Sort(names)
	if !slices.Equal(names, []string{"cosign", "goreleaser", "syft"}) {
		t.Errorf("install-tools -only names %q, want goreleaser, syft and cosign", names)
	}
	rel, text := stepWith(steps, "        run: go run ./tools/dev release\n")
	if rel < 0 {
		t.Fatal("the goreleaser job has no step that runs go run ./tools/dev release")
	}
	if inst > rel {
		t.Errorf("the tools are installed (step %d) after the release runs (step %d)", inst, rel)
	}
	if !strings.Contains(text, "timeout-minutes: 45") {
		t.Errorf("the release step lost its 45-minute limit:\n%s", text)
	}
}

// RA ("release.yml runs no tests"): a verify job runs before anything is built or published, on
// ubuntu-24.04 with contents and checks read and no secret. It checks out the tag, requires the
// tag's commit's `ci result` check run to have succeeded (ci-result), refuses while a pin is a
// placeholder (check-pins) and runs the tests with the release tags as a smoke run, each step
// with a limit. The goreleaser job needs it, and checks the real dist after the release.
func TestReleaseVerifyJob(t *testing.T) {
	ls := workflowLines(t, "release.yml")
	verify := jobOf(ls, "verify")
	if verify == nil {
		t.Fatal("release.yml has no verify job")
	}
	v := strings.Join(verify, "\n")
	for _, want := range []string{
		"    if: github.repository == 'platten/qrvideotransfer'",
		"    runs-on: ubuntu-24.04",
		"    permissions:\n      contents: read\n      checks: read\n",
	} {
		if !strings.Contains(v, want) {
			t.Errorf("the verify job lacks %q", want)
		}
	}
	for _, bad := range []string{"secrets.", "environment:", "write"} {
		if strings.Contains(v, bad) {
			t.Errorf("the verify job holds %q:\n%s", bad, v)
		}
	}
	steps := stepsOf(verify)
	ci, ciText := stepWith(steps, "go run ./tools/dev ci-result ")
	pins, pinsText := stepWith(steps, "        run: go run ./tools/dev check-pins")
	tst, tstText := stepWith(steps, "        run: go run ./tools/dev test")
	if ci < 0 || pins < 0 || tst < 0 {
		t.Fatalf("the verify job's steps: ci-result %d, check-pins %d, test %d; want all three", ci, pins, tst)
	}
	if !strings.Contains(ciText, "GITHUB_TOKEN: ${{ github.token }}") || !strings.Contains(ciText, `-sha "$commit"`) ||
		!strings.Contains(ciText, `commit=$(git rev-parse "refs/tags/${TAG}^{commit}")`) {
		t.Errorf("the ci-result step does not query the tag's commit with the job's token:\n%s", ciText)
	}
	if strings.Contains(tstText, "-untagged") || strings.Contains(tstText, "-race") || strings.Contains(tstText, "-long") {
		t.Errorf("the smoke test step is not the release-tagged run:\n%s", tstText)
	}
	limit := regexp.MustCompile(`(?m)^        timeout-minutes: (\d+)$`)
	for name, text := range map[string]string{"ci-result": ciText, "check-pins": pinsText, "test": tstText} {
		if !limit.MatchString(text) {
			t.Errorf("the %s step has no timeout-minutes", name)
		}
	}
	if m := limit.FindStringSubmatch(tstText); m == nil || m[1] != "20" {
		t.Errorf("the smoke test step's limit is %v, want 20 minutes", m)
	}
	if ci > tst || pins > tst {
		t.Errorf("the tests run (step %d) before ci-result (%d) and check-pins (%d)", tst, ci, pins)
	}
	gr := jobOf(ls, "goreleaser")
	if !slices.Contains(gr, "    needs: verify") {
		t.Error("the goreleaser job does not need verify")
	}
	grSteps := stepsOf(gr)
	rel, _ := stepWith(grSteps, "        run: go run ./tools/dev release\n")
	dist, distText := stepWith(grSteps, "run: go run ./tools/dev check-dist dist")
	if rel < 0 || dist != rel+1 {
		t.Errorf("check-dist is step %d, want the step right after the release (%d)", dist, rel)
	}
	if dist >= 0 && !limit.MatchString(distText) {
		t.Error("the check-dist step has no timeout-minutes")
	}
}

// R6 F13: SECURITY.md section 8 names the identity that signs releases, as the workflows make it.
// A keyless cosign certificate's identity is the workflow file that signs at the ref it ran from
// (GitHub's job_workflow_ref): release.yml at the tag for a tag pushed by hand, and release.yml at
// main when release-please, which runs on pushes to main, calls it. The section gives both, the
// verify-blob command whose identity regexp admits exactly those, the issuer, the provenance
// check, and marks where the owner will name the Apple and Authenticode identities.
func TestSecurityNamesReleaseSigner(t *testing.T) {
	rel := strings.Join(workflowLines(t, "release.yml"), "\n")
	rp := workflowLines(t, "release-please.yml")
	const repo, workflow = "platten/qrvideotransfer", ".github/workflows/release.yml"
	var identities []string
	if strings.Contains(rel, "on:\n  push:\n    tags: [\"v*\"]\n") {
		identities = append(identities, "https://github.com/"+repo+"/"+workflow+"@refs/tags/v")
	}
	if strings.Contains(rel, "\n  workflow_call:\n") && slices.Contains(rp, "    branches: [main]") &&
		slices.Contains(rp, "    uses: ./"+workflow) {
		identities = append(identities, "https://github.com/"+repo+"/"+workflow+"@refs/heads/main")
	}
	if len(identities) != 2 {
		t.Fatalf("release.yml's triggers give identities %q, want the tag push and release-please's call", identities)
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
	raw := s[i:j]
	sec := strings.Join(strings.Fields(raw), " ")
	for _, want := range append(identities,
		"cosign verify-blob",
		"--certificate-oidc-issuer https://token.actions.githubusercontent.com",
		"--bundle checksums.txt.sigstore.json",
		"gh attestation verify <file> --repo "+repo,
		"to be named by the owner",
		// The called workflow's identity follows GitHub's job_workflow_ref, not yet seen on a
		// certificate of this repository (designer's ruling on 2b).
		"expected; to be confirmed against the certificate of the first release or dry run",
	) {
		if !strings.Contains(sec, want) {
			t.Errorf("SECURITY.md section 8 lacks %q", want)
		}
	}
	m := regexp.MustCompile(`--certificate-identity-regexp '([^']+)'`).FindStringSubmatch(sec)
	if m == nil {
		t.Fatal("SECURITY.md section 8 gives no --certificate-identity-regexp '...'")
	}
	re, err := regexp.Compile(m[1])
	if err != nil {
		t.Fatalf("the identity regexp %q: %v", m[1], err)
	}
	for _, id := range []string{identities[0] + "1.0.0", identities[0] + "1.2.3-rc.1", identities[1]} {
		if !re.MatchString(id) {
			t.Errorf("the identity regexp %q refuses %s", m[1], id)
		}
	}
	for _, id := range []string{
		"https://github.com/" + repo + "/.github/workflows/ci.yml@refs/heads/main",
		"https://github.com/" + repo + "/" + workflow + "@refs/heads/feature",
		"https://github.com/" + repo + "/" + workflow + "@refs/pull/1/merge",
		"https://github.com/someone/qrvideotransfer/" + workflow + "@refs/heads/main",
		"https://github.com/" + repo + "/" + workflow + "@refs/heads/main.evil",
		"x" + identities[1],
	} {
		if re.MatchString(id) {
			t.Errorf("the identity regexp %q admits %s", m[1], id)
		}
	}
	// DESIGN.md section 19 carries the confirmation as an M8 exit-checklist item.
	d, err := os.ReadFile(filepath.Join("..", "..", "docs", "DESIGN.md"))
	if err != nil {
		t.Fatal(err)
	}
	if k := strings.Index(string(d), "\n## 19. "); k < 0 ||
		!strings.Contains(strings.Join(strings.Fields(string(d)[k:]), " "), "confirm the release certificate's identity against the first release or dry run") {
		t.Error("DESIGN.md section 19 has no M8 item to confirm the release certificate's identity against the first release or dry run")
	}
	for _, who := range []string{"Apple", "Authenticode"} {
		if !regexp.MustCompile(`<!-- OWNER:[^>]*` + who + `[^>]*-->`).MatchString(raw) {
			t.Errorf("SECURITY.md section 8 has no <!-- OWNER: ... --> comment for the %s identity", who)
		}
	}
}

// R6 F11: release.yml runs on a pushed v* tag and when release-please calls it with a tag input;
// every checkout names that tag, and the check that the tag is on main reads the tag's commit,
// never GITHUB_SHA, which is main's head in a called workflow.
func TestReleaseWorkflowCall(t *testing.T) {
	ls := workflowLines(t, "release.yml")
	s := strings.Join(ls, "\n")
	for _, want := range []string{
		"on:\n  push:\n    tags: [\"v*\"]\n  workflow_call:\n    inputs:\n      tag:\n",
		"        required: true\n        type: string\n",
		"  group: release-${{ inputs.tag || github.ref_name }}\n",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("release.yml lacks %q", want)
		}
	}
	for _, l := range ls {
		if m := regexp.MustCompile(`^  ([A-Za-z0-9_-]+):$`).FindStringSubmatch(l); m != nil && slices.Contains(ls, "jobs:") {
			job := jobOf(ls, m[1])
			if !slices.Contains(job, "    runs-on: ubuntu-24.04") {
				continue // not a job: a key of on, permissions or concurrency
			}
			checkouts := 0
			for _, st := range stepsOf(job) {
				if text := strings.Join(st, "\n"); strings.Contains(text, "uses: actions/checkout@") {
					checkouts++
					if !strings.Contains(text, releaseTagRef) {
						t.Errorf("a checkout in job %s does not name the tag (%s):\n%s", m[1], releaseTagRef, text)
					}
				}
			}
			if checkouts != 1 {
				t.Errorf("job %s checks out %d times, want once, the tag", m[1], checkouts)
			}
		}
	}
	_, onMain := stepWith(stepsOf(jobOf(ls, "goreleaser")), "Check that the tagged commit is on main")
	if onMain == "" {
		t.Fatal("release.yml has no on-main check")
	}
	if strings.Contains(onMain, "GITHUB_SHA") || strings.Contains(onMain, "github.sha") {
		t.Errorf("the on-main check reads GITHUB_SHA:\n%s", onMain)
	}
	if !strings.Contains(onMain, `git rev-parse "refs/tags/${TAG}^{commit}"`) || !strings.Contains(onMain, "TAG: ${{ inputs.tag || github.ref_name }}") {
		t.Errorf("the on-main check does not read the tag's commit:\n%s", onMain)
	}
}
