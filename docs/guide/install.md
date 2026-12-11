# Installing qrvt

qrvt is one static program with no runtime dependencies. It runs on five targets:

| System | Architecture |
| --- | --- |
| Linux | amd64, arm64 |
| macOS | arm64 (Apple silicon) |
| Windows | amd64, arm64 |

macOS on Intel is not supported.

## Release packages

**No release has been published yet.** There are no downloadable archives, no system packages and
no package-manager entries today. Until the first release, build qrvt from source as below.

Release packages for the other package managers are planned for the first release; this page will
name them once they exist.

### Homebrew

From the first release published after the Homebrew tap's upload token is set (not before), qrvt
is a Homebrew cask in the tap `platten/cask`, for macOS (Apple silicon) and Linux (amd64 and
arm64):

```sh
brew tap platten/cask
brew install --cask qrvt
```

`brew install --cask platten/cask/qrvt` does the same in one command.

Release candidates (rc tags) also update the cask, so until v1.0.0 exists the tap's current
version is a release candidate.

**macOS note.** On macOS the cask removes the quarantine flag from qrvt after installing it
(`/usr/bin/xattr -dr com.apple.quarantine` on the qrvt binary only), because the macOS builds are
not yet signed or notarised. This step has not yet been tried with brew on a Mac.

## Building from source

You need Git and Go 1.27 (the project pins and tests 1.27.5).

```sh
git clone https://github.com/platten/qrvideotransfer.git
cd qrvideotransfer
scripts/build.sh
```

On Windows, run `scripts\build.ps1` in PowerShell instead.

`scripts/build.sh` is a thin wrapper around `go run ./tools/dev build`. It builds a static binary for
the computer you are on, with `CGO_ENABLED=0` and the release build's tags, and checks that it is
static. The binary lands in `dist/qrvt_<system>_<architecture>/qrvt` (`qrvt.exe` on Windows), for
example `dist/qrvt_linux_amd64/qrvt`. Copy it to a folder on your `PATH`.

To build all five targets at once, for example to copy qrvt to another computer:

```sh
scripts/build.sh -all
```

Each target gets its own folder under `dist/`. Run `go run ./tools/dev build -h` for the other
flags: `-o` for another output folder, and `-version` for the version string the binary reports.

`scripts/setup.sh` (`scripts\setup.ps1` on Windows) installs or checks Go 1.27.5 and the project's
developer tools. You need it to work on qrvt, not to build it.

## Checking the install

```sh
qrvt version
```

prints the version, the Go version it was built with and its system, for example
`qrvt dev (go1.27.5, linux/amd64)` for a binary built from source without `-version`.

`qrvt --help` lists the commands, and `qrvt <command> --help` describes each flag with an example.
`qrvt man` prints the same as a manual page (`qrvt man > qrvt.1`).

## What qrvt needs at run time

Nothing else. The video engine, ffmpeg compiled to WebAssembly, is built into the binary and runs
in a sandbox. The first video command on a computer compiles the engine and keeps the result in your
user cache folder, so the first run is slower than the ones after it.

The commands that read or write video accept `--ffmpeg system` (the `ffmpeg` on your `PATH`) or
`--ffmpeg <path>` to use a native ffmpeg instead. That runs ffmpeg outside the sandbox: use it only
with recordings you made yourself. See [Decoding](decode.md#speed).

Next: [Playing the stream](encode.md).
