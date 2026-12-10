#!/bin/sh
#
# fetch-sources.sh [-o dir] [-b bundle.tar.gz] [-p pins] [-r]
#
# Fetches every source pinned in tools/ffmpreg/pins into dir (default ./ffmpreg-sources) as a
# plain archive, <name>.tar.gz, and checks each against its pin. It builds nothing, and no source
# keeps a .git folder.
#
# - A download (kind file) is fetched over https only, redirects included, and checked against its
#   SHA-256.
# - A git input (kinds git-tag and git) is fetched into a temporary clone: a git-tag input by its
#   tag, which must still name the pinned commit, a git input by its commit. The clone's commit is
#   checked, then written out with git archive --format=tar --prefix=<name>/ <commit>, through
#   gzip -n, and the clone is discarded. For opus and ffmpeg, the project's own version file is
#   added from the pinned version (opus's package_version, ffmpeg's VERSION), since an archive
#   has no git history for their version scripts to read. The SHA-256 of the uncompressed tar
#   stream is checked against the pin's archive=<sha256>, beside git=<version>, the git that
#   recorded it; gzip does not enter it. A different git could write a different tar for the same
#   commit: then the check fails closed, naming both git versions, and the archive pins are to be
#   re-derived with -r after confirming the commit, never edited to match.
# - An entry already in dir (a sources folder, or an unpacked source bundle given back to build.sh
#   -s) is checked by its tar stream's SHA-256 (or a download by its SHA-256) only; git is never
#   run on it.
# - The container image is not fetched: the Dockerfile names it by its pinned digest, which the
#   container tool checks when it pulls it.
#
# -r records the archive pins: it fetches every git input, checks its commit, writes its archive
# and prints "<name> archive=<sha256> git=<version>", whatever the archive pins say. It needs
# network, like any fresh fetch.
#
# With -b, it also copies tools/ffmpreg (the Dockerfile, the build scripts, ffmpeg.patch, the pins
# file used, LICENSE, the README and these scripts) into dir/ffmpreg and writes dir as the
# source bundle qrvt_<version>_ffmpreg-source.tar.gz (DESIGN.md section 12): GNU tar with every
# entry's time 0, owner 0 and sorted names, through gzip -n. Releases do not carry it. It is
# published once for each engine version, as the asset of the repository's engine-source-<first 8
# hex of EngineSHA256> release, which NOTICE links; run at a release's tag, it also fulfils a
# request under the written offer in NOTICE.
#
# -p reads another pins file (tests). It refuses to run while any pin is still the placeholder
# TO-BE-PINNED (with -r, any but an archive pin or the image's digest).

set -eu

here=$(cd "$(dirname "$0")" && pwd)
pins="$here/pins"
out=./ffmpreg-sources
bundle=
record=no

usage() {
    echo 'usage: fetch-sources.sh [-o dir] [-b bundle.tar.gz] [-p pins] [-r]' >&2
    exit 2
}

while getopts o:b:p:r opt; do
    case $opt in
    o) out=$OPTARG ;;
    b) bundle=$OPTARG ;;
    p) pins=$OPTARG ;;
    r) record=yes ;;
    *) usage ;;
    esac
done
shift $((OPTIND - 1))
[ $# -eq 0 ] || usage

die() {
    echo "fetch-sources.sh: $*" >&2
    exit 1
}

# An empty -o would turn the clean-ups below into ones on /.
[ -n "$out" ] || die "-o is empty; give a folder"

# -b writes the bundle with GNU tar's --sort, --mtime, --owner and --mode: gtar if present, else tar
# when it is GNU tar (macOS's bsdtar is not). Checked before anything is created; fetching and
# checking without -b need no GNU tar.
gnutar=
if [ -n "$bundle" ]; then
    if command -v gtar >/dev/null 2>&1; then
        gnutar=gtar
    elif tarver=$(tar --version 2>/dev/null) && case $tarver in *"GNU tar"*) true ;; *) false ;; esac then
        gnutar=tar
    else
        die "-b needs GNU tar (gtar, or GNU tar as tar), for a reproducible bundle; none was found"
    fi
fi

# entries prints the pins file's entries, without comments and blank lines.
entries() {
    sed -e 's/#.*//' -e '/^[[:space:]]*$/d' "$pins"
}

if [ "$record" = no ] && entries | grep -q 'TO-BE-PINNED'; then
    entries | grep 'TO-BE-PINNED' >&2
    die 'the pins above are still TO-BE-PINNED; fill them first (see the head of tools/ffmpreg/pins)'
fi

# urlok checks that a URL is https; QRVT_FFMPREG_ALLOW_FILE_URLS=1 also allows file:// URLs, for
# tools/dev's tests of this script against a local repository only.
urlok() {
    case $1 in
    https://*) return 0 ;;
    file://*) [ "${QRVT_FFMPREG_ALLOW_FILE_URLS:-}" = 1 ] ;;
    *) return 1 ;;
    esac
}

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

# noteval prints the value of the word <key>=<value> in a note, if any.
noteval() {
    key=$1
    shift
    set -f
    for w in $*; do
        case $w in
        "$key"=*) echo "${w#"$key"=}" ;;
        esac
    done
    set +f
}

# git, isolated from the user's and the system's configuration, with hooks off and no prompt, so
# that nothing from a fetched repository runs.
pgit() {
    GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null GIT_TERMINAL_PROMPT=0 \
        git -c core.hooksPath=/dev/null -c advice.detachedHead=false "$@"
}

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# version_file <name> <version> <dir>: the project's own version file, from the pinned version,
# for the version scripts that read git otherwise; prints the path, or nothing.
version_file() {
    case $1 in
    opus)
        # update_version's own form; AUTO_UPDATE=no keeps it as written.
        printf 'AUTO_UPDATE=no\nPACKAGE_VERSION="%s"\n' "${2#v}" >"$3/package_version"
        echo "$3/package_version"
        ;;
    ffmpeg)
        # ffbuild/version.sh takes the version from VERSION first.
        printf '%s\n' "$2" >"$3/VERSION"
        echo "$3/VERSION"
        ;;
    esac
}

# tarsha prints the SHA-256 of a gzipped file's uncompressed stream: an archive pin does not
# depend on gzip.
tarsha() {
    gzip -t "$1" || die "$1 is not a gzip file"
    gzip -dc "$1" >"$work/stream.tar"
    sha256 "$work/stream.tar"
    rm -f "$work/stream.tar"
}

# fetch_git <name> <tag or branch> <url> <commit> <with tag> <archive pin> <pinned git version>
fetch_git() {
    file="$out/$1.tar.gz"
    if [ "$record" = no ] && [ -e "$file" ]; then
        got=$(tarsha "$file")
        [ "$got" = "$6" ] || die "$file's tar stream has SHA-256 $got, pinned $6 with git version $7; it was made by another archive or another git, not run here. A different git can write a different tar for the same commit: confirm the commit, then re-derive the archive pins with fetch-sources.sh -r rather than editing them"
        echo "$1: $file checked, tar SHA-256 $6"
        return
    fi
    tmp="$work/$1"
    rm -rf "$tmp"
    mkdir -p "$tmp/repo" "$tmp/add"
    pgit -C "$tmp/repo" init -q
    if [ "$5" = yes ]; then
        pgit -C "$tmp/repo" fetch -q --depth=1 --no-tags "$3" "+refs/tags/$2:refs/tags/$2"
        got=$(pgit -C "$tmp/repo" rev-parse "refs/tags/$2^{commit}")
        [ "$got" = "$4" ] || die "$1: tag $2 of $3 names $got, pinned $4"
    else
        pgit -C "$tmp/repo" fetch -q --depth=1 --no-tags "$3" "$4"
    fi
    got=$(pgit -C "$tmp/repo" rev-parse "$4^{commit}")
    [ "$got" = "$4" ] || die "$1: fetched $got, pinned $4"
    add=$(version_file "$1" "$2" "$tmp/add")
    # The tar stream is as independent of this machine as git allows: no user or system
    # configuration (pgit), tar.umask set here, a fixed --prefix and --format=tar. git writes the
    # commit's time as every entry's time, so no local time leaks in.
    if [ -n "$add" ]; then
        pgit -c tar.umask=0022 -C "$tmp/repo" archive --format=tar --prefix="$1/" --add-file="$add" -o "$tmp/$1.tar" "$4"
    else
        pgit -c tar.umask=0022 -C "$tmp/repo" archive --format=tar --prefix="$1/" -o "$tmp/$1.tar" "$4"
    fi
    got=$(sha256 "$tmp/$1.tar")
    gzip -n "$tmp/$1.tar"
    gitver=$(git --version)
    gitver=${gitver#git version }
    gitver=${gitver%% *} # Apple's git appends " (Apple Git-NNN)"; the pin is one word
    if [ "$record" = yes ]; then
        mv "$tmp/$1.tar.gz" "$file"
        echo "$1 archive=$got git=$gitver"
    else
        [ "$got" = "$6" ] || die "$1: the tar stream of $4 has SHA-256 $got with git version $gitver, pinned $6 with git version $7. A different git can write a different tar for the same commit: confirm the commit, then re-derive the archive pins with fetch-sources.sh -r rather than editing them"
        mv "$tmp/$1.tar.gz" "$file"
        echo "$1: $3 $2 at $4, tar SHA-256 $got"
    fi
    rm -rf "$tmp"
}

# fetch_file <name> <url> <sha256>
fetch_file() {
    file="$out/$1.tar.gz"
    if [ ! -e "$file" ]; then
        curl --proto '=https' --proto-redir '=https' --tlsv1.2 -fsSL "$2" -o "$file.part"
        mv "$file.part" "$file"
    fi
    got=$(sha256 "$file")
    [ "$got" = "$3" ] || die "$file has SHA-256 $got, pinned $3"
    echo "$1: $file, SHA-256 $3"
}

mkdir -p "$out"
rm -rf "$out"/*.part
# The rest of a line after the five fields is a note; fetch-sources reads its archive= and git=
# words.
entries | while read -r name kind version url pin note; do
    case $name in
    *[!a-z0-9-]* | '' | -*) die "pins: $name is not a name of lower-case letters, digits and hyphens" ;;
    esac
    if [ "$kind" != image ]; then
        urlok "$url" || die "$name: $url is not https"
    fi
    case $kind in
    image)
        if [ "$record" = no ]; then
            hex 64 "${pin#sha256:}" && [ "${pin%%:*}" = sha256 ] || die "$name: $pin is not sha256:<64 hex>"
            echo "$name: image $url:$version@$pin, pulled by the container tool"
        fi
        ;;
    git-tag | git)
        hex 40 "$pin" || die "$name: $pin is not a full commit"
        # The note is split into words unquoted, so globbing is off around it.
        set -f
        archive=$(noteval archive $note)
        gitpin=$(noteval git $note)
        set +f
        [ "$record" = yes ] || hex 64 "$archive" || die "$name: archive=$archive is not a SHA-256"
        withtag=no
        [ "$kind" = git ] || withtag=yes
        fetch_git "$name" "$version" "$url" "$pin" "$withtag" "$archive" "$gitpin"
        ;;
    file)
        if [ "$record" = no ]; then
            hex 64 "$pin" || die "$name: $pin is not a SHA-256"
            fetch_file "$name" "$url" "$pin"
        fi
        ;;
    *)
        die "$name: unknown kind $kind"
        ;;
    esac
done

if [ -n "$bundle" ]; then
    case $bundle in
    "$out"/* | "$out") die "the bundle $bundle would be inside $out" ;;
    esac
    rm -rf "$out/ffmpreg"
    mkdir "$out/ffmpreg"
    cp "$here/README.md" "$here/Dockerfile" "$here/LICENSE" "$here/environ" "$here/ffmpeg.patch" \
        "$here/install_binaryen.sh" "$here/build.sh" "$here/fetch-sources.sh" "$here"/build_*.sh \
        "$out/ffmpreg/"
    cp "$pins" "$out/ffmpreg/pins"
    "$gnutar" --sort=name --format=gnu --mtime=@0 --owner=0 --group=0 --numeric-owner \
        --mode='u+rw,go+r,go-w' -C "$out" -cf "$work/bundle.tar" .
    gzip -n "$work/bundle.tar"
    mv "$work/bundle.tar.gz" "$bundle"
    echo "bundle: $bundle, SHA-256 $(sha256 "$bundle")"
fi
