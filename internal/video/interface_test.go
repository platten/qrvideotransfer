package video

import (
	"strings"
	"testing"

	"github.com/tetratelabs/wazero"
)

// tinyModule assembles a WebAssembly module with the given imports (module.name, each of type t0,
// () -> ()), local functions (each of type t0 or t1, (i32) -> ()) and exports of those functions by
// index, for interfaceDiff's tests.
func tinyModule(imports []string, funcTypes []byte, exports map[string]byte) []byte {
	sec := func(id byte, body []byte) []byte { return append([]byte{id, byte(len(body))}, body...) }
	name := func(s string) []byte { return append([]byte{byte(len(s))}, s...) }
	b := []byte{0, 'a', 's', 'm', 1, 0, 0, 0}
	b = append(b, sec(1, []byte{2, 0x60, 0, 0, 0x60, 1, 0x7f, 0})...)
	imp := []byte{byte(len(imports))}
	for _, i := range imports {
		m, n, _ := strings.Cut(i, ".")
		imp = append(append(append(imp, name(m)...), name(n)...), 0, 0)
	}
	b = append(b, sec(2, imp)...)
	b = append(b, sec(3, append([]byte{byte(len(funcTypes))}, funcTypes...))...)
	exp := []byte{byte(len(exports))}
	for _, n := range []string{"run", "go", "other"} {
		if idx, ok := exports[n]; ok {
			exp = append(append(exp, name(n)...), 0, idx)
		}
	}
	b = append(b, sec(7, exp)...)
	code := []byte{byte(len(funcTypes))}
	for range funcTypes {
		code = append(code, 2, 0, 0x0b)
	}
	return append(b, sec(10, code)...)
}

// TestInterfaceDiff: interfaceDiff, TestCandidateEngine's interface check, finds a renamed export,
// a changed signature and a duplicated import, and nothing between two identical modules; it
// compares lists, not sets, so a duplicate is not lost (review finding 7).
func TestInterfaceDiff(t *testing.T) {
	rt := wazero.NewRuntime(t.Context())
	defer func() { _ = rt.Close(t.Context()) }()
	compile := func(m []byte) wazero.CompiledModule {
		t.Helper()
		cm, err := rt.CompileModule(t.Context(), m)
		if err != nil {
			t.Fatal(err)
		}
		return cm
	}
	base := compile(tinyModule([]string{"env.f"}, []byte{0}, map[string]byte{"run": 1}))
	for name, c := range map[string]struct {
		m    []byte
		want string
	}{
		"same":      {tinyModule([]string{"env.f"}, []byte{0}, map[string]byte{"run": 1}), ""},
		"renamed":   {tinyModule([]string{"env.f"}, []byte{0}, map[string]byte{"go": 1}), "exported functions"},
		"signature": {tinyModule([]string{"env.f"}, []byte{1}, map[string]byte{"run": 1}), "exported functions"},
		"duplicate": {tinyModule([]string{"env.f", "env.f"}, []byte{0}, map[string]byte{"run": 2}), "imported functions"},
	} {
		diff := interfaceDiff(base, compile(c.m))
		switch {
		case c.want == "" && len(diff) != 0:
			t.Errorf("%s: %q, want no difference", name, diff)
		case c.want != "" && (len(diff) == 0 || !strings.Contains(strings.Join(diff, "\n"), c.want)):
			t.Errorf("%s: %q, want a difference in %s", name, diff, c.want)
		}
	}
}

// TestListDiffAllowed: a difference in the encoder, decoder, demuxer or muxer lists fails unless the
// allow-list names it with a reason.
func TestListDiffAllowed(t *testing.T) {
	allow := map[string]string{" D.V... h264  H.264": "a test's reason"}
	if bad := unlistedDiffs([]string{" D.V... h264  H.264"}, []string{" D.V... hevc  HEVC"}, allow); len(bad) != 1 || bad[0] != " D.V... hevc  HEVC" {
		t.Errorf("unlistedDiffs = %q, want the unlisted removal only", bad)
	}
	if bad := unlistedDiffs(nil, nil, nil); len(bad) != 0 {
		t.Errorf("no difference gave %q", bad)
	}
	for list, entries := range candidateListAllowed {
		for e, why := range entries {
			if strings.TrimSpace(why) == "" {
				t.Errorf("%s allow-list entry %q has no reason", list, e)
			}
		}
	}
}

// TestCandidateVersion: a rebuilt candidate's -version must name the pinned ffmpeg version, read
// from tools/ffmpreg/pins; the check is skipped for the embedded module itself (its SHA-256 is
// EngineSHA256), which is only reported.
func TestCandidateVersion(t *testing.T) {
	v, err := pinnedFFmpegVersion()
	if err != nil || v != "n5.1.10" {
		t.Fatalf("the pinned ffmpeg version is %q, %v; want n5.1.10", v, err)
	}
	if err := checkCandidateVersion("ffmpeg version n5.1.10 Copyright (c) 2000-2025 the FFmpeg developers\nbuilt with clang", v); err != nil {
		t.Errorf("the pinned version was refused: %v", err)
	}
	for _, out := range []string{"ffmpeg version 5.1.10 Copyright", "ffmpeg version git-2026-01-01-abcdef0 Copyright", "ffmpeg version n5.1.100 Copyright", ""} {
		if err := checkCandidateVersion(out, v); err == nil {
			t.Errorf("%q was accepted", out)
		}
	}
}
