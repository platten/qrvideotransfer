package payload

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestWithinFolder checks WithinFolder on paths as written, through a symbolic link, and with
// folders that do not exist.
func TestWithinFolder(t *testing.T) {
	root := t.TempDir()
	out := filepath.Join(root, "out")
	if err := os.MkdirAll(filepath.Join(out, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		path, dir string
		want      bool
	}{
		{filepath.Join(out, "a.json"), out, true},
		{filepath.Join(out, "docs", "a.json"), out, true},
		{filepath.Join(out, "new", "deeper", "a.json"), out, true},
		{filepath.Join(out, "docs", "..", "..", "a.json"), out, false},
		{out, out, true},
		{filepath.Join(root, "a.json"), out, false},
		{filepath.Join(root, "outside", "a.json"), out, false},
		{filepath.Join(root, "out2", "a.json"), out, false},
		{filepath.Join(root, "missing", "a.json"), filepath.Join(root, "missing"), true},
	}
	if runtime.GOOS != "windows" {
		link := filepath.Join(root, "link")
		if err := os.Symlink(filepath.Join(out, "docs"), link); err != nil {
			t.Fatal(err)
		}
		cases = append(cases,
			struct {
				path, dir string
				want      bool
			}{filepath.Join(link, "a.json"), out, true},
			struct {
				path, dir string
				want      bool
			}{filepath.Join(link, "x", "a.json"), out, true})
	}
	for _, c := range cases {
		if got := WithinFolder(c.path, c.dir); got != c.want {
			t.Errorf("WithinFolder(%s, %s) = %v, want %v", c.path, c.dir, got, c.want)
		}
	}
}
