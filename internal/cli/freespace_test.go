package cli

import (
	"errors"
	"strings"
	"testing"

	qrvt "github.com/platten/qrvideotransfer"
)

// TestFreeSpaceGuidance (M7 review, M1): a decode refused for free disk space exits 5, and the
// guidance names the space needed and the space available, says that nothing was written, and
// does not call the input hostile.
func TestFreeSpaceGuidance(t *testing.T) {
	err := &qrvt.LimitError{Limit: "free disk space", Value: 8 << 30, Max: 3 << 20}
	g := guide(err, nil, nil)
	var ge *guidedError
	if !errors.As(g, &ge) || ExitCode(g) != exitRefused {
		t.Fatalf("%v (exit %d)", g, ExitCode(g))
	}
	for _, w := range []string{"8589934592 bytes (8.0 GiB)", "3145728 bytes (3.0 MiB)", "Nothing was written"} {
		if !strings.Contains(ge.guidance, w) {
			t.Errorf("%q lacks %q", ge.guidance, w)
		}
	}
	if strings.Contains(ge.guidance, "hostile") {
		t.Errorf("%q calls the input hostile", ge.guidance)
	}
	if got := sizeText(1000); got != "1000 bytes" {
		t.Errorf("sizeText(1000) = %q", got)
	}
}
