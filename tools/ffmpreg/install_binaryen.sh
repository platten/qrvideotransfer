#!/bin/sh

set -ex

# binaryen version
VERSION='version_132'

# Ensure binaryen utilities are downloaded
# (qrvt: the release archive pinned in tools/ffmpreg/pins,
# fetched and checked by fetch-sources.sh, not downloaded here)
cp /sources/binaryen.tar.gz ./binaryen.tgz
tar -xvf ./binaryen.tgz

# Install binaryen utilities to system
install -m 0755 -o root -g root -t /usr/bin \
            ./binaryen-${VERSION}/bin/* && \
install -m 0644 -o root -g root -t /usr/include \
            ./binaryen-${VERSION}/include/* && \
install -m 0644 -o root -g root -t /usr/lib \
            ./binaryen-${VERSION}/lib/*
