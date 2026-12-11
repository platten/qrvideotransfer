package main

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "workflows", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestWorkflowProblemsFixtures(t *testing.T) {
	cases := []struct {
		file string
		want []string // substrings, one per expected problem, in order
	}{
		{"good.yml", nil},
		{"unpinned.yml", []string{
			"line 10: actions/checkout@v7 is not pinned",
			"line 11: actions/setup-go@main is not pinned",
			"line 12: actions/cache@55cc834 is not pinned",
			"line 13: actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9 has no version comment",
			"line 14: actions/attest@1e69f48acb82d1966a394da916b4c1698aa569d6 has no version comment",
			"line 15: docker://alpine:3 is not pinned by sha256 digest",
		}},
		{"no-permissions.yml", []string{"no top-level permissions"}},
		{"latest.yml", []string{
			"line 12: installs a tool at @latest; pin an exact version",
			"line 13: golang/govulncheck-action installs govulncheck at @latest; install the pinned version (tools/dev install-tools) instead",
			"line 15: go install example.com/a@master is not an exact version; pin vX.Y.Z",
			"line 16: go run example.com/b@HEAD is not an exact version; pin vX.Y.Z",
			"line 17: go get example.com/c@v1 is not an exact version; pin vX.Y.Z",
			"line 18: go install example.com/d@upgrade is not an exact version; pin vX.Y.Z",
		}},
		{"write-all.yml", []string{"top-level permissions: write-all"}},
		{"pr-target.yml", []string{"line 4: pull_request_target"}},
		{"pr-target-list.yml", []string{"line 3: pull_request_target"}},
		{"cancel-always.yml", []string{
			"line 9: cancel-in-progress must be false or ${{ github.event_name == 'pull_request' }}",
			"line 15: cancel-in-progress must be false or ${{ github.event_name == 'pull_request' }}",
		}},
		{"cancel-flow.yml", []string{
			"line 6: cancel-in-progress must be false or",
			"line 12: cancel-in-progress must be false or",
			"line 19: cancel-in-progress must be false or",
		}},
		{"cancel-group.yml", []string{
			"line 9: the concurrency group of a pull-request cancel must contain github.event.pull_request.number and github.sha",
			"line 14: the concurrency group of a pull-request cancel must contain github.event.pull_request.number and github.sha",
		}},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			got := workflowProblems(c.file, readFixture(t, c.file), true)
			if len(got) != len(c.want) {
				t.Fatalf("got %d problems, want %d:\n%s", len(got), len(c.want), strings.Join(got, "\n"))
			}
			for i, w := range c.want {
				if !strings.Contains(got[i], w) || !strings.HasPrefix(got[i], c.file+":") {
					t.Errorf("problem %d = %q, want it to start with %q and contain %q", i, got[i], c.file+":", w)
				}
			}
		})
	}
}

func TestWorkflowProblemsCancelAllowed(t *testing.T) {
	wf := `name: x
on: [push, pull_request]
permissions:
  contents: read
concurrency:
  group: ci-${{ github.event_name == 'pull_request' && github.event.pull_request.number || github.sha }}
  cancel-in-progress: ${{ github.event_name == 'pull_request' }}
jobs:
  a:
    concurrency:
      group: a
      cancel-in-progress: false # a comment
  b:
    concurrency: {group: "b-${{ github.event_name == 'pull_request' && github.event.pull_request.number || github.sha }}", cancel-in-progress: ${{ github.event_name == 'pull_request' }}}
  c:
    concurrency:
      group: c
      'cancel-in-progress': false
`
	if got := workflowProblems("x.yml", []byte(wf), true); len(got) != 0 {
		t.Fatalf("allowed cancel-in-progress forms gave problems: %v", got)
	}
}

// TestWorkflowRecordings: no workflow or action sets or passes QRVT_RECORDINGS, which turns on the
// real-device harness over the owner's recordings (DESIGN.md section 17); a comment naming it is
// allowed.
func TestWorkflowRecordings(t *testing.T) {
	wf := string(readFixture(t, "good.yml")) + "env:\n  QRVT_RECORDINGS: /data # the owner's\n" +
		"    # QRVT_RECORDINGS is never set here\n" + "      - run: QRVT_RECORDINGS=x go test ./...\n"
	got := workflowProblems("x.yml", []byte(wf), true)
	if len(got) != 2 || !strings.Contains(got[0], "QRVT_RECORDINGS") || !strings.Contains(got[1], "QRVT_RECORDINGS") {
		t.Fatalf("got %v, want two QRVT_RECORDINGS problems", got)
	}
	if got := workflowProblems("action.yml", []byte("runs:\n  env:\n    QRVT_RECORDINGS: x\n"), false); len(got) != 1 {
		t.Fatalf("action file: got %v", got)
	}
}

func TestWorkflowProblemsCRLF(t *testing.T) {
	b := strings.ReplaceAll(string(readFixture(t, "good.yml")), "\n", "\r\n")
	if got := workflowProblems("good.yml", []byte(b), true); len(got) != 0 {
		t.Fatalf("CRLF line endings gave problems: %v", got)
	}
}

func TestWorkflowProblemsActionFile(t *testing.T) {
	// A composite action needs pinned uses but no permissions block.
	action := "runs:\n  using: composite\n  steps:\n    - uses: actions/cache@v6\n"
	got := workflowProblems("action.yml", []byte(action), false)
	if len(got) != 1 || !strings.Contains(got[0], "not pinned") {
		t.Fatalf("got %v, want one pinning problem", got)
	}
}

func TestPinnedRefs(t *testing.T) {
	refs := pinnedRefs("good.yml", readFixture(t, "good.yml"))
	want := []actionRef{
		{"actions/checkout", "3d3c42e5aac5ba805825da76410c181273ba90b1", "v7.0.1", "good.yml:15"},
		{"actions/setup-go", "b7ad1dad31e06c5925ef5d2fc7ad053ef454303e", "v7.0.0", "good.yml:17"},
		{"github/codeql-action", "33d7b85da1a04171e211befe2c739303b9a4c066", "v4.39.3", "good.yml:18"},
		{"owner/repo", "3d3c42e5aac5ba805825da76410c181273ba90b1", "v1.2.3", "good.yml:23"},
	}
	if !slices.Equal(refs, want) {
		t.Fatalf("pinnedRefs =\n%v\nwant\n%v", refs, want)
	}
}

func TestVerifyRefs(t *testing.T) {
	const sha = "3d3c42e5aac5ba805825da76410c181273ba90b1"
	const other = "b7ad1dad31e06c5925ef5d2fc7ad053ef454303e"
	remote := map[string]string{
		// A lightweight tag.
		"https://github.com/a/light": sha + "\trefs/tags/v1.0.0\n",
		// An annotated tag: the peeled line names the commit.
		"https://github.com/a/annotated": other + "\trefs/tags/v2.0.0\n" + sha + "\trefs/tags/v2.0.0^{}\n",
		// The tag points elsewhere.
		"https://github.com/a/moved": other + "\trefs/tags/v3.0.0\n",
	}
	lsRemote := func(url string) (string, error) {
		if out, ok := remote[url]; ok {
			return out, nil
		}
		return "", errors.New("unreachable")
	}
	refs := []actionRef{
		{"a/light", sha, "v1.0.0", "w.yml:1"},
		{"a/annotated", sha, "v2.0.0", "w.yml:2"},
		{"a/moved", sha, "v3.0.0", "w.yml:3"},
		{"a/missing-tag", sha, "v4.0.0", "w.yml:4"},
		{"a/light", sha, "v9.9.9", "w.yml:5"},
	}
	got := verifyRefs(refs, lsRemote)
	want := []string{
		"w.yml:3: a/moved v3.0.0 is " + other + ", not " + sha,
		"w.yml:4: a/missing-tag: unreachable",
		"w.yml:5: a/light has no tag v9.9.9",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("verifyRefs =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestRepositoryWorkflows enforces the policy on the repository's own workflows and actions, so
// that every `go test ./...` run checks it (SECURITY.md section 8).
func TestRepositoryWorkflows(t *testing.T) {
	problems, n, err := checkWorkflowDir(filepath.Join("..", "..", ".github"))
	if err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("no workflows found under .github")
	}
	for _, p := range problems {
		t.Error(p)
	}
}

func TestCheckWorkflowDirFixtures(t *testing.T) {
	dir := t.TempDir()
	wf := filepath.Join(dir, "workflows")
	if err := os.MkdirAll(wf, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"good.yml", "write-all.yml"} {
		if err := os.WriteFile(filepath.Join(wf, f), readFixture(t, f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	act := filepath.Join(dir, "actions", "x")
	if err := os.MkdirAll(act, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(act, "action.yaml"), []byte("runs:\n  steps:\n    - uses: a/b@v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	problems, n, err := checkWorkflowDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 || len(problems) != 2 {
		t.Fatalf("checked %d files with problems %v; want 3 files and 2 problems", n, problems)
	}
	if _, _, err := checkWorkflowDir(filepath.Join(dir, "absent")); err == nil {
		t.Fatal("a missing directory gave no error")
	}
}

// TestCIResultNeedsEveryJob checks that the aggregate `ci result` job of ci.yml waits for every
// other job, so that no job can fail without failing the required check, and that every job the
// documents-only skip may skip is gated on the changes job.
func TestCIResultNeedsEveryJob(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	jobs, needs, gated := ciJobs(b)
	if !slices.Contains(jobs, "result") || !slices.Contains(jobs, "changes") {
		t.Fatalf("ci.yml jobs %v lack result or changes", jobs)
	}
	for _, j := range jobs {
		if j != "result" && !slices.Contains(needs["result"], j) {
			t.Errorf("job %s is not in the needs of ci result", j)
		}
		if j != "result" && j != "changes" && j != "repo-checks" && !gated[j] {
			t.Errorf("job %s is not gated on the changes job's code output", j)
		}
	}
}

// TestCIStackedAndCodeOutput checks properties of ci.yml from the review of PR #35: the changes job
// receives the base branch and the default branch, so that a stacked pull request never skips
// (M2); ci result fails unless the changes job's code output is exactly true or false (L3); and
// the pull_request trigger keeps its default types, without edited, because editing a title or body
// must not cost a full run (the base-branch rule closes the retarget hole by itself).
func TestCIStackedAndCodeOutput(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{
		"  pull_request:\n\n",
		`if [ "$CODE" != true ] && [ "$CODE" != false ]; then`,
		`-base-ref "$BASE_REF" -default-branch "$DEFAULT_BRANCH"`,
		"BASE_REF: ${{ github.event.pull_request.base.ref }}",
		"DEFAULT_BRANCH: ${{ github.event.repository.default_branch }}",
		`if [ "$CODE" != false ] && echo "$NEEDS" | jq -e '[.[].result] | any(. == "skipped")'`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("ci.yml lacks %q", want)
		}
	}
	for _, l := range lines(b) {
		if strings.Contains(stripComment(l), "edited") {
			t.Errorf("ci.yml triggers on edited: %q", l)
		}
	}
}

// longSecurityTests are the long-only security tests of SECURITY.md section 9 (their bounds need
// QRVT_LONG_TESTS=1), by package: the selection of the nightly's long-only security step (M8).
var longSecurityTests = map[string][]string{
	"internal/pipeline": {"TestInspectNoiseResources", "TestEvictionLoopCost", "TestHostileRecordingResources",
		"TestLocatedRecordingResources", "TestTamperedStreamEndToEnd", "TestInterleavedSessions"},
	"internal/calib":   {"TestAnalyzeNoiseResources"},
	"internal/payload": {"TestFoldersWorstCaseLong"},
}

// testFuncs returns the names of the Test functions declared in a package's _test.go files, of
// every build constraint.
func testFuncs(t *testing.T, pkg string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", filepath.FromSlash(pkg), "*_test.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("%s tests: %v", pkg, err)
	}
	var names []string
	fset := token.NewFileSet()
	for _, f := range files {
		file, err := parser.ParseFile(fset, f, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && strings.HasPrefix(fn.Name.Name, "Test") {
				names = append(names, fn.Name.Name)
			}
		}
	}
	return names
}

// TestNightlyLongSecurityStep: the nightly's "Long-only security tests" step runs exactly the
// long-only security tests, each declared in one of the step's packages only (one -run list serves
// all three), with QRVT_LONG_TESTS=1 and -v, on ubuntu-24.04 alone, fails on a skip, and counts
// that many passes (SECURITY.md section 9; DESIGN.md section 17).
func TestNightlyLongSecurityStep(t *testing.T) {
	var want, pkgs []string
	for pkg, tests := range longSecurityTests {
		pkgs = append(pkgs, "./"+pkg+"/")
		want = append(want, tests...)
		for other := range longSecurityTests {
			for _, name := range testFuncs(t, other) {
				if other != pkg && slices.Contains(tests, name) {
					t.Errorf("%s is declared in %s, want it in %s only", name, other, pkg)
				}
			}
		}
		for _, name := range tests {
			if !slices.Contains(testFuncs(t, pkg), name) {
				t.Errorf("%s has no %s", pkg, name)
			}
		}
	}
	slices.Sort(want)
	slices.Sort(pkgs)
	b, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "nightly.yml"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	j := strings.Index(s, "\n  long-security:\n")
	if j < 0 {
		t.Fatal("nightly.yml has no long-security job")
	}
	job := s[j+1:]
	if k := regexp.MustCompile(`\n  [a-z-]+:\n`).FindStringIndex(job[1:]); k != nil {
		job = job[:k[0]+1]
	}
	if !strings.Contains(job, "    runs-on: ubuntu-24.04\n") || strings.Contains(job, "matrix") {
		t.Error("the long-security job runs other than on ubuntu-24.04 alone")
	}
	i := strings.Index(job, "      - name: Long-only security tests\n")
	if i < 0 {
		t.Fatal("the long-security job has no Long-only security tests step")
	}
	step := job[i:]
	m := regexp.MustCompile(`go test -count=1 -v -timeout \d+m \\\n\s+-run '\^\(([A-Za-z0-9|]+)\)\$' \\\n\s+((?:\./[a-z/]+/ )+)>`).FindStringSubmatch(step)
	if m == nil {
		t.Fatalf("the step has no go test -count=1 -v ... -run '^(...)$' over its packages:\n%s", step)
	}
	got, gotPkgs := strings.Split(m[1], "|"), strings.Fields(m[2])
	slices.Sort(got)
	slices.Sort(gotPkgs)
	if !slices.Equal(got, want) || !slices.Equal(gotPkgs, pkgs) {
		t.Errorf("the step runs %v in %v, want %v in %v", got, gotPkgs, want, pkgs)
	}
	n := strconv.Itoa(len(want))
	for _, line := range []string{
		"if grep -q -- '--- SKIP' \"$out\"; then", `if [ "$passed" -ne ` + n + ` ]; then`,
		"long-only security tests passed, want " + n + `"`, "          QRVT_LONG_TESTS: \"1\"\n",
	} {
		if !strings.Contains(step, line) {
			t.Errorf("the step lacks %q", line)
		}
	}
}

// TestNightlyLongSecurityStepRuns runs the long-security step's script, read from nightly.yml,
// under bash -e as the runner does, with a fake go first on PATH that prints a canned log and
// exits with a given status: a subtest's skip, seven passes, or a failing go test must fail the
// step, and eight clean passes must pass it. The script runs under a minimal, explicit environment
// (PATH, RUNNER_TEMP and the fake's two variables), not the developer's (M8).
func TestNightlyLongSecurityStepRuns(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if runtime.GOOS == "windows" || err != nil {
		t.Skip("needs bash, and a fake go that is a shell script")
	}
	b, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "nightly.yml"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	s = s[strings.Index(s, "      - name: Long-only security tests\n"):]
	s = s[strings.Index(s, "        run: |\n")+len("        run: |\n") : strings.Index(s, "        env:\n")]
	script := strings.ReplaceAll("\n"+s, "\n          ", "\n")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go"), []byte("#!/bin/sh\ncat \"$FAKE_LOG\"\nexit \"$FAKE_STATUS\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// The script runs under a minimal, explicit environment, not the developer's: an exported status
	// would otherwise change its ${status:-0} and fail the clean case (M8).
	t.Setenv("status", "1")
	pass := strings.Repeat("--- PASS: TestX (1.00s)\n", 8)
	for _, c := range []struct {
		name, log, status string
		ok                bool
	}{
		{"subtest-skip", pass + "    --- SKIP: TestX/y (0.00s)\nok  \tx\t1s\n", "0", false},
		{"seven", strings.Repeat("--- PASS: TestX (1.00s)\n", 7) + "ok  \tx\t1s\n", "0", false},
		{"go-fails", pass + "FAIL\tx\t1s\n", "1", false},
		{"clean", pass + "ok  \tx\t1s\n", "0", true},
	} {
		log := filepath.Join(dir, c.name+".txt")
		// A line the step's grep drops, as a panic's goroutine dump or a -timeout's list of running
		// tests is: a failing step prints the whole log, so it must appear (M8).
		const dropped = "goroutine 1 [running]:"
		if err := os.WriteFile(log, []byte(dropped+"\n"+c.log), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(bash, "--noprofile", "--norc", "-e", "-o", "pipefail", "-c", script)
		cmd.Env = []string{"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"),
			"RUNNER_TEMP=" + dir, "FAKE_LOG=" + log, "FAKE_STATUS=" + c.status}
		out, err := cmd.CombinedOutput()
		if (err == nil) != c.ok {
			t.Errorf("%s: the step's exit error %v, want success %v:\n%s", c.name, err, c.ok, out)
		}
		if !c.ok && !strings.Contains(string(out), dropped) {
			t.Errorf("%s: the failing step did not print the whole log (no %q):\n%s", c.name, dropped, out)
		}
	}
}

// TestGoVersionPinnedAlike: every Go version of goVersion's minor series written in a workflow or a
// setup script (GO_VERSION, the version checks, the Windows install path, the setup scripts' own
// pins) is goVersion, so that a Go bump cannot leave one behind (M8's Go 1.27.5 bump).
func TestGoVersionPinnedAlike(t *testing.T) {
	want := strings.TrimPrefix(goVersion, "go")
	minor := want[:strings.LastIndex(want, ".")+1]
	re := regexp.MustCompile(regexp.QuoteMeta(minor) + `[0-9]+`)
	files, err := filepath.Glob(filepath.Join("..", "..", ".github", "workflows", "*.yml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no workflows: %v", err)
	}
	files = append(files, filepath.Join("..", "..", "scripts", "setup.sh"), filepath.Join("..", "..", "scripts", "setup.ps1"))
	n := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, l := range strings.Split(string(b), "\n") {
			for _, v := range re.FindAllString(l, -1) {
				n++
				if v != want {
					t.Errorf("%s:%d: Go %s, want %s (goVersion)", filepath.Base(f), i+1, v, want)
				}
			}
		}
	}
	if n == 0 {
		t.Errorf("no Go %sN in the workflows or setup scripts: the test reads the wrong text", minor)
	}
}

// TestContainerStepSubstitutions: shellcheck does not read the setup-scripts-container job's quoted
// sh -euc '...' script, so SC2312 cannot check it (M8, CI hygiene review N4). Each command
// substitution in it must be a plain assignment of its own, var=$(cmd), whose failure sh -e
// stops on, never inside test, export or another command, where its failure is masked; a backtick
// substitution is refused outright (review finding 6).
func TestContainerStepSubstitutions(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	i := strings.Index(s, "\n  setup-scripts-container:\n")
	if i < 0 {
		t.Fatal("ci.yml has no setup-scripts-container job")
	}
	s = s[i:]
	j := strings.Index(s, "sh -euc '\n")
	if j < 0 {
		t.Fatal("the setup-scripts-container job has no sh -euc '...' script")
	}
	s = s[j+len("sh -euc '\n"):]
	k := strings.Index(s, "\n          '\n")
	if k < 0 {
		t.Fatal("the setup-scripts-container job's sh -euc script has no closing quote on a line of its own, indented 10")
	}
	script := s[:k]
	assign := regexp.MustCompile(`^[a-z_]+=\$\([^$()` + "`" + `]*\)$`)
	n := 0
	for line := range strings.Lines(script) {
		line = strings.TrimSpace(line)
		if strings.Contains(line, "`") {
			t.Errorf("the container script's %q uses a backtick command substitution: use var=$(cmd) on a line of its own", line)
			continue
		}
		if !strings.Contains(line, "$(") {
			continue
		}
		n++
		if !assign.MatchString(line) {
			t.Errorf("the container script's %q masks a command substitution's failure: assign it first (var=$(cmd))", line)
		}
	}
	if n == 0 {
		t.Error("the container script has no command substitution: the test reads the wrong text")
	}
}

// costRatioTests returns the tests of internal/vision that call geomCostRatio, the hostile
// cost-ratio tests, sorted.
func costRatioTests(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", "internal", "vision", "*_test.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("internal/vision tests: %v", err)
	}
	var names []string
	fset := token.NewFileSet()
	for _, f := range files {
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil || !strings.HasPrefix(fn.Name.Name, "Test") {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if c, ok := n.(*ast.CallExpr); ok {
					if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "geomCostRatio" && !slices.Contains(names, fn.Name.Name) {
						names = append(names, fn.Name.Name)
					}
				}
				return true
			})
		}
	}
	slices.Sort(names)
	return names
}

// TestHostileCostStep: CI's "Hostile-cost ratios" step, where CI asserts the detector's cost ratios
// (DESIGN.md section 17), runs exactly the tests of internal/vision that call geomCostRatio, counts
// that many passes, and keeps its 5-minute limit; a cost-ratio test added to the package and not to
// the step fails here.
func TestHostileCostStep(t *testing.T) {
	want := costRatioTests(t)
	if len(want) < 5 {
		t.Fatalf("internal/vision's cost-ratio tests %v: want at least the five of SECURITY.md section 9.1", want)
	}
	b, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	i := strings.Index(s, "      - name: Hostile-cost ratios\n")
	if i < 0 {
		t.Fatal("ci.yml has no Hostile-cost ratios step")
	}
	step := s[i:]
	if j := strings.Index(step[1:], "      - name:"); j >= 0 {
		step = step[:j+1]
	}
	if !strings.Contains(step, "        timeout-minutes: 5\n") {
		t.Error("the Hostile-cost ratios step has no 5-minute limit")
	}
	m := regexp.MustCompile(`-run '\^\(([A-Za-z0-9|]+)\)\$'`).FindStringSubmatch(step)
	if m == nil {
		t.Fatalf("the Hostile-cost ratios step has no -run '^(...)$' list:\n%s", step)
	}
	got := strings.Split(m[1], "|")
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("the Hostile-cost ratios step runs %v, want internal/vision's cost-ratio tests %v", got, want)
	}
	n := strconv.Itoa(len(want))
	for _, line := range []string{`if [ "$passed" -ne ` + n + ` ]; then`, "hostile-cost tests passed, want " + n + `"`} {
		if !strings.Contains(step, line) {
			t.Errorf("the Hostile-cost ratios step lacks %q", line)
		}
	}
}

// TestActionlintCommand: check-workflows runs actionlint with the pinned shellcheck it found, by
// path, not one on PATH, and with shellcheck's optional SC2312 (check-extra-masked-returns) on
// through SHELLCHECK_OPTS, which shellcheck reads from the environment actionlint passes on.
func TestActionlintCommand(t *testing.T) {
	env, args := actionlintCommand("/gobin/shellcheck")
	if !slices.Equal(args, []string{"-shellcheck", "/gobin/shellcheck"}) {
		t.Errorf("actionlint args %q, want -shellcheck and the found path", args)
	}
	if !slices.Equal(env, []string{"SHELLCHECK_OPTS=--enable=check-extra-masked-returns"}) {
		t.Errorf("actionlint env %q, want SC2312 (check-extra-masked-returns) enabled", env)
	}
	// The step before check-workflows in ci.yml installs both.
	b, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "run: go run ./tools/dev install-tools -only actionlint,shellcheck,go-licenses,govulncheck\n"; !strings.Contains(string(b), want) {
		t.Errorf("ci.yml lacks %q", strings.TrimSpace(want))
	}
}

// TestRunActionlint: check-workflows' own actionlint run (runActionlint, which checkWorkflows calls
// with the real find and run) runs the found actionlint with the found shellcheck and with
// SHELLCHECK_OPTS, so that SC2312 reaches the real workflows and not only actionlintCommand's tests.
func TestRunActionlint(t *testing.T) {
	fakeFind := func(tl tool) (string, error) { return "/gobin/" + tl.name, nil }
	var gotEnv, gotCmd []string
	fakeRun := func(env []string, name string, args ...string) error {
		gotEnv, gotCmd = env, append([]string{name}, args...)
		return nil
	}
	if err := runActionlint(fakeFind, fakeRun); err != nil {
		t.Fatal(err)
	}
	if want := []string{"/gobin/actionlint", "-shellcheck", "/gobin/shellcheck"}; !slices.Equal(gotCmd, want) {
		t.Errorf("check-workflows ran %q, want %q", gotCmd, want)
	}
	if !slices.Contains(gotEnv, "SHELLCHECK_OPTS=--enable=check-extra-masked-returns") {
		t.Errorf("check-workflows ran actionlint with env %q, want SC2312 (check-extra-masked-returns) enabled", gotEnv)
	}
	missing := func(tl tool) (string, error) { return "", errors.New(tl.name + " missing") }
	if err := runActionlint(missing, fakeRun); err == nil {
		t.Error("runActionlint ran with no actionlint found")
	}
}

// TestShellcheckMaskedReturns runs the pinned actionlint as check-workflows does, with the pinned
// shellcheck, over two fixtures: it refuses a command substitution inline in a here-string
// (SC2312), and accepts the same check with the output assigned first. It needs both tools
// installed by install-tools, and is skipped without them.
func TestShellcheckMaskedReturns(t *testing.T) {
	al, err := find(toolNamed("actionlint"))
	if err != nil {
		t.Skip(err)
	}
	sc, err := find(toolNamed("shellcheck"))
	if err != nil {
		t.Skip(err)
	}
	env, args := actionlintCommand(sc)
	lint := func(fixture string) (string, error) {
		cmd := exec.Command(al, append(slices.Clone(args), filepath.Join("testdata", "shellcheck", fixture))...)
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := lint("masked.yml"); err == nil || !strings.Contains(out, "SC2312") {
		t.Errorf("actionlint accepted grep -q x <<< \"$(date)\" (err %v):\n%s", err, out)
	}
	if out, err := lint("assigned.yml"); err != nil {
		t.Errorf("actionlint refused the assigned form: %v\n%s", err, out)
	}
}

func TestCIJobsParse(t *testing.T) {
	wf := "on: push\njobs:\n  changes:\n    runs-on: x\n  check:\n    needs: changes\n    if: needs.changes.outputs.code == 'true'\n" +
		"  result:\n    needs: [changes, check]\n    if: always()\n"
	jobs, needs, gated := ciJobs([]byte(wf))
	if !slices.Equal(jobs, []string{"changes", "check", "result"}) || !slices.Equal(needs["result"], []string{"changes", "check"}) ||
		!slices.Equal(needs["check"], []string{"changes"}) || !gated["check"] || gated["result"] {
		t.Fatalf("ciJobs = %v, %v, %v", jobs, needs, gated)
	}
}
