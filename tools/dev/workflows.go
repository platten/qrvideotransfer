package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// The workflow policy of SECURITY.md section 8: every action is pinned by a full commit SHA with a
// version comment, and every job container and service image by digest; every workflow declares
// top-level permissions, and no permissions, top-level or a job's, are a blanket read-all or
// write-all; nothing runs on pull_request_target, nor on a trigger that runs with the repository's
// secrets on an event any user or fork can cause (privilegedTriggers); in-progress runs are
// cancelled only for pull requests; and no tool is installed at @latest, by a run line or by an
// action known to do so, nor by go install, run or get at any version query but an exact one, nor
// by apt without an exact version (DESIGN.md section 17); and no step's if reads an env variable
// that only the step's own env defines, which it would always see empty (M8); and no run script
// holds a ${{ }} expression, which GitHub writes into the script's text (M8); and no job's
// permissions grant a scope beyond the workflow's top-level ones, unless jobPermissionWidenings
// lists it with a reason (M8). Nothing names
// QRVT_RECORDINGS outside a comment, so CI never runs the real-device harness. YAML is checked line
// by line, with a shell line continuation or a folded run scalar joined into one command first,
// which is enough for workflows written by hand in this repository's style.

// actionRef is a `uses:` reference pinned by commit, with the version its comment claims.
type actionRef struct{ repo, sha, version, where string }

var (
	usesLine    = regexp.MustCompile(`^\s*(?:-\s+)?(?:uses|"uses"|'uses')\s*:\s*(['"]?)([^'"\s#]+)['"]?\s*(?:#\s*(.*))?$`)
	fullSHA     = regexp.MustCompile(`^[0-9a-f]{40}$`)
	versionNote = regexp.MustCompile(`^v\d+(\.\d+)*\S*$`)
	dockerPin   = regexp.MustCompile(`@sha256:[0-9a-f]{64}$`)
	prTarget    = regexp.MustCompile(`(^|[\s\[{,'"])pull_request_target($|[\s\]}:,'"])`)
	atLatest    = regexp.MustCompile(`@latest\b`)
	// goVersioned is a go install, run or get of a module at a version query; exactVersion the
	// queries allowed: vX.Y.Z, with a pre-release or pseudo-version suffix.
	goVersioned  = regexp.MustCompile(`\bgo\s+(install|run|get)\s+(?:-\S+\s+)*([^\s@]+)@(\S+)`)
	exactVersion = regexp.MustCompile(`^v\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?(\+incompatible)?$`)
	// aptCommand is an apt or apt-get install, with its arguments; shellSplit splits a command line
	// at its command separators.
	aptCommand = regexp.MustCompile(`\bapt(?:-get)?\s+(?:-\S+\s+)*install\s+(.*)$`)
	shellSplit = regexp.MustCompile(`&&|\|\||[;|]`)
	// blanketPerms is a permissions key, at any level, set to read-all or write-all.
	blanketPerms = regexp.MustCompile(`^(\s*)['"]?permissions['"]?\s*:\s*['"]?(read-all|write-all)['"]?\s*$`)
	// onKey is the top-level on key; triggerKey a trigger in its block, as a key or a list item.
	onKey      = regexp.MustCompile(`^(?:on|"on"|'on')\s*:(.*)$`)
	triggerKey = regexp.MustCompile(`^\s*(?:-\s+)?['"]?([A-Za-z_]+)['"]?\s*(?::|$)`)
	wordRE     = regexp.MustCompile(`[A-Za-z_]+`)
	// foldedRun opens a folded run scalar (run: > or >-), whose lines YAML joins with spaces.
	foldedRun = regexp.MustCompile(`^(\s*(?:-\s+)?)['"]?run['"]?\s*:\s*>[-+0-9]*\s*$`)
	// containerKey is a job's container or services key; imageKey an image inside either.
	containerKey = regexp.MustCompile(`^(\s*)['"]?(container|services)['"]?\s*:\s*(.*)$`)
	imageKey     = regexp.MustCompile(`^\s*(?:-\s+)?['"]?image['"]?\s*:\s*(.*)$`)
	flowImage    = regexp.MustCompile(`\bimage\s*:\s*([^,}\s]+)`)
	// dashItem is the start of a sequence item, for a step's key column.
	dashItem = regexp.MustCompile(`^\s*-\s+`)
	withKey  = regexp.MustCompile(`^\s*(?:-\s+)?['"]?with['"]?\s*:\s*(.*)$`)
	// exactInput is an exact tool version given as an action input.
	exactInput = regexp.MustCompile(`^v?\d+\.\d+\.\d+$`)
)

// latestInstallers are actions known to install a tool at @latest, whatever their own pin, with
// the tool: golang/govulncheck-action v1.1.0 runs `go install
// golang.org/x/vuln/cmd/govulncheck@latest` and has no input for the version.
var latestInstallers = map[string]string{"golang/govulncheck-action": "govulncheck"}

// versionedInstallers are actions that install a tool at the version an input names, and at the
// latest when it says latest, a range or nothing: the tool, and the input, which must then be an
// exact vX.Y.Z. goreleaser/goreleaser-action v7 installs the latest v2 ("~> v2") without it.
var versionedInstallers = map[string][2]string{"goreleaser/goreleaser-action": {"goreleaser", "version"}}

// privilegedTriggers run in the base repository's context, with its secrets and a token that may
// write, on an event that any GitHub user, or a fork's pull request run, can cause; a workflow on
// one that checks out or runs the fork's code hands that code the secrets (SECURITY.md section 8).
// No workflow uses them. pull_request_target is refused by its own rule. pull_request_review and
// pull_request_review_comment from a fork run as pull_request does, without secrets.
var privilegedTriggers = map[string]bool{
	"workflow_run": true, "issue_comment": true, "issues": true, "discussion": true,
	"discussion_comment": true, "fork": true, "watch": true,
}

// cancelOnPR is the only cancel-in-progress value allowed besides a bare false: a newer push to a
// pull request cancels its older run, while other runs finish. With it, the group must hold both
// the pull request number and the commit SHA, so that each run outside a pull request has a group
// of its own.
const cancelOnPR = "${{ github.event_name == 'pull_request' }}"

// The concurrency keys, in block or flow style, with the key quoted or not.
var (
	concurrencyKey = regexp.MustCompile(`(^|[\s{,])['"]?concurrency['"]?\s*:`)
	groupKey       = regexp.MustCompile(`(^|[\s{,])['"]?group['"]?\s*:`)
	cancelKey      = regexp.MustCompile(`['"]?cancel-in-progress['"]?\s*:\s*(\$\{\{.*?\}\}|'[^']*'|"[^"]*"|[^,}\s]+)`)
)

// jobPermissionWidenings are the jobs allowed to widen their workflow's top-level permissions, by
// "<workflow file> <job> <scope>", each with its reason. Every other job may only narrow them: a
// job-level grant beyond the top level is refused (M8 review of PR 2c, finding 6).
var jobPermissionWidenings = map[string]string{
	"codeql.yml analyze security-events":              "CodeQL uploads its findings as code-scanning alerts",
	"pages.yml deploy pages":                          "the deploy job publishes the site to GitHub Pages",
	"pages.yml deploy id-token":                       "the Pages deployment authenticates with an OIDC token",
	"release-please.yml release-please contents":      "release-please writes the release pull request's branch and the changelog",
	"release-please.yml release-please issues":        "release-please labels its release pull request",
	"release-please.yml release-please pull-requests": "release-please opens and updates the release pull request",
	"release.yml verify checks":                       "ci-result reads the tag's commit's ci result check run",
	"release.yml goreleaser contents":                 "GoReleaser creates the release and uploads its assets",
	"release.yml goreleaser id-token":                 "cosign signs keylessly and the provenance is attested with the job's OIDC token",
	"release.yml goreleaser attestations":             "the build provenance is written as an attestation",
}

var (
	// permissionsKey is a permissions key, its indentation and the rest of its line.
	permissionsKey = regexp.MustCompile(`^(\s*)['"]?permissions['"]?\s*:\s*(.*)$`)
	// jobKey is a job's key under jobs (two spaces in).
	jobKey = regexp.MustCompile(`^  ['"]?([A-Za-z0-9_-]+)['"]?\s*:\s*$`)
	// scopeLevel is a "scope: level" pair.
	scopeLevel = regexp.MustCompile(`^\s*['"]?([a-z-]+)['"]?\s*:\s*['"]?(none|read|write)['"]?\s*$`)
)

// permRank orders the permission levels.
var permRank = map[string]int{"none": 0, "read": 1, "write": 2}

// permissionsAt reads the permissions key on line i: a flow mapping on the line, a block mapping
// below it, or a scalar (read-all, write-all); scopes maps each scope to its level.
func permissionsAt(ls []string, i int) (scopes map[string]string, scalar string) {
	m := permissionsKey.FindStringSubmatch(stripComment(ls[i]))
	scopes = map[string]string{}
	rest := strings.TrimSpace(m[2])
	switch {
	case strings.HasPrefix(rest, "{"):
		for _, kv := range strings.Split(strings.Trim(rest, "{} "), ",") {
			if p := scopeLevel.FindStringSubmatch(kv); p != nil {
				scopes[p[1]] = p[2]
			}
		}
	case rest != "":
		scalar = unquote(rest)
	default:
		indent := len(m[1])
		for j := i + 1; j < len(ls); j++ {
			c := stripComment(ls[j])
			if strings.TrimSpace(c) == "" {
				continue
			}
			if indentOf(c) <= indent {
				break
			}
			if p := scopeLevel.FindStringSubmatch(c); p != nil {
				scopes[p[1]] = p[2]
			}
		}
	}
	return scopes, scalar
}

// jobPermissionProblems refuses a job whose permissions grant a scope at a higher level than the
// workflow's top-level permissions, unless jobPermissionWidenings lists it.
func jobPermissionProblems(name string, ls []string) []string {
	top, topScalar, hasTop := map[string]string{}, "", false
	for i, l := range ls {
		if m := permissionsKey.FindStringSubmatch(stripComment(l)); m != nil && m[1] == "" {
			top, topScalar = permissionsAt(ls, i)
			hasTop = true
		}
	}
	if !hasTop {
		return nil // "no top-level permissions" is reported already
	}
	topLevel := func(scope string) int {
		switch topScalar {
		case "read-all":
			return permRank["read"]
		case "write-all":
			return permRank["write"]
		}
		return permRank[top[scope]] // an absent scope is none
	}
	var probs []string
	inJobs, job := false, ""
	for i, l := range ls {
		c := stripComment(l)
		switch {
		case strings.HasPrefix(c, "jobs:"):
			inJobs = true
		case strings.TrimSpace(c) != "" && indentOf(c) == 0:
			inJobs = false
		case inJobs && jobKey.MatchString(c):
			job = jobKey.FindStringSubmatch(c)[1]
		case inJobs && job != "":
			m := permissionsKey.FindStringSubmatch(c)
			if m == nil || len(m[1]) != 4 {
				continue
			}
			scopes, _ := permissionsAt(ls, i)
			for scope, level := range scopes {
				if permRank[level] <= topLevel(scope) {
					continue
				}
				if _, ok := jobPermissionWidenings[filepath.Base(name)+" "+job+" "+scope]; ok {
					continue
				}
				probs = append(probs, fmt.Sprintf("%s: line %d: job %s's permissions widens %s to %s beyond the workflow's top level; narrow it, or list it in jobPermissionWidenings with a reason",
					name, i+1, job, scope, level))
			}
		}
	}
	slices.Sort(probs)
	return probs
}

// stripComment removes a trailing YAML comment; it is not quote-aware beyond requiring a space
// before the #, which is how comments are written here.
func stripComment(line string) string {
	if strings.HasPrefix(strings.TrimSpace(line), "#") {
		return ""
	}
	if i := strings.Index(line, " #"); i >= 0 {
		return line[:i]
	}
	return line
}

// lines splits a file into lines without carriage returns.
func lines(data []byte) []string {
	return strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
}

// indentOf returns the number of leading spaces of a line.
func indentOf(line string) int { return len(line) - len(strings.TrimLeft(line, " ")) }

// keyColumn returns the column of a line's first key: after the dash of a sequence item.
func keyColumn(line string) int {
	if m := dashItem.FindString(line); m != "" {
		return len(m)
	}
	return indentOf(line)
}

// unquote removes the quotes around a scalar.
func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

// commands joins the comment-stripped lines into commands: a line ending in a backslash continues
// on the next, and the lines of a folded run scalar are one command until a blank line. It returns
// each command by the index of its first line, and marks the lines joined into an earlier one.
func commands(ls []string) (cmd map[int]string, joined map[int]bool) {
	cmd, joined = map[int]string{}, map[int]bool{}
	fold := -1 // the run key's column while inside a folded run scalar
	for i := 0; i < len(ls); i++ {
		code := stripComment(ls[i])
		if m := foldedRun.FindStringSubmatch(code); m != nil {
			cmd[i], fold = code, len(m[1])
			continue
		}
		if fold >= 0 && strings.TrimSpace(code) != "" && indentOf(code) <= fold {
			fold = -1
		}
		start, text := i, code
		for i+1 < len(ls) {
			t := strings.TrimRight(text, " \t")
			next := stripComment(ls[i+1])
			if strings.HasSuffix(t, `\`) {
				text = strings.TrimSuffix(t, `\`) + " " + strings.TrimSpace(next)
			} else if fold >= 0 && strings.TrimSpace(text) != "" && strings.TrimSpace(next) != "" && indentOf(next) > fold {
				text += " " + strings.TrimSpace(next)
			} else {
				break
			}
			i++
			joined[i] = true
		}
		cmd[start] = text
	}
	return cmd, joined
}

// stepInput returns the value of a with: input of the step whose uses key is on line i, and
// whether the step gives it.
func stepInput(ls []string, i int, input string) (string, bool) {
	k := keyColumn(ls[i])
	start := i
	for start >= 0 && (!dashItem.MatchString(ls[start]) || keyColumn(ls[start]) != k) {
		if c := stripComment(ls[start]); strings.TrimSpace(c) != "" && indentOf(c) < k && start != i {
			return "", false // not in a sequence item: no step to read
		}
		start--
	}
	if start < 0 {
		return "", false
	}
	inputRE := regexp.MustCompile(`^\s*['"]?` + regexp.QuoteMeta(input) + `['"]?\s*:\s*(.*)$`)
	flowRE := regexp.MustCompile(`(?:^|[{,\s])['"]?` + regexp.QuoteMeta(input) + `['"]?\s*:\s*([^,}]+)`)
	with := -1 // the with key's line, while reading its block
	for j := start; j < len(ls); j++ {
		c := stripComment(ls[j])
		if strings.TrimSpace(c) == "" {
			continue
		}
		if j > start && indentOf(c) < k {
			break
		}
		if keyColumn(c) == k || j == start {
			with = -1
			if m := withKey.FindStringSubmatch(c); m != nil && keyColumn(c) == k {
				if rest := strings.TrimSpace(m[1]); rest != "" {
					if f := flowRE.FindStringSubmatch(rest); f != nil {
						return unquote(f[1]), true
					}
					continue
				}
				with = j
			}
			continue
		}
		if with >= 0 {
			if m := inputRE.FindStringSubmatch(c); m != nil {
				return unquote(m[1]), true
			}
		}
	}
	return "", false
}

// The keys of a step that stepIfOwnEnv reads, and the env names it finds.
var (
	stepsKey    = regexp.MustCompile(`^\s*['"]?steps['"]?\s*:\s*$`)
	stepIfKey   = regexp.MustCompile(`^['"]?if['"]?\s*:\s*(.*)$`)
	stepEnvKey  = regexp.MustCompile(`^['"]?env['"]?\s*:\s*(.*)$`)
	envName     = regexp.MustCompile(`^\s*['"]?([A-Za-z_][A-Za-z0-9_]*)['"]?\s*:`)
	flowEnvName = regexp.MustCompile(`(?:^|[{,])\s*['"]?([A-Za-z_][A-Za-z0-9_]*)['"]?\s*:`)
	// envRead is a read of the env context in an expression, env.X or env['X'].
	envRead = regexp.MustCompile(`\benv\s*(?:\.\s*([A-Za-z_][A-Za-z0-9_]*)|\[\s*['"]([A-Za-z_][A-Za-z0-9_]*)['"]\s*\])`)
)

// workflowSteps returns the steps of every steps: list in a workflow or action file, each as the
// indices of its non-blank, non-comment lines, the first being the line of its dash.
func workflowSteps(ls []string) [][]int {
	var steps [][]int
	in, base, item := false, 0, -1 // inside a steps list, the steps key's column, the dashes' column
	for i, l := range ls {
		code := stripComment(l)
		if strings.TrimSpace(code) == "" {
			continue
		}
		ind := indentOf(code)
		// YAML allows a list's dashes at its key's column; a line there that is not one ends it.
		sameColumnItem := ind == base && dashItem.MatchString(code) && (item < 0 || item == base)
		if in && ind <= base && !sameColumnItem {
			in = false
		}
		if !in {
			if stepsKey.MatchString(code) {
				in, base, item = true, ind, -1
			}
			continue
		}
		if dashItem.MatchString(code) && (item < 0 || ind == item) {
			item = ind
			steps = append(steps, []int{i})
			continue
		}
		if len(steps) > 0 {
			steps[len(steps)-1] = append(steps[len(steps)-1], i)
		}
	}
	return steps
}

// runKey is a step's run key, with what follows it on the line.
var runKey = regexp.MustCompile(`^['"]?run['"]?\s*:\s*(.*)$`)

// runExpressions returns, for one step of workflowSteps, the indices of the lines of its run script
// that hold a ${{ }} expression, which GitHub substitutes into the script's text before the shell
// reads it, a shell comment's line included; a value reaches a script safely only through env.
func runExpressions(ls []string, step []int) []int {
	k := keyColumn(stripComment(ls[step[0]]))
	var out []int
	inRun := false
	for i := step[0]; i <= step[len(step)-1]; i++ {
		code := stripComment(ls[i])
		if strings.TrimSpace(code) == "" && !inRun {
			continue
		}
		if i == step[0] || (strings.TrimSpace(code) != "" && indentOf(code) == k) {
			inRun = false
			if m := runKey.FindStringSubmatch(code[min(k, len(code)):]); m != nil {
				inRun = true
				if strings.Contains(m[1], "${{") {
					out = append(out, i)
				}
			}
			continue
		}
		if inRun && strings.Contains(ls[i], "${{") {
			out = append(out, i)
		}
	}
	return out
}

// stepIfOwnEnv returns, for one step of workflowSteps, the index of its if line and the env names
// its if reads that the step's own env defines. GitHub evaluates a step's if before the step's env
// exists, so such a read is always empty.
func stepIfOwnEnv(ls []string, step []int) (int, []string) {
	k := keyColumn(stripComment(ls[step[0]]))
	defined := map[string]bool{}
	ifLine, ifText := -1, ""
	block, envIndent := "", -1 // the step key whose nested lines are being read
	for n, i := range step {
		code := stripComment(ls[i])
		if n == 0 || indentOf(code) == k {
			block = ""
			rest := code[min(k, len(code)):]
			if m := stepIfKey.FindStringSubmatch(rest); m != nil {
				ifLine, ifText, block = i, m[1], "if"
			} else if m := stepEnvKey.FindStringSubmatch(rest); m != nil {
				if v := strings.TrimSpace(m[1]); strings.HasPrefix(v, "{") {
					for _, f := range flowEnvName.FindAllStringSubmatch(v, -1) {
						defined[f[1]] = true
					}
				} else {
					block, envIndent = "env", -1
				}
			}
			continue
		}
		switch block {
		case "if":
			ifText += " " + strings.TrimSpace(code)
		case "env":
			if envIndent < 0 {
				envIndent = indentOf(code)
			}
			if m := envName.FindStringSubmatch(code); m != nil && indentOf(code) == envIndent {
				defined[m[1]] = true
			}
		}
	}
	var own []string
	for _, m := range envRead.FindAllStringSubmatch(ifText, -1) {
		if name := m[1] + m[2]; defined[name] {
			own = append(own, name)
		}
	}
	return ifLine, own
}

// workflowProblems returns the policy violations in one file. workflow is false for action
// metadata files, which need pinned uses but have no permissions.
func workflowProblems(name string, data []byte, workflow bool) []string {
	var probs []string
	add := func(n int, format string, a ...any) {
		where := name + ":"
		if n > 0 {
			where += fmt.Sprintf(" line %d:", n)
		}
		probs = append(probs, where+" "+fmt.Sprintf(format, a...))
	}
	checkImage := func(n int, image string) {
		if image = unquote(image); !dockerPin.MatchString(image) {
			add(n, "container image %s is not pinned by sha256 digest", image)
		}
	}
	trigger := func(n int, t string) {
		if privilegedTriggers[t] {
			add(n, "trigger %s runs with the repository's secrets on an event any user or fork can cause; it is not allowed", t)
		}
	}
	perms := false
	group, groupLine := "", 0   // the concurrency group seen last, for the cancel-in-progress that follows it
	inOn, onIndent := false, -1 // inside the block of the top-level on key, and its triggers' column
	images := -1                // the column of a container or services key while reading its block
	ls := lines(data)
	cmds, joined := commands(ls)
	for i, line := range ls {
		n := i + 1
		uses := usesLine.FindStringSubmatch(line)
		if m := uses; m != nil {
			ref, note := m[2], strings.TrimSpace(m[3])
			switch {
			case strings.HasPrefix(ref, "./"):
			case strings.HasPrefix(ref, "docker://"):
				if !dockerPin.MatchString(ref) {
					add(n, "%s is not pinned by sha256 digest", ref)
				}
			default:
				at := strings.LastIndex(ref, "@")
				if at > 0 {
					if tool, ok := latestInstallers[ref[:at]]; ok {
						add(n, "%s installs %s at @latest; install the pinned version (tools/dev install-tools) instead", ref[:at], tool)
					}
					if vi, ok := versionedInstallers[ref[:at]]; ok {
						switch v, given := stepInput(ls, i, vi[1]); {
						case !given:
							add(n, "%s installs the latest %s without with: %s; pin an exact vX.Y.Z", ref[:at], vi[0], vi[1])
						case !exactInput.MatchString(v):
							add(n, "%s installs %s at %q, not an exact version; pin with: %s: vX.Y.Z", ref[:at], vi[0], v, vi[1])
						}
					}
				}
				switch {
				case at < 0 || !fullSHA.MatchString(ref[at+1:]):
					add(n, "%s is not pinned by a full commit SHA", ref)
				case !versionNote.MatchString(note):
					add(n, "%s has no version comment (want # vX.Y.Z)", ref)
				}
			}
		}
		code := stripComment(line)
		if text, ok := cmds[i]; ok && uses == nil && !joined[i] {
			if atLatest.MatchString(text) {
				add(n, "installs a tool at @latest; pin an exact version")
			} else {
				for _, m := range goVersioned.FindAllStringSubmatch(text, -1) {
					if !exactVersion.MatchString(m[3]) {
						add(n, "go %s %s@%s is not an exact version; pin vX.Y.Z", m[1], m[2], m[3])
					}
				}
			}
			for _, seg := range shellSplit.Split(text, -1) {
				m := aptCommand.FindStringSubmatch(seg)
				if m == nil {
					continue
				}
				for _, pkg := range strings.Fields(m[1]) {
					if strings.HasPrefix(pkg, ">") || strings.HasPrefix(pkg, "<") {
						break
					}
					if pkg = unquote(pkg); !strings.HasPrefix(pkg, "-") && !strings.Contains(pkg, "=") {
						add(n, "apt installs %s with no exact version; pin %s=<version>, or download it with a pinned SHA-256", pkg, pkg)
					}
				}
			}
		}
		if strings.Contains(code, recordingsVar) {
			add(n, "%s turns on the real-device harness over the owner's recordings; no workflow sets it", recordingsVar)
		}
		if prTarget.MatchString(code) {
			add(n, "pull_request_target is not allowed")
		}
		if workflow {
			blank := strings.TrimSpace(code) == ""
			switch m := onKey.FindStringSubmatch(code); {
			case m != nil:
				inOn, onIndent = false, -1
				if rest := strings.TrimSpace(m[1]); rest != "" {
					for _, w := range wordRE.FindAllString(rest, -1) {
						trigger(n, w)
					}
				} else {
					inOn = true
				}
			case inOn && !blank && indentOf(code) == 0:
				inOn = false
			case inOn && !blank:
				if onIndent < 0 {
					onIndent = keyColumn(code)
					if dashItem.MatchString(code) {
						onIndent = indentOf(code)
					}
				}
				if indentOf(code) == onIndent {
					if t := triggerKey.FindStringSubmatch(code); t != nil {
						trigger(n, t[1])
					}
				}
			}
		}
		if images >= 0 && strings.TrimSpace(code) != "" && indentOf(code) <= images {
			images = -1
		}
		if m := containerKey.FindStringSubmatch(code); m != nil {
			switch rest := strings.TrimSpace(m[3]); {
			case rest == "":
				images = len(m[1])
			case strings.HasPrefix(rest, "{"):
				for _, f := range flowImage.FindAllStringSubmatch(rest, -1) {
					checkImage(n, f[1])
				}
			case m[2] == "container":
				checkImage(n, rest)
			}
		} else if images >= 0 {
			if m := imageKey.FindStringSubmatch(code); m != nil {
				checkImage(n, m[1])
			}
		}
		if concurrencyKey.MatchString(code) {
			group, groupLine = "", 0
		}
		if loc := groupKey.FindStringIndex(code); loc != nil {
			group, groupLine = code[loc[1]:], n
			if i := cancelKey.FindStringIndex(group); i != nil {
				group = group[:i[0]]
			}
		}
		if m := cancelKey.FindStringSubmatch(code); m != nil {
			switch v := m[1]; {
			case v != "false" && v != cancelOnPR:
				add(n, "cancel-in-progress must be false or %s, so that ci and codeql runs on main are never cancelled", cancelOnPR)
			case v == cancelOnPR && (groupLine == 0 || !strings.Contains(group, "github.event.pull_request.number") || !strings.Contains(group, "github.sha")):
				add(n, "the concurrency group of a pull-request cancel must contain github.event.pull_request.number and github.sha")
			}
		}
		if workflow && strings.HasPrefix(code, "permissions:") {
			perms = true
		}
		if m := blanketPerms.FindStringSubmatch(code); m != nil && workflow {
			if m[1] == "" {
				add(0, "top-level permissions: %s is not least privilege", m[2])
			} else {
				add(n, "job-level permissions: %s is not least privilege", m[2])
			}
		}
	}
	if workflow && !perms {
		add(0, "no top-level permissions")
	}
	for _, step := range workflowSteps(ls) {
		for _, i := range runExpressions(ls, step) {
			add(i+1, "a ${{ }} expression in a run script is written into the script's text before the shell reads it; "+
				"pass the value through the step's env and read the variable")
		}
		line, own := stepIfOwnEnv(ls, step)
		for _, name := range own {
			add(line+1, "a step's if reads env.%s, which only the step's own env defines; the if is evaluated before that env "+
				"exists, so it is always empty there: decide in an earlier step and read its output", name)
		}
	}
	if workflow {
		probs = append(probs, jobPermissionProblems(name, ls)...)
	}
	return probs
}

// pinnedRefs returns the commit-pinned remote actions and reusable workflows of a file.
func pinnedRefs(name string, data []byte) []actionRef {
	var refs []actionRef
	for i, line := range lines(data) {
		m := usesLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		at := strings.LastIndex(m[2], "@")
		if at < 0 || !fullSHA.MatchString(m[2][at+1:]) || !versionNote.MatchString(strings.TrimSpace(m[3])) {
			continue
		}
		parts := strings.SplitN(m[2][:at], "/", 3)
		if len(parts) < 2 {
			continue
		}
		refs = append(refs, actionRef{parts[0] + "/" + parts[1], m[2][at+1:], strings.TrimSpace(m[3]), fmt.Sprintf("%s:%d", name, i+1)})
	}
	return refs
}

// verifyRefs checks that each reference's version tag names its commit. lsRemote returns the
// `git ls-remote --tags` output for a repository URL.
func verifyRefs(refs []actionRef, lsRemote func(url string) (string, error)) []string {
	var probs []string
	cache := map[string]map[string]string{}
	for _, r := range refs {
		tags, ok := cache[r.repo]
		if !ok {
			out, err := lsRemote("https://github.com/" + r.repo)
			if err != nil {
				probs = append(probs, fmt.Sprintf("%s: %s: %v", r.where, r.repo, err))
				continue
			}
			tags = map[string]string{}
			for _, l := range strings.Split(out, "\n") {
				f := strings.Fields(l)
				if len(f) != 2 || !strings.HasPrefix(f[1], "refs/tags/") {
					continue
				}
				tag := strings.TrimPrefix(f[1], "refs/tags/")
				if peeled, ok := strings.CutSuffix(tag, "^{}"); ok {
					tags[peeled] = f[0] // the commit an annotated tag points to wins
				} else if _, seen := tags[tag]; !seen {
					tags[tag] = f[0]
				}
			}
			cache[r.repo] = tags
		}
		switch got, ok := tags[r.version]; {
		case !ok:
			probs = append(probs, fmt.Sprintf("%s: %s has no tag %s", r.where, r.repo, r.version))
		case got != r.sha:
			probs = append(probs, fmt.Sprintf("%s: %s %s is %s, not %s", r.where, r.repo, r.version, got, r.sha))
		}
	}
	return probs
}

// workflowFiles lists the workflow and action metadata files under a .github directory.
func workflowFiles(dir string) (workflows, actions []string, err error) {
	if _, err := os.Stat(dir); err != nil {
		return nil, nil, err
	}
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		ext := filepath.Ext(p)
		if ext != ".yml" && ext != ".yaml" {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		switch {
		case strings.HasPrefix(rel, "workflows/"):
			workflows = append(workflows, p)
		case strings.HasPrefix(rel, "actions/"):
			actions = append(actions, p)
		}
		return nil
	})
	return workflows, actions, err
}

// checkWorkflowDir applies the policy to every workflow and action under dir and returns the
// problems and the number of files checked.
func checkWorkflowDir(dir string) ([]string, int, error) {
	wfs, acts, err := workflowFiles(dir)
	if err != nil {
		return nil, 0, err
	}
	var probs []string
	for i, p := range append(wfs, acts...) {
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, 0, err
		}
		probs = append(probs, workflowProblems(filepath.ToSlash(p), b, i < len(wfs))...)
	}
	return probs, len(wfs) + len(acts), nil
}

// checkWorkflows is the check-workflows task: the pinning policy, optionally each pin against
// its tag on GitHub, then actionlint.
func checkWorkflows(args []string) error {
	fs := newFlags("check-workflows")
	dir := fs.String("dir", ".github", "directory holding workflows/ and actions/")
	remote := fs.Bool("remote", false, "also check with git ls-remote that each version comment's tag names the pinned commit")
	lint := fs.Bool("actionlint", true, "also run the pinned actionlint")
	_ = fs.Parse(args) // ExitOnError: never returns an error
	probs, n, err := checkWorkflowDir(*dir)
	if err != nil {
		return err
	}
	if *remote {
		wfs, acts, _ := workflowFiles(*dir)
		var refs []actionRef
		for _, p := range append(wfs, acts...) {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			refs = append(refs, pinnedRefs(filepath.ToSlash(p), b)...)
		}
		probs = append(probs, verifyRefs(refs, func(url string) (string, error) {
			out, err := exec.Command("git", "ls-remote", "--tags", url).Output()
			return string(out), err
		})...)
	}
	if len(probs) > 0 {
		return errors.New("workflow policy violations:\n  " + strings.Join(probs, "\n  "))
	}
	fmt.Printf("workflow policy: %d files ok\n", n)
	if !*lint {
		return nil
	}
	return runActionlint(find, run)
}

// runActionlint is check-workflows' actionlint run: it finds the pinned actionlint and shellcheck
// with find and runs actionlint with run, as actionlintCommand builds the command. check-workflows
// passes the real find and run; a test passes fakes, to see the command CI runs.
func runActionlint(find func(tool) (string, error), run func(env []string, name string, args ...string) error) error {
	p, err := find(toolNamed("actionlint"))
	if err != nil {
		return err
	}
	sc, err := find(toolNamed("shellcheck"))
	if err != nil {
		return err
	}
	env, lintArgs := actionlintCommand(sc)
	return run(env, p, lintArgs...)
}

// shellcheckOptions turns on shellcheck's optional SC2312 (check-extra-masked-returns): a command
// substitution inline in another command's arguments, whose exit status that command masks, as in
// test "$(cmd)" = x or grep -q x <<< "$(cmd)". actionlint runs shellcheck in the environment it was
// given, and shellcheck reads SHELLCHECK_OPTS from it.
const shellcheckOptions = "SHELLCHECK_OPTS=--enable=check-extra-masked-returns"

// actionlintCommand returns the environment and arguments with which check-workflows runs
// actionlint: the pinned shellcheck that install-tools verified, by path, so that the shell checks
// never depend on a shellcheck found on PATH, with SC2312 on.
func actionlintCommand(shellcheck string) (env, args []string) {
	return []string{shellcheckOptions}, []string{"-shellcheck", shellcheck}
}
