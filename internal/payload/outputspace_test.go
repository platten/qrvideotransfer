package payload

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestOutputSpaceRule (M7 review, M1, designer's ruling): an archive is unpacked only when its
// length fits in the free space of the output folder, or of its nearest existing parent, less
// ReserveBytes; otherwise Unpack stops with the LimitError "free disk space" naming the length and
// the space available, before anything is created. The archive length counts in full, a sparse
// file's zeros included. A failed query fails closed.
func TestOutputSpaceRule(t *testing.T) {
	sparse := strings.Repeat("\x00", 1<<20) // extraction writes holes, but the length counts
	es := []tarEntry{dirHdr("d"), fileHdr("d/sparse", sparse)}
	stream := rawStream(archive(t, marshal(manifestFor(es...)), es...))
	h, err := ParseHeader(stream[:HeaderSize])
	must(t, err)
	need := h.ArchiveLen

	parent := t.TempDir()
	out := filepath.Join(parent, "new", "out") // neither exists: the parent is asked
	for _, c := range []struct {
		name string
		free int64
		err  error
		ok   bool
	}{
		{"exactly fits", ReserveBytes + need, nil, true},
		{"one byte short", ReserveBytes + need - 1, nil, false},
		{"under the reserve", ReserveBytes / 2, nil, false},
		{"query fails", 0, errors.New("injected"), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			var asked []string
			o := UnpackOptions{OutputDir: out, FreeSpace: func(dir string) (int64, error) {
				asked = append(asked, dir)
				return c.free, c.err
			}}
			_, err := unpack(stream, o)
			if len(asked) != 1 || asked[0] != parent {
				t.Errorf("free space asked of %q, want once of %q", asked, parent)
			}
			if c.ok {
				must(t, err)
				must(t, os.RemoveAll(filepath.Join(parent, "new")))
				return
			}
			var le *LimitError
			switch {
			case c.err != nil && !errors.Is(err, c.err):
				t.Errorf("Unpack: %v, want the query's error", err)
			case c.err == nil && (!errors.As(err, &le) || le.Limit != "free disk space" || le.Value != need ||
				le.Max != max(c.free-ReserveBytes, 0) || le.Flag != ""):
				t.Errorf("Unpack: %#v (%v), want LimitError{free disk space, %d, %d}", le, err, need, max(c.free-ReserveBytes, 0))
			}
			expectEmpty(t, parent)
		})
	}
}
