package payload

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestPathDepthDocumented: the path depth SECURITY.md section 5 states ("Path depth") is read back
// from it and compared with maxComponents, so that neither can change without the other, as the
// root package's TestLimitsDocumented does for the exported limits (M8).
func TestPathDepthDocumented(t *testing.T) {
	b, err := os.ReadFile("../../docs/SECURITY.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	i, j := strings.Index(doc, "\n## 5. Limits"), strings.Index(doc, "\n## 6. ")
	if i < 0 || j < i {
		t.Fatal("SECURITY.md section 5 not found")
	}
	sec := strings.Join(strings.Fields(doc[i:j]), " ")
	for _, re := range []string{
		`\| Path depth \| ([\d,]+) components, a path rule of FORMAT\.md section 12`,
		`\| Extraction work \| Bounded by the manifest limits and the ([\d,]+)-component path rule`,
	} {
		m := regexp.MustCompile(re).FindStringSubmatch(sec)
		if m == nil {
			t.Errorf("SECURITY.md section 5 no longer says %q", re)
			continue
		}
		if n, _ := strconv.Atoi(strings.ReplaceAll(m[1], ",", "")); n != maxComponents {
			t.Errorf("maxComponents is %d, SECURITY.md section 5 states %s (%q)", maxComponents, m[1], re)
		}
	}
}
