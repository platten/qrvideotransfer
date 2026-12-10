package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The user guide's pages quote qrvt's messages, the troubleshooting page "as qrvt prints them". A quotation
// is a line of a ```text block, or a table cell that is one code span. Each is tied to the code by
// its literal fragments: with every <placeholder>, format verb and number taken as a gap, and the
// text split at those gaps and at sentence ends, every fragment must appear in a string the code
// of the packages that make the messages spells out, a literal or a concatenation of literals.

// quoteGap is what a placeholder, a format verb or a number becomes on both sides.
const quoteGap = "\x00"

var (
	quotePlaceholder = regexp.MustCompile(`"?<[^<>]+>"?`)
	quoteVerb        = regexp.MustCompile(`%[-+# 0]*[0-9]*(\.[0-9]+)?[a-zA-Z]`)
	quoteNumber      = regexp.MustCompile(`[0-9][0-9,.]*[0-9]|[0-9]`)
	quoteCell        = regexp.MustCompile("^`([^`]+)`$")
	quoteProse       = regexp.MustCompile(`"([^"]*)"`)
)

// guideQuotations returns the quotations of every page of the user guide (docs/guide/*.md), by
// "page:line": the lines of its ```text blocks; on troubleshooting.md also its table cells that are
// one code span (the other pages' tables hold flags and values), and on the other pages the
// messages their prose quotes in double quotes. Each is as written: a "qrvt: " prefix is kept,
// and is matched where the code spells it out and skipped as untied text nowhere else, since a
// code string matches anywhere in a quotation.
// troubleshooting is the number of them on troubleshooting.md.
func guideQuotations(t *testing.T) (out map[string]string, troubleshooting int) {
	pages, err := filepath.Glob(filepath.Join("..", "..", "docs", "guide", "*.md"))
	if err != nil || len(pages) == 0 {
		t.Fatalf("no guide pages: %v", err)
	}
	out = map[string]string{}
	for _, page := range pages {
		b, err := os.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(page)
		inFence, inText := false, false
		para, paraLine := "", 0
		add := func(line int, q string) { out[name+":"+strconv.Itoa(line)] = q }
		// flush adds the prose quotations of the paragraph read so far, on pages other than
		// troubleshooting.md: a message quoted in double quotes, such as calibrate.md's "measured on
		// your device: ...", read a paragraph at a time, as a quotation may run over a line break.
		// Shorter quotations are words, not messages.
		flush := func() {
			if name != "troubleshooting.md" {
				for _, m := range quoteProse.FindAllStringSubmatch(para, -1) {
					if len(m[1]) >= 16 {
						add(paraLine, m[1])
					}
				}
			}
			para = ""
		}
		for i, l := range strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n") {
			switch {
			case strings.HasPrefix(l, "```"):
				flush()
				inFence, inText = !inFence, l == "```text"
			case inText && l != "":
				add(i+1, l)
			case inFence:
			case strings.HasPrefix(l, "|"):
				flush()
				if name != "troubleshooting.md" {
					continue // the other pages' tables hold flags and their values, not messages
				}
				for _, c := range strings.Split(strings.Trim(l, "|"), "|") {
					if m := quoteCell.FindStringSubmatch(strings.TrimSpace(c)); m != nil {
						add(i+1, m[1])
					}
				}
			case strings.TrimSpace(l) == "":
				flush()
			default:
				if para == "" {
					paraLine = i + 1
				}
				para += " " + strings.TrimSpace(l)
			}
		}
		flush()
	}
	for at := range out {
		if strings.HasPrefix(at, "troubleshooting.md:") {
			troubleshooting++
		}
	}
	return out, troubleshooting
}

// codeStrings returns the strings spelled out in the non-test Go files of the packages in dirs:
// every literal, and every concatenation, with any operand that is not a literal as a gap, each
// with its format verbs and numbers as gaps.
func codeStrings(t *testing.T, dirs ...string) []string {
	var out []string
	var flat func(e ast.Expr) string
	flat = func(e ast.Expr) string {
		switch x := e.(type) {
		case *ast.BasicLit:
			if s, err := strconv.Unquote(x.Value); err == nil && x.Kind == token.STRING {
				return s
			}
		case *ast.BinaryExpr:
			if x.Op == token.ADD {
				return flat(x.X) + flat(x.Y)
			}
		case *ast.ParenExpr:
			return flat(x.X)
		}
		return quoteGap
	}
	for _, d := range dirs {
		files, _ := filepath.Glob(filepath.Join(d, "*.go"))
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(file, func(n ast.Node) bool {
				if e, ok := n.(ast.Expr); ok {
					if _, lit := e.(*ast.BasicLit); lit || isConcat(e) {
						s := strings.ReplaceAll(flat(e), "%%", "\x01")
						s = quoteNumber.ReplaceAllString(quoteVerb.ReplaceAllString(s, quoteGap), quoteGap)
						out = append(out, strings.ReplaceAll(s, "\x01", "%"))
					}
				}
				return true
			})
		}
	}
	return out
}

func isConcat(e ast.Expr) bool {
	b, ok := e.(*ast.BinaryExpr)
	return ok && b.Op == token.ADD
}

// TestGuideQuotesTheCode: every message a page of the user guide quotes (every page since M8, the
// troubleshooting page alone before) is spelled out by the code of the root package, internal/cli,
// internal/cli/ui, internal/payload, internal/pipeline, internal/calib or internal/video; a
// quotation tied to none is reported with its page and line.
func TestGuideQuotesTheCode(t *testing.T) {
	code := codeStrings(t, filepath.Join("..", ".."), ".", filepath.Join("..", "payload"), filepath.Join("..", "pipeline"),
		filepath.Join("..", "calib"), filepath.Join("..", "video"), "ui")
	var res []*regexp.Regexp
	for _, s := range code {
		var parts []string
		for _, p := range strings.Split(s, quoteGap) {
			if p != "" {
				parts = append(parts, regexp.QuoteMeta(p))
			}
		}
		if longest(parts) >= 6 {
			// Case-insensitive: a message may be capitalised when it is printed.
			res = append(res, regexp.MustCompile("(?i)"+strings.Join(parts, "(.*?)")))
		}
	}
	quotes, troubleshooting := guideQuotations(t)
	if troubleshooting < 40 {
		t.Fatalf("%d quotations found in troubleshooting.md, want the page's 40 or more", troubleshooting)
	}
	for line, q := range quotes {
		q = quoteNumber.ReplaceAllString(quotePlaceholder.ReplaceAllString(q, quoteGap), quoteGap)
		// A prose quotation may be a part of a message, such as "passed with margin": it is tied
		// when it has no gap and lies within one string of the code.
		if !strings.HasPrefix(line, "troubleshooting.md:") && !strings.Contains(q, quoteGap) &&
			slices.ContainsFunc(code, func(s string) bool { return strings.Contains(strings.ToLower(s), strings.ToLower(q)) }) {
			continue
		}
		covered := make([]bool, len(q))
		for _, re := range res {
			for _, m := range re.FindAllStringSubmatchIndex(q, -1) {
			next:
				for i := m[0]; i < m[1]; i++ {
					for g := 2; g < len(m); g += 2 {
						if i >= m[g] && i < m[g+1] {
							continue next
						}
					}
					covered[i] = true
				}
			}
		}
		// A quotation must have a letter outside its gaps, or nothing of it would be checked.
		if !regexp.MustCompile(`[A-Za-z]`).MatchString(q) {
			t.Errorf("%s: untied: %q has no text outside its placeholders and numbers", line, quotes[line])
		}
		// Every letter outside a gap must lie in the literal text of some match.
		for _, run := range regexp.MustCompile(`[^\x00]+`).FindAllStringIndex(q, -1) {
			for i := run[0]; i < run[1]; i++ {
				if !covered[i] && (q[i] >= 'a' && q[i] <= 'z' || q[i] >= 'A' && q[i] <= 'Z') {
					t.Errorf("%s: untied: %q is in no string of the code", line, q[run[0]:run[1]])
					break
				}
			}
		}
	}
}

// longest returns the length of the longest of parts, each a quoted regular expression.
func longest(parts []string) int {
	n := 0
	for _, p := range parts {
		n = max(n, len(p))
	}
	return n
}
