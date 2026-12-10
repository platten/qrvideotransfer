# tools/ffmpreg

This folder rebuilds qrvt's embedded video engine, ffmpeg n5.1.10 compiled to WebAssembly
(`internal/video/ffmpreg.wasm.gz`), from source. It keeps the build of
[go-ffmpreg](https://codeberg.org/gruf/go-ffmpreg) v0.6.22, which produced the module qrvt embeds,
with the same libraries. Every input is pinned in `pins`. DESIGN.md section 12 ("Rebuild") and
SECURITY.md section 8 describe it.

The module qrvt embeds is this folder's build of the pins (M8's engine swap, 2026-12-10):
decompressed SHA-256 `52c58d29157b646a78542e1db56d3afcd1d80dd60a966fed64c9f72a1a6359aa`
(`EngineSHA256`, which two clean builds reproduced), recompressed with GNU gzip 1.12 `-9n` to
7,767,237 bytes. Every input is pinned, the git inputs' archives included (2026-12-09), and the
base image by the digest of its linux/amd64 manifest (2026-12-10). `build.sh` builds with `--platform linux/amd64`, so an arm64 host builds under
emulation.

## Files

- `pins`: every input with its URL, version and SHA-256, image digest or commit, and for each
  download a note on upstream's checksum. Fill a download pin with
  `go run ./tools/dev ffmpreg-pins -dir <folder outside the repository>` (`-only <names>` for some
  of them): it follows redirects over https only, compares a download with a recorded pin, and
  fetches the checksum file a note names (`checksum=<url>`), printing whether the SHA-256 listed
  for the download's file name matched. `-git <names>` fetches git inputs at their pinned commits
  instead, for reading, and runs nothing from them. A git pin's commit comes from `git ls-remote`,
  and its archive pin from `fetch-sources.sh -r`.
- `fetch-sources.sh [-o dir] [-b bundle.tar.gz] [-r]`: fetches every pinned source, checks it, and
  builds nothing.
  - A download is fetched over https only (redirects included) and checked by SHA-256.
  - A git input is fetched into a temporary clone, its commit checked, and written as a plain
    archive, `git archive --format=tar --prefix=<name>/` of the commit (no user or system
    configuration, `tar.umask` 0022) through `gzip -n`; the clone is discarded, so no `.git`
    reaches the sources or the bundle. git writes the commit's time as every entry's time, so
    nothing local leaks in.
  - The archive pin is the SHA-256 of the uncompressed tar stream, beside the git version that
    recorded it; gzip does not enter it.
  - An entry already present (a sources folder, or an unpacked bundle given to `build.sh -s`) is
    checked by its hash only, and git is never run in it.
  - `-r` records the archive pins. With `-b` it writes a source bundle,
    `qrvt_<version>_ffmpreg-source.tar.gz`: the archives, the downloads, and this folder with
    the pins file used, in GNU tar with every entry's time 0, owner 0 and sorted names, through
    `gzip -n`, so two bundles of the same pins on one machine are the same bytes. Releases do not
    carry it. It is published once for each engine version (owner's answer, 2026-12-10), as the
    one asset, `qrvt_engine-source-<id>_ffmpreg-source.tar.gz`, of the repository's
    `engine-source-<id>` release, where `<id>` is the first 8 hex digits of `EngineSHA256`; NOTICE
    and the offer link it, `tools/dev` records its SHA-256 outside this folder (so that recording
    it does not change the bundle), and the release workflow's verify job refuses a tag until the
    asset exists with that SHA-256 (`check-engine-source`). NOTICE and each release's notes also
    carry a written offer of the module's complete corresponding source for at least three years,
    requested through the repository's issue tracker; `-b`, run at the release's tag, is how a
    request is fulfilled. The release's
    `check-dist`, which runs after publication, fails the release workflow when an archive's
    NOTICE lacks the offer; the gate before publication is `tools/dev`'s `TestRepositoryOffer` and
    `TestReleaseOfferGuard`, in the tag commit's CI, which the verify job's `ci-result` requires.
  - It refuses to run while any pin is `TO-BE-PINNED`.
- `build.sh [-o dir] [-s sources]`: fetches the sources (or checks those in `-s`), then builds the
  module in a container (podman, else docker) and writes `dir/ffmpreg.wasm.gz`, by default in the
  repository's `dist/ffmpreg`. Before it creates anything or looks for a container tool, it refuses
  an output under `internal/video` and an output folder that is a symbolic link; the module is
  copied out under a temporary name and renamed into place. `build_ffmpeg.sh` (vendored, unchanged)
  compresses with `gzip -9` without `-n`, so `build.sh` decompresses the module and recompresses
  it with `gzip -9n`: no name, time 0. The reproducible identity of a build is the decompressed
  module's SHA-256 (`EngineSHA256`); the `.gz` is byte-identical only with the same gzip
  implementation and version. binaryen is the x86_64 Linux release,
  so every build runs with `--platform linux/amd64`, under emulation on an arm64 host. Compare the
  result with the embedded module:

  ```
  QRVT_ENGINE_CANDIDATE=<dir>/ffmpreg.wasm.gz go test -run TestCandidateEngine ./internal/video
  ```

  Set `QRVT_ENGINE_CANDIDATE_ALL_FRAMES=1` as well to compare every frame. That switch is for a
  local comparison only: the hand-started `ffmpreg-rebuild.yml` workflow builds and runs the
  default comparison (the first 48 frames of each clip), and does not set it.
- `Dockerfile`, `environ`, `install_binaryen.sh` and `build_*.sh`: go-ffmpreg v0.6.22's build,
  changed only where a pin replaces a clone or an unchecked download (each source is unpacked from
  `/sources/<name>.tar.gz`), where opus's model is put in place before its `autogen.sh`, and where
  `git apply /ffmpeg.patch` became `patch -p1 --forward < /ffmpeg.patch` (with `patch` added to
  the packages), so that no build script runs git, wget or curl. The build fails loudly unless
  `patch` exits 0 and the patch's two new files exist; the first builds (2026-12-10) applied it. The base image is named by digest, and every step after the package install runs
  without network.
- `ffmpeg.patch` and `LICENSE`: byte copies of go-ffmpreg v0.6.22's `build/ffmpeg.patch` and
  `LICENSE` (the GPL-3.0), taken from the Go module cache. They are checked against the SHA-256
  values in `tools/dev`'s `TestFfmpregVendoredUnchanged`.

## Trust order

1. A fresh fetch is anchored on the commit id, which git itself verifies: a tag must still name
   the pinned commit, and a branch input is fetched by its commit.
2. The tar stream's hash then lets an existing archive, or a bundle, be re-checked without running
   git.
3. If a different git ever writes a different tar for the same commit, the check fails closed and
   names both git versions. Confirm the commit, then re-derive the archive pins with
   `fetch-sources.sh -r`; never edit them to match. No particular git is installed on the runner,
   and no job records pins there.

## Version strings

An archive has no git history for the version scripts to read, so `fetch-sources.sh` writes each
project's own version file into its archive from the pinned version, through the project's own
mechanism, and no version script is edited: opus's `package_version` (`AUTO_UPDATE=no` and
`PACKAGE_VERSION`, in update_version's own form) and ffmpeg's `VERSION` (the pinned tag, which
`ffbuild/version.sh` reads first; the embedded module reports `ffmpeg version n5.1.10`). These
files are inside the archives, so the archive pins, and a source bundle made from them, cover them. A rebuilt
module's `-version` must name the pinned version (`TestCandidateEngine`). The version strings are a
known, intended difference from upstream's module.

## x264

Upstream clones x264's master branch, unpinned. The x264 revision of go-ffmpreg's own module,
embedded before M8's engine swap, could not be determined: its encoder writes only "x264 - core
165", with no revision or commit. The module embedded now is built from the pinned commit below,
and writes the same "core 165". Its
version.sh reads a revision only from git history (more than one commit), which upstream's
depth-1 clone did not have, and has no file to set it; nothing is written, so a rebuilt module's
revision stays empty too. `pins` takes the head of x264's stable branch instead, as of 2026-12-09,
and the pins file and any source bundle made from it carry the exact commit.

## opus

opus's `autogen.sh` downloads a DNN model unless it is already in place; the model is pinned as
`opus-model`, at the SHA-256 opus names, and matched on its first fetch. `build_opus.sh`'s
configure flags enable none of DRED, deep PLC or OSCE, so the model is probably not linked;
DESIGN.md section 19's licence-and-linking check is to confirm it.
