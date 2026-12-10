#!/bin/sh

# Setup env
set -xe
. /environ

# Clone git repository at branch / tag / commit.
# (qrvt: the archive of the commit pinned in tools/ffmpreg/pins,
# made and checked by fetch-sources.sh, not cloned here)
REPO='https://aomedia.googlesource.com/aom'; TAG='v3.14.1'
mkdir /av1 && tar -xzf /sources/aom.tar.gz -C /av1 --strip-components=1

# Create build output dir
# (aom doesn't like building
# from within its own tree)
mkdir -p /aom_build
cd /aom_build

# Configure build.
cmake ../av1 \
      -D CMAKE_INSTALL_PREFIX=/vendor \
      -D BUILD_SHARED_LIBS=OFF \
      -D CONFIG_MULTITHREAD=0 \
      -D AOM_TARGET_CPU=generic \
      -D ENABLE_DOCS=0 \
      -D ENABLE_TESTS=0 \
      -D ENABLE_EXAMPLES=0 \
      -D ENABLE_TOOLS=0 \
      -D CONFIG_RUNTIME_CPU_DETECT=0 \
      -D CONFIG_WEBM_IO=0

# Perform build + install.
make -j $(nproc) install
