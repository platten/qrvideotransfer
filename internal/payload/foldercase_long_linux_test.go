//go:build linux

package payload

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestFoldersWorstCaseLong measures the folders a decode creates for the worst manifest of
// TestFoldersBoundedByEntries at the default manifest limits (no --max-entries): SECURITY.md section
// 5's worst case at the defaults, a chain of 63 one-letter dir entries and as many empty files of 64
// components as fit the default manifest size (worstCase), with each file's path spelling the chain
// in its own mix of upper and lower case. File names are distinct, so the manifest passes the case
// folding check. FORMAT.md section 12 says the folders created are bounded by the entries. Before the
// fix this created over a million folders (several GB of folder blocks on ext4) in the test's
// temporary folder; run it with QRVT_LONG_TESTS=1, on a disk with room for that.
func TestFoldersWorstCaseLong(t *testing.T) {
	if os.Getenv("QRVT_LONG_TESTS") != "1" {
		t.Skip("long: set QRVT_LONG_TESTS=1")
	}
	es := worstCase(false, limits{DefaultMaxEntries, DefaultMaxManifestBytes})
	files := 0
	for i, e := range es {
		if e.Dir {
			continue
		}
		// Bit k of the file's number chooses the case of folder k.
		comps := strings.Split(e.Path, "/")
		for k := range len(comps) - 1 {
			if files>>k&1 == 1 {
				comps[k] = strings.ToUpper(comps[k])
			}
		}
		es[i].Path = strings.Join(comps, "/")
		files++
	}
	man := marshal(es)
	if len(man) > DefaultMaxManifestBytes {
		t.Fatalf("manifest %d bytes over the default limit", len(man))
	}
	t.Logf("the manifest names %d distinct folders by their bytes, which a case-sensitive file system would hold apart", byteFolders(es))
	f, n := archiveFile(t, es)
	out := t.TempDir()
	start := time.Now()
	_, err := unpackArchive(t.Context(), io.NewSectionReader(f, 0, n), n, UnpackOptions{OutputDir: out})
	took := time.Since(start)
	if err != nil {
		refusedUnsafe(t, err)
	}
	var dirs, blocks int64
	must(t, filepath.WalkDir(out, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == out || !d.IsDir() {
			return err
		}
		dirs++
		var st syscall.Stat_t
		if err := syscall.Lstat(p, &st); err == nil {
			blocks += st.Blocks
		}
		return nil
	}))
	t.Logf("manifest %d bytes, %d entries (%d files of %d components); extraction took %v; %d folders created, %d MiB of folder blocks",
		len(man), len(es), files, maxComponents, took, dirs, blocks*512>>20)
	if dirs > int64(len(es)) {
		t.Errorf("%d folders created for %d entries", dirs, len(es))
	}
}

// byteFolders counts the distinct folders entries name by their bytes: the dir entries and every
// folder on the way to an entry. Extraction that creates folders by their bytes makes this many on a
// case-sensitive file system.
func byteFolders(entries []Entry) int {
	seen := map[string]bool{}
	for _, e := range entries {
		if e.Dir {
			seen[e.Path] = true
		}
		for i := range len(e.Path) {
			if e.Path[i] == '/' {
				seen[e.Path[:i]] = true
			}
		}
	}
	return len(seen)
}
