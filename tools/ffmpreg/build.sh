#!/bin/sh
#
# build.sh [-o dir] [-s sources]
#
# Rebuilds the engine module, ffmpeg compiled to WebAssembly as go-ffmpreg v0.6.22 builds it, from
# the sources pinned in tools/ffmpreg/pins, and writes dir/ffmpreg.wasm.gz (default dir:
# $TMPDIR/ffmpreg-build). It never writes into internal/video: replacing the embedded module is a
# reviewed commit of its own, with EngineSHA256 changed beside it, after TestCandidateEngine has
# compared the two (QRVT_ENGINE_CANDIDATE=dir/ffmpreg.wasm.gz; DESIGN.md section 12).
#
# The sources are fetched and checked by fetch-sources.sh into a temporary directory, or into
# -s sources, where entries already present (an unpacked source bundle) are checked instead. The
# build runs in a container (podman, else docker) whose base image is pinned by digest; every step
# after the package install runs without network, so nothing unpinned is downloaded there.

set -eu

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
out=${TMPDIR:-/tmp}/ffmpreg-build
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

mkdir -p "$out"
out=$(cd "$out" && pwd -P)
video=$(cd "$root/internal/video" 2>/dev/null && pwd -P || echo "$root/internal/video")
case "$out/" in
"$video"/* | */internal/video/*)
    echo "build.sh: $out is under internal/video; give another -o" >&2
    exit 2
    ;;
esac

# Determine available docker binary
docker=$(command -v podman) ||
    docker=$(command -v docker) ||
    {
        echo 'build.sh: neither podman nor docker found' >&2
        exit 1
    }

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
    if [ -e "$src/$name.tar.gz" ]; then
        cp "$src/$name.tar.gz" "$work/context/sources/"
    else
        cp -R "$src/$name" "$work/context/sources/"
    fi
done

tag=qrvt-ffmpreg-build:latest
"$docker" build --no-cache --file="$work/context/Dockerfile" --tag="$tag" "$work/context"
id=$("$docker" create "$tag")
"$docker" cp "$id:/build/ffmpreg.gz" "$out/ffmpreg.wasm.gz"
"$docker" rm "$id" >/dev/null

if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$out/ffmpreg.wasm.gz"
    gzip -dc "$out/ffmpreg.wasm.gz" | sha256sum
fi
echo "build.sh: wrote $out/ffmpreg.wasm.gz; compare it with QRVT_ENGINE_CANDIDATE=$out/ffmpreg.wasm.gz go test -run TestCandidateEngine ./internal/video"
