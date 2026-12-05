package payload

import (
	"maps"
	"testing"
)

// TestEncodeShapesPassParentRule (M7 review, M2, the designer's condition): every shape of input an
// encode packs still round-trips under the byte-exact parent rule of FORMAT.md section 12, so the
// rule refuses no encoder output: a single file, nested folders, several roots, empty folders,
// non-ASCII names and mixed-case names. The encoder stores each folder on the way to an entry as an
// entry of its own, under the bytes the entry's path starts with.
func TestEncodeShapesPassParentRule(t *testing.T) {
	for name, tr := range map[string]tree{
		"single file":    {"only.txt": "one"},
		"nested folders": {"a/": "", "a/b/": "", "a/b/c/": "", "a/b/c/deep.txt": "deep", "a/top.txt": "top"},
		"several roots":  {"first.txt": "1", "second/": "", "second/in.txt": "2", "third/": "", "third/x/": "", "third/x/y": "3"},
		"empty folders":  {"empty/": "", "full/": "", "full/inner-empty/": "", "full/f": "f"},
		"non-ASCII": {"Ünïcödé/": "", "Ünïcödé/straße.txt": "s", "日本語/": "", "日本語/ファイル.txt": "j",
			"ελληνικά/": "", "ελληνικά/Σίσυφος": "g"},
		"mixed case": {"Docs/": "", "Docs/README.md": "r", "Docs/Sub/": "", "Docs/Sub/File.TXT": "f", "Docs/sub2/": "",
			"Docs/sub2/x": "x", "lower/": "", "lower/UPPER/": "", "lower/UPPER/MiXeD.go": "m"},
	} {
		t.Run(name, func(t *testing.T) {
			stream, _ := pack(t, PackOptions{Inputs: tr.write(t, t.TempDir())})
			out := t.TempDir()
			got, err := unpack(stream, UnpackOptions{OutputDir: out})
			if err != nil {
				t.Fatalf("Unpack: %v", err)
			}
			if have := read(t, out); !maps.Equal(have, tr) {
				t.Errorf("extracted %v, want %v", have, tr)
			}
			if dirs := len(outputDirs(t, out)); dirs != got.Dirs {
				t.Errorf("%d folders created for %d dir entries", dirs, got.Dirs)
			}
		})
	}
}
