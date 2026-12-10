package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// noticeRow matches a row of NOTICE's table of third-party components: four spaces, the library's
// name, then two or more spaces.
var noticeRow = regexp.MustCompile(`(?m)^    (\S+)  +\S`)

// TestEngineNotices: every licence notice in engineNotices is in the repository with its recorded
// SHA-256, under engineNoticeDir, which holds no other file; each comes from a pins entry and is for a
// library that NOTICE's table names; and every pins entry that NOTICE's table names has a notice.
// Only the rows marked addresses may hold an @, and NOTICE none; the walk already refuses any file
// in the folder that is not on the table.
func TestEngineNotices(t *testing.T) {
	root := filepath.Join("..", "..")
	notice, err := os.ReadFile(filepath.Join(root, "NOTICE"))
	if err != nil {
		t.Fatal(err)
	}
	var rows []string
	for _, m := range noticeRow.FindAllStringSubmatch(string(notice), -1) {
		rows = append(rows, m[1])
	}
	ps := readPins(t)
	pinned := func(name string) bool {
		return slices.ContainsFunc(ps, func(p ffmpregPin) bool { return p.name == name })
	}
	listed := map[string]bool{}
	covered := map[string]bool{}
	for _, n := range engineNotices {
		f := n.file()
		if listed[f] {
			t.Errorf("%s is listed twice", f)
		}
		listed[f] = true
		covered[n.pin] = true
		switch {
		case n.repo == "" && n.commit == "" && !pinned(n.pin):
			t.Errorf("%s: %s is not a pins entry", f, n.pin)
		case n.repo != "" || n.commit != "":
			// A notice no pins entry covers: fetched by fetch-notice at a full commit, into a folder
			// that is not a pins entry's.
			if pinned(n.pin) {
				t.Errorf("%s: %s is a pins entry; a row with a repository must not use a pins entry's folder", f, n.pin)
			}
			if err := checkNoticeURL(noticeURL(n.repo, n.commit, n.path)); err != nil {
				t.Errorf("%s: %v", f, err)
			}
		}
		if !slices.Contains(rows, n.notice) {
			t.Errorf("%s: NOTICE's table has no row %s", f, n.notice)
		}
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil {
			t.Error(err)
			continue
		}
		if got := sha256.Sum256(b); hex.EncodeToString(got[:]) != n.sha256 {
			t.Errorf("%s: SHA-256 %x, the table records %s; copy it again from its pinned source, unchanged", f, got, n.sha256)
		}
		// Only a table row marked addresses may hold an e-mail address, as upstream publishes it
		// (DESIGN.md section 12); a mark on a file without one is stale.
		switch at := bytes.Contains(b, []byte("@")); {
		case at && !n.addresses:
			t.Errorf("%s holds an @ but its table row does not allow e-mail addresses", f)
		case !at && n.addresses:
			t.Errorf("%s holds no @ but its table row allows e-mail addresses; drop the mark", f)
		}
	}
	if bytes.Contains(notice, []byte("@")) {
		t.Error("NOTICE holds an @: no e-mail address outside the table's upstream notices")
	}
	err = filepath.WalkDir(filepath.Join(root, filepath.FromSlash(engineNoticeDir)), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if rel = filepath.ToSlash(rel); !listed[rel] {
			t.Errorf("%s is not in engineNotices", rel)
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
	// The libraries linked into the module: the pins entries that NOTICE's table names (by the pins
	// name or with lib in front, in any case), less libpng, which is built but not linked.
	for _, p := range ps {
		if p.name == "png" || covered[p.name] {
			continue
		}
		if slices.ContainsFunc(rows, func(r string) bool { return strings.EqualFold(r, p.name) || strings.EqualFold(r, "lib"+p.name) }) {
			t.Errorf("NOTICE's table names %s, a pins entry, but engineNotices ships no notice for it", p.name)
		}
	}
}

// ijgCredit is NOTICE's credit to the Independent JPEG Group, which ffmpeg's LICENSE.md asks of a
// program distributed as an executable (its libjpeg-derived DCT files).
const ijgCredit = "This software is based in part on the work of the Independent JPEG Group."

// TestNoticeCreditsIJG: while the shipped copy of ffmpeg's LICENSE.md asks for the IJG credit,
// NOTICE carries it.
func TestNoticeCreditsIJG(t *testing.T) {
	root := filepath.Join("..", "..")
	lic, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(engineNoticeDir), "ffmpeg", "LICENSE.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(normalSpace(string(lic)), "you must credit the IJG") {
		t.Skip("ffmpeg's LICENSE.md no longer asks for the IJG credit")
	}
	notice, err := os.ReadFile(filepath.Join(root, "NOTICE"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(normalSpace(string(notice)), ijgCredit) {
		t.Errorf("NOTICE lacks %q, which ffmpeg's LICENSE.md asks for", ijgCredit)
	}
}

// ijgFiles are ffmpeg's files derived from libjpeg, which its LICENSE.md asks a distributor to
// credit and, if changed, to document.
var ijgFiles = []string{"libavcodec/jfdctfst.c", "libavcodec/jfdctint_template.c", "libavcodec/jrevdct.c"}

// noticeFfmpegFiles is NOTICE's sentence on ffmpeg's per-file notices and its IJG-derived files.
const noticeFfmpegFiles = "ffmpeg's files under MIT/X11/BSD-style licences carry their notices in the source " +
	"files themselves, which the hosted bundle and the written offer cover; its IJG-derived files " +
	"(libavcodec/jfdctfst.c, libavcodec/jfdctint_template.c and libavcodec/jrevdct.c) are used " +
	"unmodified from ffmpeg n5.1.10."

// patchFiles returns the files a git diff names, from its "diff --git a/<x> b/<y>" lines and its
// "--- a/<x>" and "+++ b/<y>" lines.
func patchFiles(patch []byte) []string {
	var fs []string
	for _, l := range lines(patch) {
		switch {
		case strings.HasPrefix(l, "diff --git "):
			for _, f := range strings.Fields(strings.TrimPrefix(l, "diff --git ")) {
				fs = append(fs, strings.TrimPrefix(strings.TrimPrefix(f, "a/"), "b/"))
			}
		case strings.HasPrefix(l, "--- a/"), strings.HasPrefix(l, "+++ b/"):
			fs = append(fs, strings.Fields(l[6:])[0])
		}
	}
	slices.Sort(fs)
	return slices.Compact(fs)
}

// TestNoticeFfmpegFiles: NOTICE says the IJG-derived files are used unmodified, which holds while
// tools/ffmpreg/ffmpeg.patch touches none of them, and says where ffmpeg's per-file notices are.
func TestNoticeFfmpegFiles(t *testing.T) {
	patch, err := os.ReadFile(filepath.Join(ffmpregDir, "ffmpeg.patch"))
	if err != nil {
		t.Fatal(err)
	}
	files := patchFiles(patch)
	if len(files) == 0 {
		t.Fatal("ffmpeg.patch names no file")
	}
	t.Logf("ffmpeg.patch touches %q", files)
	for _, f := range ijgFiles {
		if slices.Contains(files, f) {
			t.Errorf("ffmpeg.patch changes %s, an IJG-derived file: NOTICE must document the change, not call it unmodified", f)
		}
	}
	if got := patchFiles([]byte("diff --git a/x/y.c b/x/y.c\n--- a/x/y.c\n+++ b/x/y.c\n")); !slices.Equal(got, []string{"x/y.c"}) {
		t.Errorf("patchFiles = %q", got)
	}
	notice, err := os.ReadFile(filepath.Join("..", "..", "NOTICE"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(normalSpace(string(notice)), noticeFfmpegFiles) {
		t.Errorf("NOTICE lacks %q", noticeFfmpegFiles)
	}
}

// topBlock returns the top-level block key of a YAML text: its key line and the lines after it up
// to the next line that starts with neither a space nor #, or "" if there is no such key.
func topBlock(yaml, key string) string {
	ls := strings.SplitAfter(yaml, "\n")
	for i, l := range ls {
		if l != key+":\n" {
			continue
		}
		j := i + 1
		for j < len(ls) && (ls[j] == "\n" || strings.HasPrefix(ls[j], " ") || strings.HasPrefix(ls[j], "#")) {
			j++
		}
		return strings.Join(ls[i:j], "")
	}
	return ""
}

// engineNoticesShipped checks .goreleaser.yaml's text: the archives' files list every notice at its
// repository path, and the Linux packages' contents install every notice under engineNoticeDocDir.
func engineNoticesShipped(yaml string) error {
	archives, packages := topBlock(yaml, "archives"), topBlock(yaml, "nfpms")
	var errs []error
	for _, n := range engineNotices {
		if !strings.Contains(archives, "\n      - "+n.file()+"\n") {
			errs = append(errs, fmt.Errorf(".goreleaser.yaml's archives do not list %s in files", n.file()))
		}
		if !strings.Contains(packages, "\n      - src: "+n.file()+"\n        dst: "+n.docFile()+"\n") {
			errs = append(errs, fmt.Errorf(".goreleaser.yaml's packages do not install %s at %s", n.file(), n.docFile()))
		}
	}
	return errors.Join(errs...)
}

// TestGoreleaserShipsEngineNotices: every archive and every Linux package carries every engine
// licence notice; a configuration that drops one from either is refused.
func TestGoreleaserShipsEngineNotices(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", ".goreleaser.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	yaml := strings.ReplaceAll(string(b), "\r\n", "\n")
	if err := engineNoticesShipped(yaml); err != nil {
		t.Fatal(err)
	}
	n := engineNotices[len(engineNotices)-1]
	for name, old := range map[string]string{
		"archive": "      - " + n.file() + "\n",
		"package": "      - src: " + n.file() + "\n        dst: " + n.docFile() + "\n",
	} {
		if err := engineNoticesShipped(strings.Replace(yaml, old, "", 1)); err == nil {
			t.Errorf("%s: a configuration without %s passed", name, n.file())
		}
	}
	if topBlock("a:\n  b\n\n  # c\nd:\n", "a") != "a:\n  b\n\n  # c\n" || topBlock("a:\n", "x") != "" {
		t.Error("topBlock does not end a block at the next top-level key")
	}
}

// ignoredTags returns the entries of .goreleaser.yaml's git.ignore_tags list, unquoted.
func ignoredTags(yaml string) []string {
	var tags []string
	in := false
	for _, l := range strings.Split(topBlock(yaml, "git"), "\n") {
		switch {
		case l == "  ignore_tags:":
			in = true
		case in && strings.HasPrefix(l, "    - "):
			tags = append(tags, strings.Trim(strings.TrimSpace(strings.TrimPrefix(l, "    - ")), `"'`))
		case in && strings.TrimSpace(l) != "" && !strings.HasPrefix(strings.TrimSpace(l), "#"):
			in = false
		}
	}
	return tags
}

// TestGoreleaserIgnoresEngineTags: the engine-source tags are not version tags, and GoReleaser must
// not take one as the current or previous tag (a snapshot fails on "current tag is not semver").
// Its git.ignore_tags passes each entry to git describe as --exclude, a glob, but filters the tags
// pointing at a commit by exact name only (GoReleaser v2.20.2, internal/pipe/git/git.go getTag,
// getPreviousTag and filterOut), so the list holds both the glob engine-source-* and the current
// engine tag, engineSourceTag, by name.
func TestGoreleaserIgnoresEngineTags(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", ".goreleaser.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	got := ignoredTags(strings.ReplaceAll(string(b), "\r\n", "\n"))
	for _, want := range []string{"engine-source-*", engineSourceTag} {
		if !slices.Contains(got, want) {
			t.Errorf(".goreleaser.yaml's git.ignore_tags %q lacks %q", got, want)
		}
	}
	if g := ignoredTags("x: 1\ngit:\n  ignore_tags:\n    - \"a-*\"\n    - b\n  tag_sort: x\n    - c\nsnapshot:\n"); !slices.Equal(g, []string{"a-*", "b"}) {
		t.Errorf("ignoredTags = %q", g)
	}
}

// TestEngineNoticeSources ties each notice to its pinned source; rows fetched by fetch-notice, which
// no pins entry covers, are skipped (their SHA-256 in the table pins them). It needs the source bundle's
// archives (each pins entry's <name>.tar.gz, as fetch-sources.sh writes them), named by
// QRVT_ENGINE_NOTICE_SOURCES, and is skipped without it. Each archive must match its pin (a git
// input's archive= hash of the uncompressed tar, a download's own SHA-256), and each notice must be
// byte for byte the archive's file at its path below the archive's top folder.
func TestEngineNoticeSources(t *testing.T) {
	dir := os.Getenv("QRVT_ENGINE_NOTICE_SOURCES")
	if dir == "" {
		t.Skip("QRVT_ENGINE_NOTICE_SOURCES is not set: it names a folder holding the source bundle's <name>.tar.gz archives")
	}
	root := filepath.Join("..", "..")
	ps := readPins(t)
	byPin := map[string][]engineNotice{}
	for _, n := range engineNotices {
		if n.repo != "" {
			continue // fetched by fetch-notice, not in the source bundle; its SHA-256 pins it
		}
		byPin[n.pin] = append(byPin[n.pin], n)
	}
	for name, ns := range byPin {
		i := slices.IndexFunc(ps, func(p ffmpregPin) bool { return p.name == name })
		if i < 0 {
			t.Errorf("%s is not a pins entry", name)
			continue
		}
		var paths []string
		for _, n := range ns {
			paths = append(paths, n.path)
		}
		files, err := pinnedArchiveFiles(filepath.Join(dir, name+".tar.gz"), ps[i], paths)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		for _, n := range ns {
			want, ok := files[n.path]
			if !ok {
				t.Errorf("%s: the pinned archive has no %s", n.file(), n.path)
				continue
			}
			got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(n.file())))
			if err != nil {
				t.Error(err)
				continue
			}
			if !bytes.Equal(got, want) {
				t.Errorf("%s differs from %s in the pinned %s archive", n.file(), n.path, name)
			}
		}
	}
}

// pinnedArchiveFiles checks the archive at p against its pin and returns those of its regular files
// whose paths below the archive's top folder are in paths, by that path.
func pinnedArchiveFiles(p string, pin ffmpregPin, paths []string) (map[string][]byte, error) {
	gzBytes, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	gz, err := gzip.NewReader(bytes.NewReader(gzBytes))
	if err != nil {
		return nil, err
	}
	stream, err := io.ReadAll(gz)
	if err != nil {
		return nil, err
	}
	var got, want string
	switch pin.kind {
	case "file":
		h := sha256.Sum256(gzBytes)
		got, want = hex.EncodeToString(h[:]), pin.pin
	default:
		h := sha256.Sum256(stream)
		got, want = hex.EncodeToString(h[:]), pin.archive
	}
	if want == "" || got != want {
		return nil, fmt.Errorf("%s has SHA-256 %s, its pin records %q", p, got, want)
	}
	files := map[string][]byte{}
	tr := tar.NewReader(bytes.NewReader(stream))
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		_, rel, ok := strings.Cut(h.Name, "/")
		if !ok || !slices.Contains(paths, rel) {
			continue
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			return nil, err
		}
		files[rel] = b
	}
}
