# Calibrating

The fastest settings that work depend on your screen, your phone and how you hold it. `qrvt
calibrate` measures them once: it writes a test video, you film it as you would film a transfer, and
it reads the recording and prints the `encode` command to use.

Calibrate with the screen and the phone you will use for transfers, filmed the same way.

## 1. Make the calibration video

```sh
qrvt calibrate make -o cal.mp4 --resolution 2560x1440
```

Give `--resolution` the resolution of the **monitor that will play the video**: a preset (`480p`,
`720p`, `1080p`, `1440p`, `4k` or its other name `2160p`) or `WxH`. The default is `1080p`. Give it
in landscape, the width first: portrait frames are not supported.

The video is at 60 fps and steps through display rates (12, 30 and 60 fps), cell sizes (4, 8, 12 and
16 pixels) and modes (black and white, four greys, colour), 4 seconds a step. Only the steps that fit
the monitor are shown, so its length depends on the resolution: 36 s at 480p, 72 s at 720p, 104 s at
1080p, 100 s at 1440p and 120 s at 4K. Before any work `calibrate make` prints the steps, the length
and an estimate of how long making it will take, then shows progress.

`calibrate make` also takes `--ffmpeg` and `--jobs`, as `encode` does.

## 2. Play it and film it

Play `cal.mp4` full screen on that monitor and film the **whole** video with the phone, from start
to end, following [Filming](film.md): the camera's highest frame rate, the code filling most of the
picture with a margin around it, held as you will hold it for a transfer.

## 3. Read the recording

```sh
qrvt calibrate read recording.mov
```

`calibrate read` measures every step in the recording and prints:

- each **recording's** size, frame rate and bitrate;
- the recommended **command**, for example
  `qrvt encode <files> -o transfer.mp4 --resolution 2560x1440 --cell 8 --fps 30 --mode gray4 --protection normal`;
- the video, protection and **planning rate** of that setting;
- **filming**: film two loops of the video that command makes;
- one line per **step**: the frames seen, the camera pixels per cell measured, and for `fast`,
  `normal` and `robust` the share of codewords decoded, marked "passed" or "passed with margin", and
  "not established" where the setting is not established at the camera pixels per cell measured.

Several recordings of the calibration video can be given; they add up, as for `decode`. Reading
takes a long time: a 4K 60 fps recording of the 1080p calibration video, 88 seconds long, took
39 min 48 s and 44 min 15 s to read in two runs on the project's 16-thread development machine, and
46 min 24 s when it was first read. Unlike a decode, a calibration reads every capture.

`calibrate read` also takes `--ffmpeg` and `--jobs` (and lists `--unsandboxed-hevc`, which the
builds of `scripts/build.sh` refuse; see [Decoding](decode.md#speed)).

## The recommendation

The recommendation is the fastest setting whose step passed, that your camera can film (its frame
rate at least twice the display rate, enough recording bitrate, and a display video the player can
handle) and that is **established**: supported by the simulator and by real recordings at your
camera pixels per cell.

A setting that is not established is recommended only when its step **passed with margin**. It is
then labelled "measured on your device: this setting is not established at your camera's pixels per
cell, and your recording passed it with margin", and the fastest setting established in general is
printed beside it. The measured setting holds for your screen, phone and way of filming; if transfers
at it fall short, use the established one.

No setting is recommended below the camera pixels per cell needed to find the code reliably under
hand movement, even if its step passed.

## Warnings

`calibrate read` warns when the recording shows something that limits the result:

- clipped highlights, dropped frames or a too-long exposure;
- a scaled video (4-pixel cells failing where 8-pixel cells pass): play the video full screen, made
  with the monitor's own `--resolution`;
- a recording that may be a re-compressed copy: copy the original file from the phone;
- moire (tested on the simulator only).

The exact messages and what to do about each are in [Troubleshooting](troubleshooting.md#calibration-warnings).

## When it cannot recommend anything

If no code, no readable header or no passing step is found, or the recording shows a transfer
instead of the calibration video, `calibrate read` says so and what to do; see
[Troubleshooting](troubleshooting.md#calibration).

Next: [encode](encode.md) with the recommended command.
