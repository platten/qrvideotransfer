package main

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// TestFfmpregBuildShNormalisesGzip: the vendored build_ffmpeg.sh compresses the module with gzip -9
// without -n, so the .gz the container yields carries a time and a name, and two builds of the same
// module differ (M8's engine swap). build.sh recompresses its output with gzip -9n: the header has
// time 0 and no file name, and the decompressed module is unchanged.
//
// build.sh runs from a copy in a temporary repository, beside a stub fetch-sources.sh that writes
// empty archives (so nothing is fetched or checked) and empty build scripts, with a fake docker
// first on PATH whose cp yields a .gz with a time and a name. build.sh itself is unchanged by the
// test.
func TestFfmpregBuildShNormalisesGzip(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("build.sh is a POSIX shell script")
	}
	if _, err := exec.LookPath("gzip"); err != nil {
		t.Skip("no gzip here")
	}
	src, err := os.ReadFile(filepath.Join(ffmpregDir, "build.sh"))
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	here := filepath.Join(repo, "tools", "ffmpreg")
	if err := os.MkdirAll(here, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(dir, name, content string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(here, "build.sh", string(src), 0o755)
	// The stub writes every archive build.sh copies into the build context into -o.
	write(here, "fetch-sources.sh", "#!/bin/sh\nset -eu\n[ \"$1\" = -o ]\nmkdir -p \"$2\"\n"+
		"for n in binaryen zlib png x264 webp lame opus opus-model vpx aom ffmpeg; do : >\"$2/$n.tar.gz\"; done\n", 0o755)
	for _, f := range []string{"Dockerfile", "environ", "ffmpeg.patch", "install_binaryen.sh", "build_ffmpeg.sh"} {
		write(here, f, "", 0o644)
	}

	module := bytes.Repeat([]byte("\x00asm module bytes "), 4096)
	var gz bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&gz, gzip.BestCompression)
	zw.Name = "ffmpreg"
	zw.ModTime = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	_, _ = zw.Write(module)
	_ = zw.Close()
	fakeGz := filepath.Join(t.TempDir(), "yielded.gz")
	write(filepath.Dir(fakeGz), filepath.Base(fakeGz), gz.String(), 0o644)
	if b := gz.Bytes(); b[3]&0x08 == 0 || bytes.Equal(b[4:8], []byte{0, 0, 0, 0}) {
		t.Fatal("the fake .gz does not carry a name and a time")
	}

	stubs := t.TempDir()
	fake := "#!/bin/sh\ncase \"$1\" in\nbuild) exit 0 ;;\ncreate) echo fake-id ;;\ncp) cp \"$QRVT_FAKE_GZ\" \"$3\" ;;\nrm) exit 0 ;;\n*) exit 98 ;;\nesac\n"
	write(stubs, "docker", fake, 0o755)
	path := stubs + string(os.PathListSeparator) + "/usr/bin:/bin"
	// build.sh prefers podman: where the system has one, the same fake stands in for it, so that no
	// real container tool runs.
	if _, err := exec.LookPath("podman"); err == nil {
		write(stubs, "podman", fake, 0o755)
	}
	out := filepath.Join(t.TempDir(), "out")
	cmd := exec.Command("/bin/sh", filepath.Join(here, "build.sh"), "-o", out)
	cmd.Env = append(os.Environ(), "PATH="+path, "QRVT_FAKE_GZ="+fakeGz)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build.sh: %v\n%s", err, b)
	}
	got, err := os.ReadFile(filepath.Join(out, "ffmpreg.wasm.gz"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) < 10 || got[0] != 0x1f || got[1] != 0x8b {
		t.Fatalf("the output is not gzip: % x", got[:min(len(got), 10)])
	}
	if got[3]&0x08 != 0 {
		t.Error("the output's gzip header has the FNAME flag: it carries a file name")
	}
	if !bytes.Equal(got[4:8], []byte{0, 0, 0, 0}) {
		t.Errorf("the output's gzip header has mtime % x, want 0", got[4:8])
	}
	zr, err := gzip.NewReader(bytes.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(plain, module) {
		t.Error("the output decompresses to other bytes than the module the container yielded")
	}
	if es, _ := os.ReadDir(out); len(es) != 1 {
		t.Errorf("the output folder holds %d entries, want ffmpreg.wasm.gz alone", len(es))
	}
}
