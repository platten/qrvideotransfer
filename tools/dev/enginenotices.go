package main

// The licence notices of the libraries in the embedded engine (DESIGN.md section 19, SECURITY.md
// section 8): each is a file copied byte for byte from a source pinned in tools/ffmpreg/pins, kept in
// the repository under engineNoticeDir, shipped in every release archive at the same path and in
// every Linux package under engineNoticeDocDir (.goreleaser.yaml), and required by check-dist.
// TestEngineNotices ties each file to this table, the pins and NOTICE; TestEngineNoticeSources,
// given the source bundle's archives, ties each file to its pinned source.

// engineNoticeDir is the repository folder, and the archive folder, of the notices: one folder per
// pins entry, holding each file at its path inside that source's archive.
const engineNoticeDir = "third_party/engine-notices"

// engineNoticeDocDir is the Linux packages' folder of the notices.
const engineNoticeDocDir = "/usr/share/doc/qrvt/engine-notices"

// engineNotice is one licence notice file: the pins entry whose source it is copied from, the
// library's name in NOTICE's table, its path inside that source's archive (below the archive's top
// folder), and its SHA-256.
type engineNotice struct {
	pin, notice, path, sha256 string
}

// file is the notice's path in the repository and in each release archive.
func (n engineNotice) file() string { return engineNoticeDir + "/" + n.pin + "/" + n.path }

// docFile is the notice's path in the Linux packages.
func (n engineNotice) docFile() string { return engineNoticeDocDir + "/" + n.pin + "/" + n.path }

// engineNotices lists every notice shipped, in the order of NOTICE's table.
var engineNotices = []engineNotice{
	{"ffmpeg", "ffmpeg", "LICENSE.md", "cb48bf09a11f5fb576cddb0431c8f5ed0a60157a9ec942adffc13907cbe083f2"},
	{"x264", "x264", "COPYING", "32b1062f7da84967e7019d01ab805935caa7ab7321a7ced0e30ebe75e5df1670"},
	{"vpx", "libvpx", "LICENSE", "8267348d5af1262c11d1a08de2f5afc77457755f1ac658627dd9acf71011d615"},
	{"vpx", "libvpx", "PATENTS", "cc3273e0694ea5896145e0677699b53471b03ea43021ddc50e7923fbb9f5023c"},
	{"aom", "libaom", "LICENSE", "4764a286d8b2faeaf42f4418e7d7a28d58fc8fd4d00a3d0a7f44b0a4099de7f2"},
	{"aom", "libaom", "PATENTS", "661fb8e504744e95587b556b94a58343448300606a41bea8c7a9b97125696e61"},
	{"aom", "libaom", "third_party/fastfeat/LICENSE", "499041ddee5227b6f29ca06c17803e5fe24d60f243c69635cd76b7ba08d0ddd5"},
	{"aom", "libaom", "third_party/vector/LICENSE", "ff6c857ce2708e87701323078aef115c1872a1f80a9649f86dc899b48083bc60"},
	{"opus", "opus", "COPYING", "01e1167d54a096d123cf6dfbbeb19587278845c6481d2d66d545669846079551"},
	{"webp", "libwebp", "COPYING", "5aec868f669e384a22372a4e8a1a6cd7d44c64cd451f960ca69cc170d1e13acf"},
	{"webp", "libwebp", "PATENTS", "cc3273e0694ea5896145e0677699b53471b03ea43021ddc50e7923fbb9f5023c"},
	{"lame", "LAME", "COPYING", "e64f9c5a18f56828c10a575df13ade641aa3af4512a7afe6c411256943b57aaf"},
	{"lame", "LAME", "LICENSE", "5c1f8d44f1eacbea3e1c31ff6ee11a4e1690ccbed4ee4af16de3b6eb61dc69a8"},
	{"zlib", "zlib", "LICENSE", "e32ff4e00d9d94930537635291da39e7e612703334bf6fde8c7f1686fe8a45a2"},
}
