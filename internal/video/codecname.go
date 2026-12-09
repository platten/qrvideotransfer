package video

import (
	"strconv"
	"unicode/utf8"
)

// QuoteCodec quotes a codec name taken from a recording for a message: Go-quoted, so control
// characters are escaped, and cut to 32 bytes on a character boundary. The root's
// UnsupportedCodecError and the command line's guidance both quote the codec with it.
func QuoteCodec(codec string) string {
	if len(codec) > 32 {
		i := 32
		for i > 0 && !utf8.RuneStart(codec[i]) {
			i--
		}
		codec = codec[:i]
	}
	return strconv.Quote(codec)
}
