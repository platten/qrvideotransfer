package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

// Stubs for TestCheckNoticeURL and TestFetchNoticeCapAndRedirect, which fail against them: no URL
// rule, the default redirect policy, a release asset's cap and no -o. The fetch-notice task replaces
// them.

const noticeFetchCap = maxAsset

func noticeURL(repo, commit, path string) string {
	return "https://raw.githubusercontent.com/" + repo + "/" + commit + "/" + path
}

func checkNoticeURL(string) error { return nil }

func noticeClient() *http.Client { return &http.Client{} }

func fetchNotice(c *http.Client, u, out string, w io.Writer, delay time.Duration) error {
	return fetchNoticeUnchecked(c, u, out, w, delay)
}

func fetchNoticeUnchecked(c *http.Client, u, _ string, w io.Writer, delay time.Duration) error {
	b, err := fetchCapped(c, u, noticeFetchCap, delay)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s  %d  %s\n", sha256Hex(b), len(b), u)
	return err
}

var _ = os.Stdout
