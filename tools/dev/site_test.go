package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// siteFixture writes files (repository-relative path to content) into a new temporary repository
// and returns its root. docs/site and docs/guide always exist.
func siteFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{"docs/site", "docs/guide"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// siteBody converts one guide page, docs/guide/t.md, and returns its HTML page.
func siteBody(t *testing.T, md string) (string, error) {
	t.Helper()
	files, err := renderSite(siteFixture(t, map[string]string{"docs/guide/t.md": md}))
	if err != nil {
		return "", err
	}
	return string(files["guide/t.html"]), nil
}

// TestSiteConvertsTheRealDocs converts every page of docs/guide and docs/site, as they are in the
// repository: each must convert, with no refusal.
func TestSiteConvertsTheRealDocs(t *testing.T) {
	root := filepath.Join("..", "..")
	files, err := renderSite(root)
	if err != nil {
		t.Fatalf("the real docs do not convert: %v", err)
	}
	want := 1 // style.css
	for _, d := range []string{"docs/guide", "docs/site"} {
		mds, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(d), "*.md"))
		if err != nil {
			t.Fatal(err)
		}
		if len(mds) == 0 {
			t.Fatalf("no pages in %s", d)
		}
		want += len(mds)
	}
	if len(files) != want {
		t.Errorf("%d files, want %d", len(files), want)
	}
	for _, name := range []string{"index.html", "guide/index.html", "guide/limits.html", "guide/troubleshooting.html", "style.css"} {
		if files[name] == nil {
			t.Errorf("no %s", name)
		}
	}
	for name, b := range files {
		s := string(b)
		if name == "style.css" {
			continue
		}
		if !strings.Contains(s, "<h1 id=") {
			t.Errorf("%s has no title heading", name)
		}
		for _, bad := range []string{"<!--", "OWNER", ".md\"", ".md#", "](", "```"} {
			if strings.Contains(siteStripBlob(s), bad) {
				t.Errorf("%s contains %q", name, bad)
			}
		}
	}
	if !strings.Contains(string(files["guide/index.html"]), `href="limits.html"`) {
		t.Error("the guide's index does not link limits.html")
	}
	if !strings.Contains(string(files["guide/index.html"]), `href="`+siteBlob+`docs/DESIGN.md"`) {
		t.Error("the guide's index does not link DESIGN.md on GitHub")
	}
	if !strings.Contains(string(files["index.html"]), `href="guide/limits.html"`) {
		t.Error("the landing page does not link guide/limits.html")
	}
}

// siteStripBlob removes the GitHub blob links, whose targets keep their .md names.
func siteStripBlob(s string) string {
	var b strings.Builder
	for {
		i := strings.Index(s, siteBlob)
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		s = s[i:]
		if j := strings.IndexByte(s, '"'); j >= 0 {
			s = s[j:]
		} else {
			s = ""
		}
	}
}

// TestSiteConstructs: each supported construct converts as GitHub renders it.
func TestSiteConstructs(t *testing.T) {
	for _, c := range []struct {
		name, md string
		want     []string
	}{
		{"headings", "# Title\n\n## The camera's frame rate\n\n### Two\n\n### Two\n", []string{
			`<title>Title | qrvt</title>`, `<h1 id="title">Title</h1>`,
			`<h2 id="the-cameras-frame-rate">The camera&#39;s frame rate</h2>`,
			`<h3 id="two">Two</h3>`, `<h3 id="two-1">Two</h3>`,
		}},
		{"heading with code", "# The `qrvt` tool\n", []string{`<h1 id="the-qrvt-tool">The <code>qrvt</code> tool</h1>`}},
		{"paragraph", "# T\n\nOne line\nand another, a < b & c > d.\n", []string{"<p>One line\nand another, a &lt; b &amp; c &gt; d.</p>"}},
		{"bullets", "# T\n\n- one\n  continued\n- two\n", []string{"<ul>\n<li>one\ncontinued</li>\n<li>two</li>\n</ul>"}},
		{"numbered", "# T\n\n1. one\n2. two\n   more\n", []string{"<ol>\n<li>one</li>\n<li>two\nmore</li>\n</ol>"}},
		{"numbered from 3", "# T\n\n3. three\n", []string{`<ol start="3">`}},
		{"list then heading", "# T\n\n- one\n## H\n", []string{"</ul>\n<h2 id=\"h\">H</h2>"}},
		{"list then other list", "# T\n\n- one\n1. two\n", []string{"</ul>\n<ol>\n<li>two</li>"}},
		{"paragraph then list", "# T\n\nText\n- one\n", []string{"<p>Text</p>\n<ul>"}},
		{"fence", "# T\n\n```sh\nqrvt encode a <b> -o c\n\n  indented\n```\n", []string{"<pre><code class=\"language-sh\">qrvt encode a &lt;b&gt; -o c\n\n  indented\n</code></pre>"}},
		{"fence without info", "# T\n\n```\nx\n```\n", []string{"<pre><code>x\n</code></pre>"}},
		{"inline code", "# T\n\nRun `` a`b `` and `qrvt\ndecode` and ` x `.\n", []string{"<code>a`b</code>", "<code>qrvt decode</code>", "<code>x</code>"}},
		{"emphasis", "# T\n\n**Bold *and it* `c`** and *it*, 2 * 3 and a_b.\n", []string{"<strong>Bold <em>and it</em> <code>c</code></strong> and <em>it</em>, 2 * 3 and a_b."}},
		{"lone stars", "# T\n\na * b * c*\n", []string{"<p>a * b * c*</p>"}},
		{"comment", "<!-- OWNER: x -->\n# T\n\n<!-- one\ntwo -->\nText\n", []string{"<p>Text</p>"}},
		{"table", "# T\n\n| A | B | C | D |\n| --- | :-- | --: | :-: |\n| `x` | *y* | | [d](#t) |\n", []string{
			"<thead>\n<tr><th>A</th><th style=\"text-align: left\">B</th><th style=\"text-align: right\">C</th><th style=\"text-align: " + siteCentre + "\">D</th></tr>",
			"<tr><td><code>x</code></td><td style=\"text-align: left\"><em>y</em></td><td style=\"text-align: right\"></td><td style=\"text-align: " + siteCentre + "\"><a href=\"#t\">d</a></td></tr>",
		}},
		{"links", "# T\n\n## Here\n\n[same](#here), [web](https://example.org/a?b=1), [**bold** `c`](#t).\n", []string{
			`<a href="#here">same</a>`, `<a href="https://example.org/a?b=1">web</a>`, `<a href="#t"><strong>bold</strong> <code>c</code></a>`,
		}},
		{"crlf", "# T\r\n\r\nText\r\n", []string{"<p>Text</p>"}},
		{"non-ASCII", "# Café – 2×\n\nCafé – moiré ×2, *été*\n\n- naïve\n\n| ö |\n| --- |\n| ü |\n", []string{
			"<title>Café – 2× | qrvt</title>", `<h1 id="café--2">Café – 2×</h1>`,
			"<p>Café – moiré ×2, <em>été</em></p>", "<li>naïve</li>", "<th>ö</th>", "<td>ü</td>",
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := siteBody(t, c.md)
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range c.want {
				if !strings.Contains(got, w) {
					t.Errorf("output lacks %q:\n%s", w, got)
				}
			}
			if strings.Contains(got, "OWNER") {
				t.Error("a comment was not dropped")
			}
		})
	}
}

// TestSiteRefusals: every construct outside the subset fails, naming the file and line.
func TestSiteRefusals(t *testing.T) {
	for _, c := range []struct {
		name, md, want string
	}{
		{"no title", "Text\n", ":1: no '# ' title heading"},
		{"trailing space", "# T\n\nText  \nmore\n", ":3: trailing whitespace"},
		{"indented code", "# T\n\n    code\n", ":3: an indented line"},
		{"raw HTML block", "# T\n\n<div>x</div>\n", ":3: raw HTML"},
		{"long fence", "# T\n\n````\nx\n````\n", ":3: a code fence of more than three backticks"},
		{"tilde fence", "# T\n\n~~~\nx\n~~~\n", ":3: a ~~~ code fence"},
		{"bad heading", "# T\n\n#Heading\n", ":3: a '#' line that is not a heading"},
		{"closing hashes", "# T\n\n## H ##\n", ":3: closing '#'s"},
		{"quote", "# T\n\n> q\n", ":3: a block quote"},
		{"rule", "# T\n\n---\n", ":3: a horizontal rule"},
		{"setext", "# T\n\nTitle\n==\n", ":4: a setext heading"},
		{"star list", "# T\n\n* x\n", ":3: a '*' or '+' list item"},
		{"two spaces after dash", "# T\n\n-  x\n", ":3: a list item needs one space"},
		{"paren list", "# T\n\n1) x\n", ":3: a numbered list item needs the form"},
		{"reference definition", "# T\n\n[a]: https://example.org\n", ":3: a link reference definition"},
		{"unclosed comment", "# T\n\n<!-- x\n", ":3: an unclosed HTML comment"},
		{"text after comment", "# T\n\n<!-- x --> y\n", ":3: text after an HTML comment"},
		{"fence info", "# T\n\n```sh x\ny\n```\n", ":3: a code fence's info"},
		{"unclosed fence", "# T\n\n```\nx\n", ":3: an unclosed code fence"},
		{"fence inside fence", "# T\n\n```\n```sh\n```\n", ":4: a line starting with ```"},
		{"table in paragraph", "# T\n\nText\n| a |\n| --- |\n", ":4: a table row inside a paragraph"},
		{"number in paragraph", "# T\n\nText\n2. more\n", ":4: a numbered line inside a paragraph"},
		{"refused line in paragraph", "# T\n\nText\n> q\n", ":4: a block quote"},
		{"nested list", "# T\n\n- a\n  - b\n", ":4: only text may continue a list item"},
		{"lazy continuation", "# T\n\n- a\nb\n", ":4: a list item's continuation must be indented by 2"},
		{"refused line in list", "# T\n\n- a\n> q\n", ":4: a block quote"},
		{"loose list", "# T\n\n1. a\n\n2. b\n", ":5: a blank line between list items"},
		{"table without delimiter", "# T\n\n| a |\nb\n", ":3: a line starting with '|' must be a table header"},
		{"table at end", "# T\n\n| a |\n", ":3: a line starting with '|' must be a table header"},
		{"table row without end", "# T\n\n| a |\n| --- |\n| b\n", ":5: a table row must start and end"},
		{"table row with trailing space", "# T\n\n| a |\n| --- |\n| b | \n", ":5: trailing whitespace"},
		{"table columns", "# T\n\n| a | b |\n| --- | --- |\n| c |\n", ":5: a table row of 1 cells in a table of 2 columns"},
		{"header columns", "# T\n\n| a | b |\n| --- |\n", ":3: a table row of 2 cells in a table of 1 columns"},
		{"table followed by text", "# T\n\n| a |\n| --- |\nb\n", ":5: a table must be followed by a blank line"},
		{"pipe in code cell", "# T\n\n| a |\n| --- |\n| `x|y` |\n", ":5: a table row of 2 cells in a table of 1 columns"},
		{"unclosed code in cell", "# T\n\n| a | b |\n| --- | --- |\n| `x | y |\n", ":5: an unclosed code span"},
		{"unclosed code", "# T\n\nText\nand `x\n", ":4: an unclosed code span"},
		{"three stars", "# T\n\n***x***\n", ":3: a run of three"},
		{"unclosed emphasis", "# T\n\n**a\nb\n", ":3: an unclosed emphasis"},
		{"bad inside emphasis", "# T\n\n**a\n\\b**\n", ":4: a backslash escape"},
		{"link in link", "# T\n\n[a [b](#t)](#t)\n", ":3: a link inside a link"},
		{"brackets", "# T\n\nsee [1] here\n", ":3: square brackets that are not an inline link"},
		{"reference link", "# T\n\n[a][b]\n", ":3: square brackets that are not an inline link"},
		{"unclosed bracket", "# T\n\n[a\n", ":3: square brackets"},
		{"bracket at end", "# T\n\n[a]\n", ":3: square brackets"},
		{"unclosed target", "# T\n\n[a](x\n", ":3: an unclosed link target"},
		{"stray bracket", "# T\n\na]\n", ":3: a ']' without its '['"},
		{"image", "# T\n\n![a](b.png)\n", ":3: an image"},
		{"inline HTML", "# T\n\na <b>c</b>\n", ":3: raw HTML or an autolink"},
		{"autolink", "# T\n\n<https://example.org>\n", ":3: raw HTML"},
		{"entity", "# T\n\na &amp; b\n", ":3: an HTML entity"},
		{"backslash", "# T\n\na \\* b\n", ":3: a backslash escape"},
		{"underscore", "# T\n\n_a_\n", ":3: a '_' that may mark emphasis"},
		{"underscore at end", "# T\n\na_\n", ":3: a '_' that may mark emphasis"},
		{"strikethrough", "# T\n\n~~a~~\n", ":3: strikethrough"},
		{"bare URL", "# T\n\nsee https://example.org\n", ":3: a bare URL"},
		{"www", "# T\n\nsee www.example.org\n", ":3: a bare URL"},
		{"bad inside link text", "# T\n\n[a `b](#t)\n", ":3: an unclosed code span"},
		{"bad link text", "# T\n\n[a \\ b](#t)\n", ":3: a backslash escape"},
		{"bad heading inline", "# T\n\n## a \\ b\n", ":3: a backslash escape"},
		{"bad cell", "# T\n\n| \\ |\n| --- |\n", ":3: a backslash escape"},
		{"bad item", "# T\n\n- \\\n", ":3: a backslash escape"},
		{"invalid UTF-8", "# T\n\nCaf\xe9 au lait\n", ":3: a byte that is not UTF-8 (0xe9)"},
		{"invalid UTF-8 in a cell", "# T\n\n| a |\n| --- |\n| \xff |\n", ":5: a byte that is not UTF-8 (0xff)"},
		{"invalid UTF-8 in code", "# T\n\nRun `a\xff`.\n", ":3: a byte that is not UTF-8"},
		{"invalid UTF-8 in a fence", "# T\n\n```\na\xff\n```\n", ":4: a byte that is not UTF-8"},
		{"mailto", "# T\n\n[a](mailto:x@example.org)\n", ":3: link target \"mailto:x@example.org\": only http(s) URLs"},
		{"URL with quote", "# T\n\n[a](https://example.org/\")\n", ":3: link target \"https://example.org/\\\"\": a URL with spaces"},
		{"empty fragment", "# T\n\n[a](#)\n", ":3: link target \"#\": an empty #fragment"},
		{"missing anchor", "# T\n\n[a](#nowhere)\n", ":3: link target \"#nowhere\": no heading #nowhere in docs/guide/t.md"},
		{"absolute path", "# T\n\n[a](/etc/passwd)\n", ":3: link target \"/etc/passwd\": an absolute path"},
		{"outside the repository", "# T\n\n[a](../../../x.md)\n", ":3: link target \"../../../x.md\": outside the repository"},
		{"missing file", "# T\n\n[a](nothing.md)\n", ":3: link target \"nothing.md\": no such file docs/guide/nothing.md"},
		{"fragment on a blob link", "# T\n\nSee\n[b](../../README.md#x).\n", ":4: link target \"../../README.md#x\": a #fragment on a link to a file outside the site"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := siteBody(t, c.md)
			var se *siteError
			if !errors.As(err, &se) {
				t.Fatalf("err = %v, want a refusal; output:\n%s", err, got)
			}
			if !strings.Contains(err.Error(), "docs/guide/t.md"+c.want) {
				t.Fatalf("err = %v, want %q", err, "docs/guide/t.md"+c.want)
			}
		})
	}
}

// TestSiteLinks: links between the converted pages become links to their .html files, with their
// fragments checked; links to the rest of the repository become GitHub blob URLs.
func TestSiteLinks(t *testing.T) {
	root := siteFixture(t, map[string]string{
		"docs/site/index.md":   "# qrvt\n\n[guide](../guide/index.md), [limits](../guide/a.md#the-range), [readme](../../README.md)\n",
		"docs/site/style.txt":  "not a page\n",
		"docs/guide/index.md":  "# Guide\n\n[a](a.md) [home](../site/index.md) [design](../DESIGN.md) [notes](notes.txt) [dir](../../tools)\n",
		"docs/guide/a.md":      "# A\n\n## The range\n\n[back](index.md#guide) [self](#a)\n",
		"docs/guide/notes.txt": "x\n",
		"docs/DESIGN.md":       "# D\n",
		"README.md":            "# R\n",
		"tools/x":              "",
	})
	if err := os.Mkdir(filepath.Join(root, "docs", "guide", "sub.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	files, err := renderSite(root)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string][]string{
		"index.html": {`<title>qrvt</title>`, `href="style.css"`, `href="guide/index.html">guide`, `href="guide/a.html#the-range"`, `href="` + siteBlob + `README.md"`},
		"guide/index.html": {`<title>Guide | qrvt</title>`, `href="../style.css"`, `href="a.html">a`, `href="../index.html">home`,
			`href="` + siteBlob + `docs/DESIGN.md"`, `href="` + siteBlob + `docs/guide/notes.txt"`, `href="` + siteBlob + `tools"`},
		"guide/a.html": {`href="index.html#guide"`, `href="#a"`},
	} {
		for _, w := range want {
			if !strings.Contains(string(files[name]), w) {
				t.Errorf("%s lacks %q:\n%s", name, w, files[name])
			}
		}
	}
	if len(files) != 4 {
		t.Errorf("files %d, want 3 pages and style.css", len(files))
	}

	// A fragment naming no heading of the other page is refused on the second pass.
	bad := siteFixture(t, map[string]string{
		"docs/guide/index.md": "# Guide\n\n[a](a.md#nowhere)\n",
		"docs/guide/a.md":     "# A\n",
	})
	if _, err := renderSite(bad); err == nil || !strings.Contains(err.Error(), "docs/guide/index.md:3: link target \"a.md#nowhere\": no heading #nowhere in docs/guide/a.md") {
		t.Errorf("err = %v, want the missing heading named", err)
	}
	// A page that is a symbolic link is refused, not followed.
	linked := siteFixture(t, map[string]string{"docs/guide/index.md": "# Guide\n", "elsewhere.md": "# E\n"})
	if err := os.Symlink(filepath.Join(linked, "elsewhere.md"), filepath.Join(linked, "docs", "guide", "l.md")); err != nil {
		t.Logf("no symbolic links here: %v", err)
	} else if _, err := renderSite(linked); err == nil || !strings.Contains(err.Error(), "docs/guide/l.md:1: a symbolic link") {
		t.Errorf("err = %v, want the symbolic link refused", err)
	}
	// A missing source folder.
	empty := t.TempDir()
	if _, err := renderSite(empty); err == nil {
		t.Error("renderSite without docs/site succeeded")
	}
}

// TestSiteOutDir: the output may not be the repository root, a folder holding it, or anything under
// docs/ or out/.
func TestSiteOutDir(t *testing.T) {
	root := siteFixture(t, nil)
	for _, c := range []struct {
		out, want string
	}{
		{root, "the repository root"},
		{filepath.Dir(root), "the repository root or a folder holding it"},
		{filepath.Join(root, "docs"), "under docs/"},
		{filepath.Join(root, "docs", "guide", "new"), "under docs/"},
		{filepath.Join(root, "out"), "under out/"},
		{filepath.Join(root, "out", "a", "b"), "under out/"},
		{filepath.Join(root, ".git"), "under .git/"},
		{filepath.Join(root, ".git", "site"), "under .git/"},
		{filepath.Join(root, "internal", "site"), "under internal/"},
		{filepath.Join(root, "tools"), "under tools/"},
		{filepath.Join(root, "cmd", "qrvt", "site"), "under cmd/"},
		{filepath.Join(root, "testdata", "site"), "under testdata/"},
		{filepath.Join(root, "scripts", "site"), "under scripts/"},
		{filepath.Join(root, ".github", "site"), "under .github/"},
	} {
		if err := siteOutDir(root, c.out); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("siteOutDir(%s) = %v, want %q", c.out, err, c.want)
		}
	}
	for _, ok := range []string{filepath.Join(root, "dist", "site"), filepath.Join(root, "outside"), filepath.Join(root, "docsite"), t.TempDir()} {
		if err := siteOutDir(root, ok); err != nil {
			t.Errorf("siteOutDir(%s) = %v", ok, err)
		}
	}
	// A symbolic link into docs/ is refused too.
	link := filepath.Join(root, "link")
	if err := os.Symlink(filepath.Join(root, "docs"), link); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	if err := siteOutDir(root, filepath.Join(link, "site")); err == nil || !strings.Contains(err.Error(), "under docs/") {
		t.Errorf("siteOutDir through a link = %v, want under docs/", err)
	}
}

// siteBlock returns the comment-stripped, non-blank lines of the block under a top-level key of a
// workflow, such as "on:" or "permissions:".
func siteBlock(ls []string, key string) []string {
	var out []string
	in := false
	for _, l := range ls {
		code := strings.TrimRight(stripComment(l), " ")
		switch {
		case code == key:
			in = true
		case in && code != "" && !strings.HasPrefix(code, " "):
			return out
		case in && code != "":
			out = append(out, code)
		}
	}
	return out
}

// TestSiteWorkflow: site.yml builds the site on manual dispatch only, with read-only contents
// permission and no job widening it, a time limit, a checkout that keeps no credentials, and no
// upload, deployment or secret: it publishes nothing (DESIGN.md section 17).
func TestSiteWorkflow(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "site.yml"))
	if err != nil {
		t.Fatal(err)
	}
	ls := lines(b)
	if got := siteBlock(ls, "on:"); len(got) != 1 || got[0] != "  workflow_dispatch:" {
		t.Errorf("site.yml triggers %q, want workflow_dispatch only", got)
	}
	if got := siteBlock(ls, "permissions:"); len(got) != 1 || got[0] != "  contents: read" {
		t.Errorf("site.yml permissions %q, want contents: read only", got)
	}
	var code []string
	for _, l := range ls {
		code = append(code, stripComment(l))
	}
	s := strings.Join(code, "\n")
	if n := strings.Count(s, "permissions:"); n != 1 {
		t.Errorf("site.yml has %d permissions keys, want the top-level one only", n)
	}
	for _, want := range []string{
		"    runs-on: ubuntu-24.04\n", "    timeout-minutes: ", "          persist-credentials: false\n",
		"        run: go run ./tools/dev site\n",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("site.yml lacks %q", want)
		}
	}
	for _, bad := range []string{"upload", "deploy", "pages", "secrets", "id-token", "write", "GITHUB_TOKEN", "github.token"} {
		if strings.Contains(strings.ToLower(s), strings.ToLower(bad)) {
			t.Errorf("site.yml contains %q: it must publish nothing and use no secret", bad)
		}
	}
	if got := workflowProblems("site.yml", b, true); len(got) != 0 {
		t.Errorf("site.yml breaks the workflow policy: %q", got)
	}
}

// TestSiteTask runs the task in a repository: it writes the pages and the stylesheet into -o and
// nothing else, and writes nothing when a page is refused.
func TestSiteTask(t *testing.T) {
	root := siteFixture(t, map[string]string{
		"docs/site/index.md":  "# qrvt\n\n[guide](../guide/index.md)\n",
		"docs/guide/index.md": "# Guide\n",
	})
	t.Chdir(root)
	if err := site(nil); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"dist/site/index.html", "dist/site/guide/index.html", "dist/site/style.css"} {
		if _, err := os.Stat(filepath.FromSlash(f)); err != nil {
			t.Error(err)
		}
	}
	if err := site([]string{"-o", "docs"}); err == nil || !strings.Contains(err.Error(), "under docs/") {
		t.Errorf("site -o docs = %v", err)
	}
	if err := site([]string{"extra"}); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Errorf("site extra = %v", err)
	}
	// A refused page: nothing is written.
	if err := os.WriteFile(filepath.Join("docs", "guide", "bad.md"), []byte("# B\n\n> q\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := site([]string{"-o", "other"}); err == nil || !strings.Contains(err.Error(), "docs/guide/bad.md:3:") {
		t.Errorf("site with a refused page = %v", err)
	}
	if _, err := os.Stat("other"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused build wrote its output folder: %v", err)
	}
	// An output folder that cannot be made.
	if err := os.WriteFile("file", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join("docs", "guide", "bad.md")); err != nil {
		t.Fatal(err)
	}
	if err := site([]string{"-o", filepath.Join("file", "site")}); err == nil {
		t.Error("site into a path under a file succeeded")
	}
}
