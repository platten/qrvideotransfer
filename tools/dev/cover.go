package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

const module = "github.com/platten/qrvideotransfer"

// generated matches the Go convention for generated files.
var generated = regexp.MustCompile(`(?m)^// Code generated .* DO NOT EDIT\.$`)

// excluded reports whether a file (module-relative, slash-separated) is outside the coverage gate:
// cmd/qrvt/main.go, tools/, spikes/ and generated tables. Keep in step with .testcoverage.yml.
func excluded(rel string) bool {
	if rel == "cmd/qrvt/main.go" || strings.HasPrefix(rel, "tools/") || strings.HasPrefix(rel, "spikes/") ||
		strings.HasSuffix(rel, "_gen.go") {
		return true
	}
	b, err := os.ReadFile(rel)
	return err == nil && generated.Match(b)
}

// coverArgs returns the `go test` arguments of the coverage step. The per-package limit is set to
// 15 minutes: go test's 10-minute default was never a chosen limit, and internal/vision reached
// it on the then slowest runner (macos-26-intel) beside the end-to-end packages (DESIGN.md section 19);
// the CI steps' own limits and the job's 70 minutes are the real guard.
func coverArgs(tags string) []string {
	return goTest(tags, "-timeout=15m", "-coverprofile=PROFILE", "./...")
}

// cover runs the tests with coverage and enforces a minimum statement coverage per package.
func cover(args []string) error {
	fs := newFlags("cover")
	minimum := fs.Float64("min", 95, "minimum statement coverage per package, percent")
	profile := fs.String("profile", "coverage.out", "coverage profile to write")
	split := fs.String("part", "", "rest: every package but internal/video, its profile kept for -part video; video: internal/video, then the gate over both (CI's two steps)")
	_ = fs.Parse(args) // ExitOnError: never returns an error
	tags, err := releaseTags()
	if err != nil {
		return err
	}
	// The runs of the test task (isolatedRuns): every other package, then the root package and
	// internal/pipeline each on its own, then internal/video on its own; their profiles are merged
	// into one, so the gate covers every package.
	list, err := packages(tags, "./...")
	if err != nil {
		return err
	}
	goArgs := coverArgs(tags)
	runs, err := coverRuns(isolatedRuns(goArgs[:len(goArgs)-1], list), *split)
	if err != nil {
		return err
	}
	var parts []string
	var errs []error
	for i, a := range runs {
		part := fmt.Sprintf("%s.%d", *profile, i)
		parts = append(parts, part)
		a = slices.Clone(a)
		a[slices.Index(a, "-coverprofile=PROFILE")] = "-coverprofile=" + part
		errs = append(errs, run([]string{"CGO_ENABLED=0"}, "go", a...))
	}
	defer func() {
		for _, p := range parts {
			_ = os.Remove(p)
		}
	}()
	if err := errors.Join(errs...); err != nil {
		return err
	}
	if gate, err := coverMerge(*profile, *split, parts); err != nil || !gate {
		if err == nil {
			fmt.Printf("coverage of every package but %s kept in %s.rest; cover -part video gates both\n", isolated, *profile)
		}
		return err
	}
	pkgs, err := parseProfile(*profile)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(pkgs))
	for p := range pkgs {
		names = append(names, p)
	}
	sort.Strings(names)
	var failed []string
	for _, p := range names {
		c := pkgs[p]
		pct := 100 * float64(c[1]) / float64(c[0])
		mark := "ok  "
		if pct < *minimum {
			mark = "FAIL"
			failed = append(failed, p)
		}
		fmt.Printf("%s %6.1f%%  %5d statements  %s\n", mark, pct, c[0], p)
	}
	if len(failed) > 0 {
		return fmt.Errorf("%d packages below %.0f%% coverage: %s", len(failed), *minimum, strings.Join(failed, ", "))
	}
	fmt.Printf("coverage gate passed: every package at least %.0f%% (packages without statements are skipped)\n", *minimum)
	return nil
}

// coverRuns returns the runs of the whole module's isolatedRuns split that cover's -part selects:
// "" all of them, "rest" every run but internal/video's, "video" internal/video's alone. CI runs
// the last as a step of its own, with its own limit (DESIGN.md section 17).
func coverRuns(runs [][]string, part string) ([][]string, error) {
	n := len(runs)
	if part != "" && (n == 0 || !slices.Contains(runs[n-1], isolated)) {
		return nil, fmt.Errorf("-part %s: the split has no run of %s", part, isolated)
	}
	switch part {
	case "":
		return runs, nil
	case "rest":
		return runs[:n-1], nil
	case "video":
		return runs[n-1:], nil
	}
	return nil, fmt.Errorf("-part %q: want rest or video", part)
}

// coverMerge merges the profiles of the runs just made, parts, and reports whether the gate is
// due. Without a part, they become profile. -part rest keeps them as profile.rest and leaves the
// gate to -part video, which merges that file with its own run's into profile.
func coverMerge(profile, part string, parts []string) (bool, error) {
	rest := profile + ".rest"
	switch part {
	case "rest":
		return false, mergeProfiles(rest, parts...)
	case "video":
		if _, err := os.Stat(rest); err != nil {
			return false, fmt.Errorf("no profile of the other packages (%w); run cover -part rest first", err)
		}
		if err := mergeProfiles(profile, append([]string{rest}, parts...)...); err != nil {
			return false, err
		}
		return true, os.Remove(rest)
	}
	return true, mergeProfiles(profile, parts...)
}

// parseProfile returns, per package directory (per file at the module's root), the total and
// covered statements of a coverage profile, merging duplicate blocks and skipping excluded files.
func parseProfile(name string) (map[string][2]int, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	type block struct{ stmts, count int }
	blocks := map[string]block{}
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := s.Text()
		if strings.HasPrefix(line, "mode:") || line == "" {
			continue
		}
		// file:start.col,end.col statements count
		f := strings.Fields(line)
		if len(f) != 3 {
			return nil, fmt.Errorf("bad profile line %q", line)
		}
		stmts, err1 := strconv.Atoi(f[1])
		count, err2 := strconv.Atoi(f[2])
		if err1 != nil || err2 != nil {
			return nil, fmt.Errorf("bad profile line %q", line)
		}
		b := blocks[f[0]]
		blocks[f[0]] = block{stmts, max(b.count, count)}
	}
	if err := s.Err(); err != nil {
		return nil, err
	}
	pkgs := map[string][2]int{}
	skip := map[string]bool{}
	for key, b := range blocks {
		file := key[:strings.LastIndex(key, ":")]
		rel := strings.TrimPrefix(strings.TrimPrefix(file, module), "/")
		ex, ok := skip[rel]
		if !ok {
			ex = excluded(rel)
			skip[rel] = ex
		}
		if ex {
			continue
		}
		// As CI's go-test-coverage groups them: up to the last slash of the module-relative path,
		// so each file at the module's root is gated on its own.
		p := path.Dir(file)
		if !strings.Contains(rel, "/") {
			p = file
		}
		c := pkgs[p]
		c[0] += b.stmts
		if b.count > 0 {
			c[1] += b.stmts
		}
		pkgs[p] = c
	}
	return pkgs, nil
}
