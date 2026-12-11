# Decoding the recording

Copy the recording from the phone to the receiving computer, as the phone's own file, and run:

```sh
qrvt decode recording.mov -o received/
```

`decode` reads the recording, finds the code in each captured frame, corrects errors and writes the
files into the output folder, which it creates if it is missing. **Nothing is written unless every
file is complete and its hash matches.** Existing files are not replaced unless you give
`--overwrite`.

## Several recordings

Recordings of the same video add up: each fills in what the others missed. If one recording falls
short, film one more loop and pass both:

```sh
qrvt decode first.mov second.mov -o received/
```

A decode follows the first transfer it reads. Captures of another transfer in the same recordings
are counted and ignored, so decode each transfer's recordings separately. Merging recordings is
tested on the simulator only (see [Limits](limits.md)).

Decoding stops as soon as it has enough, so a later recording may be read in part or not at all.

## What it prints

The summary names the files and bytes written and the folder, then:

- **Recordings**: how many, and the captures read.
- **Frames**: the code frames seen of the loop's total, and the share of each capture that was
  clean (showed one code frame rather than a blend of two).
- **Margin**: how much the decode had to spare, for example "had enough after 1859 of 2131 captures
  (87.2%); 895 of 1000 code frames seen (89.5%)". A margin close to 100% means the next recording
  should be longer.
- **Session**, **Encrypted** and **Signature**.

## Flags

| Flag | Default | What it does |
| --- | --- | --- |
| `-o`, `--output` | (required) | The folder to write the files into; it is created if missing |
| `--overwrite` | off | Allow existing files in the output folder to be replaced |
| `--passphrase-file` | none | Read the passphrase of an encrypted transfer from the first line of this file instead of asking |
| `--verify-key` | none | A trusted public key: a file made by `qrvt keygen`, or the key line itself. May be repeated |
| `--max-size` | `16GiB` | Largest total size that may be unpacked, with a unit: `B`, `KiB`, `MiB`, `GiB`, `TiB` (`K`, `M`, `G`, `T` mean the same) or `kB`, `MB`, `GB`, `TB` |
| `--max-entries` | `0` | Largest number of files and folders that may be unpacked, 1 to 1,000,000; 0 uses the default of 100,000 entries and 6,710,886 bytes of manifest |
| `--report` | none | Write a JSON report of the decode to this file. It may not be inside the output folder, nor an existing file unless `--overwrite` is given |
| `--ffmpeg` | `embedded` | The video engine (see [Speed](#speed)) |
| `--jobs` | `0` | Number of workers, 0 to 1024; 0 uses the CPU count, reduced to fit memory |

The [output options](encode.md#output-options) work here too.

### Signed and encrypted transfers

- An **encrypted** transfer asks for its passphrase on the terminal when `decode` finds that it is
  encrypted, unless `--passphrase-file` gives it. Passphrases are never accepted on the command line.
  Without a terminal and without `--passphrase-file`, an encrypted transfer stops with exit 4.
- With `--verify-key`, the transfer must be signed by one of the keys given, or it is refused
  **before anything is decrypted or unpacked**.
- Without `--verify-key`, a signed transfer decodes and the summary says "signed by" the key's
  fingerprint, "not checked against a trusted key". Compare the fingerprint with the one the sender's
  `qrvt keygen` printed, or pass their public key.

```sh
qrvt decode first.mov second.mov -o received/ --verify-key alice.pub
```

### Limits on what is unpacked

`--max-size` and `--max-entries` protect the receiving computer from a transfer larger than you
expect. When a transfer exceeds one, nothing is written and the message names the flag that raises
it. The sender's `encode` warns when the transfer needs a larger `--max-entries` than the default,
and says which value to give.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Success |
| 1 | Any other failure |
| 2 | A bad command line |
| 3 | Not enough data yet: record more and try again |
| 4 | Wrong or missing passphrase, or a bad or missing signature |
| 5 | The input was refused: an unsafe archive, a limit, an unsupported version, or a video codec qrvt does not read |
| 130 | Stopped by the user |

Each failure prints what went wrong and, where qrvt can tell, what to do. See
[Troubleshooting](troubleshooting.md).

## Checking a recording first

`qrvt inspect` reads a code video, or a recording of one, and prints what it carries (session, size,
grid, mode, protection, frame count, display rate, the stream's size and hash, and its blocks)
without unpacking or writing anything. It stops reading as soon as it has the stream's description.

```sh
qrvt inspect recording.mov
```

## Speed

Decoding takes a while. The two real phone recordings that were measured, 4K 60 fps HEVC recordings
of one transfer of about 19 MiB at two settings, each took between 8 and 12 minutes to decode with
the embedded engine; the figures and the machine are on the
[Limits](limits.md#decode-times-as-measured) page. The video
engine's HEVC decoding, not qrvt's own processing, sets the pace of a 4K decode.

The embedded engine runs in a sandbox and is the default for every recording. For recordings you
made yourself, `--ffmpeg system` uses the `ffmpeg` on your `PATH` (or `--ffmpeg <path>` a given
one), outside the sandbox. That ffmpeg needs its built-in `h264` and `hevc` decoders: qrvt allows
only decoders of those names, so an ffmpeg that decodes H.264 only through an external library fails
with ffmpeg's "not on whitelist" error.

`decode`, `inspect` and `calibrate read` also list `--unsandboxed-hevc`, a faster pure-Go HEVC
decoder that runs outside the sandbox. It is compiled only into builds made with the
`unsandboxedhevc` build tag; the builds that `scripts/build.sh` makes do not have it and refuse the
flag (see [Troubleshooting](troubleshooting.md#the-video-engine)).
