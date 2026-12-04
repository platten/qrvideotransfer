package main

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The committed fuzz corpora's budget (SECURITY.md section 9.1), in bytes of file content: every
// Fuzz target's testdata/fuzz/<Target>/ at most 64 KiB, and all of them together at most 1 MiB.
// The corpora run as seeds in every go test run and in the fuzz step, so their size is CI time.
const (
	fuzzCorpusTargetMax = 64 << 10
	fuzzCorpusTotalMax  = 1 << 20
)

// corpusSize is one committed corpus: its files and their bytes.
type corpusSize struct {
	entries int
	bytes   int64
}

// skipModuleDir reports whether a walk of the module leaves out the folder named name: hidden
// folders (.git, .claude and its worktrees) and the untracked local recordings/, out/ and dist/.
func skipModuleDir(name string) bool {
	return strings.HasPrefix(name, ".") || name == "recordings" || name == "out" || name == "dist"
}

// corpusKey is how a target is named here: its package folder relative to the module root, slash
// separated, then the target, as "internal/payload/FuzzXZ"; a root-package target is its name.
func corpusKey(dir, name string) string {
	if dir == "." {
		return name
	}
	return path.Join(filepath.ToSlash(dir), name)
}

// fuzzCorpora returns every committed corpus under root: each folder of a testdata/fuzz folder.
func fuzzCorpora(root string) (map[string]corpusSize, error) {
	sizes := map[string]corpusSize{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		if p != root && skipModuleDir(d.Name()) {
			return filepath.SkipDir
		}
		if d.Name() != "fuzz" || filepath.Base(filepath.Dir(p)) != "testdata" {
			return nil
		}
		rel, err := filepath.Rel(root, filepath.Dir(filepath.Dir(p)))
		if err != nil {
			return err
		}
		targets, err := os.ReadDir(p)
		if err != nil {
			return err
		}
		for _, t := range targets {
			if !t.IsDir() {
				continue
			}
			s, err := corpusOf(filepath.Join(p, t.Name()))
			if err != nil {
				return err
			}
			sizes[corpusKey(rel, t.Name())] = s
		}
		return filepath.SkipDir
	})
	return sizes, err
}

// corpusOf sums one target's corpus folder.
func corpusOf(dir string) (corpusSize, error) {
	var s corpusSize
	es, err := os.ReadDir(dir)
	if err != nil {
		return s, err
	}
	for _, e := range es {
		if !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return s, err
		}
		s.entries++
		s.bytes += info.Size()
	}
	return s, nil
}

// fuzzFunc matches a Fuzz target's declaration.
var fuzzFunc = regexp.MustCompile(`^func (Fuzz\w*)\(\w+ \*testing\.F\)`)

// fuzzFuncs returns every Fuzz target declared in the module's test files under root, sorted and
// keyed as fuzzCorpora keys them. Packages under spikes/ are left out, as the fuzz task leaves them.
func fuzzFuncs(root string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != root && (skipModuleDir(d.Name()) || d.Name() == "testdata" || p == filepath.Join(root, "spikes")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, filepath.Dir(p))
		if err != nil {
			return err
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		sc := bufio.NewScanner(f)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			if m := fuzzFunc.FindStringSubmatch(sc.Text()); m != nil {
				out = append(out, corpusKey(rel, m[1]))
			}
		}
		return sc.Err()
	})
	slices.Sort(out)
	return out, err
}

// fuzzBudget returns a problem for every target over fuzzCorpusTargetMax and for a total over
// fuzzCorpusTotalMax.
func fuzzBudget(sizes map[string]corpusSize) []string {
	var probs []string
	var total int64
	for _, k := range slices.Sorted(maps.Keys(sizes)) {
		total += sizes[k].bytes
		if sizes[k].bytes > fuzzCorpusTargetMax {
			probs = append(probs, fmt.Sprintf("%s: %d bytes, over %d", k, sizes[k].bytes, fuzzCorpusTargetMax))
		}
	}
	if total > fuzzCorpusTotalMax {
		probs = append(probs, fmt.Sprintf("the corpora hold %d bytes in all, over %d", total, fuzzCorpusTotalMax))
	}
	return probs
}

// corpusEntry is one input a fuzzing run found: its file name (the fuzzer names it by its content's
// hash) and size.
type corpusEntry struct {
	name string
	size int64
}

// selectCorpus picks the inputs of a run to commit: smallest first, ties by name, while the target's
// corpus, already holding have bytes, stays within max. The choice does not depend on the order the
// inputs are listed in.
func selectCorpus(es []corpusEntry, have, max int64) []corpusEntry {
	es = slices.Clone(es)
	slices.SortFunc(es, func(a, b corpusEntry) int {
		return cmp.Or(cmp.Compare(a.size, b.size), strings.Compare(a.name, b.name))
	})
	var out []corpusEntry
	for _, e := range es {
		if have+e.size > max {
			break
		}
		have += e.size
		out = append(out, e)
	}
	return out
}

// fuzzCorpus builds the committed corpora (SECURITY.md section 9.1): for every Fuzz target that -run
// matches, one fuzzing run of -time from the target's seeds and its committed corpus, with the
// fuzzer's cache in a fresh temporary folder, so that only that run's inputs are in it. The fuzzer
// keeps an input only when it reaches new coverage, and minimises it first; of those, the smallest
// are added to testdata/fuzz/<Target>/ while the target stays within -budget bytes. A failing input
// is written there by go test itself, and the task fails: a finding is reported, not committed.
func fuzzCorpus(args []string) error {
	flags := newFlags("fuzz-corpus")
	d := flags.Duration("time", time.Minute, "fuzzing time per target")
	match := flags.String("run", ".", "regular expression selecting the targets, matched against package/Target")
	parallel := flags.Int("parallel", 4, "fuzzing workers per target")
	budget := flags.Int64("budget", fuzzCorpusTargetMax/2, "bytes a target's corpus may hold after the run")
	_ = flags.Parse(args) // ExitOnError: never returns an error
	re, err := regexp.Compile(*match)
	if err != nil {
		return err
	}
	if *budget > fuzzCorpusTargetMax {
		return fmt.Errorf("-budget %d is over the %d a target may hold", *budget, fuzzCorpusTargetMax)
	}
	tags, err := releaseTags()
	if err != nil {
		return err
	}
	tags = fuzzTags(tags)
	out, err := exec.Command("go", goTest(tags, "-list", "^Fuzz", "./...")...).Output()
	if err != nil {
		return fmt.Errorf("listing fuzz targets: %w", err)
	}
	var ts []fuzzTarget
	for _, t := range fuzzTargets(string(out)) {
		if re.MatchString(t.pkg + "/" + t.name) {
			ts = append(ts, t)
		}
	}
	if len(ts) == 0 {
		return errors.New("no fuzz target matches -run")
	}
	return fuzzAll(ts, func(t fuzzTarget) error {
		return fuzzCorpusOne(t, tags, *d, *parallel, *budget)
	})
}

// fuzzCorpusOne runs one target and adds its run's selected inputs to its corpus.
func fuzzCorpusOne(t fuzzTarget, tags string, d time.Duration, parallel int, budget int64) error {
	dir, err := output("go", "list", "-f", "{{.Dir}}", t.pkg)
	if err != nil {
		return fmt.Errorf("go list: %v: %s", err, dir)
	}
	corpus := filepath.Join(strings.TrimSpace(dir), "testdata", "fuzz", t.name)
	cache, err := os.MkdirTemp("", "qrvt-fuzz-corpus-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(cache) }()
	args := goTest(tags, "-run", "^$", "-fuzz", "^"+t.name+"$", "-fuzztime", d.String(),
		"-parallel", fmt.Sprint(parallel), t.pkg, "-args", "-test.fuzzcachedir="+cache)
	if err := run([]string{"CGO_ENABLED=0"}, "go", args...); err != nil {
		return err
	}
	found, err := os.ReadDir(filepath.Join(cache, t.name))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var es []corpusEntry
	for _, e := range found {
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() {
			es = append(es, corpusEntry{e.Name(), info.Size()})
		}
	}
	have, err := corpusOf(corpus)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	keep := selectCorpus(es, have.bytes, budget)
	if err := os.MkdirAll(corpus, 0o750); err != nil {
		return err
	}
	for _, e := range keep {
		b, err := os.ReadFile(filepath.Join(cache, t.name, e.name))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(corpus, e.name), b, 0o644); err != nil { //nolint:gosec // committed test data, read by everyone
			return err
		}
	}
	fmt.Printf("%s %s: the run found %d inputs; %d added (%d bytes before)\n", t.pkg, t.name, len(es), len(keep), have.bytes)
	return nil
}
