#!/bin/sh

# Setup env
set -xe
. /environ

# Clone git repository at branch / tag / commit.
# (qrvt: the archive of the commit pinned in tools/ffmpreg/pins,
# made and checked by fetch-sources.sh, not cloned here; it holds
# the VERSION file fetch-sources.sh writes from the pinned tag)
REPO='https://github.com/FFmpeg/FFmpeg'; TAG='n5.1.10'
mkdir /ffmpeg && tar -xzf /sources/ffmpeg.tar.gz -C /ffmpeg --strip-components=1
cd /ffmpeg

# Make modifications to flags.
export CFLAGS=$(trim_spaces ${CFLAGS} \
-I/vendor/include \
-D_WASI_EMULATED_MMAN \
-D_WASI_EMULATED_PROCESS_CLOCKS \
-D_WASI_EMULATED_SIGNAL)
export LDFLAGS=$(trim_spaces ${LDFLAGS} \
--no-entry \
--no-stack-first \
--import-undefined \
--export-memory \
-L/vendor/lib \
-lsetjmp \
-lwasi-emulated-process-clocks \
-lwasi-emulated-mman \
-lwasi-emulated-signal \
${WASI_SYSROOT}/lib/wasm32-wasip1/crt1-command.o)
export PKG_CONFIG_PATH='/vendor/lib/pkgconfig'

# Apply our own changes
# (qrvt: with patch, not git apply, so that no build script runs git;
# the build fails loudly unless the patch applies completely and creates
# its two new files; the first builds, on 2026-12-10, applied it)
patch -p1 --forward --fuzz=0 --no-backup-if-mismatch < /ffmpeg.patch || { echo 'build_ffmpeg.sh: ffmpeg.patch did not apply' >&2; exit 1; }
[ -z "$(find . -name '*.rej' -o -name '*.orig')" ] || { echo 'build_ffmpeg.sh: ffmpeg.patch left a reject or backup file' >&2; exit 1; }
[ -f fftools/ffmpreg.c ] || { echo 'build_ffmpeg.sh: ffmpeg.patch did not create fftools/ffmpreg.c' >&2; exit 1; }
[ -f fftools/ffprobe.h ] || { echo 'build_ffmpeg.sh: ffmpeg.patch did not create fftools/ffprobe.h' >&2; exit 1; }

# Configure build parameters
./configure --cc="$CC" \
            --cxx="$CXX" \
            --ld="$LD" \
            --nm="$NM" \
            --ar="$AR" \
            --ranlib="$RANLIB" \
            --strip="$STRIP" \
            --enable-cross-compile \
            --disable-shared \
            --disable-stripping \
            --enable-small \
            --enable-static \
            --arch=x86_32 \
            --target-os=none \
            --disable-doc \
            --disable-debug \
            --disable-network \
            --disable-pthreads \
            --disable-w32threads \
            --disable-os2threads \
            --disable-runtime-cpudetect \
            --disable-asm \
            --disable-ffprobe \
            --disable-ffmpeg \
            --disable-ffplay \
            --enable-ffmpreg \
            --disable-protocols \
            --enable-protocol=file \
            --enable-protocol=pipe \
            --enable-gpl \
            --enable-version3 \
            --enable-libwebp \
            --enable-libx264 \
            --enable-libmp3lame \
            --enable-libopus \
            --enable-libvpx \
            --enable-libaom \
|| { cat ffbuild/config.log; exit 1; }

# Various configuration and other fixes to get build working
sed -i config.h -e 's|#define HAVE_SYSCTL 1|#define HAVE_SYSCT 0L|'
sed -i config.h -e 's|#define HAVE_MKSTEMP 1|#define HAVE_MKSTEMP 0|'
sed -i config.h -e 's|#define HAVE_GETHRTIME 1|#define HAVE_GETHRTIME 0|'
sed -i config.h -e 's|#define HAVE_SETRLIMIT 1|#define HAVE_SETRLIMIT 0|'
sed -i ffbuild/config.mak -e 's|SHFLAGS=.*|SHFLAGS=|'
echo '#define F_DUPFD_CLOEXEC 1' >> config.h
sed -i libavutil/file_open.c -e '1s/^/char *tempnam(const char *dir, const char *pfx);\n/'

# Build all components
make -j $(nproc) all

# Create build
mkdir -p /build

# For more information on arguments passed to
# wasm-opt please see `wasm-opt --help` and:
# https://github.com/WebAssembly/binaryen/wiki/Optimizer-Cookbook
#
# --dce                       : dead code elimination
# --vacuum                    : remove more obviously un-needed code
# --precompute-propagate      : compute compile-time evaluatable exprs and propagate through locals
# --generate-global-effects   : generate global effect info (helping later passes)
# --gufa                      : grand unified flow analysis
# --converge                  : keep repeating following passes until file size no longer changes
# -Oz                         : a combined set of optimization passes focused on *size*
for tool in ffmpreg; do
    wasm-opt ${WASMOPTFLAGS} \
            --dce --vacuum \
            --precompute-propagate \
            --generate-global-effects \
            --gufa --converge -Oz \
            -o /build/${tool} \
            ${tool}
done

# GZip compress outputs
for tool in ffmpreg; do
    gzip -9 /build/${tool} -c \
        > /build/${tool}.gz
done
