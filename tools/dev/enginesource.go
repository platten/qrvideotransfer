package main

// The hosted engine source (the owner's answer of 2026-12-10, M8's engine swap): the bundle that
// tools/ffmpreg/fetch-sources.sh -b writes for the embedded engine is published once for each
// engine version, as the one asset of this repository's release engine-source-<the first 8 hex
// digits of EngineSHA256>, and NOTICE and the written offer link it. Its identity is recorded here,
// outside tools/ffmpreg, because a pin inside the folder the bundle copies would change the bundle.
// The release workflow's verify job requires the asset with this SHA-256 (check-engine-source), and
// check-pins refuses while it is the placeholder.
const (
	// engineSourceTag is the engine-source release's tag. TestEngineSourceTagFollowsEngine ties it to
	// internal/video's EngineSHA256, so that a new engine cannot ship pointing at the old bundle.
	engineSourceTag = "engine-source-52c58d29"
	// engineSourceAsset is the release's one asset, the bundle.
	engineSourceAsset = "qrvt_" + engineSourceTag + "_ffmpreg-source.tar.gz"
	// engineSourceURL is where NOTICE and the offer say the bundle is.
	engineSourceURL = "https://github.com/platten/qrvideotransfer/releases/download/" + engineSourceTag + "/" + engineSourceAsset
	// engineSourceSHA256 is the bundle's SHA-256, as fetch-sources.sh -b wrote it.
	engineSourceSHA256 = toBePinned
	// engineSourceMadeWith names the GNU tar and gzip versions that wrote the bundle.
	engineSourceMadeWith = toBePinned
)
