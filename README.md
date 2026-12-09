# qrvt

qrvt turns files into a looping video. Play the video full-screen, film the screen with a phone, copy
the recording to another machine, and qrvt turns the recording back into the files. Nothing but light
crosses between the two machines.

**Status:** no release has been published yet; transfers work end to end in the tests and on real
recordings from one phone of transfers of up to about 19 MiB, last checked at M5's exit (see
[Limits](docs/guide/limits.md)).

- [User guide](docs/guide/index.md): installing, encoding, filming, decoding, calibrating and
  troubleshooting
- [Limits](docs/guide/limits.md): what has been tested on real footage, the measured decode times,
  and what rests on the simulator only
- [Design](docs/DESIGN.md)
- [On-screen format](docs/FORMAT.md)
- [Security](docs/SECURITY.md)

## Developing

```sh
scripts/setup.sh            # installs or verifies Go 1.27.4 and the pinned tools
scripts/test.sh             # unit tests (CGO_ENABLED=0)
scripts/test.sh -race       # race detector (needs cgo)
scripts/test.sh cover       # tests with the 95% per-package coverage gate
scripts/test.sh lint        # golangci-lint
scripts/test.sh fuzz -time 10s
scripts/build.sh -all       # static builds for the five targets into dist/
go run ./tools/dev site     # the website, from docs/guide and docs/site, into dist/site
```

On Windows use the `.ps1` scripts. All scripts are thin wrappers around `go run ./tools/dev <task>`.

Every machine needs `go run ./tools/dev install-tools` once (setup.sh runs it): lint and the other
tasks use only the project's pinned tools as install-tools installed them, stamped and hashed, never
a copy found on PATH. With GOBIN set, it installs there, and lint must be given the same GOBIN.

## Platforms

Linux and Windows on amd64 and arm64, and macOS on Apple silicon (arm64). macOS Intel is not
supported.

## Licence

GPL-3.0-or-later. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
