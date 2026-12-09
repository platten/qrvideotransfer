#!/bin/sh

# Setup env
set -xe
. /environ

# Enter build dir
mkdir /mp3; cd /mp3

# Download latest
# (qrvt: the tarball pinned in tools/ffmpreg/pins, fetched
# and checked by fetch-sources.sh, not downloaded here)
VERSION='4.0'
cp /sources/lame.tar.gz 'mp3.tgz'

# Unpack mp3 tar
tar -xvf 'mp3.tgz'
cd lame-*

# Make modifications to flags.
export CFLAGS=$(trim_spaces ${CFLAGS} \
                            -D_WASI_EMULATED_SIGNAL)
export LDFLAGS=$(trim_spaces ${LDFLAGS} \
                             -lwasi-emulated-signal)

# Configure build parameters.
./configure --host=none \
            --prefix=/vendor \
            --exec-prefix=/vendor \
            --disable-shared \
            --enable-static \
            --disable-cpml \
            --disable-frontend \
            --disable-decoder \
            --disable-gtktest \
            --disable-analyzer-hooks \
|| { cat config.log; exit 1; }

# Get rid of their additional prefixed CFLAGS
sed -i Makefile -e "s|CFLAGS = .*|CFLAGS = ${CFLAGS}|"

# Perform library build.
make -j $(nproc) install
