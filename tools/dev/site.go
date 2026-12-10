package main

import (
	"errors"
	"fmt"
	"html"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The site task builds the project's website from the user guide (docs/guide/*.md) and the landing
// page (docs/site/index.md):
//
//	go run ./tools/dev site [-o dir]
//
// It converts the subset of Markdown the guide uses: ATX headings, paragraphs, "- " and "1. "
// lists, ``` code fences, inline code, *emphasis* and **strong**, inline links and pipe tables.
// HTML comments on lines of their own (the OWNER markers) are dropped. Links between the converted
// pages become links to their .html files; links to anything else in the repository become GitHub
// blob URLs. Any other construct fails the build, naming the file and line, so that nothing is
// published half-converted. Every page is converted before anything is written.

// siteBlob is where a link to a file of the repository that is not a converted page points.
const siteBlob = "https://" + module + "/blob/main/"

// siteSources are the folders converted, repository-relative, and the folder of the output each
// one's pages go to ("" for the output's top).
var siteSources = [][2]string{{"docs/site", ""}, {"docs/guide", "guide"}}

// siteCSS is the stylesheet every page links to, written as style.css at the output's top.
const siteCSS = `:root {
  --bg: #ffffff;
  --fg: #1d1f23;
  --muted: #5b616b;
  --line: #d9dce1;
  --code-bg: #f3f4f6;
  --link: #0b5cad;
  color-scheme: light dark;
}
@media (prefers-color-scheme: dark) {
  :root {
    --bg: #15171a;
    --fg: #e6e8eb;
    --muted: #9aa1ab;
    --line: #33373d;
    --code-bg: #1f2226;
    --link: #79b4f2;
  }
}
* { box-sizing: border-box; }
body {
  margin: 0;
  background: var(--bg);
  color: var(--fg);
  font: 16px/1.6 system-ui, -apple-system, "Segoe UI", Roboto, sans-serif;
}
header, main, footer { max-width: 50rem; margin: 0 auto; padding: 0 1rem; }
header { border-bottom: 1px solid var(--line); padding-top: 0.75rem; padding-bottom: 0.75rem; }
header nav a { margin-right: 1.25rem; font-weight: 600; }
footer { border-top: 1px solid var(--line); margin-top: 3rem; padding-top: 1rem; padding-bottom: 2rem; color: var(--muted); font-size: 0.9rem; }
a { color: var(--link); }
h1, h2, h3, h4, h5, h6 { line-height: 1.25; margin: 2rem 0 0.75rem; }
h1 { font-size: 2rem; }
h2 { font-size: 1.5rem; border-bottom: 1px solid var(--line); padding-bottom: 0.25rem; }
code { font: 0.9em/1.4 ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; background: var(--code-bg); padding: 0.1em 0.3em; border-radius: 4px; overflow-wrap: anywhere; }
pre { background: var(--code-bg); padding: 0.75rem 1rem; border-radius: 6px; overflow-x: auto; }
pre code { padding: 0; background: none; white-space: pre; overflow-wrap: normal; }
.table { overflow-x: auto; margin: 1rem 0; }
table { border-collapse: collapse; }
th, td { border: 1px solid var(--line); padding: 0.4rem 0.6rem; vertical-align: top; text-align: left; }
th { background: var(--code-bg); }
li { margin: 0.25rem 0; }
`

// sitePageHTML is the page template: {{title}} and {{prefix}} (the way back to the output's top,
// "" or "../") are filled in, then {{body}}, the converted Markdown.
const sitePageHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{title}}</title>
<link rel="stylesheet" href="{{prefix}}style.css">
</head>
<body>
<header><nav><a href="{{prefix}}index.html">qrvt</a><a href="{{prefix}}guide/index.html">User guide</a><a href="https://` + module + `">Source</a></nav></header>
<main>
{{body}}</main>
<footer>qrvt is free software under the GPL-3.0-or-later. This site is built from the repository's docs/ folder.</footer>
</body>
</html>
`

// siteError is a Markdown construct the converter refuses, at a file's line.
type siteError struct {
	file string
	line int
	msg  string
}

func (e *siteError) Error() string { return fmt.Sprintf("%s:%d: %s", e.file, e.line, e.msg) }

// sitePage is one Markdown file and what converting it gave.
type sitePage struct {
	src     string          // repository-relative, slash-separated
	out     string          // output-relative, slash-separated
	lines   []string        // the file's lines
	title   string          // the first level-1 heading's text
	anchors map[string]bool // the heading ids, as GitHub makes them, from the last whole pass
	ids     map[string]bool // the heading ids of the pass in progress
	body    string          // the converted HTML
}

func (p *sitePage) errf(line int, format string, a ...any) error {
	return &siteError{p.src, line, fmt.Sprintf(format, a...)}
}

// siteConv converts the pages. The first pass collects every page's heading ids; the second,
// with check set, also checks each link's #fragment against them.
type siteConv struct {
	root  string
	pages map[string]*sitePage // by src
	check bool
}

// Kinds of line, as the start of a block.
const (
	siteText = iota
	siteBlank
	siteComment
	siteFence
	siteHeading
	siteTable
	siteBullet
	siteOrdered
)

var (
	siteHeadingRe = regexp.MustCompile(`^(#{1,6}) (\S.*)$`)
	siteBulletRe  = regexp.MustCompile(`^- (\S.*)$`)
	siteOrderedRe = regexp.MustCompile(`^([0-9]{1,9})\. (\S.*)$`)
	siteNumberRe  = regexp.MustCompile(`^[0-9]{1,9}[.)]( |$)`)
	siteDelimRe   = regexp.MustCompile(`^\|( *:?-+:? *\|)+$`)
	siteRuleRe    = regexp.MustCompile(`^([-*_] *){3,}$`)
	siteSetextRe  = regexp.MustCompile(`^(=+|-{1,2})$`)
	siteRefDefRe  = regexp.MustCompile(`^\[[^\]]*\]:`)
	siteInfoRe    = regexp.MustCompile(`^[A-Za-z0-9_+-]*$`)
	siteEntityRe  = regexp.MustCompile(`^&(#[0-9]+|#[xX][0-9a-fA-F]+|[A-Za-z][A-Za-z0-9]*);`)
)

// siteKind classifies a line as the start of a block, or says why it is refused.
func siteKind(l string) (int, string) {
	switch {
	case l == "":
		return siteBlank, ""
	case l != strings.TrimRight(l, " \t"):
		return 0, "trailing whitespace (a hard line break is not supported)"
	case l[0] == ' ' || l[0] == '\t':
		return 0, "an indented line (indented code, nested content or a lazy continuation is not supported)"
	case strings.HasPrefix(l, "<!--"):
		return siteComment, ""
	case l[0] == '<':
		return 0, "raw HTML is not supported"
	case strings.HasPrefix(l, "````"):
		return 0, "a code fence of more than three backticks is not supported"
	case strings.HasPrefix(l, "```"):
		return siteFence, ""
	case strings.HasPrefix(l, "~~~"):
		return 0, "a ~~~ code fence is not supported; use ```"
	case l[0] == '#':
		m := siteHeadingRe.FindStringSubmatch(l)
		if m == nil {
			return 0, "a '#' line that is not a heading: '#' to '######', one space, then the text"
		}
		if t := strings.TrimRight(m[2], "#"); t != m[2] && (t == "" || strings.HasSuffix(t, " ")) {
			return 0, "closing '#'s on a heading are not supported"
		}
		return siteHeading, ""
	case l[0] == '>':
		return 0, "a block quote is not supported"
	case l[0] == '|':
		return siteTable, ""
	case siteRuleRe.MatchString(l):
		return 0, "a horizontal rule is not supported"
	case siteSetextRe.MatchString(l):
		return 0, "a setext heading underline is not supported; use '#' headings"
	case siteBulletRe.MatchString(l):
		return siteBullet, ""
	case strings.HasPrefix(l, "- ") || l == "-":
		return 0, "a list item needs one space after '-' and then its text"
	case strings.HasPrefix(l, "* ") || strings.HasPrefix(l, "+ "):
		return 0, "a '*' or '+' list item is not supported; use '- '"
	case siteOrderedRe.MatchString(l):
		return siteOrdered, ""
	case siteNumberRe.MatchString(l):
		return 0, "a numbered list item needs the form '1. text'"
	case siteRefDefRe.MatchString(l):
		return 0, "a link reference definition is not supported; use an inline link"
	}
	return siteText, ""
}

// convert converts one page into p.body, setting its title and anchors.
func (c *siteConv) convert(p *sitePage) error {
	p.title, p.ids = "", map[string]bool{}
	var b strings.Builder
	ls := p.lines
	// A byte that is not UTF-8 is refused wherever it is (text, code, a fence), not written out raw.
	for i, l := range ls {
		for k := 0; k < len(l); {
			r, size := utf8.DecodeRuneInString(l[k:])
			if r == utf8.RuneError && size == 1 {
				return p.errf(i+1, "a byte that is not UTF-8 (%#x)", l[k])
			}
			k += size
		}
	}
	for i := 0; i < len(ls); {
		kind, why := siteKind(ls[i])
		if why != "" {
			return p.errf(i+1, "%s", why)
		}
		var err error
		switch kind {
		case siteBlank:
			i++
		case siteComment:
			i, err = siteCommentEnd(p, i)
		case siteFence:
			i, err = siteFenceBlock(p, &b, i)
		case siteHeading:
			err = c.heading(p, &b, i)
			i++
		case siteTable:
			i, err = c.table(p, &b, i)
		case siteBullet, siteOrdered:
			i, err = c.list(p, &b, i, kind)
		default:
			i, err = c.paragraph(p, &b, i)
		}
		if err != nil {
			return err
		}
	}
	if p.title == "" {
		return p.errf(1, "no '# ' title heading")
	}
	p.body, p.anchors = b.String(), p.ids
	return nil
}

// siteCommentEnd skips an HTML comment that starts line i and returns the line after it. The
// comment must end at the end of a line.
func siteCommentEnd(p *sitePage, i int) (int, error) {
	for j := i; j < len(p.lines); j++ {
		l := p.lines[j]
		if j == i {
			l = l[len("<!--"):]
		}
		if k := strings.Index(l, "-->"); k >= 0 {
			if k+len("-->") != len(l) {
				return 0, p.errf(j+1, "text after an HTML comment on its line is not supported")
			}
			return j + 1, nil
		}
	}
	return 0, p.errf(i+1, "an unclosed HTML comment")
}

// siteFenceBlock converts the code fence that starts line i and returns the line after it.
func siteFenceBlock(p *sitePage, b *strings.Builder, i int) (int, error) {
	info := p.lines[i][3:]
	if !siteInfoRe.MatchString(info) {
		return 0, p.errf(i+1, "a code fence's info must be one word such as sh, not %q", info)
	}
	for j := i + 1; j < len(p.lines); j++ {
		l := p.lines[j]
		if l == "```" {
			if info == "" {
				b.WriteString("<pre><code>")
			} else {
				fmt.Fprintf(b, "<pre><code class=\"language-%s\">", info)
			}
			for _, c := range p.lines[i+1 : j] {
				b.WriteString(html.EscapeString(c) + "\n")
			}
			b.WriteString("</code></pre>\n")
			return j + 1, nil
		}
		if strings.HasPrefix(l, "```") {
			return 0, p.errf(j+1, "a line starting with ``` inside a code block is not supported")
		}
	}
	return 0, p.errf(i+1, "an unclosed code fence")
}

// heading converts the heading on line i.
func (c *siteConv) heading(p *sitePage, b *strings.Builder, i int) error {
	m := siteHeadingRe.FindStringSubmatch(p.lines[i])
	inner, plain, err := c.inline(p, m[2], i+1)
	if err != nil {
		return err
	}
	id := siteSlug(plain)
	for n := 1; p.ids[id]; n++ {
		id = siteSlug(plain) + "-" + strconv.Itoa(n)
	}
	p.ids[id] = true
	if len(m[1]) == 1 && p.title == "" {
		p.title = plain
	}
	fmt.Fprintf(b, "<h%d id=\"%s\">%s</h%d>\n", len(m[1]), html.EscapeString(id), inner, len(m[1]))
	return nil
}

// siteSlug is a heading's id as GitHub makes it: lower case, punctuation dropped, spaces as '-'.
func siteSlug(text string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(text) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
	}
	return b.String()
}

// paragraph converts the paragraph that starts line i and returns the line after it.
func (c *siteConv) paragraph(p *sitePage, b *strings.Builder, i int) (int, error) {
	start := i
	lines := []string{p.lines[i]}
	for i++; i < len(p.lines); i++ {
		l := p.lines[i]
		kind, why := siteKind(l)
		if why != "" {
			return 0, p.errf(i+1, "%s", why)
		}
		if kind == siteTable {
			return 0, p.errf(i+1, "a table row inside a paragraph: leave a blank line before the table")
		}
		if kind == siteOrdered && !strings.HasPrefix(l, "1. ") {
			return 0, p.errf(i+1, "a numbered line inside a paragraph is not supported")
		}
		if kind != siteText {
			break
		}
		lines = append(lines, l)
	}
	inner, _, err := c.inline(p, strings.Join(lines, "\n"), start+1)
	if err != nil {
		return 0, err
	}
	b.WriteString("<p>" + inner + "</p>\n")
	return i, nil
}

// list converts the list that starts line i, of the given kind, and returns the line after it.
func (c *siteConv) list(p *sitePage, b *strings.Builder, i, kind int) (int, error) {
	re, tag := siteBulletRe, "ul"
	if kind == siteOrdered {
		re, tag = siteOrderedRe, "ol"
	}
	b.WriteString("<" + tag)
	if kind == siteOrdered {
		if n, _ := strconv.Atoi(re.FindStringSubmatch(p.lines[i])[1]); n != 1 {
			fmt.Fprintf(b, " start=\"%d\"", n)
		}
	}
	b.WriteString(">\n")
	for i < len(p.lines) {
		m := re.FindStringSubmatch(p.lines[i])
		if m == nil {
			break
		}
		width := 2
		if kind == siteOrdered {
			width = len(m[1]) + 2
		}
		indent := strings.Repeat(" ", width)
		start, lines := i, []string{m[len(m)-1]}
		for i++; i < len(p.lines) && p.lines[i] != ""; i++ {
			l := p.lines[i]
			if strings.HasPrefix(l, indent) {
				k, why := siteKind(l[width:])
				if why != "" || k != siteText {
					return 0, p.errf(i+1, "only text may continue a list item: nested lists, code and other blocks are not supported")
				}
				lines = append(lines, l[width:])
				continue
			}
			k, why := siteKind(l)
			if why != "" {
				return 0, p.errf(i+1, "%s", why)
			}
			if k == siteText || k == siteTable {
				return 0, p.errf(i+1, "a list item's continuation must be indented by %d spaces", width)
			}
			break
		}
		inner, _, err := c.inline(p, strings.Join(lines, "\n"), start+1)
		if err != nil {
			return 0, err
		}
		b.WriteString("<li>" + inner + "</li>\n")
	}
	b.WriteString("</" + tag + ">\n")
	// A blank line and then more of the same list would make a loose list.
	j := i
	for j < len(p.lines) && p.lines[j] == "" {
		j++
	}
	if j > i && j < len(p.lines) && re.MatchString(p.lines[j]) {
		return 0, p.errf(j+1, "a blank line between list items (a loose list) is not supported")
	}
	return i, nil
}

// siteCentre is CSS's keyword for a centred column.
const siteCentre = "center" //nolint:misspell // the CSS keyword, in US spelling

// siteCells splits a table row into its trimmed cells, or returns nil when the row does not end
// with '|'. As GitHub does, a '|' splits cells even inside a code span.
func siteCells(l string) []string {
	if len(l) < 2 || !strings.HasSuffix(l, "|") {
		return nil
	}
	cells := strings.Split(l[1:len(l)-1], "|")
	for k := range cells {
		cells[k] = strings.TrimSpace(cells[k])
	}
	return cells
}

// table converts the pipe table that starts line i and returns the line after it.
func (c *siteConv) table(p *sitePage, b *strings.Builder, i int) (int, error) {
	ls := p.lines
	if i+1 >= len(ls) || !siteDelimRe.MatchString(ls[i+1]) {
		return 0, p.errf(i+1, "a line starting with '|' must be a table header, followed by a delimiter row such as | --- |")
	}
	var aligns []string
	for _, d := range siteCells(ls[i+1]) {
		switch {
		case strings.HasPrefix(d, ":") && strings.HasSuffix(d, ":"):
			aligns = append(aligns, siteCentre)
		case strings.HasSuffix(d, ":"):
			aligns = append(aligns, "right")
		case strings.HasPrefix(d, ":"):
			aligns = append(aligns, "left")
		default:
			aligns = append(aligns, "")
		}
	}
	b.WriteString("<div class=\"table\"><table>\n")
	row := func(j int, cell string) error {
		if j > i+1 {
			if _, why := siteKind(ls[j]); why != "" {
				return p.errf(j+1, "%s", why)
			}
		}
		cells := siteCells(ls[j])
		if cells == nil {
			return p.errf(j+1, "a table row must start and end with '|'")
		}
		if len(cells) != len(aligns) {
			return p.errf(j+1, "a table row of %d cells in a table of %d columns", len(cells), len(aligns))
		}
		b.WriteString("<tr>")
		for k, text := range cells {
			inner, _, err := c.inline(p, text, j+1)
			if err != nil {
				return err
			}
			style := ""
			if aligns[k] != "" {
				style = " style=\"text-align: " + aligns[k] + "\""
			}
			fmt.Fprintf(b, "<%s%s>%s</%s>", cell, style, inner, cell)
		}
		b.WriteString("</tr>\n")
		return nil
	}
	b.WriteString("<thead>\n")
	if err := row(i, "th"); err != nil {
		return 0, err
	}
	b.WriteString("</thead>\n<tbody>\n")
	j := i + 2
	for ; j < len(ls) && strings.HasPrefix(ls[j], "|"); j++ {
		if err := row(j, "td"); err != nil {
			return 0, err
		}
	}
	b.WriteString("</tbody>\n</table></div>\n")
	if j < len(ls) && ls[j] != "" {
		return 0, p.errf(j+1, "a table must be followed by a blank line")
	}
	return j, nil
}

// inline converts the inline Markdown of s, whose first line is line, returning its HTML and its
// plain text (for heading ids and titles).
func (c *siteConv) inline(p *sitePage, s string, line int) (string, string, error) {
	in := siteInline{c, p, s, line}
	return in.parse(0, len(s), false)
}

// siteInline is one run of inline Markdown being converted.
type siteInline struct {
	c    *siteConv
	p    *sitePage
	s    string
	line int // the line of s[0]
}

func (in *siteInline) errAt(i int, format string, a ...any) error {
	return in.p.errf(in.line+strings.Count(in.s[:i], "\n"), format, a...)
}

// run returns the length of the run of ch starting at i, up to to.
func (in *siteInline) run(i, to int, ch byte) int {
	n := 0
	for i+n < to && in.s[i+n] == ch {
		n++
	}
	return n
}

// codeEnd returns the index of the run of exactly n backticks closing a code span whose content
// starts at i, or -1.
func (in *siteInline) codeEnd(i, to, n int) int {
	for i < to {
		if in.s[i] != '`' {
			i++
			continue
		}
		m := in.run(i, to, '`')
		if m == n {
			return i
		}
		i += m
	}
	return -1
}

// skipCode returns the index after the code span starting at i, or i+1 when it is not closed.
func (in *siteInline) skipCode(i, to int) int {
	n := in.run(i, to, '`')
	if e := in.codeEnd(i+n, to, n); e >= 0 {
		return e + n
	}
	return i + n
}

// emphasisEnd returns the index of the run of exactly n '*' that closes emphasis whose content
// starts at i, or -1.
func (in *siteInline) emphasisEnd(i, to, n int) int {
	for i < to {
		switch in.s[i] {
		case '`':
			i = in.skipCode(i, to)
		case '*':
			m := in.run(i, to, '*')
			if m == n && !isSpaceByte(in.s[i-1]) {
				return i
			}
			i += m
		default:
			i++
		}
	}
	return -1
}

// bracketEnd returns the index of the ']' matching a '[' just before i, or -1.
func (in *siteInline) bracketEnd(i, to int) int {
	depth := 1
	for i < to {
		switch in.s[i] {
		case '`':
			i = in.skipCode(i, to)
			continue
		case '[':
			depth++
		case ']':
			if depth--; depth == 0 {
				return i
			}
		}
		i++
	}
	return -1
}

func isSpaceByte(b byte) bool { return b == ' ' || b == '\n' || b == '\t' }

func isWordByte(b byte) bool {
	return b >= 0x80 || b >= '0' && b <= '9' || b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z'
}

// parse converts s[from:to]; inLink is set inside a link's text.
func (in *siteInline) parse(from, to int, inLink bool) (string, string, error) {
	var h, t strings.Builder
	s := in.s
	for i := from; i < to; {
		ch := s[i]
		rest := s[i:to]
		switch {
		case ch == '`':
			n := in.run(i, to, '`')
			end := in.codeEnd(i+n, to, n)
			if end < 0 {
				return "", "", in.errAt(i, "an unclosed code span")
			}
			code := strings.ReplaceAll(s[i+n:end], "\n", " ")
			if len(code) > 2 && code[0] == ' ' && code[len(code)-1] == ' ' && strings.TrimSpace(code) != "" {
				code = code[1 : len(code)-1]
			}
			h.WriteString("<code>" + html.EscapeString(code) + "</code>")
			t.WriteString(code)
			i = end + n
		case ch == '*':
			n := in.run(i, to, '*')
			if n > 2 {
				return "", "", in.errAt(i, "a run of three or more '*' is not supported")
			}
			if i+n >= to || isSpaceByte(s[i+n]) {
				// Followed by a space, as in 2 * 3, it opens nothing: plain text.
				h.WriteString(s[i : i+n])
				t.WriteString(s[i : i+n])
				i += n
				continue
			}
			end := in.emphasisEnd(i+n, to, n)
			if end < 0 {
				return "", "", in.errAt(i, "an unclosed emphasis")
			}
			inner, plain, err := in.parse(i+n, end, inLink)
			if err != nil {
				return "", "", err
			}
			tag := "em"
			if n == 2 {
				tag = "strong"
			}
			h.WriteString("<" + tag + ">" + inner + "</" + tag + ">")
			t.WriteString(plain)
			i = end + n
		case ch == '[':
			if inLink {
				return "", "", in.errAt(i, "a link inside a link's text")
			}
			end := in.bracketEnd(i+1, to)
			if end < 0 || end+1 >= to || s[end+1] != '(' {
				return "", "", in.errAt(i, "square brackets that are not an inline link [text](target)")
			}
			k := strings.IndexByte(s[end+2:to], ')')
			if k < 0 {
				return "", "", in.errAt(i, "an unclosed link target")
			}
			target := s[end+2 : end+2+k]
			href, err := in.c.href(in.p, target)
			if err != nil {
				return "", "", in.errAt(i, "link target %q: %v", target, err)
			}
			inner, plain, err := in.parse(i+1, end, true)
			if err != nil {
				return "", "", err
			}
			h.WriteString("<a href=\"" + html.EscapeString(href) + "\">" + inner + "</a>")
			t.WriteString(plain)
			i = end + 2 + k + 1
		case ch == ']':
			return "", "", in.errAt(i, "a ']' without its '['")
		case strings.HasPrefix(rest, "!["):
			return "", "", in.errAt(i, "an image is not supported")
		case ch == '<' && len(rest) > 1 && (isWordByte(rest[1]) || strings.ContainsRune("/!?", rune(rest[1]))):
			return "", "", in.errAt(i, "raw HTML or an autolink is not supported")
		case ch == '&' && siteEntityRe.MatchString(rest):
			return "", "", in.errAt(i, "an HTML entity is not supported")
		case ch == '\\':
			return "", "", in.errAt(i, "a backslash escape is not supported")
		case ch == '_' && (i == 0 || !isWordByte(s[i-1]) || i+1 >= len(s) || !isWordByte(s[i+1])):
			return "", "", in.errAt(i, "a '_' that may mark emphasis is not supported; use '*' or a code span")
		case strings.HasPrefix(rest, "~~"):
			return "", "", in.errAt(i, "strikethrough is not supported")
		case strings.HasPrefix(rest, "http://") || strings.HasPrefix(rest, "https://") || strings.HasPrefix(rest, "www."):
			return "", "", in.errAt(i, "a bare URL is not supported; write it as a link")
		case ch == '\n':
			h.WriteByte('\n')
			t.WriteByte(' ')
			i++
		default:
			// A whole rune, so that UTF-8 text other than ASCII is kept as written (convert has
			// refused any byte that is not UTF-8).
			_, size := utf8.DecodeRuneInString(rest)
			h.WriteString(html.EscapeString(rest[:size]))
			t.WriteString(rest[:size])
			i += size
		}
	}
	return h.String(), t.String(), nil
}

// href returns where a link of page p to target points on the site.
func (c *siteConv) href(p *sitePage, target string) (string, error) {
	if strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "http://") {
		if strings.ContainsAny(target, " \n\t\"<>") {
			return "", errors.New("a URL with spaces, quotes or angle brackets")
		}
		return target, nil
	}
	if target == "" || strings.ContainsAny(target, " \n\t\"<>:\\") {
		return "", errors.New("only http(s) URLs and relative paths without spaces are supported")
	}
	file, frag, hasFrag := strings.Cut(target, "#")
	if hasFrag && frag == "" {
		return "", errors.New("an empty #fragment")
	}
	suffix := ""
	if hasFrag {
		suffix = "#" + frag
	}
	if file == "" {
		return suffix, c.checkAnchor(p, frag)
	}
	if strings.HasPrefix(file, "/") {
		return "", errors.New("an absolute path; use a relative one")
	}
	rel := path.Join(path.Dir(p.src), file)
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return "", errors.New("outside the repository")
	}
	if q := c.pages[rel]; q != nil {
		if hasFrag {
			if err := c.checkAnchor(q, frag); err != nil {
				return "", err
			}
		}
		if path.Dir(p.out) == path.Dir(q.out) {
			return path.Base(q.out) + suffix, nil
		}
		return strings.Repeat("../", strings.Count(p.out, "/")) + q.out + suffix, nil
	}
	if hasFrag {
		// GitHub's ids for another file's headings are not checked here, so none is linked to.
		return "", errors.New("a #fragment on a link to a file outside the site is not supported; link the file without it")
	}
	if _, err := os.Stat(filepath.Join(c.root, filepath.FromSlash(rel))); err != nil {
		return "", fmt.Errorf("no such file %s in the repository", rel)
	}
	return siteBlob + rel + suffix, nil
}

// checkAnchor checks, on the second pass, that page q has a heading with the id frag.
func (c *siteConv) checkAnchor(q *sitePage, frag string) error {
	if c.check && !q.anchors[frag] {
		return fmt.Errorf("no heading #%s in %s", frag, q.src)
	}
	return nil
}

// renderSite converts the pages under root and returns every file of the site by its
// output-relative, slash-separated path. It returns the first refusal, and no files, if any page
// uses a construct the converter does not support.
func renderSite(root string) (map[string][]byte, error) {
	c := &siteConv{root: root, pages: map[string]*sitePage{}}
	var order []string
	for _, src := range siteSources {
		entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(src[0])))
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			rel := src[0] + "/" + e.Name()
			if e.Type()&fs.ModeSymlink != 0 {
				return nil, &siteError{rel, 1, "a symbolic link is not converted; commit the page itself"}
			}
			b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
			if err != nil {
				return nil, err
			}
			text := strings.TrimSuffix(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
			out := path.Join(src[1], strings.TrimSuffix(e.Name(), ".md")+".html")
			c.pages[rel] = &sitePage{src: rel, out: out, lines: strings.Split(text, "\n")}
			order = append(order, rel)
		}
	}
	for _, check := range []bool{false, true} {
		c.check = check
		for _, rel := range order {
			if err := c.convert(c.pages[rel]); err != nil {
				return nil, err
			}
		}
	}
	files := map[string][]byte{"style.css": []byte(siteCSS)}
	for _, rel := range order {
		p := c.pages[rel]
		title := p.title
		if title != "qrvt" {
			title += " | qrvt"
		}
		files[p.out] = []byte(strings.NewReplacer(
			"{{title}}", html.EscapeString(title),
			"{{prefix}}", strings.Repeat("../", strings.Count(p.out, "/")),
			"{{body}}", p.body,
		).Replace(sitePageHTML))
	}
	return files, nil
}

// siteReal returns p as an absolute path with the symbolic links of its longest existing prefix
// resolved.
func siteReal(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	rest := ""
	for {
		if r, err := filepath.EvalSymlinks(abs); err == nil {
			return filepath.Join(r, rest), nil
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			return filepath.Join(abs, rest), nil
		}
		rest = filepath.Join(filepath.Base(abs), rest)
		abs = parent
	}
}

// siteWithin reports whether path p is base or inside it.
func siteWithin(base, p string) bool {
	rel, err := filepath.Rel(base, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// siteNoOutput are the repository's folders the site is never written into: the site's sources,
// the other source folders, git's own, and out/.
var siteNoOutput = []string{"docs", "out", ".git", ".github", "internal", "tools", "cmd", "scripts", "testdata"}

// siteOutDir refuses an output folder that is the repository root, a folder holding it, or one
// under any of siteNoOutput.
func siteOutDir(root, out string) error {
	r, err := siteReal(root)
	if err != nil {
		return err
	}
	o, err := siteReal(out)
	if err != nil {
		return err
	}
	if siteWithin(o, r) {
		return fmt.Errorf("-o %s: the repository root or a folder holding it; choose a folder such as dist/site", out)
	}
	for _, d := range siteNoOutput {
		if siteWithin(filepath.Join(r, d), o) {
			return fmt.Errorf("-o %s: under %s/, which holds the repository's sources or output that is kept; choose a folder such as dist/site", out, d)
		}
	}
	return nil
}

// buildSite converts the pages under root and writes the site's files into out.
func buildSite(root, out string) error {
	if err := siteOutDir(root, out); err != nil {
		return err
	}
	files, err := renderSite(root)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		p := filepath.Join(out, filepath.FromSlash(n))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, files[n], 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("site: wrote %d files to %s\n", len(names), out)
	return nil
}

// site is the site task.
func site(args []string) error {
	fs := newFlags("site")
	out := fs.String("o", filepath.Join("dist", "site"), "output folder; not the repository root, nor under docs/, out/, .git/ or a source folder")
	_ = fs.Parse(args) // ExitOnError: never returns an error
	if fs.NArg() > 0 {
		return errors.New("usage: site [-o dir]")
	}
	return buildSite(".", *out)
}
