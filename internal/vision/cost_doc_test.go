package vision

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestCostBoundsDocumented: the bounds the hostile cost-ratio tests pass to geomCostRatio are the
// figures docs/SECURITY.md section 9.1 states, read back from it, so that neither can change
// without the other. A changed bound cannot be caught by its own test (a looser one still passes),
// only by disagreeing with the document.
func TestCostBoundsDocumented(t *testing.T) {
	b, err := os.ReadFile("../../docs/SECURITY.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	i, j := strings.Index(doc, "\n### 9.1 "), strings.Index(doc, "\n### 9.2 ")
	if i < 0 || j < i {
		t.Fatal("SECURITY.md section 9.1 not found")
	}
	sec := strings.Join(strings.Fields(doc[i:j]), " ")
	find := func(re string) []int {
		t.Helper()
		m := regexp.MustCompile(re).FindStringSubmatch(sec)
		if m == nil {
			t.Fatalf("SECURITY.md section 9.1 no longer says %q", re)
		}
		var out []int
		for _, v := range m[1:] {
			n, err := strconv.Atoi(v)
			if err != nil {
				t.Fatalf("%q: %v", v, err)
			}
			out = append(out, n)
		}
		return out
	}
	ratios := find("`TestDetectThreeHostile`, `TestDetectThreeHostile4K`, `TestDetectHostileGrid` and " +
		"`TestDetectHostileGrid4K` assert these as ratios to the cost reference's Detect in the same process " +
		`\((\d+), (\d+), (\d+) and (\d+) times\)`)
	mirrored := find("`TestDetectMirroredHostile4K` asserts a bound of (\\d+)")
	alloc := find(`which allocate the most \(\d+\.\d+ MB, against the bound of (\d+) MB\)`)
	first := find(`a detector's first Detect, which allocates its buffers, stays under (\d+) MB at 4K`)
	later := find(`and every later Detect under (\d+) MB`)
	for _, k := range []struct {
		name      string
		code, doc float64
	}{
		{"TestDetectThreeHostile", geomThreeMost, float64(ratios[0])},
		{"TestDetectThreeHostile4K", geomThree4KMost, float64(ratios[1])},
		{"TestDetectHostileGrid", geomGridMost, float64(ratios[2])},
		{"TestDetectHostileGrid4K", hostileGrid4KMost, float64(ratios[3])},
		{"TestDetectMirroredHostile4K", geomMirrored4KMost, float64(mirrored[0])},
		{"the 4K tests' allocation, MB", geomCost4KAlloc >> 20, float64(alloc[0])},
		{"a later Detect's allocation, MB", geomCost4KAlloc >> 20, float64(later[0])},
		{"TestFirstDetectAlloc4K, MB", geomFirst4KAlloc >> 20, float64(first[0])},
	} {
		if k.code != k.doc {
			t.Errorf("%s: the test's bound is %v, SECURITY.md section 9.1 states %v", k.name, k.code, k.doc)
		}
	}
}
