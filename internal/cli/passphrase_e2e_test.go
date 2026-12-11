package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	qrvt "github.com/platten/qrvideotransfer"
)

// TestEncryptedWithoutPassphraseEndToEnd: an encrypted transfer decoded through the command line
// with the real root package, with no --passphrase-file and no terminal, exits 4, the passphrase and
// signature class, not 1 (designer's ruling, M8; a behaviour change before v1). The error line says
// the transfer is encrypted and no passphrase was given, with no "payload: reading the passphrase"
// in it, and the advice line names --passphrase-file. Nothing is written.
func TestEncryptedWithoutPassphraseEndToEnd(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.txt")
	if err := os.WriteFile(in, []byte("an encrypted transfer\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code := filepath.Join(dir, "code.mp4")
	if _, err := qrvt.Encode(context.Background(), qrvt.EncodeOptions{Inputs: []string{in}, Output: code,
		Profile:    qrvt.Profile{Width: 848, Height: 480},
		Passphrase: func() (string, error) { return "correct horse", nil }, TempDir: dir}); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	_, errOut, err := runRoot(t, "decode", code, "-o", out)
	if got := ExitCode(err); got != exitAuth {
		t.Errorf("exit %d, want %d (%v)", got, exitAuth, err)
	}
	lines := strings.Split(strings.TrimRight(errOut, "\n"), "\n")
	last2 := lines[max(len(lines)-2, 0):]
	want := []string{"qrvt: the transfer is encrypted and no passphrase was given",
		"Give the passphrase with --passphrase-file, or run qrvt in a terminal to be asked."}
	if len(last2) != 2 || last2[0] != want[0] || last2[1] != want[1] {
		t.Errorf("stderr ends %q, want %q", last2, want)
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("the output folder was created")
	}
	// --json: the error line has exit 4 and the advice in its guidance field.
	jsonOut, _, err := runRoot(t, "--json", "decode", code, "-o", out)
	jl := strings.Split(strings.TrimSpace(jsonOut), "\n")
	if ExitCode(err) != exitAuth || !strings.Contains(jl[len(jl)-1], "--passphrase-file") {
		t.Errorf("--json: exit %d, last line %q", ExitCode(err), jl[len(jl)-1])
	}
}
