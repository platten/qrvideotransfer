#!/bin/sh

# Setup env
set -xe
. /environ

# Clone git repository at branch / tag / commit.
# (qrvt: the archive of the commit pinned in tools/ffmpreg/pins,
# made and checked by fetch-sources.sh, not cloned here)
REPO='https://github.com/pnggroup/libpng'; TAG='v1.6.58'
mkdir /png && tar -xzf /sources/png.tar.gz -C /png --strip-components=1
cd /png

# Make modifications to flags.
export CFLAGS=$(trim_spaces ${CFLAGS} \
-mllvm \
-wasm-enable-sjlj \
)

# Configure build parameters.
./configure --host=x86-gnu \
            --prefix=/vendor \
            --exec-prefix=/vendor \
            --enable-static \
            --disable-hardware-optimizations \
            --disable-tests \
            --disable-tools \
|| { cat config.log; exit 1; }

# Copy zlib install across
# otherwise it fails to find...
cp /vendor/include/zlib.h \
   /vendor/include/zconf.h \
   .

# Perform library install.
make -j $(nproc) install
