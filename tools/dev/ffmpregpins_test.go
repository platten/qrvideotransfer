package main

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFfmpregPinsTask: the ffmpreg-pins task downloads every download pin (kind file) of a pins
// file into -dir, over https, with fetchHashed, and prints each one's URL, SHA-256 and size; it
// fetches nothing else (no git source, no image), executes nothing, and writes nothing but those
// files. The server is local (httptest); no test touches the network.
func TestFfmpregPinsTask(t *testing.T) {
	bodies := map[string][]byte{"/a.tar.gz": []byte("archive a"), "/lame/download": []byte("lame archive")}
	var got []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.Path)
		b, ok := bodies[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
	defer srv.Close()
	pins := "img image v1 example.org/img sha256:" + unpinned + " waits on the owner\n" +
		"a file 1 " + srv.URL + "/a.tar.gz " + unpinned + " first fetch, no upstream checksum\n" +
		"src git-tag v1 " + srv.URL + "/src.git " + unpinned + "\n" +
		"lame file 4.0 " + srv.URL + "/lame/download " + strings.Repeat("0", 64) + " first fetch, no upstream checksum\n"
	p, err := parsePins([]byte(pins))
	if err != nil {
		t.Fatal(err)
	}
	root, dir := t.TempDir(), t.TempDir()
	var out strings.Builder
	if err := fetchPinnedTarballs(srv.Client(), p, dir, root, &out, 0); err != nil {
		t.Fatal(err)
	}
	var want strings.Builder
	for _, e := range []struct{ name, path string }{{"a", "/a.tar.gz"}, {"lame", "/lame/download"}} {
		b := bodies[e.path]
		fmt.Fprintf(&want, "%s %s sha256=%x size=%d\n", e.name, srv.URL+e.path, sha256.Sum256(b), len(b))
		f, err := os.ReadFile(filepath.Join(dir, e.name+".tar.gz"))
		if err != nil || string(f) != string(b) {
			t.Errorf("%s.tar.gz: %q, %v; want the served bytes", e.name, f, err)
		}
	}
	if out.String() != want.String() {
		t.Errorf("printed:\n%s\nwant:\n%s", out.String(), want.String())
	}
	if strings.Join(got, ",") != "/a.tar.gz,/lame/download" {
		t.Errorf("fetched %q, want the two download pins only", got)
	}
	if es, _ := os.ReadDir(dir); len(es) != 2 {
		t.Errorf("-dir holds %d entries, want the two downloads", len(es))
	}
	if es, _ := os.ReadDir(root); len(es) != 0 {
		t.Errorf("the module root gained %d entries", len(es))
	}
}

// TestFfmpregPinsTaskRefusals: the task needs -dir, refuses a -dir inside the module root (it must
// never write into the repository), refuses a download over plain http, and fails on a server
// error.
func TestFfmpregPinsTaskRefusals(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	root := t.TempDir()
	p, err := parsePins([]byte("a file 1 " + srv.URL + "/a.tar.gz " + unpinned + " first fetch, no upstream checksum\n"))
	if err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{
		"empty":   "",
		"root":    root,
		"inside":  filepath.Join(root, "tools", "ffmpreg"),
		"dotdot":  filepath.Join(root, "x", ".."),
		"missing": filepath.Join(root, "new", "deeper"),
	} {
		want := "inside the repository"
		if dir == "" {
			want = "-dir is required"
		}
		if err := fetchPinnedTarballs(srv.Client(), p, dir, root, &strings.Builder{}, 0); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: -dir %q gave %v, want a refusal: %s", name, dir, err, want)
		}
	}
	if es, _ := os.ReadDir(root); len(es) != 0 {
		t.Errorf("a refused run wrote into the module root: %d entries", len(es))
	}
	if err := fetchPinnedTarballs(srv.Client(), p, t.TempDir(), root, &strings.Builder{}, 0); err == nil ||
		!strings.Contains(err.Error(), "404") {
		t.Errorf("a 404 gave %v", err)
	}
	plain, err := parsePins([]byte("a file 1 http://example.invalid/a.tar.gz " + unpinned + " first fetch, no upstream checksum\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := fetchPinnedTarballs(srv.Client(), plain, t.TempDir(), root, &strings.Builder{}, 0); err == nil ||
		!strings.Contains(err.Error(), "https") {
		t.Errorf("a plain-http pin gave %v", err)
	}
}

// TestFetchHashed: fetchHashed returns the body and its SHA-256, with fetchVerified's size cap, and
// fetchVerified still refuses a body whose SHA-256 is not the pinned one.
func TestFetchHashed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("body")) }))
	defer srv.Close()
	b, sum, err := fetchHashed(srv.Client(), srv.URL, 0)
	if err != nil || string(b) != "body" || sum != fmt.Sprintf("%x", sha256.Sum256([]byte("body"))) {
		t.Fatalf("fetchHashed = %q, %s, %v", b, sum, err)
	}
	if _, err := fetchVerified(srv.Client(), srv.URL, strings.Repeat("0", 64), 0); err == nil {
		t.Error("fetchVerified accepted a wrong SHA-256")
	}
	if _, err := fetchVerified(srv.Client(), srv.URL, sum, 0); err != nil {
		t.Errorf("fetchVerified refused the right SHA-256: %v", err)
	}
}
