package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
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
		"lame file 4.0 " + srv.URL + "/lame/download " + unpinned + " first fetch, no upstream checksum\n"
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
	if err := os.Mkdir(filepath.Join(root, "tools"), 0o755); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"empty":   "",
		"root":    root,
		"inside":  filepath.Join(root, "tools", "ffmpreg"),
		"dotdot":  filepath.Join(root, "x", ".."),
		"missing": filepath.Join(root, "new", "deeper"),
	}
	// The link cases need a symbolic link, which a Windows host without the privilege cannot make;
	// there they skip, on the failure itself, and every other case still runs.
	link := filepath.Join(t.TempDir(), "link") // outside the root, pointing into it
	linkErr := os.Symlink(filepath.Join(root, "tools"), link)
	if linkErr == nil {
		cases["link"], cases["under"] = link, filepath.Join(link, "new")
	} else {
		for _, name := range []string{"link", "under"} {
			t.Run(name, func(t *testing.T) { t.Skipf("no symbolic links here: %v", linkErr) })
		}
	}
	for name, dir := range cases {
		t.Run(name, func(t *testing.T) {
			want := "inside the repository"
			if dir == "" {
				want = "-dir is required"
			}
			if err := fetchPinnedTarballs(srv.Client(), p, dir, root, &strings.Builder{}, 0); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("-dir %q gave %v, want a refusal: %s", dir, err, want)
			}
		})
	}
	if es, _ := os.ReadDir(root); len(es) != 1 {
		t.Errorf("a refused run wrote into the module root: %d entries", len(es))
	}
	if es, _ := os.ReadDir(filepath.Join(root, "tools")); len(es) != 0 {
		t.Errorf("a refused run wrote through the link: %d entries", len(es))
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

// TestFfmpregPinsUpstreamChecksum: a download pin whose note names checksum=<url> has that file
// fetched after the tarball, its first SHA-256 read, and "<name> upstream-sha256=<hex> match" or
// "... MISMATCH" printed; a mismatch, or a checksum file with no SHA-256 in it, fails the task. The
// checksum file is written nowhere.
func TestFfmpregPinsUpstreamChecksum(t *testing.T) {
	body := []byte("binaryen archive")
	sum := fmt.Sprintf("%x", sha256.Sum256(body))
	for _, c := range []struct {
		name, checksum, want string
		ok                   bool
	}{
		{"match", sum + "  b.tar.gz\n", "b upstream-sha256=" + sum + " match\n", true},
		{"other name", sum + "  binaryen-version_132-x86_64-linux.tar.gz\n", "", false},
		{"match-upper", strings.ToUpper(sum) + " *b.tar.gz\n", "b upstream-sha256=" + sum + " match\n", true},
		{"mismatch", strings.Repeat("ab", 32) + "  b.tar.gz\n", "b upstream-sha256=" + strings.Repeat("ab", 32) + " MISMATCH\n", false},
		{"malformed", "<html>not a checksum</html>\n", "", false},
		{"short", sum[:40] + "  b.tar.gz\n", "", false},
		{"oversize", sum + "  b.tar.gz\n" + strings.Repeat("x", maxChecksums), "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/b.tar.gz":
					_, _ = w.Write(body)
				case "/b.tar.gz.sha256":
					_, _ = w.Write([]byte(c.checksum))
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			p, err := parsePins([]byte("b file 1 " + srv.URL + "/b.tar.gz " + unpinned + " checksum=" + srv.URL + "/b.tar.gz.sha256 upstream publishes a .sha256 asset\n"))
			if err != nil {
				t.Fatal(err)
			}
			if len(p) != 1 || p[0].checksum != srv.URL+"/b.tar.gz.sha256" {
				t.Fatalf("parsed %+v, want the checksum URL", p)
			}
			dir := t.TempDir()
			var out strings.Builder
			err = fetchPinnedTarballs(srv.Client(), p, dir, t.TempDir(), &out, 0)
			if (err == nil) != c.ok {
				t.Errorf("error %v, want success %v", err, c.ok)
			}
			first := fmt.Sprintf("b %s/b.tar.gz sha256=%s size=%d\n", srv.URL, sum, len(body))
			if out.String() != first+c.want {
				t.Errorf("printed:\n%s\nwant:\n%s", out.String(), first+c.want)
			}
			if es, _ := os.ReadDir(dir); len(es) != 1 {
				t.Errorf("-dir holds %d entries, want the tarball only", len(es))
			}
		})
	}
}

// TestFfmpregPinsOnlyAndPin: -only limits the downloads fetched to those named; a download whose
// pin is already recorded (a hash upstream names, such as opus's model) is compared with it, printing
// "<name> pin=<hex> match" or "MISMATCH", and a mismatch fails the task.
func TestFfmpregPinsOnlyAndPin(t *testing.T) {
	body := []byte("model")
	sum := fmt.Sprintf("%x", sha256.Sum256(body))
	var got []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.Path)
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	for _, c := range []struct {
		name, pin, want string
		ok              bool
	}{
		{"match", sum, "m pin=" + sum + " match\n", true},
		{"mismatch", strings.Repeat("cd", 32), "m pin=" + strings.Repeat("cd", 32) + " MISMATCH\n", false},
		{"placeholder", unpinned, "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			got = nil
			p, err := parsePins([]byte("big file 1 " + srv.URL + "/big.tar.gz " + unpinned + " first fetch, no upstream checksum\n" +
				"m file 1 " + srv.URL + "/m.tar.gz " + c.pin + " hash named upstream\n"))
			if err != nil {
				t.Fatal(err)
			}
			var out strings.Builder
			err = fetchPinnedTarballsOnly(srv.Client(), p, []string{"m"}, t.TempDir(), t.TempDir(), &out, 0)
			if (err == nil) != c.ok {
				t.Errorf("error %v, want success %v", err, c.ok)
			}
			first := fmt.Sprintf("m %s/m.tar.gz sha256=%s size=%d\n", srv.URL, sum, len(body))
			if out.String() != first+c.want {
				t.Errorf("printed:\n%s\nwant:\n%s", out.String(), first+c.want)
			}
			if strings.Join(got, ",") != "/m.tar.gz" {
				t.Errorf("fetched %q, want /m.tar.gz only", got)
			}
		})
	}
	p, _ := parsePins([]byte("m file 1 " + srv.URL + "/m.tar.gz " + unpinned + " x\n"))
	if err := fetchPinnedTarballsOnly(srv.Client(), p, []string{"zz"}, t.TempDir(), t.TempDir(), &strings.Builder{}, 0); err == nil {
		t.Error("-only naming no download was accepted")
	}
}

// TestFfmpregRedirectsHTTPSOnly: ffmpreg-pins' client follows a redirect only to https, and
// fetch-sources.sh's curl is restricted the same way (--proto-redir).
func TestFfmpregRedirectsHTTPSOnly(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("x")) }))
	defer plain.Close()
	var self string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/to-http":
			http.Redirect(w, r, plain.URL+"/f", http.StatusFound)
		case "/to-https":
			http.Redirect(w, r, self+"/f", http.StatusFound)
		default:
			_, _ = w.Write([]byte("x"))
		}
	}))
	defer srv.Close()
	self = srv.URL
	c := ffmpregClient()
	c.Transport = srv.Client().Transport
	if _, _, err := fetchHashed(c, srv.URL+"/to-http", 0); err == nil || !strings.Contains(err.Error(), "https") {
		t.Errorf("a redirect to http gave %v, want a refusal", err)
	}
	if _, _, err := fetchHashed(c, srv.URL+"/to-https", 0); err != nil {
		t.Errorf("a redirect to https gave %v", err)
	}
	b, err := os.ReadFile(filepath.Join(ffmpregDir, "fetch-sources.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "curl --proto '=https' --proto-redir '=https' ") {
		t.Error("fetch-sources.sh's curl does not restrict redirects to https")
	}
}

// TestFetchCaps: fetchCapped refuses a body over its limit rather than truncating it, at the limit
// and one byte over, for the asset cap fetchHashed uses and the checksum-file cap.
func TestFetchCaps(t *testing.T) {
	var size int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte("a"), size))
	}))
	defer srv.Close()
	for _, limit := range []int64{16, maxChecksums} {
		size = int(limit)
		if b, err := fetchCapped(srv.Client(), srv.URL, limit, 0); err != nil || int64(len(b)) != limit {
			t.Errorf("limit %d: a body of the limit gave %d bytes, %v", limit, len(b), err)
		}
		size = int(limit) + 1
		if b, err := fetchCapped(srv.Client(), srv.URL, limit, 0); err == nil {
			t.Errorf("limit %d: a body one byte over was accepted (%d bytes)", limit, len(b))
		}
	}
	if fetchHashedCap != maxAsset {
		t.Errorf("fetchHashed's cap is %d, want maxAsset", fetchHashedCap)
	}
	// The checksum-file path refuses an oversize file rather than reading its head.
	size = maxChecksums + 1
	if _, err := upstreamSHA256(srv.Client(), srv.URL+"/x.sha256", "x", 0); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("an oversize checksum file gave %v", err)
	}
}

// TestFetchCappedStopsReading: a body far over the cap is refused without being read whole (review
// addendum g2): the server counts the bytes the client took, which stay far under the body's size.
// fetchHashed's own cap is fetchHashedCap, pinned to maxAsset by TestFetchCaps (g1).
func TestFetchCappedStopsReading(t *testing.T) {
	const body = 256 << 20
	var sent atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(body))
		chunk := bytes.Repeat([]byte("a"), 64<<10)
		for sent.Load() < body {
			n, err := w.Write(chunk)
			sent.Add(int64(n))
			if err != nil {
				return
			}
		}
	}))
	defer srv.Close()
	if _, err := fetchCapped(srv.Client(), srv.URL, 16, 0); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("a %d-byte body under a 16-byte cap gave %v", body, err)
	}
	srv.CloseClientConnections()
	if n := sent.Load(); n >= body/2 {
		t.Errorf("the client read %d of the body's %d bytes before refusing it", n, body)
	}
}

// TestUpstreamSHA256Name: a checksum file listing several files gives the SHA-256 listed for the
// download's own file name; a lone hash (binaryen's .sha256 form, "<hex>  <name>" or "<hex>") is
// taken when it names that file or no file; another file's line is not taken.
func TestUpstreamSHA256Name(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
	defer srv.Close()
	for _, c := range []struct {
		body, want string
		ok         bool
	}{
		{a + "  other.tar.gz\n" + b + "  x.tar.gz\n", b, true},
		{a + " *x.tar.gz\n", a, true},
		{a + "\n", a, true},
		{a + "  other.tar.gz\n", "", false},
		{"SHA256 (x.tar.gz) = " + b + "\n", b, true},
	} {
		body = c.body
		got, err := upstreamSHA256(srv.Client(), srv.URL+"/s", "x.tar.gz", 0)
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("%q: %q, %v; want %q ok %v", c.body, got, err, c.want, c.ok)
		}
	}
}

// TestParsePinsNames: a pins name is lower-case letters, digits and hyphens, since it becomes a
// file name.
func TestParsePinsNames(t *testing.T) {
	for _, n := range []string{"../x", "a/b", "A", "-x", "x.y", ".."} {
		if _, err := parsePins([]byte(n + " file 1 https://x/a " + unpinned + "\n")); err == nil {
			t.Errorf("name %q was accepted", n)
		}
	}
	if _, err := parsePins([]byte("opus-model file 1 https://x/a " + unpinned + "\n")); err != nil {
		t.Errorf("opus-model was refused: %v", err)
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
