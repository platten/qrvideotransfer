#!/bin/sh
#
# fetch-sources.sh [-o dir] [-b bundle.tar.gz]
#
# Downloads every source pinned in tools/ffmpreg/pins into dir (default ./ffmpreg-sources) and
# checks each against its pin: a git source's checked-out commit, a download's SHA-256. It builds
# nothing. An entry already in dir is checked, not fetched again, so an unpacked source bundle can
# be given back to build.sh -s. The container image is not fetched: the Dockerfile names it by its
# pinned digest, which the container tool checks when it pulls it.
#
# With -b, it also copies tools/ffmpreg (the Dockerfile, the build scripts, ffmpeg.patch, pins,
# LICENSE and these scripts) into dir/ffmpreg and writes dir as a gzipped tar: the per-release
# source bundle qrvt_<version>_ffmpreg-source.tar.gz (DESIGN.md section 12). Writing it needs GNU
# tar, for a reproducible archive.
#
# It refuses to run while any pin is still the placeholder TO-BE-PINNED.

set -eu

here=$(cd "$(dirname "$0")" && pwd)
pins="$here/pins"
out=./ffmpreg-sources
bundle=

usage() {
    echo 'usage: fetch-sources.sh [-o dir] [-b bundle.tar.gz]' >&2
    exit 2
}

while getopts o:b: opt; do
    case $opt in
    o) out=$OPTARG ;;
    b) bundle=$OPTARG ;;
    *) usage ;;
    esac
done
shift $((OPTIND - 1))
[ $# -eq 0 ] || usage

die() {
    echo "fetch-sources.sh: $*" >&2
    exit 1
}

# entries prints the pins file's entries, without comments and blank lines.
entries() {
    sed -e 's/#.*//' -e '/^[[:space:]]*$/d' "$pins"
}

if entries | grep -q 'TO-BE-PINNED'; then
    entries | grep 'TO-BE-PINNED' >&2
    die 'the pins above are still TO-BE-PINNED; fill them first (see the head of tools/ffmpreg/pins)'
fi

# sha256 prints a file's SHA-256.
sha256() {
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$1" | cut -d ' ' -f 1
    else
        shasum -a 256 "$1" | cut -d ' ' -f 1
    fi
}

# hex checks that $2 is $1 lower-case hex digits.
hex() {
    case $2 in
    *[!0-9a-f]* | '') return 1 ;;
    esac
    [ "${#2}" -eq "$1" ]
}

# clean checks that a git work tree is at commit $2 with nothing changed, added or ignored.
clean() {
    [ "$(git -C "$1" rev-parse HEAD)" = "$2" ] || return 1
    [ -z "$(git -C "$1" status --porcelain --ignored --untracked-files=all)" ]
}

# fetch_git <name> <tag or branch> <url> <commit> <with tag>
fetch_git() {
    dir="$out/$1"
    if [ -e "$dir" ]; then
        clean "$dir" "$4" || die "$dir is not $3 at $4, unchanged"
        echo "$1: $dir checked, $4"
        return
    fi
    rm -rf "$dir.part"
    mkdir -p "$dir.part"
    git -C "$dir.part" init -q
    git -C "$dir.part" config advice.detachedHead false
    if [ "$5" = yes ]; then
        git -C "$dir.part" fetch -q --depth=1 "$3" "+refs/tags/$2:refs/tags/$2"
        got=$(git -C "$dir.part" rev-parse "refs/tags/$2^{commit}")
        [ "$got" = "$4" ] || die "$1: tag $2 of $3 names $got, pinned $4"
    else
        git -C "$dir.part" fetch -q --depth=1 "$3" "$4"
    fi
    git -C "$dir.part" checkout -q --detach "$4"
    clean "$dir.part" "$4" || die "$1: checkout of $4 is not clean"
    mv "$dir.part" "$dir"
    echo "$1: $3 $2 at $4"
}

# fetch_file <name> <url> <sha256>
fetch_file() {
    file="$out/$1.tar.gz"
    if [ ! -e "$file" ]; then
        curl --proto '=https' --tlsv1.2 -fsSL "$2" -o "$file.part"
        mv "$file.part" "$file"
    fi
    got=$(sha256 "$file")
    [ "$got" = "$3" ] || die "$file has SHA-256 $got, pinned $3"
    echo "$1: $file, SHA-256 $3"
}

mkdir -p "$out"
# The rest of a line after the five fields is a note, for people; it is not read.
entries | while read -r name kind version url pin _note; do
    case $kind:$url in
    image:* | *:https://*) ;;
    *) die "$name: $url is not https" ;;
    esac
    case $kind in
    image)
        hex 64 "${pin#sha256:}" && [ "${pin%%:*}" = sha256 ] || die "$name: $pin is not sha256:<64 hex>"
        echo "$name: image $url:$version@$pin, pulled by the container tool"
        ;;
    git-tag)
        hex 40 "$pin" || die "$name: $pin is not a full commit"
        fetch_git "$name" "$version" "$url" "$pin" yes
        ;;
    git)
        hex 40 "$pin" || die "$name: $pin is not a full commit"
        fetch_git "$name" "$version" "$url" "$pin" no
        ;;
    file)
        hex 64 "$pin" || die "$name: $pin is not a SHA-256"
        fetch_file "$name" "$url" "$pin"
        ;;
    *)
        die "$name: unknown kind $kind"
        ;;
    esac
done

if [ -n "$bundle" ]; then
    rm -rf "$out/ffmpreg"
    mkdir "$out/ffmpreg"
    cp "$here/README.md" "$here/Dockerfile" "$here/LICENSE" "$here/pins" "$here/environ" "$here/ffmpeg.patch" \
        "$here/install_binaryen.sh" "$here/build.sh" "$here/fetch-sources.sh" "$here"/build_*.sh \
        "$out/ffmpreg/"
    tar --sort=name --mtime=@0 --owner=0 --group=0 --numeric-owner \
        -C "$out" -czf "$bundle" .
    echo "bundle: $bundle, SHA-256 $(sha256 "$bundle")"
fi
