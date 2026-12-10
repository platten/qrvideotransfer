#!/bin/sh

# Setup env
set -xe
. /environ

# Clone git repository at branch / tag / commit.
# (qrvt: the archive of the commit pinned in tools/ffmpreg/pins,
# made and checked by fetch-sources.sh, not cloned here)
REPO='https://github.com/xiph/opus'; TAG='v1.6.1'
mkdir /opus && tar -xzf /sources/opus.tar.gz -C /opus --strip-components=1
cd /opus

# (qrvt: autogen.sh's dnn/download_model.sh downloads this model
# unless it is already here; the file pinned in tools/ffmpreg/pins
# as opus-model, at the SHA-256 autogen.sh names, is put in place)
cp /sources/opus-model.tar.gz /opus/opus_data-a5177ec6fb7d15058e99e57029746100121f68e4890b1467d4094aa336b6013e.tar.gz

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
