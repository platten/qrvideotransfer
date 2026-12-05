package qrvt_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	qrvt "github.com/platten/qrvideotransfer"
	"github.com/platten/qrvideotransfer/internal/cli"
	"github.com/platten/qrvideotransfer/internal/video"
)

// TestEngineLimitIsLimitError is a regression test for security review 5, finding F2: a recording
// refused by an engine limit of SECURITY.md section 5 (here MaxDecodedPixelsPerInputByte, from the
// probe of testdata/video/skip.mkv) reached the command line as a bare video.LimitError, which
// ExitCode mapped to 1 ("any other failure"), not to 5 ("unsafe archive, a limit exceeded, or an
// unsupported version"), and which got none of the limit guidance ("No flag raises it: the input
// is unusual, damaged or hostile").
func TestEngineLimitIsLimitError(t *testing.T) {
	_, err := qrvt.Decode(context.Background(), qrvt.DecodeOptions{
		Recordings: []string{filepath.Join("testdata", "video", "skip.mkv")},
		OutputDir:  filepath.Join(t.TempDir(), "out"),
		Backend:    "embedded",
	})
	var le *video.LimitError
	if !errors.As(err, &le) || le.Limit != "MaxDecodedPixelsPerInputByte" {
		t.Fatalf("decode: %v, want the MaxDecodedPixelsPerInputByte limit", err)
	}
	var ql *qrvt.LimitError
	if !errors.As(err, &ql) {
		t.Errorf("the engine limit is not a *qrvt.LimitError: %T %v", err, err)
	} else if ql.Limit != le.Limit || ql.Flag != "" || ql.Value <= ql.Max ||
		!strings.HasPrefix(err.Error(), "qrvt: MaxDecodedPixelsPerInputByte exceeded: ") || !strings.Contains(err.Error(), le.Hint) {
		t.Errorf("converted engine limit %+v, message %q; want the limit's name, no flag, the value over the limit and the engine's message", *ql, err)
	}
	if code := cli.ExitCode(err); code != 5 {
		t.Errorf("exit code %d for an engine limit, want 5 (a limit exceeded)", code)
	}
}
