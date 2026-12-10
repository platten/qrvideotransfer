package main

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// These tests never reach a real host, whatever fetch-notice's code does (a stub or a mutant): every
// request goes through a client whose Transport is a refusingTransport, which refuses and counts
// every request, or a localOnlyTransport, which passes only requests to the test's own httptest
// server and refuses and counts every other. A URL that must be refused is checked to have made no
// request at all. The client is fetch-notice's only route to the network: there is no package-level
// client, and only fetchNoticeTask builds a real one. That structure is what keeps these tests
// offline.

// noticeTestCommit is a well-formed commit for the URL cases.
const noticeTestCommit = "161b3195fc2558d2b1ba3eb9ffae3b2b47407623"

// refusingTransport refuses every request and counts them.
type refusingTransport struct{ calls int }

func (r *refusingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r.calls++
	return nil, errors.New("refusingTransport: no request may leave the test")
}

// localOnlyTransport passes requests to host (an httptest server's) to next and refuses and counts
// every other.
type localOnlyTransport struct {
	host    string
	next    http.RoundTripper
	refused int
}

func (l *localOnlyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "http" || req.URL.Host != l.host {
		l.refused++
		return nil, errors.New("localOnlyTransport: " + req.URL.Host + " is not the test server")
	}
	return l.next.RoundTrip(req)
}

// TestCheckNoticeURL: fetch-notice accepts only https, only raw.githubusercontent.com, and only a
// full 40-hex commit after the repository.
func TestCheckNoticeURL(t *testing.T) {
	good := noticeURL("WebAssembly/wasi-libc", noticeTestCommit, "libc-top-half/musl/COPYRIGHT")
	if good != "https://raw.githubusercontent.com/WebAssembly/wasi-libc/"+noticeTestCommit+"/libc-top-half/musl/COPYRIGHT" {
		t.Fatalf("noticeURL = %s", good)
	}
	if err := checkNoticeURL(good); err != nil {
		t.Fatalf("a good URL: %v", err)
	}
	for name, u := range map[string]string{
		"http":           strings.Replace(good, "https://", "http://", 1),
		"other host":     strings.Replace(good, "raw.githubusercontent.com", "example.com", 1),
		"host suffix":    strings.Replace(good, "raw.githubusercontent.com", "raw.githubusercontent.com.example.com", 1),
		"host prefix":    strings.Replace(good, "raw.githubusercontent.com", "evilraw.githubusercontent.com", 1),
		"github.com":     strings.Replace(good, "raw.githubusercontent.com", "github.com", 1),
		"port":           strings.Replace(good, "raw.githubusercontent.com", "raw.githubusercontent.com:8443", 1),
		"user":           strings.Replace(good, "https://", "https://u@", 1),
		"query":          good + "?x=1",
		"fragment":       good + "#x",
		"branch":         strings.Replace(good, noticeTestCommit, "main", 1),
		"tag":            strings.Replace(good, noticeTestCommit, "wasi-sdk-33", 1),
		"short commit":   strings.Replace(good, noticeTestCommit, noticeTestCommit[:39], 1),
		"long commit":    strings.Replace(good, noticeTestCommit, noticeTestCommit+"0", 1),
		"upper commit":   strings.Replace(good, noticeTestCommit, strings.ToUpper(noticeTestCommit), 1),
		"non-hex commit": strings.Replace(good, noticeTestCommit, "g"+noticeTestCommit[1:], 1),
		"commit first":   "https://raw.githubusercontent.com/" + noticeTestCommit + "/WebAssembly/wasi-libc/LICENSE-MIT",
		"no path":        "https://raw.githubusercontent.com/WebAssembly/wasi-libc/" + noticeTestCommit,
		"dot dot":        "https://raw.githubusercontent.com/WebAssembly/wasi-libc/" + noticeTestCommit + "/../x",
		"empty segment":  "https://raw.githubusercontent.com/WebAssembly//" + noticeTestCommit + "/x",
	} {
		if err := checkNoticeURL(u); err == nil {
			t.Errorf("%s: %s was accepted", name, u)
		}
		// fetchNotice checks the URL before it fetches anything: no request is made.
		rt := &refusingTransport{}
		c := noticeClient()
		c.Transport = rt
		if err := fetchNotice(c, u, "", &bytes.Buffer{}, 0); err == nil {
			t.Errorf("%s: fetchNotice accepted %s", name, u)
		}
		if rt.calls != 0 {
			t.Errorf("%s: fetchNotice made %d requests for a refused URL", name, rt.calls)
		}
	}
}

// TestFetchNoticeCapAndRedirect: fetch-notice prints the SHA-256, the size and the URL and writes
// -o; it accepts a notice of exactly noticeFetchCap bytes, refuses one byte more, and follows no
// redirect.
func TestFetchNoticeCapAndRedirect(t *testing.T) {
	if noticeFetchCap != 1<<20 {
		t.Errorf("noticeFetchCap = %d, want 1 MiB", noticeFetchCap)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cap":
			_, _ = w.Write(bytes.Repeat([]byte("a"), noticeFetchCap))
		case "/over":
			_, _ = w.Write(bytes.Repeat([]byte("a"), noticeFetchCap+1))
		case "/moved":
			http.Redirect(w, r, "/notice", http.StatusFound)
		case "/notice":
			_, _ = w.Write([]byte("notice\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := noticeClient()
	local := &localOnlyTransport{host: strings.TrimPrefix(srv.URL, "http://"), next: srv.Client().Transport}
	c.Transport = local
	defer func() {
		if local.refused != 0 {
			t.Errorf("%d requests went to another host than the test server", local.refused)
		}
	}()

	out := filepath.Join(t.TempDir(), "sub", "LICENSE")
	var buf bytes.Buffer
	if err := fetchNoticeUnchecked(c, srv.URL+"/notice", out, &buf, 0); err != nil {
		t.Fatal(err)
	}
	want := sha256Hex([]byte("notice\n")) + "  7  " + srv.URL + "/notice\n"
	if buf.String() != want {
		t.Errorf("printed %q, want %q", buf.String(), want)
	}
	if b, err := os.ReadFile(out); err != nil || string(b) != "notice\n" {
		t.Errorf("-o wrote %q, %v", b, err)
	}

	buf.Reset()
	if err := fetchNoticeUnchecked(c, srv.URL+"/cap", "", &buf, 0); err != nil {
		t.Errorf("a notice of exactly the cap: %v", err)
	} else if !strings.Contains(buf.String(), "  "+strconv.Itoa(noticeFetchCap)+"  ") {
		t.Errorf("printed %q", buf.String())
	}
	if err := fetchNoticeUnchecked(c, srv.URL+"/over", "", &bytes.Buffer{}, 0); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("one byte over the cap: %v", err)
	}
	if err := fetchNoticeUnchecked(c, srv.URL+"/moved", "", &bytes.Buffer{}, 0); err == nil || !strings.Contains(err.Error(), "302") {
		t.Errorf("a redirect: %v, want it refused", err)
	}
	if err := fetchNoticeUnchecked(c, srv.URL+"/absent", "", &bytes.Buffer{}, 0); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("an absent file: %v, want a 404", err)
	}
}
