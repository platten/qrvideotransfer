package payload

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The folders a decode creates (M7 review, finding M2). FORMAT.md section 12 requires every folder that
// contains an entry to be an entry of type dir, "compared after the same folding", and says this
// "bounds the folders a decoder creates by the number of entries". Before the fix the parent check
// compared folded keys while extraction created folders under the bytes of each path, so a dir entry
// "A" admitted a file "a/x" and extraction created a folder "a" that no entry names. These tests
// accept either outcome a fix may choose: the transfer refused with an UnsafeArchiveError and nothing
// created, or admitted with only the manifest's folders created.

// outputDirs returns every folder under dir, as slash paths relative to it.
func outputDirs(tb testing.TB, dir string) []string {
	tb.Helper()
	var dirs []string
	must(tb, filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == dir || !d.IsDir() {
			return err
		}
		dirs = append(dirs, filepath.ToSlash(p[len(dir)+1:]))
		return nil
	}))
	return dirs
}

// refusedUnsafe fails unless err is an UnsafeArchiveError.
func refusedUnsafe(tb testing.TB, err error) {
	tb.Helper()
	var ua *UnsafeArchiveError
	if !errors.As(err, &ua) {
		tb.Fatalf("Unpack: %v; want an UnsafeArchiveError or success", err)
	}
	tb.Logf("refused: %v", err)
}

// TestFoldersNamedByManifest: a decode creates no folder that the manifest does not name. The first
// case differs only in case (a new folder on a case-sensitive file system); the second differs by full
// case folding only ("ß" folds to "ss"), which case-insensitive file systems such as NTFS and APFS also
// keep apart, so before the fix it created a new folder on every platform.
func TestFoldersNamedByManifest(t *testing.T) {
	for _, c := range []struct{ dir, file string }{{"A", "a/x"}, {"SS", "ß/x"}} {
		t.Run(c.dir, func(t *testing.T) {
			es := []tarEntry{dirHdr(c.dir), fileHdr(c.file, "data")}
			stream := rawStream(archive(t, marshal(manifestFor(es...)), es...))
			out := t.TempDir()
			if _, err := unpack(stream, UnpackOptions{OutputDir: out}); err != nil {
				refusedUnsafe(t, err)
			}
			for _, d := range outputDirs(t, out) {
				if d != c.dir {
					t.Errorf("folder %q was created, but the manifest names only the folder %q", d, c.dir)
				}
			}
		})
	}
}

// TestFoldersBoundedByEntries: with one chain of dir entries, files whose paths spell that chain in
// other cases made the extractor create a new chain of folders for each file, growing as files x
// depth. The folders created must be bounded by the entries.
func TestFoldersBoundedByEntries(t *testing.T) {
	const depth, files = 8, 32
	var es []tarEntry
	chain := ""
	for range depth {
		chain += "/A"
		es = append(es, dirHdr(chain[1:]))
	}
	for f := range files {
		// A distinct mix of cases for each file, spelling the same folded chain.
		var parts []string
		for k := range depth {
			if f>>k&1 == 1 {
				parts = append(parts, "a")
			} else {
				parts = append(parts, "A")
			}
		}
		es = append(es, fileHdr(strings.Join(parts, "/")+fmt.Sprintf("/f%d", f), "x"))
	}
	// manifestFor + MarshalManifest keep the manifest order; the archive follows it.
	stream := rawStream(archive(t, marshal(manifestFor(es...)), es...))
	out := t.TempDir()
	if _, err := unpack(stream, UnpackOptions{OutputDir: out}); err != nil {
		refusedUnsafe(t, err)
	}
	if got := len(outputDirs(t, out)); got > len(es) {
		t.Errorf("%d folders created for a manifest of %d entries (%d dirs, %d files); FORMAT.md section 12 says the rule bounds the folders a decoder creates by the number of entries", got, len(es), depth, files)
	}
}

// TestFoldedParentCreatesNoFolder: a manifest with the folder "A" and the file "a/x" passed
// validation, and on a case-sensitive file system extraction then created a second folder, "a", that
// is no entry of the manifest (with qrvt's default mode, not a manifest mode), and left "A" empty; the
// same transfer gave a different tree on macOS and Windows.
func TestFoldedParentCreatesNoFolder(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs a case-sensitive file system")
	}
	es := []tarEntry{dirHdr("A"), fileHdr("a/x", "data")}
	stream := rawStream(archive(t, marshal(manifestFor(es...)), es...))
	out := filepath.Join(t.TempDir(), "out")
	res, err := unpack(stream, UnpackOptions{OutputDir: out})
	if err != nil {
		t.Logf("refused: %v", err)
		return
	}
	got := read(t, out)
	t.Logf("manifest paths %q; extracted tree %v", res.Paths, got)
	if _, ok := got["a/"]; ok {
		t.Fatalf("extraction created the folder %q, which is not an entry of the manifest %q", "a", res.Paths)
	}
}
