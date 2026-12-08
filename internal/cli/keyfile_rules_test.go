package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Regression tests for security review 5, finding F1. SECURITY.md section 6: "one trailing line
// ending (LF or CRLF) is accepted and nothing else; a key file over 4 KiB is refused". The CLI read
// at most 4096 bytes of a key file (without the +1 that detects a larger file) and trimmed all
// surrounding white space before the strict parser, so key files the stated rules refuse were
// accepted by qrvt encode --sign-key and qrvt decode --verify-key.

// keyFileRuleBreaks returns key files that break the rules of SECURITY.md section 6, built around
// the key line line.
func keyFileRuleBreaks(line string) map[string]string {
	return map[string]string{
		// Over 4 KiB: the key line and 5,000 line endings.
		"over 4 KiB, line endings": line + strings.Repeat("\n", 5000),
		// Over 4 KiB, and the bytes after the first 4 KiB, never read, are not white space.
		"over 4 KiB, text beyond the first 4 KiB": line + "\n" + strings.Repeat(" ", 5000) + "this is not a key file",
		// Within 4 KiB, but more than one trailing line ending, or other white space.
		"two line endings":    line + "\n\n",
		"leading spaces":      "   " + line + "\n",
		"trailing tab":        line + "\t\n",
		"lone CR line ending": line + "\r",
	}
}

// TestVerifyKeyFileRules: qrvt decode --verify-key with a public key file that breaks the key-file
// rules of SECURITY.md section 6 is refused as a usage error.
func TestVerifyKeyFileRules(t *testing.T) {
	for name, content := range keyFileRuleBreaks(testPub) {
		t.Run(name, func(t *testing.T) {
			f := newFiles(t)
			key := filepath.Join(f.dir, "k.pub")
			if err := os.WriteFile(key, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			fa := &fakeAPI{}
			_, _, err := run(t, fa, nil, "decode", f.r1, "-o", f.dir, "--verify-key", key)
			if err == nil || ExitCode(err) != exitUsage {
				t.Errorf("a %d-byte public key file that breaks SECURITY.md section 6 was accepted (error %v, API called %v)",
					len(content), err, fa.dec != nil)
			}
		})
	}
}

// TestKeyFileLineEndings: a key file with no line ending, LF or CRLF is accepted for both flags,
// and the key line reaches the API without its line ending.
func TestKeyFileLineEndings(t *testing.T) {
	for _, end := range []string{"", "\n", "\r\n"} {
		f := newFiles(t)
		pub := filepath.Join(f.dir, "k.pub")
		priv := filepath.Join(f.dir, "k.key")
		if err := os.WriteFile(pub, []byte(testPub+end), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(priv, []byte(testPriv+end), 0o600); err != nil {
			t.Fatal(err)
		}
		fa := &fakeAPI{}
		if _, _, err := run(t, fa, nil, "decode", f.r1, "-o", f.dir, "--verify-key", pub); err != nil {
			t.Fatalf("%q: decode: %v", end, err)
		}
		if got := string(fa.dec.VerifyKeys[0]); got != testPub {
			t.Errorf("%q: verify key %q, want %q", end, got, testPub)
		}
		fa = &fakeAPI{}
		if _, _, err := run(t, fa, nil, "encode", f.a, "-o", filepath.Join(f.dir, "o.mp4"), "--sign-key", priv); err != nil {
			t.Fatalf("%q: encode: %v", end, err)
		}
		if got := string(fa.enc.SignKey); got != testPriv {
			t.Errorf("%q: sign key %q, want %q", end, got, testPriv)
		}
	}
}

// TestSignKeyFileRules: the same for qrvt encode --sign-key and a private key file.
func TestSignKeyFileRules(t *testing.T) {
	for name, content := range keyFileRuleBreaks(testPriv) {
		t.Run(name, func(t *testing.T) {
			f := newFiles(t)
			key := filepath.Join(f.dir, "k.key")
			if err := os.WriteFile(key, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			fa := &fakeAPI{}
			_, _, err := run(t, fa, nil, "encode", f.a, "-o", filepath.Join(f.dir, "o.mp4"), "--sign-key", key)
			if err == nil || ExitCode(err) != exitUsage {
				t.Errorf("a %d-byte private key file that breaks SECURITY.md section 6 was accepted (error %v, API called %v)",
					len(content), err, fa.enc != nil)
			}
		})
	}
}
