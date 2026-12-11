# Playing the stream

On the sending computer, `qrvt encode` turns files and folders into one looping video of codes. You
play that video full screen and film it with a phone.

```sh
qrvt encode report.pdf photos/ -o transfer.mp4
```

Every file and folder named is packed into one archive, compressed, protected against errors and,
if you ask, encrypted and signed. The output is an ordinary H.264 MP4 that plays in any stock
player.

When it finishes, `encode` prints a summary: the video's size, rate and mode, the number of files,
the stream's size, the frame count, the **loop length**, the video's file size and the **filming
time**. The filming time is two loops: one loop left a thin margin on real footage, and one and a
half loops is the least to plan for.

## Choosing settings

The defaults are a 1920 x 1080 video at 12 frames a second, four greys, `normal` protection, 20%
parity and 4-pixel cells. The fastest settings that work depend on your screen and your phone:
[calibrate](calibrate.md) measures them and prints an `encode` command to use. `qrvt profiles` lists
the presets with what one frame carries at each protection level.

| Flag | Default | What it does |
| --- | --- | --- |
| `-o`, `--output` | (required) | The video to write |
| `--resolution` | `1080p` | Video size: a preset (`480p`, `720p`, `1080p`, `1440p`, `4k` or its other name `2160p`) or `WxH`. The width must be at least the height: portrait frames are not supported. The height must be at least 480. Use the resolution of the monitor that will play it, in landscape |
| `--fps` | `12` | Display frame rate, 1 to 240. The camera should record at least twice this rate |
| `--mode` | `gray4` | How cells carry bits: `gray4` (four greys, 2 bits), `bw` (black and white, 1 bit, the most robust) or `color` (eight colours, 3 bits) |
| `--protection` | `normal` | Error correction inside each frame: `fast`, `normal` or `robust` (for poor recordings) |
| `--parity` | `20` | Parity shards as a percentage of data shards, 5 to 100. At 20, any 83% of the loop is enough |
| `--cell` | `4` | Cell size in pixels: 4, 8, 12 or 16. Larger cells survive a poorer camera but carry less |
| `--compress` | `auto` | `auto` (zstd unless a sample does not compress), `zstd`, `xz` or `none` |
| `--dry-run` | off | Print the video length, file size and expected filming time, then stop without writing |
| `--encrypt` | off | Encrypt with a passphrase (below) |
| `--passphrase-file` | none | Read the passphrase from the first line of this file instead of asking. Needs `--encrypt` |
| `--sign-key` | none | Sign the transfer with a private key made by `qrvt keygen` (below) |
| `--ffmpeg` | `embedded` | The video engine (see [Installing](install.md#what-qrvt-needs-at-run-time)) |
| `--jobs` | `0` | Number of workers, 0 to 1024; 0 uses the CPU count, reduced to fit memory |

The video's size is reduced to a multiple of the cell size, and the summary reports the size used.
`encode` refuses a grid smaller than 120 x 67 cells, the smallest the decoder is known to locate,
and names a smaller `--cell` or a larger `--resolution` that works.

Check a large transfer before you make it: `--dry-run` packs the files and prints the loop length,
the video's estimated size and the filming time, and writes nothing.

```sh
qrvt encode big.iso -o big.mp4 --dry-run
```

## Encryption and signing

**Encryption.** `--encrypt` asks for a passphrase twice on the terminal. Passphrases are never
accepted on the command line; to avoid the prompt, put the passphrase on the first line of a file
and give `--passphrase-file`. The receiver needs the same passphrase.

**Signing.** Make a key pair once:

```sh
qrvt keygen -o alice
```

This writes `alice.key`, the private key, readable by you only, and `alice.pub`, the public key,
and prints the public key's fingerprint. `keygen` refuses to replace an existing file. Sign with
`--sign-key alice.key`; give `alice.pub` to receivers, who check it with `--verify-key` (see
[Decoding](decode.md#signed-and-encrypted-transfers)).

```sh
qrvt encode secrets/ -o s.mp4 --encrypt --sign-key alice.key
```

## Playing the video

- **Play it full screen**, on the monitor whose resolution you gave `--resolution`, so that the
  player does not scale it. A scaled video loses its smallest cells; `calibrate read` warns when it
  sees that.
- **Let it loop.** The stream repeats, so filming can start anywhere in the loop. Film for the
  filming time `encode` printed: two loops.
- Keep other windows, notifications and on-screen controls off the code while you film.

Then [film it](film.md).

## Output options

These work with every command:

| Flag | What it does |
| --- | --- |
| `--plain` | Plain progress lines instead of the dashboard, even on a terminal |
| `--json` | One JSON object per line: a start line, every progress event, then a summary or an error. For programs and other front ends |
| `-q`, `--quiet` | Print nothing but errors |
| `-v`, `--verbose` | Progress in 5% steps, decoding statistics, and every warning on the dashboard |

`--json` cannot be combined with `--plain` or `--quiet`, nor `--quiet` with `--verbose`.
