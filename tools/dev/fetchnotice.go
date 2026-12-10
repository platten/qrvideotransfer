package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The fetch-notice task fetches one licence notice that no pins entry covers (the wasi-sdk-33
// runtime's, at the commits wasi-sdk's wasi-sdk-33 tag pins as submodules) so that its SHA-256 can
// be recorded in engineNotices: one file, from raw.githubusercontent.com at a full commit, over
// https, following no redirect, at most noticeFetchCap bytes. It prints "<sha256>  <bytes>  <url>"
// and, with -o, writes the file. Only the task's entry point builds a real client; the tests inject
// their own.

// noticeFetchHost is the one host fetch-notice fetches from.
const noticeFetchHost = "raw.githubusercontent.com"

// noticeFetchCap is the largest notice fetch-notice accepts.
const noticeFetchCap = 1 << 20

// noticeURL is a notice's URL on noticeFetchHost: the repository (owner/name), the commit and the
// file's path in it.
func noticeURL(repo, commit, path string) string {
	return "https://" + noticeFetchHost + "/" + repo + "/" + commit + "/" + path
}

// isCommit reports whether s is a full git commit: 40 lower-case hex digits.
func isCommit(s string) bool {
	return len(s) == 40 && strings.Trim(s, "0123456789abcdef") == ""
}

// checkNoticeURL accepts only https://raw.githubusercontent.com/<owner>/<repo>/<40-hex commit>/<path>,
// with no port, user, query or fragment, and no empty, . or .. path segment.
func checkNoticeURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	switch {
	case u.Scheme != "https":
		return fmt.Errorf("%s: https only", raw)
	case u.Host != noticeFetchHost:
		return fmt.Errorf("%s: only %s", raw, noticeFetchHost)
	case u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "":
		return fmt.Errorf("%s: no user, query or fragment", raw)
	}
	segs := strings.Split(strings.TrimPrefix(u.EscapedPath(), "/"), "/")
	if len(segs) < 4 {
		return fmt.Errorf("%s: want /<owner>/<repo>/<commit>/<path>", raw)
	}
	for _, s := range segs {
		if s == "" || s == "." || s == ".." {
			return fmt.Errorf("%s: empty, . or .. path segment", raw)
		}
	}
	if !isCommit(segs[2]) {
		return fmt.Errorf("%s: %q is not a full commit (40 lower-case hex digits)", raw, segs[2])
	}
	return nil
}

// noticeClient follows no redirect: a redirect's response is returned as is, which fetchCapped
// refuses as not 200 OK.
func noticeClient() *http.Client {
	return &http.Client{
		Timeout:       2 * time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// fetchNotice checks u (checkNoticeURL) before any request, then fetches it with c.
func fetchNotice(c *http.Client, u, out string, w io.Writer, delay time.Duration) error {
	if err := checkNoticeURL(u); err != nil {
		return err
	}
	return fetchNoticeUnchecked(c, u, out, w, delay)
}

// fetchNoticeUnchecked fetches u with c (fetchCapped, at most noticeFetchCap bytes), prints
// "<sha256>  <bytes>  <url>" to w and, when out is not "", writes the file there. Tests call it
// with their httptest server's URL.
func fetchNoticeUnchecked(c *http.Client, u, out string, w io.Writer, delay time.Duration) error {
	b, err := fetchCapped(c, u, noticeFetchCap, delay)
	if err != nil {
		return err
	}
	if out != "" {
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(out, b, 0o644); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintf(w, "%s  %d  %s\n", sha256Hex(b), len(b), u)
	return err
}

// fetchNoticeTask is the fetch-notice task.
func fetchNoticeTask(args []string) error {
	fs := newFlags("fetch-notice")
	u := fs.String("url", "", "https://"+noticeFetchHost+"/<owner>/<repo>/<40-hex commit>/<path> (required)")
	out := fs.String("o", "", "file to write the notice to (default: print its SHA-256, size and URL only)")
	_ = fs.Parse(args) // ExitOnError: never returns an error
	if *u == "" || fs.NArg() != 0 {
		return errors.New("usage: fetch-notice -url <url> [-o file]")
	}
	return fetchNotice(noticeClient(), *u, *out, os.Stdout, 5*time.Second)
}
