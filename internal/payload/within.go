package payload

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Errors of [ResolveBeside].
var (
	// ErrInsideFolder: the path, resolved, is inside the folder it must stay out of.
	ErrInsideFolder = errors.New("inside the output folder")
	// ErrNotAFileName: the path's base name is "." or "..", or the path ends in a separator, so it
	// names no file.
	ErrNotAFileName = errors.New("does not name a file")
)

// ResolveBeside resolves the path of a file qrvt writes beside a decode, such as the report, as
// the kernel will when the file is written, and refuses it inside dir (SECURITY.md section 4, T5).
//
// The path's folder, the path as written up to its last separator, is resolved with its symbolic
// links followed before any lexical cleaning, so "link/.." is the parent of the link's target, as
// the kernel takes it, and not removed as written; the result is then made absolute. A folder that
// does not exist is resolved as far as it exists and the rest joined as written; folderExists then
// says false. The resolved file, the resolved folder and the base name, is inside dir when it is dir
// or below dir resolved the same way, or when the resolved folder or one above it is dir itself
// (os.SameFile, which also sees through a difference of case on a file system that ignores case);
// then ErrInsideFolder. A base name of "." or "..", or a path ending in a separator, is
// ErrNotAFileName. The caller writes to resolved, so the path checked is the path written; links
// are resolved at the time of the call, and one changed after it is not seen.
func ResolveBeside(path, dir string) (resolved string, folderExists bool, err error) {
	if path == "" || os.IsPathSeparator(path[len(path)-1]) {
		return "", false, ErrNotAFileName
	}
	folder, base := ".", path
	if i := lastSeparator(path); i >= 0 {
		folder, base = path[:i], path[i+1:]
		if i <= len(filepath.VolumeName(path)) { // the separator of the root: "/x", `C:\x`
			folder = path[:i+1]
		}
	}
	if base == "." || base == ".." {
		return "", false, ErrNotAFileName
	}
	rf, folderExists := resolveExisting(folder)
	resolved = filepath.Join(rf, base)
	rd, _ := resolveExisting(dir)
	if within(resolved, rd) {
		return resolved, folderExists, ErrInsideFolder
	}
	if dst, err := os.Stat(dir); err == nil {
		for a := rf; ; {
			if st, err := os.Stat(a); err == nil && os.SameFile(st, dst) {
				return resolved, folderExists, ErrInsideFolder
			}
			up := filepath.Dir(a)
			if up == a {
				break
			}
			a = up
		}
	}
	return resolved, folderExists, nil
}

// WithinFolder reports whether path, resolved as [ResolveBeside] resolves it, is dir itself or
// inside it.
func WithinFolder(path, dir string) bool {
	_, _, err := ResolveBeside(path, dir)
	return errors.Is(err, ErrInsideFolder)
}

// lastSeparator returns the index of the last path separator in p, or -1.
func lastSeparator(p string) int {
	for i := len(p) - 1; i >= 0; i-- {
		if os.IsPathSeparator(p[i]) {
			return i
		}
	}
	return -1
}

// resolveExisting returns p, as written, with its symbolic links followed by the file system
// (filepath.EvalSymlinks, which resolves each link before a ".." after it), made absolute. When p
// does not exist, its longest existing prefix of whole components is resolved and the rest joined
// to it as written (lexically), and exists is false.
func resolveExisting(p string) (resolved string, exists bool) {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		if a, err := filepath.Abs(r); err == nil {
			return a, true
		}
	}
	i := lastSeparator(p)
	for i >= 0 && i > len(filepath.VolumeName(p)) && os.IsPathSeparator(p[i-1]) {
		i-- // a doubled separator
	}
	if i < 0 {
		a, _ := filepath.Abs(p)
		return a, false
	}
	head, tail := p[:i], p[i+1:]
	if i <= len(filepath.VolumeName(p)) {
		head = p[:i+1] // the root
		if head == p {
			a, _ := filepath.Abs(p)
			return a, false
		}
	}
	r, _ := resolveExisting(head)
	return filepath.Join(r, tail), false
}

// within reports whether the absolute, clean path p is dir or below it, as written.
func within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
