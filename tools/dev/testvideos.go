package main

import "path/filepath"

// testVideosRuns returns the `go test` invocation that regenerates the synthetic "as filmed" clips
// (DESIGN.md section 15, test videos) through the root package's TestTestVideosRegenerate: with out
// empty, it rewrites the committed clips of testdata/testvideos and their manifest; otherwise it
// writes every clip, committed or generated at test time, to out and checks each against the
// manifest.
func testVideosRuns(tags, out string) []string {
	args := goTest(tags, "-count=1", "-timeout=60m", "-run", "^TestTestVideosRegenerate$", ".", "-args")
	if out == "" {
		return append(args, "-update-testvideos")
	}
	return append(args, "-testvideos-out", out)
}

// testVideos regenerates the synthetic clips, or with -o writes them all to a folder.
func testVideos(args []string) error {
	fs := newFlags("testvideos")
	out := fs.String("o", "", "write every clip, committed or generated at test time, to this folder and check it against the manifest, instead of regenerating the committed clips")
	_ = fs.Parse(args) // ExitOnError: never returns an error
	tags, err := releaseTags()
	if err != nil {
		return err
	}
	dir := ""
	if *out != "" {
		if dir, err = filepath.Abs(*out); err != nil {
			return err
		}
	}
	return run([]string{"CGO_ENABLED=0"}, "go", testVideosRuns(tags, dir)...)
}
