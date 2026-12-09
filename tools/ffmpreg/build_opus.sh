#!/bin/sh

# Setup env
set -xe
. /environ

# Clone git repository at branch / tag / commit.
# (qrvt: the commit pinned in tools/ffmpreg/pins, fetched
# and checked by fetch-sources.sh, not cloned here)
REPO='https://github.com/xiph/opus'; TAG='v1.6.1'
cp -R /sources/opus /opus
cd /opus

# Gen scripts.
./autogen.sh

# Configure build parameters.
./configure --host=none \
            --disable-shared \
            --enable-static \
            --disable-doc \
            --disable-asm \
            --disable-rtcd \
            --disable-stack-protector \
            --disable-extra-programs \
            --disable-dot-product \
|| { cat config.log; exit 1; }

# Perform library build + install.
make -j $(nproc); make install
