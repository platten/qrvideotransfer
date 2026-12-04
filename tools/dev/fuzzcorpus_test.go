package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestFuzzCorpusBudget: every Fuzz target of the module has a committed corpus, and the corpora keep
// to their budget (SECURITY.md section 9.1): at most 64 KiB per target and 1 MiB in all.
func TestFuzzCorpusBudget(t *testing.T) {
	root := filepath.Join("..", "..")
	funcs, err := fuzzFuncs(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(funcs) < 12 {
		t.Fatalf("found %d Fuzz targets (%v); the walk missed the module", len(funcs), funcs)
	}
	sizes, err := fuzzCorpora(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range funcs {
		if sizes[f].entries == 0 {
			t.Errorf("%s has no committed corpus", f)
		}
	}
	var total int64
	for k, s := range sizes {
		total += s.bytes
		t.Logf("%s: %d entries, %d bytes", k, s.entries, s.bytes)
	}
	t.Logf("%d corpora, %d bytes in all", len(sizes), total)
	for _, p := range fuzzBudget(sizes) {
		t.Error(p)
	}
}

// TestFuzzBudget: the check refuses a target over 64 KiB and a total over 1 MiB, and accepts both
// limits exactly.
func TestFuzzBudget(t *testing.T) {
	at := map[string]corpusSize{}
	for i := range 16 {
		at["p/Fuzz"+string(rune('A'+i))] = corpusSize{1, fuzzCorpusTargetMax}
	}
	if p := fuzzBudget(at); len(p) != 0 {
		t.Errorf("at both limits: %v", p)
	}
	over := map[string]corpusSize{"p/FuzzA": {2, fuzzCorpusTargetMax + 1}}
	if p := fuzzBudget(over); len(p) != 1 || !strings.Contains(p[0], "p/FuzzA") {
		t.Errorf("one target over: %v", p)
	}
	at["p/FuzzZ"] = corpusSize{1, 1}
	if p := fuzzBudget(at); len(p) != 1 || !strings.Contains(p[0], "in all") {
		t.Errorf("total over: %v", p)
	}
}

// TestFuzzCorpora: corpora are found in every package's testdata/fuzz, keyed by package and target,
// in bytes of content; the walk does not enter hidden folders, recordings or out.
func TestFuzzCorpora(t *testing.T) {
	root := t.TempDir()
	write := func(p string, n int) {
		t.Helper()
		p = filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("testdata/fuzz/FuzzRoot/a", 10)
	write("internal/x/testdata/fuzz/FuzzX/a", 3)
	write("internal/x/testdata/fuzz/FuzzX/b", 4)
	write("internal/x/testdata/fuzz/FuzzY/a", 5)
	write("internal/x/testdata/other/b", 100)
	write(".hidden/testdata/fuzz/FuzzH/a", 1)
	write("recordings/testdata/fuzz/FuzzR/a", 1)
	write("out/testdata/fuzz/FuzzO/a", 1)
	write("internal/x/x_test.go", 0)
	got, err := fuzzCorpora(root)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]corpusSize{"FuzzRoot": {1, 10}, "internal/x/FuzzX": {2, 7}, "internal/x/FuzzY": {1, 5}}
	if len(got) != len(want) {
		t.Fatalf("fuzzCorpora = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
}

// TestFuzzFuncs: Fuzz functions are found in test files only, keyed as fuzzCorpora keys them, with
// spikes/ left out as the fuzz task leaves it out.
func TestFuzzFuncs(t *testing.T) {
	root := t.TempDir()
	write := func(p, src string) {
		t.Helper()
		p = filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("a_test.go", "package a\n\nfunc FuzzRoot(f *testing.F) {}\n")
	write("internal/x/x_test.go", "package x\n\nfunc FuzzX(f *testing.F) {}\n\nfunc FuzzY(f *testing.F) {}\n// func FuzzComment(f *testing.F) {}\n")
	write("internal/x/x.go", "package x\n\nfunc FuzzNotATest(f *testing.F) {}\n")
	write("spikes/s/s_test.go", "package s\n\nfunc FuzzSpike(f *testing.F) {}\n")
	write("recordings/r_test.go", "package r\n\nfunc FuzzR(f *testing.F) {}\n")
	got, err := fuzzFuncs(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"FuzzRoot", "internal/x/FuzzX", "internal/x/FuzzY"}
	if !slices.Equal(got, want) {
		t.Fatalf("fuzzFuncs = %v, want %v", got, want)
	}
}

// TestSelectCorpus: a run's new inputs are taken smallest first, ties by name, while the target
// stays within its budget, counting what it already holds; the choice is the same whatever the
// order the run listed them in.
func TestSelectCorpus(t *testing.T) {
	es := []corpusEntry{{"d", 40}, {"b", 10}, {"a", 10}, {"c", 30}, {"e", 1}}
	got := selectCorpus(es, 5, 60)
	var names []string
	for _, e := range got {
		names = append(names, e.name)
	}
	if !slices.Equal(names, []string{"e", "a", "b", "c"}) {
		t.Fatalf("selectCorpus = %v", names)
	}
	slices.Reverse(es)
	if again := selectCorpus(es, 5, 60); !slices.Equal(again, got) {
		t.Fatalf("order changed the choice: %v, %v", again, got)
	}
	if none := selectCorpus(es, 60, 60); len(none) != 0 {
		t.Fatalf("a full target took %v", none)
	}
}
