# Limits: what has been tested

qrvt is tested mostly on a simulator: a modelled camera filming the code through real H.264 and HEVC
encoders. Real phone footage is scarce. This page says exactly how much real footage stands behind
qrvt, what was measured on it, and what rests on the simulator alone. The full record is in the
[design document](../DESIGN.md), sections 11 and 19.

## The tested range on real footage

All of the real footage of transfers and calibration comes from **one phone, held by hand**: a
camera recording 4K (3840 x 2160) HEVC at 59.96 fps, filming a 3200 x 2000 display. These are the
owner's recordings:

- **one calibration recording**, of the 1920 x 1080 calibration video;
- **two transfers of one payload of 18.7 MiB** (an 11.7 MiB stream), at 30 fps display, 8-pixel
  cells and four greys, one with `normal` protection and one with `fast`, at 6.8 camera pixels per
  cell. **Both decoded**, byte for byte.

| Setting | Calibration | Transfer of 18.7 MiB |
| --- | --- | --- |
| 30 fps, cell 8, four greys `normal` | passed; the fastest established step, planning rate 215.6 KiB/s | decoded: enough after 1,859 of 2,131 captures; 895 of 1,000 frames seen |
| 30 fps, cell 8, four greys `fast` | passed with margin; recommended as measured on the device, planning rate 262.4 KiB/s | decoded: enough after 1,503 of 1,798 captures; 703 of 816 frames seen |

So the tested range on a real phone is **up to about 19 MiB**. Anything larger has been tested only
by simulation or by loopback (decoding the video file itself, without a camera).

**Not filmed, so not verified on real footage:** a tripod, a shaky take, a stopped and restarted
pair of recordings, transfers of 1 MB, 10 MB or 50 MB, a second phone, a budget-class camera and a
deliberate start in the middle of the loop.

What the one phone showed beyond the two transfers, as evidence only:

- Four greys `fast` worked at 6.8 camera pixels per cell on this phone; that does not establish it
  in general, and the planning figures do not use it.
- A 60 fps display filmed at 60 fps failed on 8-pixel cells and was unreliable on 16-pixel cells.
- Colour `fast` and `normal` failed at 6.8 camera pixels per cell and passed at about 13.5. Colour
  is not planned below that.
- Black and white on 4-pixel cells decoded at 3.4 camera pixels per cell, below the handheld floor
  of 4.0, which stays.

Earlier, a test pattern without data was filmed by two phones (spike S2). It measured the channel; it
carried no transfer.

## Decode times as measured

Each figure is the wall time of reading one of the three real recordings above with the embedded
engine. The two runs of the project's real-device test harness, one recording at a time, were on
the project's 16-thread development machine; the design record does not state the machine of the
first reading.

| Recording | First reading | First harness run | Harness run at M5's exit |
| --- | --- | --- | --- |
| Transfer, four greys `normal` (decode) | 11 min 22 s | 10 min 41 s | 11 min 32 s |
| Transfer, four greys `fast` (decode) | 9 min 42 s | 8 min 3 s | 9 min 24 s |
| Calibration, an 88 s recording (`calibrate read`) | 46 min 24 s | 39 min 48 s | 44 min 15 s |

During these decodes the engine's HEVC decoding, running at about one core, set the pace; qrvt's
own processing waited for captures. A calibration reads every capture; a transfer stops once it has
enough.

<!-- OWNER: performance -->
Whether these times are acceptable for the first release, and what if anything is done about
decode speed, is a question for the project owner. This page reports the times as measured and
makes no claim about future speed. The opt-in speed-ups that run outside the sandbox are described
in [Decoding](decode.md#speed).

## Not re-verified since M5's exit

The real recordings were last decoded at M5's exit (2026-12-03). The decoder changed after that in
M7 (the limit on the grid a frame header may claim, the agreement of a frame's header copies, the
refusal of video codecs other than H.264 and HEVC, and the memory accounting of the shard store).
**Those changes have not been re-verified on real footage.** They are tested on the simulator and on
synthetic inputs.

## What rests on the simulator only

- **Merging several recordings** of one video into one decode.
- **Stripe cancellation and moire detection**, and the threshold of the moire warning.
- **Mirrored recordings.**
- **Glare tolerance**: `robust` surviving a patch over 20% of the code and `normal` one over 5%,
  measured on one grid size and not claimed for the smallest grids.
- **Tripod settings**: the denser settings a tripod allows are simulated and indicative only, and
  never recommended.
- **The planning rates** for each class of camera (for example about 280 KB/s for a 4K 60 fps
  phone), from which `calibrate` ranks settings. Spike S2's real recordings gave a lower figure,
  about 3.3% of the recording's bitrate at a setting decodable with margin.
- **Older and budget-class cameras** (1080p at 30 fps), and every case listed above as not filmed.

## Outside version 1

These are not built, and the guide does not describe them: transfers of 1 GB and the scale work they
need, resuming an interrupted decode, the experimental 10-bit (HDR) output, 10-bit recordings, and
work on decode and analysis speed.
