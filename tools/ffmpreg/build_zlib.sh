#!/bin/sh

# Setup env
set -xe
. /environ

# Clone git repository at branch / tag / commit.
# (qrvt: the archive of the commit pinned in tools/ffmpreg/pins,
# made and checked by fetch-sources.sh, not cloned here)
REPO='https://github.com/madler/zlib'; TAG='v1.3.2'
mkdir /zlib && tar -xzf /sources/zlib.tar.gz -C /zlib --strip-components=1
cd /zlib

# Configure build parameters.
#
# NOTE: ffmpeg does not support
# 2 versions of the same library
# so only build with 8 bit-depth.
./configure --prefix=/vendor \
            --eprefix=/vendor \
            --static \
|| { cat config.log; exit 1; }

# Perform library build.
make -j $(nproc) install
