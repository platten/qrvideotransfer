# The engine build: go-ffmpreg v0.6.22's build/build.dockerfile, changed only where pins replace
# unpinned inputs. The base image is named by the digest of its linux/amd64 manifest
# (tools/ffmpreg/pins; build.sh builds with --platform linux/amd64), and the sources come
# from /sources, fetched and checked by fetch-sources.sh, instead of being cloned or downloaded
# here. Every step after the package install runs with no network.
#
# The packages installed by apt are not pinned: they are build tools (none is linked into the
# module), and their versions are whatever the base image's distribution serves on the day.
FROM ghcr.io/webassembly/wasi-sdk:wasi-sdk-33@sha256:737535e2e75a90303fb2b9783c03002c1b8623264e2c853297e9a965a6b6d795 AS build

# Install
# dependencies
RUN set -x; \
    apt-get update && \
    apt-get install -y curl \
                       git \
                       nasm \
                       pkg-config \
                       cmake \
                       wget \
                       libncurses-dev \
                       patch

# Copy over
# scripts, and the pinned sources.
COPY environ ffmpeg.patch install_binaryen.sh build_*.sh /
COPY sources /sources

# Run dep build scripts
RUN --network=none /install_binaryen.sh
RUN --network=none /build_zlib.sh
RUN --network=none /build_png.sh
RUN --network=none /build_x264.sh
RUN --network=none /build_webp.sh
RUN --network=none /build_mp3.sh
RUN --network=none /build_opus.sh
RUN --network=none /build_vpx.sh
RUN --network=none /build_av1.sh
#RUN /build_jxl.sh

# Perform the build!
RUN --network=none /build_ffmpeg.sh
