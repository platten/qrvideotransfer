package video

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// TestInputOpens (M7 security review, R1 S2): the input view opens a new host file descriptor for
// each open, so it refuses the open after MaxInputOpens in one instance, as a missing file; a view
// without its counter refuses every open.
func TestInputOpens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.mp4")
	if err := os.WriteFile(path, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	v := inputFS{path: path, name: "input.mp4", reads: &atomic.Int64{}, opens: &atomic.Int64{}}
	var open []fs.File
	defer func() {
		for _, f := range open {
			_ = f.Close()
		}
	}()
	for i := range MaxInputOpens {
		f, err := v.Open("input.mp4")
		if err != nil {
			t.Fatalf("open %d of %d: %v", i+1, MaxInputOpens, err)
		}
		open = append(open, f)
	}
	if _, err := v.Open("input.mp4"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("open %d: %v, want refused as not existing", MaxInputOpens+1, err)
	}
	// Closing does not give an open back: the bound is on opens, not on files held.
	_ = open[0].Close()
	open = open[1:]
	if _, err := v.Open("input.mp4"); err == nil {
		t.Error("an open after a close past the bound succeeded")
	}
	if _, err := (inputFS{path: path, name: "input.mp4", reads: &atomic.Int64{}}).Open("input.mp4"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a view without its counter: %v", err)
	}
}
