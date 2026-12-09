package qrvt

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/platten/qrvideotransfer/internal/payload"
)

// TestCheckReportResolveErrors (M8): checkReport refuses every error payload.ResolveBeside returns
// with ErrReportPath, wrapping the resolver's own, and with the message it had. ResolveBeside
// returns two errors, ErrInsideFolder and ErrNotAFileName; checkReport had a third case for any
// other error, which no input reached. Now every error that is not ErrInsideFolder is refused as
// naming no file, wrapping the resolver's error, so a new error of the resolver cannot pass.
func TestCheckReportResolveErrors(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	sep := string(filepath.Separator)
	for _, report := range []string{dir + sep + "..", dir + sep + ".", dir + sep + "x.json" + sep, ".", "..", ""} {
		_, err := checkReport(report, out, true)
		if !errors.Is(err, ErrReportPath) || !errors.Is(err, payload.ErrNotAFileName) {
			t.Errorf("report %q: %v, want ErrReportPath wrapping payload.ErrNotAFileName", report, err)
		}
		if want := "qrvt: report path refused: " + report + " does not name a file"; err == nil || err.Error() != want {
			t.Errorf("report %q: %v, want %q", report, err, want)
		}
	}
	inside := filepath.Join(out, "r.json")
	_, err := checkReport(inside, out, true)
	if want := "qrvt: report path refused: " + inside + " is inside the output folder " + out + "; write the report elsewhere"; !errors.Is(err, ErrReportPath) || err.Error() != want {
		t.Errorf("report inside: %v, want %q", err, want)
	}
}
