#!/bin/sh
#
# build.sh [-o dir] [-s sources]
#
# Rebuilds the engine module, ffmpeg compiled to WebAssembly as go-ffmpreg v0.6.22 builds it, from
# the sources pinned in tools/ffmpreg/pins, and writes dir/ffmpreg.wasm.gz (default dir: the
# repository's dist/ffmpreg). It never writes into internal/video: replacing the embedded module is
# a reviewed commit of its own, with EngineSHA256 changed beside it, after TestCandidateEngine has
# compared the two (QRVT_ENGINE_CANDIDATE=dir/ffmpreg.wasm.gz; DESIGN.md section 12).
#
# Before it creates anything or looks for a container tool, it refuses an output folder under
# internal/video (after resolving .. and symbolic links) and an output folder that is itself a
# symbolic link. The module is copied out under a temporary name and then renamed into place, so
# a link planted at dir/ffmpreg.wasm.gz is replaced, not followed.
#
# The sources are fetched and checked by fetch-sources.sh into a temporary folder, or into
# -s sources, where entries already present (an unpacked source bundle) are checked by their
# SHA-256 only. The build runs in a container (podman, else docker) whose base image is pinned by
# digest; every step after the package install runs without network, so nothing unpinned is
# downloaded there. binaryen is the x86_64 Linux release and the base image is pinned by its
# linux/amd64 manifest, so the build always runs with --platform linux/amd64; an arm64 host builds
# under emulation, much more slowly.

set -eu

here=$(cd "$(dirname "$0")" && pwd -P)
root=$(cd "$here/../.." && pwd -P)
out=$root/dist/ffmpreg
src=

usage() {
    echo 'usage: build.sh [-o dir] [-s sources]' >&2
    exit 2
}

while getopts o:s: opt; do
    case $opt in
    o) out=$OPTARG ;;
    s) src=$OPTARG ;;
    *) usage ;;
    esac
done
shift $((OPTIND - 1))
[ $# -eq 0 ] || usage

refuse() {
    echo "build.sh: $*" >&2
    exit 2
}

# resolve prints a path made absolute, with .. and the symbolic links of its longest existing
# prefix resolved, creating nothing.
resolve() {
    p=$1
    case $p in
    /*) ;;
    *) p=$(pwd -P)/$p ;;
    esac
    rest=
    while [ ! -d "$p" ]; do
        rest=/$(basename "$p")$rest
        p=$(dirname "$p")
    done
    p=$(cd "$p" && pwd -P)$rest
    # Fold the .. and . left in the part that does not exist yet.
    printf '%s\n' "$p" | awk -F/ '{ n = 0; for (i = 2; i <= NF; i++) { if ($i == "" || $i == ".") continue; if ($i == "..") { if (n > 0) n--; continue } s[++n] = $i } r = ""; for (i = 1; i <= n; i++) r = r "/" s[i]; print (r == "" ? "/" : r) }'
}

[ ! -L "$out" ] || refuse "$out is a symbolic link; give a real folder"
target=$(resolve "$out")
video=$(resolve "$root/internal/video")
case "$target" in
"$video" | "$video"/* | */internal/video/* | */internal/video)
    refuse "$out is under internal/video; give another -o"
    ;;
esac

# Determine available docker binary
docker=$(command -v podman) ||
    docker=$(command -v docker) ||
    {
        echo 'build.sh: neither podman nor docker found' >&2
        exit 1
    }

mkdir -p "$target"
out=$target

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

if [ -z "$src" ]; then
    src="$work/sources"
fi
"$here/fetch-sources.sh" -o "$src"

# The build context: the Dockerfile, the vendored scripts and patch, and the checked sources.
mkdir "$work/context"
cp "$here/Dockerfile" "$here/environ" "$here/ffmpeg.patch" "$here/install_binaryen.sh" \
    "$here"/build_*.sh "$work/context/"
mkdir "$work/context/sources"
for name in binaryen zlib png x264 webp lame opus opus-model vpx aom ffmpeg; do
    cp "$src/$name.tar.gz" "$work/context/sources/"
done

tag=qrvt-ffmpreg-build:latest
"$docker" build --platform linux/amd64 --no-cache --file="$work/context/Dockerfile" --tag="$tag" "$work/context"
id=$("$docker" create "$tag")
"$docker" cp "$id:/build/ffmpreg.gz" "$work/ffmpreg.gz"
"$docker" rm "$id" >/dev/null
# The vendored build_ffmpeg.sh compresses with gzip -9 without -n, so its .gz carries a time and a
# name. Recompress with gzip -9n: no name, time 0. The decompressed module is unchanged, and its
# SHA-256 is the reproducible identity; the .gz is the same bytes only with the same gzip.
gzip -dc "$work/ffmpreg.gz" >"$work/ffmpreg.wasm"
part=$(mktemp "$out/.ffmpreg.wasm.gz.XXXXXX")
gzip -9n <"$work/ffmpreg.wasm" >"$part"
mv -f "$part" "$out/ffmpreg.wasm.gz"

if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$out/ffmpreg.wasm.gz"
    gzip -dc "$out/ffmpreg.wasm.gz" | sha256sum
fi
echo "build.sh: wrote $out/ffmpreg.wasm.gz; compare it with QRVT_ENGINE_CANDIDATE=$out/ffmpreg.wasm.gz go test -run TestCandidateEngine ./internal/video"
