package pipeline

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDecodeTreeProblem: the whole-decode fuzz targets' check of the per-input folder (SECURITY.md
// section 9.1) sees every entry of any type, folders included, anywhere under it. A decode that
// succeeds must leave exactly the transfer's files and folders in the output folder, its empty
// folders included; one that fails, no output folder at all, not even an empty one; and either the
// recording, an empty temporary folder and nothing else.
func TestDecodeTreeProblem(t *testing.T) {
	files := map[string][32]byte{"payload/first.bin": {}, "payload/sub/b.bin": {}}
	type layout struct {
		dirs, files []string
	}
	base := layout{dirs: []string{"tmp"}, files: []string{"rec.raw"}}
	decoded := layout{dirs: []string{"tmp", "out/payload/sub", "out/payload/empty"},
		files: []string{"rec.raw", "out/payload/first.bin", "out/payload/sub/b.bin"}}
	with := func(l layout, dirs, fs []string) layout {
		return layout{append(append([]string(nil), l.dirs...), dirs...), append(append([]string(nil), l.files...), fs...)}
	}
	for _, k := range []struct {
		name    string
		l       layout
		decoded bool
		want    string // "" for no problem, else a part of it
	}{
		{"failed, clean", base, false, ""},
		{"failed, empty output folder left", with(base, []string{"out"}, nil), false, "out"},
		{"failed, empty staging folder left", with(base, []string{"out/.qrvt-staging"}, nil), false, "out/.qrvt-staging"},
		{"failed, empty folder in tmp", with(base, []string{"tmp/qrvt-decode-1"}, nil), false, "tmp/qrvt-decode-1"},
		{"failed, file beside the output", with(base, nil, []string{"stray"}), false, "stray"},
		{"decoded, exact", decoded, true, ""},
		{"decoded, an empty folder of the transfer missing", layout{decoded.dirs[:2], decoded.files}, true, "out/payload/empty"},
		{"decoded, an extra empty folder", with(decoded, []string{"out/extra"}, nil), true, "out/extra"},
		{"decoded, a file missing", layout{decoded.dirs, decoded.files[:2]}, true, "out/payload/sub/b.bin"},
		{"decoded, a file in tmp", with(decoded, nil, []string{"tmp/x/shards"}), true, "tmp/x/shards"},
	} {
		dir := t.TempDir()
		for _, d := range k.l.dirs {
			if err := os.MkdirAll(filepath.Join(dir, filepath.FromSlash(d)), 0o750); err != nil {
				t.Fatal(err)
			}
		}
		for _, f := range k.l.files {
			p := filepath.Join(dir, filepath.FromSlash(f))
			if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		got := decodeTreeProblem(dir, filepath.Join(dir, "rec.raw"), k.decoded, files, "payload/empty")
		switch {
		case k.want == "" && got != "":
			t.Errorf("%s: %s", k.name, got)
		case k.want != "" && !strings.Contains(got, k.want):
			t.Errorf("%s: problem %q, want one naming %q", k.name, got, k.want)
		}
	}
	if got := decodeTreeProblem(filepath.Join(t.TempDir(), "absent"), "rec.raw", false, files); got == "" {
		t.Error("a missing folder gave no problem")
	}
}
