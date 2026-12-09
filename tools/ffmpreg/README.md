# tools/ffmpreg

This folder rebuilds qrvt's embedded video engine, ffmpeg n5.1.10 compiled to WebAssembly
(`internal/video/ffmpreg.wasm.gz`), from source. It keeps the build of
[go-ffmpreg](https://codeberg.org/gruf/go-ffmpreg) v0.6.22, which produced the module qrvt embeds,
with the same libraries. Every input is pinned in `pins`. DESIGN.md section 12 ("Rebuild") and
SECURITY.md section 8 describe it.

**Not yet run.** No container build has been allowed yet, and the module qrvt embeds is still
go-ffmpreg's own build. Every input is pinned (2026-12-09) except the base image's digest, which
is still `TO-BE-PINNED` while it waits on the owner's answer about container builds; until it is
filled, `fetch-sources.sh` refuses to run.

## Files

- `pins`: every input with its URL, version and SHA-256, image digest or commit, and for each
  download a note on upstream's checksum. Fill a download pin with
  `go run ./tools/dev ffmpreg-pins -dir <folder outside the repository>`, which also fetches the
  checksum file a note names (`checksum=<url>`) and prints whether it matched, and a git pin with
  `git ls-remote`.
- `fetch-sources.sh [-o dir] [-b bundle.tar.gz]`: downloads every pinned source, checks it against
  its pin, and builds nothing. With `-b` it also writes the per-release source bundle,
  `qrvt_<version>_ffmpreg-source.tar.gz`. It refuses to run while any pin is `TO-BE-PINNED`.
- `build.sh [-o dir] [-s sources]`: fetches the sources, then builds the module in a container
  (podman, else docker) and writes `dir/ffmpreg.wasm.gz`. It never writes into `internal/video`.
  Compare the result with the embedded module:

  ```
  QRVT_ENGINE_CANDIDATE=<dir>/ffmpreg.wasm.gz go test -run TestCandidateEngine ./internal/video
  ```

  Set `QRVT_ENGINE_CANDIDATE_ALL_FRAMES=1` as well to compare every frame. That switch is for a
  local comparison only: the hand-started `ffmpreg-rebuild.yml` workflow builds and runs the
  default comparison (the first 48 frames of each clip), and does not set it.
- `Dockerfile`, `environ`, `install_binaryen.sh` and `build_*.sh`: go-ffmpreg v0.6.22's build,
  changed only where a pin replaces a clone or an unchecked download, and where `git apply
  /ffmpeg.patch` became `patch -p1 --forward < /ffmpeg.patch` (with `patch` added to the
  packages), so that no build script runs git. Only a real build can confirm that `patch` applies
  the git-format patch, its two new files included. The base image is named by
  digest, and every step after the package install runs without network.
- `ffmpeg.patch` and `LICENSE`: byte copies of go-ffmpreg v0.6.22's `build/ffmpeg.patch` and
  `LICENSE` (the GPL-3.0), taken from the Go module cache. They are checked against the SHA-256
  values in `tools/dev`'s `TestFfmpregVendoredUnchanged`.

## x264

Upstream clones x264's master branch, unpinned. The x264 revision of the shipped module could not
be determined: its encoder writes only "x264 - core 165", with no revision or commit. `pins` takes
the head of x264's stable branch instead, as of 2026-12-09.
