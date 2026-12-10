package cli

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/platten/qrvideotransfer/internal/frame"
	"github.com/platten/qrvideotransfer/internal/prng"
	"github.com/platten/qrvideotransfer/internal/render"
	"github.com/platten/qrvideotransfer/internal/video"
	"github.com/platten/qrvideotransfer/internal/vision"
)

// settingCells and settingModes are the --cell and --mode values the documentation offers.
var (
	settingCells = []int{4, 8, 12, 16}
	settingModes = []string{"bw", "gray4", "color"}
)

// TestEncodeSettingsLocated (designer's ruling Q4, M8; DESIGN.md section 19, "Portrait grids not
// located"): every encode setting the documentation offers in landscape, each --resolution preset
// at each --cell in each --mode, that encode accepts (fitCell), is rendered as encode renders it
// and must be located by the decoder's detector on the rendered frame itself, the simulator's best
// case. Settings encode refuses are skipped, as no video of them can exist. A square frame of each
// preset's height (H x H) is located too, so it is allowed.
func TestEncodeSettingsLocated(t *testing.T) {
	for _, p := range presets {
		for _, size := range [][2]int{{p.w, p.h}, {p.h, p.h}} {
			w, h := size[0], size[1]
			for _, cell := range settingCells {
				fw, fh, err := fitCell(w, h, cell, "", true)
				if err != nil {
					continue // refused by encode
				}
				gx, gy := fw/cell, fh/cell
				for _, mode := range settingModes {
					if !locatedPlain(t, gx, gy, cell, uint8(modes[mode])) {
						t.Errorf("not located: %s (%dx%d) --cell %d --mode %s, grid %d x %d", p.name, w, h, cell, mode, gx, gy)
					}
				}
			}
		}
	}
}

// TestEncodePortraitRefused (designer's ruling Q4, M8): every portrait setting, each --resolution
// preset with its sides swapped (WxH taller than wide) at each --cell, is refused by encode and
// calibrate make (fitCell) before anything is rendered, as a usage error with advice: 31 of them
// were not located on the rendered frame itself (DESIGN.md section 19).
func TestEncodePortraitRefused(t *testing.T) {
	for _, p := range presets {
		w, h := p.h, p.w
		for _, cell := range settingCells {
			for _, small := range []bool{true, false} { // encode, calibrate make
				_, _, err := fitCell(w, h, cell, "", small)
				if err == nil {
					t.Errorf("%dx%d --cell %d (small %v): accepted, want refused", w, h, cell, small)
					continue
				}
				var u *usageError
				msg, g := splitGuidance(err)
				want := fmt.Sprintf("--resolution %dx%d: portrait frames are not supported; the width must be at least the height", w, h)
				if !errors.As(err, &u) || ExitCode(err) != exitUsage || msg != want || !strings.Contains(g, "landscape resolution") {
					t.Errorf("%dx%d --cell %d (small %v): %v (exit %d), want a usage error %q with advice", w, h, cell, small, err,
						ExitCode(err), want)
				}
			}
		}
	}
}

// locatedPlain renders one code frame of a gx x gy grid at the given cell and modulation, with
// random symbols, and reports whether the decoder's detector locates it.
func locatedPlain(t *testing.T, gx, gy, cell int, mod uint8) bool {
	t.Helper()
	r, err := render.New(gx, gy, cell, mod)
	if err != nil {
		t.Fatal(err)
	}
	w, h := r.Size()
	hd := frame.Header{Version: frame.Version, Session: 7, FrameIndex: 0, TotalFrames: 4, GridX: uint16(gx), GridY: uint16(gy), //nolint:gosec // grids below 2048
		Modulation: mod, InnerCode: 2}
	syms := make([]uint8, len(r.Layout().DataCells()))
	g := prng.SplitMix64{State: uint64(gx*7919 + gy*31 + cell)} //nolint:gosec // small positive values
	for i := range syms {
		syms[i] = uint8(g.Next() >> 56)
	}
	f := &video.Frame{W: w, H: h, Bits: 8, Y: make([]uint16, w*h), Cb: make([]uint16, w*h/4), Cr: make([]uint16, w*h/4)}
	if err := r.Render(f, hd, syms); err != nil {
		t.Fatal(err)
	}
	var d vision.FinderDetector
	_, ok := d.Detect(f, nil)
	return ok
}
