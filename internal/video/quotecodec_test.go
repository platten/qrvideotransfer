package video

import (
	"strconv"
	"strings"
	"testing"
)

// TestQuoteCodec (M8): QuoteCodec, which the root's UnsupportedCodecError and the command line's
// guidance both use, Go-quotes a codec name and cuts it to 32 bytes on a character boundary, never
// inside a character. Before M8 the cut was written in each of them.
func TestQuoteCodec(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"", `""`},
		{"vp9", `"vp9"`},
		{"a\x1b[31mb\n", `"a\x1b[31mb\n"`},
		{strings.Repeat("a", 32), strconv.Quote(strings.Repeat("a", 32))},
		{strings.Repeat("a", 33), strconv.Quote(strings.Repeat("a", 32))},
		{strings.Repeat("é", 20), strconv.Quote(strings.Repeat("é", 16))},              // 2-byte characters, the cut at a boundary
		{"a" + strings.Repeat("é", 20), strconv.Quote("a" + strings.Repeat("é", 15))},  // the cut inside a character, moved back
		{strings.Repeat("a", 30) + "€x", strconv.Quote(strings.Repeat("a", 30))},       // a 3-byte character over the bound
		{strings.Repeat("a", 29) + "€x", strconv.Quote(strings.Repeat("a", 29) + "€")}, // one ending exactly at it
		{strings.Repeat("\x80", 40), strconv.Quote("")},                                // no character starts before the bound
	} {
		if got := QuoteCodec(c.in); got != c.want {
			t.Errorf("QuoteCodec(%q) = %s, want %s", c.in, got, c.want)
		}
	}
}
