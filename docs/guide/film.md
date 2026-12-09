# Filming the stream

The receiving side starts with a phone recording of the video playing full screen. How you film it
decides whether it decodes and how fast a setting you can use. Everything on this page comes from
what the project measured or decided; where a point rests on the simulator only, it says so.
[Limits](limits.md) says how much real footage stands behind it.

qrvt is designed for a handheld phone. A tripod allows denser settings in the simulator, but no
tripod recording has been tested.

## The camera's frame rate

**Record at least twice the display rate.** This is the one hard rule. A 12 fps video needs a
camera at 24 fps or more, and a 30 fps video one at 60 fps. A phone's "60 fps" mode records at about
59.94 or 59.96 fps, and qrvt allows for that (1% short of twice the display rate still counts).

- A camera at the display rate itself (a 60 fps video filmed at 60 fps, or 30 at 30) is not
  supported: every pass over the loop repeats the same mixing of two frames, and filming longer does
  not help. On the one real phone tested, a 60 fps display filmed at 60 fps failed on 8-pixel
  cells and was unreliable on 16-pixel cells. When qrvt sees this, its message says the camera is
  locked to the display rate.
- `calibrate read` and `decode` report the recording's frame rate; `calibrate` only recommends
  display rates your camera can film.

## Recording format

- **Use the camera's own file.** Copy the recording from the phone as it is. A copy that a
  messaging app or a cloud service re-compressed loses detail: `calibrate read` warns when a
  recording is smaller than 1920 x 1080 or below 4 Mbit/s, which a phone's own file is not.
- **H.264 or HEVC.** qrvt reads recordings whose video is H.264 or HEVC, in MP4, MOV, Matroska,
  WebM or MPEG-TS files, or as an H.264 or HEVC elementary stream. Other video codecs are refused;
  change the camera's recording format if it uses one.
- **A higher-bitrate recording mode** is the single most effective speed-up: the recording's
  bitrate is the ceiling on what each frame can carry. 4K at 60 fps is the camera mode the tested
  phone used.
- Record in the camera's standard video mode. 10-bit (HDR) recordings are outside version 1.

## Distance and framing

- **Film the whole code**, in focus, **filling most of the picture**. The planning figures assume
  the code fills about 80% of the frame's width handheld.
- **Leave a margin around the code.** Keep all four corners, with their square markers, inside the
  picture and away from its edges. When the code reached the corners of the frame, as in the
  project's early laptop-screen recordings, the corner markers were often lost and those frames could
  not be read.
- **Get close enough for the cells.** What matters is how many camera pixels each cell covers. The
  handheld minimum is 4 camera pixels per cell for finding the code at all, and the settings need
  more: four greys `normal` needs about 6. `calibrate read` measures it for each step and prints it,
  so you do not have to work it out.
- **Moire** (fine stripes or ripples across the code, from the screen's pixels beating against the
  camera's) is reduced by the decoder. If `calibrate read` warns of it, move the phone a little closer
  to or further from the screen, or tilt it slightly, and record again. Moire handling is tested on
  the simulator only.

## Steadiness

- Hold the phone as still as you comfortably can. When qrvt finds the code's corners but cannot read
  its header, its advice is to film closer and steadier.
- Keep the whole code in the picture for the whole recording. A capture in which the code cannot be
  found adds nothing; the parity covers some loss (at the default 20%, any 83% of the loop is
  enough), and filming two loops leaves room for more.

## Lighting and glare

- **Avoid reflections on the screen.** Glare patches erase the cells under them. In the simulator,
  `robust` survives a patch over 20% of the code, and `normal` one over 5% only when the camera has
  some pixels per cell to spare. Tilt the phone or turn off the light that reflects.
- **Avoid clipped highlights.** If `calibrate read` or `decode` reports clipping, lower the screen's
  brightness or the camera's exposure.
- **Avoid a long exposure.** If qrvt says no part of a capture shows a single code frame, the
  exposure is too long for the display rate: brighten the screen, film in more light, or use a lower
  display rate.
- Evenly lit and sharp is the aim: the guidance for an unreadable header asks for the screen
  "sharp and evenly lit".

## How long to film

Film for the **filming time** that `encode` prints: two loops. One loop left a thin margin on real
footage, and one and a half loops is the least to plan for. If a decode falls short, record one more
loop and pass both recordings to `qrvt decode`: recordings of the same video add up (tested on the
simulator only).

Next: [Decoding](decode.md).
