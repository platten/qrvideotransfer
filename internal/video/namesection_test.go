package video

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// wasmFunctionNames reads a WebAssembly module's function names from its "name" custom section
// (subsection 1), walking only the section headers; found is false when the module has no name
// section or the section has no function names.
func wasmFunctionNames(mod []byte) (names []string, found bool, err error) {
	if len(mod) < 8 || !bytes.Equal(mod[:8], []byte{0, 'a', 's', 'm', 1, 0, 0, 0}) {
		return nil, false, errors.New("not a WebAssembly 1 module")
	}
	p := mod[8:]
	for len(p) > 0 {
		id := p[0]
		size, n, err := wasmU32(p[1:])
		if err != nil {
			return nil, false, err
		}
		body := p[1+n:]
		if uint64(size) > uint64(len(body)) {
			return nil, false, errors.New("section runs past the end of the module")
		}
		body, p = body[:size], body[size:]
		if id != 0 {
			continue
		}
		name, rest, err := wasmName(body)
		if err != nil {
			return nil, false, err
		}
		if name != "name" {
			continue
		}
		for len(rest) > 0 {
			sub := rest[0]
			subSize, m, err := wasmU32(rest[1:])
			if err != nil {
				return nil, false, err
			}
			sb := rest[1+m:]
			if uint64(subSize) > uint64(len(sb)) {
				return nil, false, errors.New("name subsection runs past its section")
			}
			sb, rest = sb[:subSize], sb[subSize:]
			if sub != 1 {
				continue
			}
			count, k, err := wasmU32(sb)
			if err != nil {
				return nil, false, err
			}
			sb = sb[k:]
			for range count {
				_, k, err := wasmU32(sb) // the function index
				if err != nil {
					return nil, false, err
				}
				var s string
				if s, sb, err = wasmName(sb[k:]); err != nil {
					return nil, false, err
				}
				names = append(names, s)
			}
			return names, true, nil
		}
	}
	return nil, false, nil
}

// wasmU32 reads an unsigned LEB128 number of at most 32 bits.
func wasmU32(b []byte) (v uint32, n int, err error) {
	for shift := 0; n < len(b) && shift < 35; shift += 7 {
		c := b[n]
		n++
		v |= uint32(c&0x7f) << shift
		if c&0x80 == 0 {
			return v, n, nil
		}
	}
	return 0, 0, errors.New("bad LEB128 number")
}

// wasmName reads a length-prefixed UTF-8 name.
func wasmName(b []byte) (string, []byte, error) {
	l, n, err := wasmU32(b)
	if err != nil {
		return "", nil, err
	}
	if uint64(l) > uint64(len(b)-n) {
		return "", nil, fmt.Errorf("name of %d bytes runs past its section", l)
	}
	return string(b[n : n+int(l)]), b[n+int(l):], nil
}

// ffmpegPNGNames are the png_ function names in the embedded module, all ffmpeg's own (its PNG
// decoder, encoder, parser and image probe), not libpng's. png_write_chunk and png_write_row are
// libpng API names too, so the case that libpng is not linked rests on libpngAPINames, of which the
// module holds none; this list guards against a new png_ name going unnoticed.
var ffmpegPNGNames = []string{
	"png_choose_filter", "png_dec_end", "png_dec_init", "png_enc_close", "png_enc_init", "png_filter_row",
	"png_parse", "png_probe", "png_write_chunk", "png_write_image_data", "png_write_row",
}

// libpngAPINames are functions any program that uses libpng calls, so a module that links libpng
// holds at least one of them.
var libpngAPINames = []string{
	"png_create_read_struct", "png_create_read_struct_2", "png_create_write_struct",
	"png_create_write_struct_2", "png_create_info_struct", "png_read_info", "png_read_image",
	"png_write_info", "png_sig_cmp", "png_get_libpng_ver", "png_access_version_number",
	"png_image_begin_read_from_memory",
}

// NOTICE's sentences on what the module links, which TestEngineNameSection establishes: each must
// be in NOTICE (with white space normalised) while the module's names bear it out.
const (
	noticeLibpng = "libpng v1.6.58 is built by the same scripts but is not linked: the module's function names " +
		"hold no libpng function, and each png_ function in it is ffmpeg's own."
	noticeLibcxx = "libc++ is on the link line, but the module's function names (its name section) hold no C++ " +
		"function: no mangled name and no C++ runtime function."
	noticeLibcxxRow = "(linked by flag; no symbols found)"
	noticeOpusModel = "opus's neural network model is unpacked by its build but not compiled: opus compiles the " +
		"model's sources only with DRED, deep PLC or OSCE, and the build enables none of them."
	noticeAomPrecaution = "with the licences of libaom's fastfeat and vector code, shipped as a precaution; not found in " +
		"the module's names."
)

// aomPrecautionPrefixes begin the functions of libaom's fastfeat (third_party/fastfeat: fast9.c,
// nonmax.c) and vector (third_party/vector: vector.c) code, whose licences NOTICE ships as a
// precaution although the module holds none of them.
var aomPrecautionPrefixes = []string{"aom_fast9_", "aom_nonmax_", "aom_vector_"}

// minEngineNames is a floor on the module's function names (21,592 in the module embedded since
// M8's engine swap), so that a name section emptied or misread cannot pass.
const minEngineNames = 20000

// knownEngineNames are functions the module must hold: libaom's encoder entry and ffmpeg's own png_
// functions, so that the parser is seen to read the real names.
var knownEngineNames = append([]string{"av1_encode"}, ffmpegPNGNames...)

// noticeText returns NOTICE with white space normalised.
func noticeText(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "NOTICE"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(strings.Fields(string(b)), " ")
}

// TestNoticeStatesLinking: NOTICE holds each of its sentences on what the module links, word for
// word as TestEngineNameSection checks them.
func TestNoticeStatesLinking(t *testing.T) {
	notice := noticeText(t)
	for _, s := range []string{noticeLibpng, noticeLibcxx, noticeLibcxxRow, noticeOpusModel, noticeAomPrecaution} {
		if !strings.Contains(notice, s) {
			t.Errorf("NOTICE lacks %q", s)
		}
	}
}

// opusDNNPrefixes begin the functions of opus's DNN code, which its build compiles only with DRED,
// deep PLC or OSCE (dnn/lpcnet.h, dnn/dred_encoder.h, dnn/osce.h, dnn/fargan.h).
var opusDNNPrefixes = []string{"lpcnet_", "dred_", "osce_", "fargan_"}

// TestEngineNameSection reads the embedded module's function names, from its name custom section
// (kept by the build's wasm-opt --debuginfo), for DESIGN.md section 19's licence-and-linking check,
// which NOTICE states: libpng is not linked (no libpng function; every png_ name is one of ffmpeg's
// own), and no C++ function is in the module (no mangled _Z name and no __cxa_ runtime function),
// although libc++ is on the link line; and no function of opus's DNN code (opusDNNPrefixes) is in
// it, nor of libaom's fastfeat and vector code (aomPrecautionPrefixes). It requires at least
// minEngineNames names and every one of knownEngineNames, and, for each finding, NOTICE's sentence
// on it (noticeLibpng, noticeLibcxx and noticeLibcxxRow, noticeOpusModel, noticeAomPrecaution): a
// new engine that changes a finding, or a NOTICE that changes its sentence,
// fails here.
func TestEngineNameSection(t *testing.T) {
	mod, err := engineWasm()
	if err != nil {
		t.Fatal(err)
	}
	names, found, err := wasmFunctionNames(mod)
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("the engine module has no function names: libpng's and libc++'s presence is not established; update NOTICE and DESIGN.md section 19")
	}
	var png, cxx []string
	for _, n := range names {
		switch {
		case strings.HasPrefix(n, "png_"):
			png = append(png, n)
		case strings.HasPrefix(n, "_Z"), strings.HasPrefix(n, "__cxa_"):
			cxx = append(cxx, n)
		}
	}
	slices.Sort(png)
	t.Logf("%d function names; png_ names %q; C++ names %d", len(names), png, len(cxx))
	// The names are the real ones: enough of them, and the known ones among them (review N6).
	if len(names) < minEngineNames {
		t.Errorf("the engine module has %d function names, fewer than %d: the name section is misread or stripped", len(names), minEngineNames)
	}
	for _, n := range knownEngineNames {
		if !slices.Contains(names, n) {
			t.Errorf("the engine module has no function %s", n)
		}
	}
	// Each finding, and NOTICE's sentence on it: a change on either side fails (review L5).
	notice := noticeText(t)
	stated := func(s string) {
		if !strings.Contains(notice, s) {
			t.Errorf("the module bears out NOTICE's sentence %q, which NOTICE lacks", s)
		}
	}
	libpng := false
	for _, n := range libpngAPINames {
		if slices.Contains(names, n) {
			libpng = true
			t.Errorf("the engine module holds libpng's %s: libpng is linked; ship its LICENSE and correct NOTICE's %q", n, noticeLibpng)
		}
	}
	for _, n := range png {
		if !slices.Contains(ffmpegPNGNames, n) {
			libpng = true
			t.Errorf("the engine module holds %s, not one of ffmpeg's known png_ functions: check whether libpng is linked (NOTICE: %q)", n, noticeLibpng)
		}
	}
	if !libpng {
		stated(noticeLibpng)
	}
	// opus's DNN code (DRED, deep PLC, OSCE: dnn/lpcnet_sources.mk) is not in the module.
	dnn := false
	for _, n := range names {
		for _, p := range opusDNNPrefixes {
			if strings.HasPrefix(n, p) {
				dnn = true
				t.Errorf("the engine module holds opus's DNN function %s: opus's model may be linked; correct NOTICE's %q", n, noticeOpusModel)
			}
		}
	}
	if !dnn {
		stated(noticeOpusModel)
	}
	// libaom's fastfeat and vector code, whose licences ship as a precaution, is not in the module.
	aom := false
	for _, n := range names {
		for _, p := range aomPrecautionPrefixes {
			if strings.HasPrefix(n, p) {
				aom = true
				t.Errorf("the engine module holds libaom's %s: its fastfeat or vector code is linked; correct NOTICE's %q", n, noticeAomPrecaution)
			}
		}
	}
	if !aom {
		stated(noticeAomPrecaution)
	}
	if len(cxx) > 0 {
		t.Errorf("the engine module holds %d C++ functions (%q…): libc++ may be in the module; correct NOTICE's %q", len(cxx), cxx[:min(len(cxx), 5)], noticeLibcxx)
	} else {
		stated(noticeLibcxx)
		stated(noticeLibcxxRow)
	}
	// The parser reads a module it builds itself.
	tiny := []byte{0, 'a', 's', 'm', 1, 0, 0, 0, 0, 15, 4, 'n', 'a', 'm', 'e', 1, 8, 2, 0, 1, 'f', 1, 2, 'g', 'h'}
	if got, ok, err := wasmFunctionNames(tiny); err != nil || !ok || !slices.Equal(got, []string{"f", "gh"}) {
		t.Errorf("wasmFunctionNames(tiny) = %q, %v, %v", got, ok, err)
	}
	if _, ok, err := wasmFunctionNames(tiny[:8]); err != nil || ok {
		t.Errorf("a module without a name section: found %v, %v", ok, err)
	}
}
