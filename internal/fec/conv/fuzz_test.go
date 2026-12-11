package conv

import (
	"slices"
	"testing"
)

// FuzzViterbi decodes arbitrary soft bits (SECURITY.md section 9.1, "Viterbi and LDPC decoding
// from arbitrary soft bits"), each input byte one int8 soft bit, odd lengths included. It must not
// panic, and it terminates by construction (one trellis step per pair of soft bits; Viterbi has no
// iterations). Its output is len(llr)/2 bits, each 0 or 1; the last Memory of them (all, for a
// shorter output) are zero, since the trellis is traced back from the all-zero state; and the
// output is a codeword's message: decoding its clean code gives it back; and, independently of the
// decoder's own output, its code correlates with the soft bits at least as well as the all-zero
// codeword's, as any maximum-likelihood decoder's must (M8). Before M8 the decoder was
// fuzzed only through the frame header (FuzzDecodeHeader in internal/frame).
func FuzzViterbi(f *testing.F) {
	m := make([]uint8, msgBits)
	for i := range msgBits - Memory {
		m[i] = uint8(i * 7 % 3 % 2)
	}
	for _, s := range [][]int8{nil, {5}, {-128, 127, 0}, llr(Encode(m)), llr(Encode(m), 3, 50, 100, 200)} {
		b := make([]byte, len(s))
		for i, v := range s {
			b[i] = byte(v)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		soft := make([]int8, len(b))
		for i, v := range b {
			soft[i] = int8(v)
		}
		out := Decode(soft)
		if len(out) != len(soft)/2 {
			t.Fatalf("%d soft bits gave %d bits, want %d", len(soft), len(out), len(soft)/2)
		}
		for i, u := range out {
			if u > 1 {
				t.Fatalf("bit %d is %d", i, u)
			}
			if i >= len(out)-Memory && u != 0 {
				t.Fatalf("tail bit %d of %d is 1", i, len(out))
			}
		}
		if again := Decode(llr(Encode(out))); !slices.Equal(again, out) {
			t.Fatalf("the decoded message's own code decodes to another message")
		}
		// A check that holds for any maximum-likelihood decoder, whatever its own output (M8): the
		// all-zero message is among the terminated messages it chooses from, so the decoded
		// message's code correlates with the soft bits at least as well as the all-zero codeword's.
		if got, zero := correlation(Encode(out), soft), correlation(make([]uint8, 2*len(out)), soft); got < zero {
			t.Fatalf("the decoded message's code correlates %d with the soft bits, less than the all-zero codeword's %d", got, zero)
		}
	})
}

// correlation is the correlation of coded bits with soft bits: each soft bit counted positive where
// its coded bit is 0 and negative where it is 1, over the coded bits (a trailing odd soft bit is
// not counted).
func correlation(coded []uint8, soft []int8) int64 {
	var c int64
	for i, b := range coded {
		if b == 0 {
			c += int64(soft[i])
		} else {
			c -= int64(soft[i])
		}
	}
	return c
}
