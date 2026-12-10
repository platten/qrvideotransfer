# Troubleshooting

When a command fails, qrvt prints the error on one line, starting `qrvt:`, and, where it can tell,
what to do on the next. A bad command line adds `Run qrvt help or add --help for usage.` The exit
code says what kind of failure it was (see [Decoding](decode.md#exit-codes)). With `--json`, the
error is the last line, with the advice in its `guidance` field.

The messages below are quoted as qrvt prints them. Values that qrvt fills in are shown in angle
brackets, such as `<N>`; everything else is the literal text.

## A decode falls short (exit 3)

The error line is:

```text
qrvt: not enough data: <B> blocks short by <S> shards in total
```

and the line after it says what was missing and what to do. It is one of these, in the order qrvt
checks them.

**The header copies disagree.**

```text
The copies of the frame header disagree in <D> of <C> captures: the recording is damaged or altered. Nothing was written. Filming again will not help if the video itself is at fault; check that the video playing is one qrvt encode wrote.
```

Most captures showed a code whose four copies of the frame header name different transfers. The
fault is in the video, not in the filming. Make sure the video playing is the one `qrvt encode`
wrote, unchanged.

**It is the calibration video.**

```text
The frame headers read in <H> of <C> captures are those of the calibration video (qrvt calibrate make), not of a transfer. Measure it with qrvt calibrate read.
```

You filmed the calibration video. Use [`qrvt calibrate read`](calibrate.md) on it.

**No code was found.**

```text
No code was found in any of the <C> captures. Film the whole code, in focus and filling most of the picture, and run qrvt decode again.
```

qrvt never found the code's corner markers. The recording may not show the screen, the code may be
out of focus, too small in the picture, or cut off at the edges. See [Filming](film.md#distance-and-framing).

**The corners were found, but no header could be read.**

```text
The code's corners were found in <L> of <C> captures, but no frame header could be read. Film closer and steadier, with the screen sharp and evenly lit, and check that the video was made by qrvt.
```

When most captures agree on why the header was refused, the reason appears in brackets after
"could be read", for example `(header reserved bits are not zero)`. Film closer and steadier, and
check for glare. If the reason names a value, the video may not have been made by qrvt.

**Another transfer.**

```text
<O> of the <H> captures with a frame header showed another transfer, which was ignored: a decode follows the first transfer it reads. Decode each transfer's recordings separately.
```

The recordings show more than one transfer. A decode keeps to the first one it reads; pass only the
recordings of one transfer.

**Blocks short.**

```text
<P>% short: <S> shards missing in <B> of <T> blocks (<F> of <N> code frames seen). Record one more loop and pass both files to qrvt decode.
```

The decode came close. Film one more loop and pass the new recording together with the old one.
With several recordings already, the last sentence reads `Record one more loop and pass all the
recordings to qrvt decode.` If another transfer was also seen, the first sentence gains `, and <O>
of the <H> captures with a frame header showed another transfer, which was ignored`.

**Headers read, but not the stream descriptor.**

```text
Frame headers were read in <H> of <C> captures (<F> of <N> code frames seen), but not the stream descriptor. Record one more loop and pass both files to qrvt decode.
```

The code was read, but not the frame that describes the stream. Record more, as above.

**The camera is locked to the display rate.** The two messages above end differently when every
pass over the loop repeated the same mixing of frames:

```text
<P>% short: <S> shards missing in <B> of <T> blocks (<F> of <N> code frames seen), and every pass repeated the same frame mixing, <K>% of each capture clean on average: the camera is locked to the display rate. Film again with a camera at least twice the display rate, such as 60 fps for a 30 fps video: more passes at this rate repeat the same mixing.
```

The clause `, <K>% of each capture clean on average` is left out when qrvt has no figure for it.
Filming longer will not help. Film at a camera frame rate at least twice the video's display rate,
or make the video at a lower `--fps`. See [Filming](film.md#the-cameras-frame-rate).

With `--verbose`, a shortfall where some captures' header copies disagreed, but not most, adds
`<D> captures were not used: the copies of their frame header disagreed.`

`qrvt inspect` falls short in the same ways, with its own advice. Where decode says to record one
more loop, inspect says `Record at least one whole loop in one recording and run qrvt inspect on
it.`; when no code was found, the message ends `and run qrvt inspect again.`; and for another
transfer it reads:

```text
<O> of the <H> captures with a frame header showed another transfer, which was ignored: inspect follows the first transfer it reads. Film one transfer at a time.
```

## The input was refused (exit 5)

Nothing is written in any of these cases.

**A newer or foreign video.**

```text
qrvt: unsupported <what> <V>
The video uses <what> <V>, which this qrvt cannot read: it was made by a newer qrvt or another program. Update qrvt, or use the program that made the video.
```

`<what>` is `format version`, `modulation` or `inner code`.

**A video codec qrvt does not read.**

```text
qrvt: unsupported video codec "<codec>": qrvt reads H.264 and HEVC recordings only
The recording's video is in the codec "<codec>"; qrvt reads H.264 and HEVC recordings only. Nothing was written. Change the camera's recording format to one that gives H.264 or HEVC video, and record again.
```

**A frame header claiming an impossible grid.**

```text
qrvt: grid cells <V> exceeds the limit 2073600
The recording shows a code whose frame header claims a grid of <V> cells, more than any qrvt encode writes (2073600): the recording is damaged or hostile. Nothing was written. No flag raises this limit.
```

**Not enough disk space.**

```text
qrvt: free disk space <V> exceeds the limit <M>
The decode needs <V bytes> of free disk space where it writes, beyond the 1 GiB it leaves free, and <M bytes> is available. Nothing was written. Free some space, or choose an output folder on a disk with more room.
```

**A limit on what is unpacked.**

```text
qrvt: <limit> <V> exceeds the limit <M>
If you expect a transfer this large, raise the limit with <flag>.
```

`<flag>` is `--max-size` or `--max-entries`. Raise it only if you expected a transfer this large.
When no flag can raise the limit, the advice reads `No flag raises it: the input is unusual,
damaged or hostile.`

**A limit of the video engine.** The error line carries the engine's own message, and the advice is
`No flag raises it: the input is unusual, damaged or hostile.` For the engine's time limits it is
`No flag raises it: the input is unusual, damaged or hostile, or the computer was too busy to run
the video engine.` In that case, close other heavy programs and try again.

**An unsafe archive.**

```text
qrvt: unsafe archive entry "<path>": <reason>
Nothing was written. The archive tries to do something unsafe; do not trust its sender.
```

## Passphrase and signature (exit 4)

| Error line begins | Advice printed |
| --- | --- |
| `qrvt: wrong passphrase` | `Check the passphrase (and the --passphrase-file, if you used one) and try again.` |
| `qrvt: the transfer is encrypted and no passphrase was given` | `Give the passphrase with --passphrase-file, or run qrvt in a terminal to be asked.` |
| `qrvt: signature does not verify` | `The video was altered or damaged after it was signed. Nothing was decrypted or unpacked.` |
| `qrvt: transfer is not signed by a trusted key` | `The transfer is not signed by any key given with --verify-key. Nothing was decrypted or unpacked. Check that you have the sender's current public key.` |

The second row is an encrypted transfer decoded without a terminal and without
`--passphrase-file`: no passphrase was tried, but it exits 4 with the other passphrase failures.

## The stream descriptor was refused (exit 1)

```text
The stream descriptor was read but is not one qrvt can read: the video was made by another program or a newer qrvt, or was altered. Nothing was written. Check that the video playing is one qrvt encode wrote, and update qrvt if a newer one made it.
```

The error line before it names what was wrong with the descriptor.

## Stopped (exit 130)

Pressing Ctrl-C stops the command; the advice line reads `Stopped.`

## Calibration

`qrvt calibrate read` stops with one of these when it can recommend nothing.

| Error line | Advice printed | Exit |
| --- | --- | --- |
| `qrvt: no calibration video found: no code in any of the <C> captures` | `Play the calibration video full screen and film the whole screen, in focus and filling most of the picture, then run qrvt calibrate read again.` | 3 |
| `qrvt: no calibration video found: the code was found in <L> of <C> captures, but no frame header was read` | `Film closer and steadier, with the screen sharp and evenly lit, and check that the video playing is the one qrvt calibrate make wrote.` | 3 |
| `qrvt: no calibration video found: the <H> captures with a frame header show a transfer` | `The recordings show a qrvt transfer, not the calibration video: decode them with qrvt decode, or film the video qrvt calibrate make wrote.` | 1 |
| `qrvt: not a calibration video: its frame headers recover to <N> video sizes` | the same as the row above | 1 |
| `qrvt: no step of the calibration video passed in its <N> captures` | `Film the calibration video again, closer and steadier, for its whole length. If the recording is of a qrvt transfer rather than the calibration video, decode it with qrvt decode instead.` | 3 |

When no step passed, the advice is followed by the warnings the reading raised, which may say why.

`qrvt calibrate make` refuses a monitor size that no step fits:

```text
qrvt: --resolution <W>x<H>: no calibration step fits it: the video needs a cell of 4, 8, 12 or 16 pixels that divides both sides into a grid of at least 120 x 90 cells
```

### Calibration warnings

`calibrate read` prints these as warnings beside its result.

| Warning | What to do |
| --- | --- |
| `Highlights clip in <P>% of the palette patches: lower the screen's brightness or the camera's exposure.` | As it says |
| `The recording skipped <D> of <T> frames: close other apps on the phone, or record at a lower frame rate.` | As it says |
| `Most captures of the <R> fps steps show no single code frame, and code frames were missed: the exposure is too long for the display rate. Brighten the screen or film in more light.` | As it says; the steps at that rate are not usable as filmed |
| `The steps with 4-pixel cells fail where 8-pixel cells pass, with enough camera pixels per cell: the player may be scaling the video. Play it full screen, made with the monitor's own --resolution.` | Make the calibration video again with the monitor's own resolution and play it full screen |
| `Recording <n> is <W>x<H> at <rate>: this may be a re-compressed copy; if so, copy the original file from the phone.` | Copy the phone's own file again, not one sent through a messaging app or service. Several recordings are listed in one warning, separated by `; ` |
| `Stripes (moire) cross the code, <P>% of the black-to-white range on average: move the phone a little closer to or further from the screen, or tilt it slightly, and record again.` | As it says. The threshold is tested on the simulator only |

## Warnings during an encode

A warning does not stop the command. `encode` prints these two.

**A link or special file was skipped.**

```text
skipped "<path>": only regular files and folders are packed, not <type>
```

A folder you named holds a symbolic link, a named pipe, a device or another special file. It is
left out of the transfer; everything else is packed. `<type>` is the kind of file as Go writes it,
for example `L---------` for a symbolic link or `p---------` for a named pipe. If the receiver needs
what a link points to, copy that file into the folder as an ordinary file, or name it on the command
line, and encode again.

**The receiver needs a larger --max-entries.**

```text
the receiver must decode with --max-entries <N>: this transfer has <E> entries and a manifest of <B> bytes, more than the default limits of 100000 entries and 6710886 bytes
```

The transfer holds more files and folders, or a longer list of them, than `decode` accepts by
default. Tell the receiver to add `--max-entries <N>` with the value the warning names; without it,
their decode refuses the transfer (exit 5) and writes nothing. See
[Limits on what is unpacked](decode.md#limits-on-what-is-unpacked).

## Warnings during a decode

`decode` and `inspect` print this warning when a recording's captures blend code frames:

```text
No part of a capture shows a single code frame: the exposure is too long for the display rate. Lower the display rate or brighten the screen.
```

It is raised only when the camera films at least twice the display rate, fewer than 90% of the
code frames were seen and most captures blend two frames. Brighten the screen, film in more light,
or make the video at a lower `--fps`.

`decode`, and `inspect` and `calibrate read`, which read recordings the same way, print this one
when the recording's captures are too large for all the workers asked for to fit in the decode's
memory budget:

```text
<J> workers asked for; <U>, the most whose <W> x <H> captures fit the decode's memory budget, are used.
```

`<J>` is the `--jobs` value, or the CPU count when `--jobs` is 0, and `<W> x <H>` is the size of
the recording's frames. The decode goes on with `<U>` workers, which may make it slower; nothing
needs to be done. Give a smaller `--jobs` if you want the warning gone.

The highlight clipping and dropped-frame warnings come from `calibrate read` only (see
[Calibration warnings](#calibration-warnings)); `decode` does not raise them.

## The video engine running in qrvt's own process

The video engine normally runs in a separate worker process. When no worker process can be
started, qrvt warns and runs the engine in its own process instead, with the same guarantees but 4
to 11 times slower. The warning's text is the error that starting the worker process gave, so it
varies. Nothing is wrong with the input, and the command carries on, only more slowly. If you see
the warning, the error it quotes says why the worker process could not be started.

## The command line (exit 2)

These are refused before any work starts. A selection of the ones met most often:

| Message after `qrvt: ` | What to do |
| --- | --- |
| `--output is required` | Give `-o` |
| `encode needs at least one file or folder` | Name what to send |
| `decode needs at least one recording` | Name the recording |
| `recording <path>: <reason>` | The recording is missing or unreadable; `recording <path>: is a folder` when a folder was given |
| `input <path>: <reason>` | A file or folder given to `encode` is missing or unreadable |
| `--resolution <W>x<H>: <X> x <Y> cells at --cell <c>; the decoder locates grids of at least 120 x 67: <fix>` | Follow the fix it names: a smaller `--cell`, or a larger `--resolution` |
| `--resolution <W>x<H>: portrait frames are not supported; the width must be at least the height` | Give the monitor's landscape resolution, such as 1920x1080, as the advice line says, and play the video full screen without rotating it. `calibrate make` refuses it too |
| `--resolution <W>x<H>: the height must be at least 480` | Use a larger video |
| `--resolution "<value>": use a preset (480p, 720p, 1080p, 1440p, 4k) or WxH such as 1920x1080` | Correct the value |
| `--cell <c>: use 4, 8, 12 or 16` | |
| `--fps <r>: use 1 to 240` | |
| `--parity <p>: use 5 to 100` | |
| `--passphrase-file needs --encrypt` | On `encode`, add `--encrypt` |
| `--encrypt needs a passphrase: run qrvt in a terminal to be asked, or use --passphrase-file` | |
| `--passphrase-file: <reason> (the value is not shown, in case it is a secret)` | The file is missing, empty, too long or not text; the path is not shown, in case you typed the passphrase itself |
| `--sign-key: not a qrvt private key (the value is not shown, in case it is a secret)` | Give the `.key` file `qrvt keygen` wrote |
| `--sign-key: give the path of the key file, not the key` | |
| `--verify-key: this is a private key; give the public key` | Give the `.pub` file, never the `.key` |
| `--verify-key: not a qrvt public key (the value is not shown, in case it is a secret)` | |
| `--report <path>: inside the output folder <dir>, where it could replace a decoded file; write the report elsewhere` | |
| `--report <path>: the file exists; use --overwrite to replace it` | |
| `--json and --plain cannot be used together` | Choose one output option |

Two related failures exit 1 instead. `keygen` refuses to replace a key: `qrvt: <name>.key already
exists; choose another name or remove it` (or `.pub`). With `--encrypt` on a terminal, `qrvt: the
passphrases do not match` and `qrvt: the passphrase is empty` mean the two entries differed, or
were empty.

## The video engine

The builds that `scripts/build.sh` makes do not include the pure-Go HEVC decoder, and refuse
`--unsandboxed-hevc`:

```text
qrvt: video: unsupported: this build has no HEVC fast path (build tag unsandboxedhevc)
```

Leave the flag out, or use `--ffmpeg system` for recordings you made yourself (see
[Decoding](decode.md#speed)).

With `--ffmpeg system` or a path, an `ffmpeg` that decodes H.264 only through an external library
fails with ffmpeg's own "not on whitelist" error (exit 1): qrvt allows only the built-in `h264` and
`hevc` decoders. The error line carries the end of ffmpeg's log, and the advice is:

```text
qrvt lets ffmpeg decode a recording only with its built-in h264 and hevc decoders, and the ffmpeg chosen with --ffmpeg refused them. Use the embedded engine (leave out --ffmpeg), or an ffmpeg that has the built-in h264 and hevc decoders.
```

`--ffmpeg <path>` must name a program: `qrvt: --ffmpeg <path>: is a folder` or the reason it cannot
be found.
