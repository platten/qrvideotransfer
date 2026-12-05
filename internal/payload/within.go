package payload

import (
	"os"
	"path/filepath"
	"strings"
)

// WithinFolder reports whether path names dir itself or something inside it, on the paths as
// written or through the file system: path's deepest existing folder, its symbolic links resolved,
// or a folder above that, is dir (os.SameFile, which also sees through a difference of case on a
// file system that ignores case). Either may be relative to the working folder, and neither need
// exist. It is the check that keeps a file qrvt writes beside a decode, such as the report, from
// replacing a file the decode placed (SECURITY.md section 6).
func WithinFolder(path, dir string) bool {
	p, perr := filepath.Abs(path)
	d, derr := filepath.Abs(dir)
	if perr != nil || derr != nil {
		return true // cannot tell: treat as inside, which refuses
	}
	if within(p, d) {
		return true
	}
	dst, err := os.Stat(d)
	if err != nil {
		return false // dir does not exist: nothing inside it can be replaced
	}
	if rd, err := filepath.EvalSymlinks(d); err == nil && within(p, rd) {
		return true
	}
	// The deepest existing folder of path, with its symbolic links resolved.
	a := filepath.Dir(p)
	for {
		if r, err := filepath.EvalSymlinks(a); err == nil {
			a = r
			break
		}
		up := filepath.Dir(a)
		if up == a {
			return false
		}
		a = up
	}
	for {
		if st, err := os.Stat(a); err == nil && os.SameFile(st, dst) {
			return true
		}
		up := filepath.Dir(a)
		if up == a {
			return false
		}
		a = up
	}
}

// within reports whether the absolute, clean path p is dir or below it, as written.
func within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
