package vision

import (
	"testing"
)

// TestDetectMirrored: a capture mirrored left to right, as a front camera films, is located with
// its corners named as the code's, on a 16:9 grid, where the sides of the finder rectangle tell the
// mirror image apart, and on a square grid, where only the header read through the reflected
// geometry does (FORMAT.md section 4.1). Its header reads and the mesh fits. Simulated only: no
// mirrored real footage exists.
func TestDetectMirrored(t *testing.T) {
	for _, k := range []struct {
		name         string
		gx, gy, w, h int
		fill         float64
	}{{"16:9", 212, 120, 1920, 1080, 0.8}, {"square", 120, 120, 1280, 1280, 0.6}} {
		c := geomNewCode(t, k.gx, k.gy, 4, 2, 4, 21)
		cfg := geomConfig(t, "handheld", k.w, k.h)
		cfg.Geometry.Mirror, cfg.Geometry.Fill = true, k.fill
		for i, p := range geomPoses(t, c, cfg, raceSize(6, 2), 900) {
			var d FinderDetector
			q, ok := d.Detect(p.f, nil)
			if !ok {
				t.Errorf("%s pose %d: not located", k.name, i)
				continue
			}
			if v := geomJudge(c, p.tr, q, d.hidden, true, true, 0); v != geomExact {
				t.Errorf("%s pose %d: quad %v judged %d, want exact", k.name, i, q, v)
			}
			hs, ok := SlotReader{}.Read(p.f, q)
			if !ok || int(hs[0].FrameIndex) >= len(c.headers) || hs[0] != c.headers[hs[0].FrameIndex] {
				t.Errorf("%s pose %d: header %v %v", k.name, i, hs, ok)
			}
			if _, _, err := (MeshFitter{}).Fit(p.f, q, c.layout); err != nil {
				t.Errorf("%s pose %d: mesh: %v", k.name, i, err)
			}
		}
	}
}
