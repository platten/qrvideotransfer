package main

// Tests of the release workflows' shape (M8, SECURITY.md section 8, DESIGN.md section 17): the
// release-please token (R6 F11), how the release tools are installed (R6 F12), the identity that
// signs releases (R6 F13) and the verify job that runs before anything is published (RA).

import (
	"encoding/json"
	"os"
	"path"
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

// onBlock returns a workflow's top-level on block: the on line and every line up to the next
// top-level key, blank lines left out.
func onBlock(ls []string) string {
	var out []string
	in := false
	for _, l := range ls {
		switch {
		case l == "on:":
			in = true
			out = append(out, l)
		case in && strings.TrimSpace(l) != "" && indentOf(l) == 0:
			return strings.Join(out, "\n")
		case in && strings.TrimSpace(l) != "":
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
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

// releaseTagRef is the ref every checkout of release.yml names: the pushed tag, in full, so that a
// branch of the same name is never checked out.
const releaseTagRef = "ref: refs/tags/${{ github.ref_name }}"

// defaultToken matches the workflow's default token in any spelling an expression accepts:
// github.token or secrets.GITHUB_TOKEN, in any case, with or without spaces, by dot or by index.
var defaultToken = regexp.MustCompile(`(?i)\bgithub\s*(\.\s*token\b|\[\s*['"]token['"]\s*\])|\bsecrets\s*(\.\s*github_token\b|\[\s*['"]github_token['"]\s*\])`)

// R6 F11 (designer's rulings on 2b, L1): release-please's token is exactly
// ${{ secrets.RELEASE_PLEASE_TOKEN }}, never the default token in any spelling. A tag the default
// token creates starts no workflow, so a release made with it would get no files.
func TestReleasePleaseToken(t *testing.T) {
	for _, s := range []string{
		"${{ secrets.RELEASE_PLEASE_TOKEN || github.token }}", "${{ github.token }}", "${{github.token}}",
		"${{ GitHub.Token }}", "${{ github . token }}", "${{ secrets.GITHUB_TOKEN }}", "${{ Secrets.github_token }}",
		"${{ secrets['GITHUB_TOKEN'] }}", "${{ github['token'] }}",
	} {
		if !defaultToken.MatchString(s) {
			t.Errorf("the default-token pattern misses %q", s)
		}
	}
	if defaultToken.MatchString("${{ secrets.RELEASE_PLEASE_TOKEN }}") || defaultToken.MatchString("${{ github.token_x }}") {
		t.Error("the default-token pattern matches what is not the default token")
	}
	ls := workflowLines(t, "release-please.yml")
	tokens := 0
	for i, l := range ls {
		if m := regexp.MustCompile(`^\s*token\s*:\s*(.*)$`).FindStringSubmatch(l); m != nil {
			tokens++
			if defaultToken.MatchString(m[1]) {
				t.Errorf("release-please.yml line %d uses the default token: %s", i+1, strings.TrimSpace(l))
			}
			if strings.TrimSpace(m[1]) != "${{ secrets.RELEASE_PLEASE_TOKEN }}" {
				t.Errorf("release-please.yml line %d: token %q, want exactly ${{ secrets.RELEASE_PLEASE_TOKEN }}", i+1, strings.TrimSpace(m[1]))
			}
		}
	}
	if tokens != 1 {
		t.Errorf("release-please.yml has %d token inputs, want one", tokens)
	}
}

// R6 F11 (designer's ruling on 2b, I1): release-please's job fails first, with a clear ::error::,
// when RELEASE_PLEASE_TOKEN is absent. The check reads the token through its own env, in a run
// script, with no if (which could not read that env).
func TestReleasePleaseRequiresToken(t *testing.T) {
	ls := workflowLines(t, "release-please.yml")
	rp := jobOf(ls, "release-please")
	if !strings.Contains(strings.Join(rp, "\n"), "vars.RELEASE_PLEASE_ENABLED == 'true'") {
		t.Error("the release-please job lost the RELEASE_PLEASE_ENABLED gate")
	}
	steps := stepsOf(rp)
	if len(steps) < 2 {
		t.Fatalf("the release-please job has %d steps, want the token check first", len(steps))
	}
	check := strings.Join(steps[0], "\n")
	for _, want := range []string{
		"          RELEASE_PLEASE_TOKEN: ${{ secrets.RELEASE_PLEASE_TOKEN }}",
		`if [ -z "${RELEASE_PLEASE_TOKEN}" ]; then`,
		"echo \"::error::RELEASE_PLEASE_TOKEN is not set; release-please would create a release that starts no workflow\"",
		"exit 1",
		"timeout-minutes:",
	} {
		if !strings.Contains(check, want) {
			t.Errorf("the first step lacks %q:\n%s", want, check)
		}
	}
	if regexp.MustCompile(`(?m)^\s+(- )?if:`).MatchString(check) {
		t.Errorf("the token check has an if:\n%s", check)
	}
	if i, _ := stepWith(steps, "uses: googleapis/release-please-action@"); i != 1 {
		t.Errorf("release-please's action is step %d, want the one right after the token check", i)
	}
}

// R6 F11 (designer's ruling on 2b, I1): one path starts a release, a v* tag push. release-please
// does not call release.yml (its tag, made with RELEASE_PLEASE_TOKEN, starts release.yml by the
// push), and release.yml has no workflow_call, inputs or declared secrets.
func TestReleaseOnePath(t *testing.T) {
	rp := strings.Join(workflowLines(t, "release-please.yml"), "\n")
	for _, bad := range []string{"uses: ./.github/workflows/release.yml", "\n  release:\n", "outputs:", "secrets: inherit"} {
		if strings.Contains(rp, bad) {
			t.Errorf("release-please.yml still holds %q", bad)
		}
	}
	rel := strings.Join(workflowLines(t, "release.yml"), "\n")
	for _, bad := range []string{"workflow_call", "inputs.", "inputs:", "required: false"} {
		if strings.Contains(rel, bad) {
			t.Errorf("release.yml still holds %q", bad)
		}
	}
}

// L5 (designer's ruling on 2b): each workflow's triggers are pinned exactly. release.yml runs on a
// pushed v* tag and on nothing else, never on a pull request; release-please.yml on pushes to main.
func TestReleaseTriggers(t *testing.T) {
	for name, want := range map[string]string{
		"release.yml":        "on:\n  push:\n    tags: [\"v*\"]",
		"release-please.yml": "on:\n  push:\n    branches: [main]",
	} {
		if got := onBlock(workflowLines(t, name)); got != want {
			t.Errorf("%s's on block is\n%s\nwant\n%s", name, got, want)
		}
	}
}

// L3 (designer's ruling on 2b): release-please tags v<version>, with no component prefix, which is
// what release.yml's v* trigger and check-tag accept: include-v-in-tag true and
// include-component-in-tag false, for the one root package.
func TestReleasePleaseTagFormat(t *testing.T) {
	var cfg struct {
		IncludeV         *bool                      `json:"include-v-in-tag"`
		IncludeComponent *bool                      `json:"include-component-in-tag"`
		Packages         map[string]json.RawMessage `json:"packages"`
	}
	b, err := os.ReadFile(filepath.Join("..", "..", ".github", "release-please-config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.IncludeV == nil || !*cfg.IncludeV {
		t.Error("release-please-config.json does not set include-v-in-tag: true")
	}
	if cfg.IncludeComponent == nil || *cfg.IncludeComponent {
		t.Error("release-please-config.json does not set include-component-in-tag: false; its tags would be qrvt-v<version>")
	}
	for name, raw := range cfg.Packages {
		if name != "." {
			t.Errorf("release-please-config.json has package %q; only the root package is released", name)
		}
		if strings.Contains(string(raw), "include-component-in-tag") || strings.Contains(string(raw), "include-v-in-tag") {
			t.Errorf("package %q overrides the tag format: %s", name, raw)
		}
	}
	var manifest map[string]string
	b, err = os.ReadFile(filepath.Join("..", "..", ".github", ".release-please-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest) != 1 || manifest["."] == "" {
		t.Errorf("the manifest is %v, want the root package alone", manifest)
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
// ubuntu-24.04 with contents and checks read and no secret. It checks out the tag, refuses a tag
// that is not v<version> (check-tag, L3), requires the tag's commit's `ci result` check run to have
// succeeded (ci-result), refuses while a pin is a placeholder (check-pins) and runs the tests with
// the release tags as a smoke run, each step with a limit. The goreleaser job needs it, and checks
// the real dist after the release.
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
	tag, tagText := stepWith(steps, `run: go run ./tools/dev check-tag "$TAG"`)
	ci, ciText := stepWith(steps, "go run ./tools/dev ci-result ")
	pins, pinsText := stepWith(steps, "        run: go run ./tools/dev check-pins")
	tst, tstText := stepWith(steps, "        run: go run ./tools/dev test")
	if tag < 0 || ci < 0 || pins < 0 || tst < 0 {
		t.Fatalf("the verify job's steps: check-tag %d, ci-result %d, check-pins %d, test %d; want all four", tag, ci, pins, tst)
	}
	for name, text := range map[string]string{"check-tag": tagText, "ci-result": ciText} {
		if !strings.Contains(text, "TAG: ${{ github.ref_name }}") {
			t.Errorf("the %s step does not read the pushed tag through env:\n%s", name, text)
		}
	}
	if !strings.Contains(ciText, "GITHUB_TOKEN: ${{ github.token }}") || !strings.Contains(ciText, `-sha "$commit"`) ||
		!strings.Contains(ciText, `commit=$(git rev-parse "refs/tags/${TAG}^{commit}")`) {
		t.Errorf("the ci-result step does not query the tag's commit with the job's token:\n%s", ciText)
	}
	if strings.Contains(tstText, "-untagged") || strings.Contains(tstText, "-race") || strings.Contains(tstText, "-long") {
		t.Errorf("the smoke test step is not the release-tagged run:\n%s", tstText)
	}
	limit := regexp.MustCompile(`(?m)^        timeout-minutes: (\d+)$`)
	for name, text := range map[string]string{"check-tag": tagText, "ci-result": ciText, "check-pins": pinsText, "test": tstText} {
		if !limit.MatchString(text) {
			t.Errorf("the %s step has no timeout-minutes", name)
		}
	}
	if m := limit.FindStringSubmatch(tstText); m == nil || m[1] != "20" {
		t.Errorf("the smoke test step's limit is %v, want 20 minutes", m)
	}
	if tag > ci || ci > tst || pins > tst {
		t.Errorf("step order: check-tag %d, ci-result %d, check-pins %d, test %d; want the tag checked first and the tests last", tag, ci, pins, tst)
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

// The hosted engine source (owner's answer, 2026-12-10): the verify job checks, with its own token
// and no other permission, that the engine-source release holds the bundle with the recorded
// SHA-256, before the tests; CI on pull requests and main never calls the check, which needs the
// asset to exist.
func TestReleaseVerifiesEngineSource(t *testing.T) {
	ls := workflowLines(t, "release.yml")
	steps := stepsOf(jobOf(ls, "verify"))
	es, esText := stepWith(steps, "        run: go run ./tools/dev check-engine-source\n")
	pins, _ := stepWith(steps, "        run: go run ./tools/dev check-pins")
	tst, _ := stepWith(steps, "        run: go run ./tools/dev test")
	if es < 0 {
		t.Fatal("the verify job has no step running go run ./tools/dev check-engine-source")
	}
	if es < pins || es > tst {
		t.Errorf("check-engine-source is step %d; want it after check-pins (%d) and before the tests (%d)", es, pins, tst)
	}
	if !strings.Contains(esText, "GITHUB_TOKEN: ${{ github.token }}") {
		t.Errorf("the check-engine-source step does not pass the job's token through env:\n%s", esText)
	}
	if !regexp.MustCompile(`(?m)^        timeout-minutes: \d+$`).MatchString(esText) {
		t.Error("the check-engine-source step has no timeout-minutes")
	}
	for _, l := range strings.Split(esText, "\n") {
		if strings.Contains(l, "run:") && strings.Contains(l, "${{") {
			t.Errorf("the check-engine-source step has an expression in run: %s", l)
		}
	}
	// Every other workflow (review addendum A6), and release-snapshot, never reach it.
	wfs, err := filepath.Glob(filepath.Join("..", "..", ".github", "workflows", "*.yml"))
	if err != nil || len(wfs) < 2 {
		t.Fatalf("workflows: %q, %v", wfs, err)
	}
	for _, wf := range wfs {
		name := filepath.Base(wf)
		if name == "release.yml" {
			continue
		}
		if strings.Contains(strings.Join(workflowLines(t, name), "\n"), "check-engine-source") {
			t.Errorf("%s calls check-engine-source; only release.yml's verify job may, since it needs the asset to exist", name)
		}
	}
	src, err := os.ReadFile("release.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, fn := range []string{"releaseSnapshot", "checkRelease"} {
		body := funcBody(string(src), fn)
		if body == "" {
			b, _ := os.ReadFile("verify.go")
			body = funcBody(string(b), fn)
		}
		if body == "" {
			t.Fatalf("no func %s in release.go or verify.go", fn)
		}
		for _, bad := range []string{"checkEngineSource", "check-engine-source"} {
			if strings.Contains(body, bad) {
				t.Errorf("%s calls %s; a snapshot must not need the hosted asset", fn, bad)
			}
		}
	}
}

// funcBody returns the text of a top-level func name in Go source src, from its func line to its
// closing brace at column 0, or "".
func funcBody(src, name string) string {
	i := strings.Index(src, "\nfunc "+name+"(")
	if i < 0 {
		return ""
	}
	j := strings.Index(src[i+1:], "\n}\n")
	if j < 0 {
		return ""
	}
	return src[i+1 : i+1+j+2]
}

// githubTagFilter reports whether a tag filter of an on: push: tags list matches tag, for the
// filters used here: a literal, or one with * (any run of characters but /).
func githubTagFilter(filter, tag string) bool {
	ok, err := path.Match(filter, tag)
	return err == nil && ok
}

// An engine-source-* tag, made by the owner for the hosted bundle, must not start release.yml: its
// trigger is v* exactly (TestReleaseTriggers), which matches v1.2.3 and not engine-source-<id>.
func TestReleaseTriggerSkipsEngineSource(t *testing.T) {
	const want = "on:\n  push:\n    tags: [\"v*\"]"
	if got := onBlock(workflowLines(t, "release.yml")); got != want {
		t.Fatalf("release.yml's on block is\n%s\nwant\n%s", got, want)
	}
	if !githubTagFilter("v*", "v1.2.3") {
		t.Error("v* does not match v1.2.3")
	}
	for _, tag := range []string{engineSourceTag, "engine-source-00000000"} {
		if githubTagFilter("v*", tag) {
			t.Errorf("release.yml's trigger v* matches %s", tag)
		}
	}
}

// R6 F13: SECURITY.md section 8 names the identity that signs releases, as the workflows make it.
// A keyless cosign certificate's identity is the workflow file that signs at the ref it ran from:
// with a tag push the one path (TestReleaseTriggers), that is release.yml at refs/tags/v<version>.
// The section gives it, marked expected until a certificate confirms it, the verify-blob command
// whose identity regexp admits exactly that form, the issuer, the provenance check, and marks
// where the owner will name the Apple and Authenticode identities.
func TestSecurityNamesReleaseSigner(t *testing.T) {
	const repo, workflow = "platten/qrvideotransfer", ".github/workflows/release.yml"
	if got := onBlock(workflowLines(t, "release.yml")); got != "on:\n  push:\n    tags: [\"v*\"]" {
		t.Fatalf("release.yml's triggers are\n%s\nnot the tag push alone; the identity below assumes it", got)
	}
	identity := "https://github.com/" + repo + "/" + workflow + "@refs/tags/v"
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
	for _, want := range []string{
		identity,
		"cosign verify-blob",
		"--certificate-oidc-issuer https://token.actions.githubusercontent.com",
		"--bundle checksums.txt.sigstore.json",
		"gh attestation verify <file> --repo " + repo,
		"to be named by the owner",
		"expected; to be confirmed against the certificate of the first release or dry run",
	} {
		if !strings.Contains(sec, want) {
			t.Errorf("SECURITY.md section 8 lacks %q", want)
		}
	}
	if strings.Contains(sec, workflow+"@refs/heads/") {
		t.Error("SECURITY.md section 8 still names release.yml at a branch, which no longer signs")
	}
	m := regexp.MustCompile(`--certificate-identity-regexp '([^']+)'`).FindStringSubmatch(sec)
	if m == nil {
		t.Fatal("SECURITY.md section 8 gives no --certificate-identity-regexp '...'")
	}
	re, err := regexp.Compile(m[1])
	if err != nil {
		t.Fatalf("the identity regexp %q: %v", m[1], err)
	}
	for _, id := range []string{identity + "1.0.0", identity + "1.2.3-rc.1", identity + "0.10.2"} {
		if !re.MatchString(id) {
			t.Errorf("the identity regexp %q refuses %s", m[1], id)
		}
	}
	for _, id := range []string{
		"https://github.com/" + repo + "/" + workflow + "@refs/heads/main",
		"https://github.com/" + repo + "/.github/workflows/ci.yml@refs/tags/v1.0.0",
		"https://github.com/" + repo + "/" + workflow + "@refs/heads/feature",
		"https://github.com/" + repo + "/" + workflow + "@refs/pull/1/merge",
		"https://github.com/someone/qrvideotransfer/" + workflow + "@refs/tags/v1.0.0",
		"https://github.com/" + repo + "/" + workflow + "@refs/tags/qrvt-v1.0.0",
		"https://github.com/" + repo + "/" + workflow + "@refs/tags/v1.0.0/x",
		"https://github.com/" + repo + "/" + workflow + "@refs/tags/vx",
		"x" + identity + "1.0.0",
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

// R6 F11: every job of release.yml checks out the pushed tag by its full ref, so that a branch of
// the same name is never checked out; the check that the tag is on main reads the tag's commit,
// not GITHUB_SHA; and there is one concurrency group per tag, never cancelled.
func TestReleaseChecksOutTheTag(t *testing.T) {
	ls := workflowLines(t, "release.yml")
	s := strings.Join(ls, "\n")
	if !strings.Contains(s, "concurrency:\n  group: release-${{ github.ref_name }}\n  cancel-in-progress: false\n") {
		t.Error("release.yml's concurrency is not one group per tag, never cancelled")
	}
	jobs := 0
	for _, l := range ls {
		if m := regexp.MustCompile(`^  ([A-Za-z0-9_-]+):$`).FindStringSubmatch(l); m != nil {
			job := jobOf(ls, m[1])
			if !slices.Contains(job, "    runs-on: ubuntu-24.04") {
				continue // not a job: a key of on, permissions or concurrency
			}
			jobs++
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
	if jobs != 2 {
		t.Errorf("release.yml has %d jobs, want verify and goreleaser", jobs)
	}
	_, onMain := stepWith(stepsOf(jobOf(ls, "goreleaser")), "Check that the tagged commit is on main")
	if onMain == "" {
		t.Fatal("release.yml has no on-main check")
	}
	if strings.Contains(onMain, "GITHUB_SHA") || strings.Contains(onMain, "github.sha") {
		t.Errorf("the on-main check reads GITHUB_SHA:\n%s", onMain)
	}
	if !strings.Contains(onMain, `git rev-parse "refs/tags/${TAG}^{commit}"`) || !strings.Contains(onMain, "TAG: ${{ github.ref_name }}") {
		t.Errorf("the on-main check does not read the tag's commit:\n%s", onMain)
	}
}
