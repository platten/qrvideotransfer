# qrvt design

qrvt turns files into a looping video. You play the video full-screen, film the screen with a phone, copy
the phone's recording to another machine, and qrvt turns the recording back into the files. Nothing but
light crosses between the two machines.

This document explains the design and why each choice was made. Exact bit layouts are in
[FORMAT.md](FORMAT.md), the threat model in [SECURITY.md](SECURITY.md), and the build plan in
[IMPLEMENTATION_PROMPT.md](IMPLEMENTATION_PROMPT.md).

**How much to trust the numbers.** Figures marked *simulated* come from about 110 runs through real
H.264 and HEVC encoders with a modelled camera. Figures marked *estimated* are arithmetic on top of those.
Nothing here has been measured on a phone yet. Steps S1 and S2 of the build plan exist to replace these
figures with measurements before anything is frozen.

## 1. Requirements

| Topic | Decision |
| --- | --- |
| File sizes | 1-50 MB typical; 1 GB was a first-class goal and is not verified, outside v1 (owner's decision, 2026-11-30, section 18) |
| Inputs | Any number of files and directories |
| Output | One H.264 (8-bit 4:2:0) MP4 that plays in any stock player and loops |
| Resolution and rate | Presets 480p, 720p, 1080p, 1440p, 4K at 12, 30 or 60 fps; arbitrary values allowed |
| Modes | Greyscale (default), black-and-white, colour; experimental HDR output (outside v1); HDR recordings read at full precision |
| Progress | Payload length and frame count travel in the video, so every progress bar is exact |
| Capture | Handheld by design; a tripod unlocks denser settings |
| Recording devices | iPhone, Android flagship, older Android (1080p30), other cameras |
| Camera frame rate | Unknown in advance, so `calibrate` measures and recommends |
| Binary | Static, no runtime dependencies, Linux, macOS and Windows on amd64 and arm64 |
| Video engine | ffmpeg embedded as WebAssembly; a native ffmpeg is an opt-in speed-up |
| Licence | GPL-3.0-or-later, which follows from embedding ffmpeg with x264 |
| Extras | Optional passphrase encryption, optional signing, merging several recordings |
| Out of scope for now | Top-up videos, live camera decoding, a built-in player, quarantine flags, antivirus hooks |
| Quality | Test-driven, at least 95% statement coverage, concise documented code |
| Later | A desktop GUI on a stack not yet chosen |

## 2. Overview

```
ENCODE  files/dirs -> manifest + tar -> compress -> [encrypt] -> [sign] -> stream
        -> shards -> Reed-Solomon parity, spread over the whole loop
        -> per frame: LDPC codewords -> interleave -> scramble -> cells
        -> frame layout -> H.264 / MP4 through the embedded engine

DECODE  recording(s) -> embedded engine, one instance per CPU core -> raw frames
        -> per capture: find the code -> correct geometry -> sample cells -> calibrate levels
        -> decide which code frame each cell shows -> soft bits
        -> add soft bits per code frame across captures -> LDPC -> CRC
        -> Reed-Solomon -> verify hash [and signature] -> [decrypt] -> decompress -> unpack
```

Terms: a **code frame** is one image of the encoded video; a **capture** is one frame of the recording.
A **soft bit** is a bit together with a confidence, written as a log-likelihood ratio (LLR): large and
positive means "surely 0", large and negative "surely 1", zero "no idea". **LDPC** is an error-correcting
code that uses those confidences. A **shard** is a fixed-size piece of the data stream.

## 3. Go, and when to reconsider Rust

The tool is written in Go. Security was the reason Rust was raised, and it does not separate the two:

| Question | Go | Rust |
| --- | --- | --- |
| Memory safety | Safe, except that a data race can corrupt memory | Safe, and data races are ruled out at compile time |
| Official guidance | NSA/CISA list both as memory-safe languages | Same |
| Parsing untrusted video | ffmpeg inside the wazero sandbox; no published sandbox advisories, though less scrutinised. Every codec, HEVC included, is decoded in the sandbox; a pure-Go HEVC decoder outside it is only an opt-in fast path (section 12) | wasmtime is heavily fuzzed but had several sandbox-escape CVEs in 2024-26, two rated critical in October 2026. The pure-Rust H.264 and HEVC decoders are all under 8 months old with single maintainers |
| Unpacking and crypto | Standard-library tar; the reference age implementation | tar crate: two CVEs in 2026. zstd binding (C code): three advisories in October 2026. age crate still labelled beta |
| Static binary on five targets | Pure Go, no C in the process | wasmtime is lowest-tier on Linux-musl and Windows-arm64; C libraries need a toolchain per target |
| Decode speed | wazero about 4.7x slower than native in the one benchmark found (cryptography, not video) | wasmtime about 2.4x in the same benchmark |
| Tooling | Fuzzing and coverage built in; GoReleaser covers every release channel | Good tools, more assembly; fuzzing needs the nightly compiler |

Go's one real gap is data races. Two measures close it: the race detector runs on every pull request,
and workers share no mutable state and communicate only through channels.

Rust's real advantage is speed. Spike S1 therefore runs the same ffmpeg module under wasmtime's
command-line runner beside wazero, which needs no Rust code. If wazero misses its decode threshold *and*
wasmtime is at least twice as fast, work stops and the numbers go to the project owner. At that point
only scaffolding exists, and the format, the simulator design and this document are language-neutral.

**Outcome (spike S1).** wasmtime ran the same module 1.22-1.30x faster than wazero on the same clips,
well under twice as fast, so work continues in Go. wazero decodes 4K HEVC at 3.1-3.9 fps, below the
4 fps target; that is accepted for version 1, with two opt-in speed-ups (section 12).

## 4. What limits throughput

The intuitive answer is camera resolution. Simulation says otherwise.

**Method (simulated).** Random cells were encoded with x264 intra-only as the display video, resampled to
*s* camera pixels per cell with per-frame half-pixel jitter, blurred (Gaussian, sigma 1.0 pixel; 1.5 for
handheld), given noise of plus or minus 4 code values, reduced to 4:2:0, and encoded with x265 at
constant quantiser as a stand-in for the phone (x264 for phones that record H.264). Each code frame was
captured twice. Cells were then sampled and classified, and the information actually delivered per cell
was computed.

**Not modelled:** moire, phone sharpening and noise reduction, tone mapping, HDR, mixed frames, real
optics. The ratios between options are more trustworthy than the absolute values.

| | Finding | Evidence |
| --- | --- | --- |
| F1 | The recording's bitrate is the ceiling. Delivered bits per cell depend on *q*, the recorder's bits per cell per code frame, almost regardless of cell size or captures per frame | Four grey levels, HEVC: q = 2.3 gives 0.78 bit; 4.1 gives 1.26; 5.9 gives 1.68; 7.5 gives 1.87; 9 gives 1.95. One, two or four captures per frame at fixed quantiser: 1.19, 1.26, 1.29 bit |
| F2 | At each one's best cell size, all sensible modulations are within about 20% | Delivered bits per camera pixel per frame on a 4K HEVC phone: four greys 0.109, eight colours 0.093, layered 0.093, two greys 0.076 |
| F3 | The display video's size depends on aligning cells to H.264's 4x4 transform blocks | Bits per cell at quantiser 32: four greys at 4 pixels 8.4 (x264 `veryfast`; 6.1 with `medium` or the settings of section 12, spike S1); at 8 pixels 10.1; at 3 pixels 29.1; at 6 pixels 26.3; eight colours at 4 pixels 28.1. No cell errors through the display codec up to quantiser 38 |
| F4 | Blur moves the best cell size by about one camera pixel | Sigma 1.0 to 1.5: four greys at 5.1 camera pixels per cell drop from 1.7 to 1.5 bits (code-value blur; with blur in linear light and sharpening the loss is larger, section 11 condition 2, 2026-11-18) |

**Rule of thumb:** net throughput is 13-16% of the recording's bitrate. An iPhone recording 4K60 HEVC at
about 53 Mbit/s therefore carries roughly 0.9 MB/s at best. This is section 4's simulation, and it
is superseded for planning: the handheld planning rates of section 11, re-derived on 2026-11-18, are
about 280 KB/s at 4K60, and S2's real recordings gave about 3.3% of the bitrate at a setting
decodable with margin.

Consequences that shaped the design:

- Cells are always a multiple of 4 video pixels (4 by default), aligned to the transform grid. Density
  is changed by changing the video's resolution, never by using 3- or 6-pixel cells.
- A faster display rate only helps while the camera still has bits to spare.
- The single most effective speed-up for a user is a higher-bitrate recording mode.

## 5. Modulation

**CMYK does not apply to a screen.** It describes ink absorbing light. A screen emits red, green and blue;
cyan, magenta and yellow are pairs of those. The eight corners of the RGB cube are K, R, G, B, C, M, Y, W,
so an "RGB or CMYK" code is an 8-colour cell carrying 3 bits. That is the `color` mode.

| Mode | Flag | Bits per cell | Camera pixels per cell needed, steady / handheld (simulated) | Display bits per cell (simulated) | Role |
| --- | --- | --- | --- | --- | --- |
| Four greys | `--mode gray4` | 2 | 3.5 (section 4; `normal` re-checked at 3.6, 99.7%; `fast` and `robust` not re-derived) / 6 (`normal`; 4.8 `robust`; `fast` not established, 10 provisionally) | 8.4 | Provisional default |
| Black and white | `--mode bw` | 1 | 2.6 / 4.8 (`normal`; 4.0 `robust`; `fast` not established; not settled by G1's one phone) | 7.3 | Most robust |
| Eight colours | `--mode color` | 3 | 4.3 / 5.5-6 | 28 | Best when the recording bitrate is generous |
| Eight greys, 10-bit | `--hdr` (not in version 1; no such flag) | 3 | not simulated | not simulated | Experimental; outside v1, not built |

The handheld figures for four greys were re-derived on 2026-11-18 and those for black and white
on 2026-11-28 (section 11, condition 2). The other figures are those of the simulation of
section 4.

**Colour on a real phone (G1).** Colour's handheld 5.5-6 above is the simulator's, and it is the
figure condition 2 uses. On the one real phone filmed (handheld, section 11, "Measured on real
footage (G1)"), colour `fast` and `normal` failed at 6.8 camera pixels per cell (`fast` 0% of
codewords; `normal` 61% at 12 fps and 17% at 30 fps), while `robust` passed with margin. All three
passed with margin at about 13.5 (13.3-13.7), at 12, 30 and 60 fps display. The thresholds for
`fast` and `normal` lie between those two figures and are not known. Colour, `robust` included, is
not planned below about 13.5 camera pixels per cell: `robust` passing at 6.8 is one phone's
measurement and establishes nothing, like four greys `fast` (section 11).

M5's colour diagnosis (section 19, "Real colour fails where the simulator passes") found why: the
phone's colour is softer than its brightness. The palette's large patches read close to their
nominal colours, but at 6.8 the data cells kept only about 0.36 of their nominal colour swing
(0.80 at 13.7), where the simulator kept 0.79 (0.96). The colours that differ only in blue then
merge, and about 8% of the raw bits are wrong. The fitted preset now reproduces this (section 15,
"Fitted to one phone"). The diagnosis does not move the number: colour stays not planned below
about 13.5 until more phones are measured.

Why four greys is the provisional default:

- It delivered the most per recorded bit: 0.29-0.36 against 0.23-0.28 for eight colours.
- Its video is about a third the size of the colour video.
- Calibration is one-dimensional, and it is immune to colour subsampling, colour noise reduction, white
  balance, Night Shift and True Tone.
- The decoder needs only the brightness plane, which makes video decoding cheaper.

Its weak points are tone mapping and highlight clipping, which were not simulated. **The default is not
frozen until step S2 measures it on real phones.** If grey levels merge there, the default becomes
black-and-white or colour, whichever measures best. The mode travels in every frame's header, so
changing the default never breaks existing videos.

Colour stays because it wins when the recorder is not bitrate-starved (q above about 15: 1080p H.264 at
17 Mbit/s, ProRes, mirrorless cameras), where it delivered about 2.9 bits per cell against 2.0.

**HDR** works in two directions:

- *Recordings* made in HDR, which is the iPhone default, are decoded to 10-bit samples and used at full
  precision in every mode. No tone mapping is applied; the monotone transfer curve is absorbed by level
  calibration.
- *Output* with `--hdr` writes a 10-bit video with eight grey levels. The embedded engine has no HEVC
  encoder. Spike S1 found its libaom unusable for 10-bit AV1: 0.33 fps at 1080p (realtime, cpu-used 8)
  and 0.07 fps (good quality, cpu-used 6, 724 MB). The measured alternative is 10-bit H.264 (High 10)
  from the engine's x264: 2.3 fps at 1080p, 1.4 fps at 4K, about 10.5 bits per cell, no cell errors;
  but many stock players and hardware decoders lack High 10. `--hdr` output is outside version 1
  (owner's decision, 2026-11-30, which removed M6, where the choice was to be made), so the choice
  is not made. This mode cannot play in every stock player and is labelled experimental.

Considered and rejected:

| Technique | Why not |
| --- | --- |
| Colour QR codes | About 3 KB per symbol, heavy fixed patterns, and byte-oriented hard-decision Reed-Solomon. Camera errors are typically 1-3 bits, which such codes handle poorly |
| Brightness at full resolution plus colour at half | No simulated gain over plain cells; the RGB gamut squeezes the colour swing to about 32 code values once brightness also carries data |
| Shaped tiles (libcimbar) | A 16-shape alphabet over 64 pixels is a weak code. It suits live decoding on a phone CPU, which is not needed here |
| Frequency-domain (OFDM) | Needs amplitude linearity, which gamma and tone mapping break, and sub-pixel coherence, which rolling shutter and lens distortion break. The recorder's quantiser also removes exactly the faint high-frequency carriers |

## 6. Frame layout

The frame has two layers.

- The **structure layer** (border, four finders, four header copies, four palette strips) is defined as
  fractions of the screen, the same for every resolution. A decoder finds it and reads the header without
  knowing anything about the grid.
- The **data layer** (anchors and data cells) is defined on the cell grid, whose size the header announces.

At 1080p (480 x 270 cells):

| Element | Purpose | Share |
| --- | --- | --- |
| Mid-grey border, 2 cells | Separates the code from the bezel and player controls without biasing exposure | 2.3% |
| Four finders, 14 x 14 cells plus separator | Concentric squares giving a 1:1:3:1:1 signature at any scale or angle. The bottom-right one is inverted to fix rotation. It does not reveal a mirror image, which qrvt's decoder tries last (section 10, step 1) | 0.8% |
| Four header copies, 59 x 4 slots of 2 x 2 cells | Frame identity. Four copies because a capture can show two code frames at once | 2.9% |
| Four palette strips, 8 patches | A reference patch for every level | 0.4% |
| 131 anchors every 32 x 30 cells | A checker corner for sub-pixel geometry and a four-quadrant phase marker | 3.2% |
| Data cells | 117,112 of 129,600 | 90.4% |

Design notes:

- There are no timing tracks. The anchor lattice gives a denser and more robust correction mesh.
- Data is scrambled with a per-frame pseudo-random sequence. That keeps average brightness constant
  (steady auto-exposure), removes regular patterns (less moire), makes every level equally frequent
  (so level centres can be learned from the data itself), and makes consecutive frames differ everywhere
  (so mixing is detectable).
- A player may scale or letterbox the video. The decoder never assumes pixel alignment; the only rule is
  that a cell must cover at least 3 physical screen pixels. A video larger than the screen's native
  resolution is downscaled by the player and loses cells, so `calibrate` checks for it.

### Header and descriptor

The **header** is 112 bits: format version, session id, frame index, total frames, grid size, mode,
protection level and a CRC. It is protected by a rate-1/2 convolutional code and drawn in large
black-and-white slots. The decoder samples the four copies at fixed fractions of the finder rectangle,
decodes each alone first (copies in one capture may belong to different code frames), then in pairs,
then all four.

The **stream descriptor** is 59 bytes carried as the first codeword of every frame: full session id,
stream length in bytes, shard and block sizes, block count, total frames, a seed, and a hash of the
stream. It is identical in every frame, so its soft bits can be summed across frames until it decodes.

Together they give exact progress from the first readable capture: frames seen of total, bytes recovered
of total, blocks complete, and time remaining. On the encode side the payload is packed and compressed
to a spool file first, so its length is known before the first frame is drawn.

## 7. Time

A phone sensor reads its rows over 5-30 ms. An LCD refreshes top to bottom over about one refresh period.
Exposure time and pixel response widen the transition further. A capture therefore often shows frame *n*
in one region and *n+1* in another, with a blended band between. The boundary is horizontal only if
phone and screen scan in the same direction; with the phone rotated it is vertical or diagonal.

With grey levels this is dangerous, not merely noisy: a half-and-half blend of black and white looks like
a valid mid-grey. Mixed cells must be discarded reliably.

Rules for version 1:

1. **Identity.** A capture is usable if at least one header copy passes its CRC with a matching session.
   If two copies give different frame indices, both are kept. If none decodes, the capture is skipped:
   in M2 the detector does not return a quad without a decoded header (section 10, step 1). Inferring
   the index as the last index plus 0 to 3, chosen by the phase markers, when fewer than four frame
   periods have passed, was deferred to M5, where a tracked quad could carry the header from a
   neighbouring capture (designer ruling, 2026-11-15; section 18), and is after v1: on real
   footage it would serve 0.11% of captures (section 19, after v1, "Frame-index inference").
2. **Phase field.** At each anchor, the four quadrant intensities are linearised using the anchor's own
   black and the palette's gamma and divided by their own total, which is the white reference because the
   weights sum to one (the anchor's white serves when that total is below half of it); the result is
   projected onto non-negative weights summing to one, one per value of frame index mod 4. Interpolating
   bilinearly across the lattice, with missing anchors predicted linearly from their neighbours, gives
   per-cell weights. This handles boundaries in any direction, player tearing and three-frame blends.
   Measured in M2: dividing by the anchor's white instead let fringes of 24 code values make clean
   anchors look mixed, so that two of three recordings had no codeword left to decode. The per-cell
   weight error reaches 0.08 where a blend spans only a few lattice steps and 0.15 beyond the outermost
   anchors; the owner accepted this on 2026-11-15 (section 15). A cell the field misjudges is at worst
   left out or credited with a little of the next frame in it; it is never credited to the wrong frame.
3. **Assignment.** A cell contributes to code frame *k* only if the weight for *k* mod 4 is at least 0.92.
   Otherwise its soft bits are zero. Measured in M2, about 1.4% of truly clean cells (true weight at
   least 0.92) are left out this way, and every credited cell's true weight is at least 0.80.
4. **Guarantee.** With camera interval *Tc*, exposure *E*, pixel response *tr* and display period *Td*,
   every cell of every code frame is captured cleanly in one pass if *Tc + E + tr <= Td*. That holds for
   12 fps on a 30 fps camera with 50 ms to spare, and for 30 fps on a 60 fps camera when *E + tr* is
   under 16.7 ms.
5. **Slow cameras.** When the camera is slower than twice the display rate, the mixed band is discarded in
   each capture. Its position moves between loop passes only as far as the camera's rate drifts against
   the display's, so several passes fill in when it drifts; a camera locked to the display rate repeats
   the same mixing every pass, and some phase offsets then never decode (section 15, measured). `decode`
   reports the clean fraction and recommends a lower display rate. Single-pass success is not promised,
   and equal rates are not a supported setting.
6. **Loop wrap.** The frame count is padded to a multiple of 4 so the phase sequence is continuous across
   the seam. Black frames or a freeze at the seam simply fail finder detection.
7. **Duplicates.** Soft bits are added. The first capture of a code frame in a pass has weight 1; adjacent
   captures of the same frame have weight about 0.5, because their codec noise is correlated. Other
   passes and other recordings have weight 1. This is what makes merging recordings work
   (accepted on the simulator only; not verified on real footage, section 19).
8. **Drops.** A code frame never seen becomes missing shards for the outer code.
9. **Variable frame rate.** Timestamps are never trusted for identity, only for diagnostics and, once
   rule 1's inference of an undecoded index is built (after v1), for its bound of four frame
   periods.
10. **Long exposure.** If no region of a capture reaches a weight of 0.92, the capture is unusable.
    When most captures of a recording are unusable, frames were missed and the camera films the
    display rate, an `ExposureTooLong` warning is raised (section 13).
11. **When to decode.** LDPC is attempted for code frame *k* once two captures have passed without it.
    Codewords that fail keep their summed soft bits (8-bit, capped at 256 MB, least confident evicted
    first) for later passes or recordings.

| Display rate | Camera needed | Status |
| --- | --- | --- |
| 12 fps | 30 fps | Default; works with every device |
| 30 fps | 60 fps | Supported |
| 60 fps | 120 fps and a fast panel | Experimental: a 60 Hz panel is mid-refresh almost all the time |

Deferred to a later version: recovering mixed bands by subtracting an already-decoded neighbouring frame,
and refining the geometry mesh from decoded data.

## 8. Error correction

There are two kinds of damage, so there are two codes.

**Inside a frame: LDPC.** The inner code is the IEEE 802.11n quasi-cyclic LDPC code of length 1944,
shortened so that each codeword carries exactly one shard and a CRC-32C.

| `--protection` | Shard | Net rate | Survives roughly (estimated) |
| --- | --- | --- | --- |
| `fast` | 192 bytes | 0.81 | 3% of cells unreadable |
| `normal` (default) | 128 bytes | 0.66 | 15% |
| `robust` | 64 bytes | 0.34 | 50% |

- Encoder (`internal/fec/ldpc`): systematic, through the dual-diagonal parity structure; the first
  parity block is the sum of the per-row syndromes of the information part, each later one follows
  from the row before.
- Decoder: layered normalised min-sum, one layer per block row, scaling 13/16 (computed as
  floor(13m/16)), 8-bit soft bits multiplied by 4 on entry so that small messages keep their
  precision, int16 messages, at most 25 iterations (`ldpc.MaxIterations`). M1 shipped scaling 0.75
  (floor(3m/4)) on the soft bits as given; the follow-up below replaced it by measurement. The
  checks are tested before the first iteration (a clean codeword costs 0 iterations) and after each
  one, stopping when all pass; then the CRC. Block columns that are entirely shortened are left out of
  the schedule; the known-zero bits of the one partly shortened column always send the largest
  magnitude with sign 0, so the checks can never flip them. Posteriors are clamped to +-8,191 and
  check-to-variable magnitudes to 24,573, which keeps every message within int16 without saturation
  (|L - R| <= 32,764), so no input can overflow; a fuzz target checks that arbitrary soft bits never
  panic and stop within the cap.
  A `Code` holds its working memory and belongs to one worker.
- Speed (spike S3, `normal` code, one core, sent bits): 7.6 Mbit/s at a fixed 10 iterations in portable
  Go, against a threshold of 20 Mbit/s, which is **not met**; 18.6 Mbit/s with the experimental
  `simd/archsimd` package; 19.4 Mbit/s with early stopping at Eb/N0 3.0 dB (0.5 dB above the
  waterfall, mean 3.5 iterations). Decoding is parallel across codewords.
- Speed of the production decoder (M1, `BenchmarkDecode`: `normal` code, one goroutine pinned to one
  core, early stopping, 64 noisy codewords, sent bits; median of 6 runs with range): 9.8 Mbit/s
  (9.3-11.6) at Eb/N0 2.5 dB, mean 6.0 iterations; 14.2 Mbit/s (13.1-16.1) at 3.0 dB, 3.7 iterations;
  22.7 Mbit/s (19.5-23.7) at 4.0 dB, 2.25 iterations. The S3 spike decoder, rebuilt from history and
  run alternately with it on the same core, gave 8.8-10.4 and 13.8-14.1 Mbit/s at 2.5 and 3.0 dB
  against 8.2-10.8 and 13.0-16.0 for the production decoder in the same session: the same speed within
  the noise. Both are below S3's own figures (13.4 and 19.4) because the machine was shared with other
  jobs during M1; the S3 verdict (threshold not met per core) stands. No SIMD path was written.
- Speed after the decoder follow-up (`BenchmarkDecodeCandidates`, the same 64 codewords, M1 and new
  decoder in 5 alternating runs pinned to one core, median): 12.9 against 12.2 Mbit/s at Eb/N0 2.5 dB
  (5.73 against 6.03 mean iterations) and 19.7 against 18.9 Mbit/s at 3.0 dB (3.55 against 3.67): the
  new decoder is no slower, because it needs fewer iterations.
- Release builds must not depend on a Go experiment or an amd64-only package. The portable decoder is
  the default on all five targets; a SIMD path may exist only as an optional build behind a build tag,
  tested to give output identical to the portable decoder.
- The matrices must come from the standard, not from memory. A wrong table still gives a
  self-consistent code, so the guard is an error-rate test against published curves (`TestErrorRate`):
  the unshortened mother code of each rate, BPSK over AWGN, soft bits 4 per unit of LLR, must reach
  frame error rate 1e-2 within 0.5 dB of the published Eb/N0, shown with 95% confidence (at most 4
  frame errors in 1,000 frames per rate; 20,000 frames with `QRVT_LONG_TESTS=1`). Measured
  (`TestErrorRateCurves`, 4,000 frames per 0.1 dB step), Eb/N0 at FER 1e-2:

  | Rate | Published | Source | Measured (decoder of the follow-up) | Measured (M1 decoder) |
  | --- | --- | --- | --- | --- |
  | 1/2 | 1.81 dB | [A] Fig. 4, layered offset min-sum, 12 iterations | 1.51 dB | 1.82 dB |
  | 2/3 | 2.32 dB | [B], flooding sum-product, 20 iterations | 2.23 dB | 2.23 dB |
  | 3/4 | 2.84 dB | [B], flooding sum-product, 20 iterations | 2.76 dB | 2.77 dB |
  | 5/6 | 3.70 dB | [A] Fig. 4, layered offset min-sum, 12 iterations | 3.50 dB | 3.53 dB |

  [A] Balatsoukas-Stimming, Giard, Burg, "Comparison of Polar Decoders with Existing Low-Density
  Parity-Check and Turbo Decoders", arXiv:1702.04707v2, 2017, curve "IEEE 802.11n (I = 12)", BPSK,
  Eb/N0. [B] S. Tavildar, github.com/tavildar/LDPC, `results/wifi_ldpc_qpsk.png`, curves N = 1944, one
  bit per real dimension, Eb/N0; the only source found for rates 2/3 and 3/4, and not peer-reviewed.
  Each published value is a log-linear interpolation between the two bracketing points of the curve.
  Our decoder is within 0.3 dB of every reference and never behind it (it runs more iterations than
  [A] and [B]). A cross-check from Roth et al., IEEE ASSCC 2010, Fig. 5 (Z = 81, 10 iterations of a
  5-bit offset min-sum) gives 2.16 dB and 3.71 dB for rates 1/2 and 5/6.
- The shortened inner codes that ship (ids 1-4) have no published curves, so they are checked against
  the binary-input AWGN capacity limit for their rate, counted with the CRC: R = (8S + 32) / N sent
  bits (`TestShortenedErrorRate`, the weaker check). Measured (BPSK, AWGN, same channel as above):

  | Code | R | Capacity limit | FER 1e-2 at Eb/N0 | Gap | Es/N0 at FER 1e-2 | M1 decoder: Eb/N0, gap |
  | --- | --- | --- | --- | --- | --- | --- |
  | 1 `fast` | 0.829 | 2.32 dB | 3.44 dB | 1.12 dB | 2.63 dB | 3.46, 1.14 dB |
  | 2 `normal` | 0.685 | 1.17 dB | 2.49 dB | 1.32 dB | 0.85 dB | 2.48, 1.31 dB |
  | 3 | 0.620 | 0.79 dB | 2.10 dB | 1.31 dB | 0.02 dB | 2.07, 1.28 dB |
  | 4 `robust` | 0.359 | -0.40 dB | 1.35 dB | 1.75 dB | -3.10 dB | 2.20, 2.60 dB |

  Es/N0 = Eb/N0 + 10 log10(R) is per sent bit, which is what the noise of a cell sets. The test
  asserts FER below 1e-2 at the limit plus 2.5 dB for all four codes. With the M1 decoder `robust`
  missed that criterion by about 0.1 dB, and the cause was the decoder, not the code; with the decoder
  of the follow-up it meets it with 0.75 dB to spare, and a regression check holds it at the limit
  plus 2.1 dB (the measured 1.75 dB plus 0.3 dB of margin, 5,000 frames because its waterfall is
  shallow). Codes 1-3 moved by at most 0.03 dB, within the resolution of these sweeps.
- Decoder comparison (`TestMinSumVariants`, `QRVT_LONG_TESTS=1`; a test-only floating-point reference
  with the same layered schedule; 4,000 frames per 0.1 dB step, the same frames for every decoder; Eb/N0
  at FER 1e-2, each code's capacity gap in brackets):

  | Decoder | `robust` (4) | code 3 | `normal` (2) | `fast` (1) |
  | --- | --- | --- | --- | --- |
  | M1 decoder: int16, x0.75 as floor(3m/4), 25 iterations | 2.26 (2.66) | 2.07 (1.29) | 2.49 (1.32) | 3.48 (1.16) |
  | Sum-product, 50 iterations, float LLRs | 1.13 (1.53) | 1.97 (1.18) | 2.43 (1.25) | 3.41 (1.10) |
  | Sum-product, 50 iterations, the shipped 8-bit soft bits | 1.14 | 1.98 | 2.42 | 3.42 |
  | Min-sum x0.75, float, 25 iterations | 1.96 | 2.07 | 2.49 | 3.46 |
  | Min-sum x0.75, float, 50 iterations | 1.93 | 2.04 | 2.46 | 3.45 |
  | Min-sum x0.8125, float, 25 iterations | 1.36 | 2.12 | 2.51 | 3.45 |
  | Min-sum x0.875, float, 25 iterations | 1.35 | 2.21 | 2.60 | 3.48 |
  | Offset min-sum, 0.25 LLR, float, 25 iterations | 1.33 | 2.20 | 2.62 | 3.50 |
  | Offset min-sum, 0.5 LLR, float, 25 iterations | 1.33 | 2.07 | 2.51 | 3.47 |

  For codes 1-3 the M1 decoder is within 0.1 dB of sum-product, and x0.75 is the best of the
  min-sum variants. For `robust` it is 1.13 dB behind sum-product. About 0.3 dB of that is integer
  truncation: floor(3m/4) of small messages at the low Es/N0 where `robust` works (the float model of
  the same algorithm is at 1.96 dB, and soft bits at 8 or 16 per unit of LLR instead of 4 bring the M1
  decoder to 2.09 and 2.02 dB, `TestSoftBitUnits`). About 0.6 dB is the normalisation: after
  shortening, `robust`'s checks keep only 5 to 7 unshortened variables, and min-sum over few inputs
  needs less damping than x0.75. The 8-bit soft bits cost nothing (sum-product on them equals
  sum-product on float LLRs).
- Decoder follow-up (after M1, designer's decision; no format bit changes). Two integer candidates
  in shipping form were measured on the same frames (`TestDecoderCandidates`, `QRVT_LONG_TESTS=1`,
  20,000 frames per 0.1 dB step, sum-product on the first 4,000), with the soft bits handed to the
  decoder multiplied by 0.5, 1 and 2 relative to their true LLRs before quantisation and clipping
  (that is 2, 4 and 8 steps per unit of LLR). Eb/N0 in dB at FER 1e-2 / 1e-3:

  | Decoder | Scale | `robust` | code 3 | `normal` | `fast` |
  | --- | --- | --- | --- | --- | --- |
  | M1: x0.75 | 0.5 | 2.60 / 3.05 | 2.13 / 2.34 | 2.50 / 2.71 | 3.51 / 3.72 |
  | | 1 | 2.28 / 2.80 | 2.08 / 2.26 | 2.47 / 2.68 | 3.48 / 3.71 |
  | | 2 | 2.11 / 2.64 | 2.07 / 2.26 | 2.46 / 2.66 | 3.47 / 3.71 |
  | A1: offset 1 step | 0.5 | 1.37 / 1.60 | 2.09 / 2.29 | 2.49 / 2.72 | 3.49 / 3.72 |
  | | 1 | 1.34 / 1.60 | 2.20 / 2.40 | 2.58 / 2.81 | 3.53 / 3.75 |
  | | 2 | 1.50 / 1.76 | 2.34 / 2.54 | 2.70 / 2.92 | 3.58 / 3.79 |
  | A2: offset 2 steps (0.5 LLR) | 0.5 | 2.20 / 2.38 | 2.28 / 2.42 | 2.63 / 2.82 | 3.58 / 3.77 |
  | | 1 | 1.34 / 1.61 | 2.07 / 2.26 | 2.48 / 2.71 | 3.48 / 3.71 |
  | | 2 | 1.34 / 1.62 | 2.19 / 2.38 | 2.58 / 2.81 | 3.52 / 3.75 |
  | A3: offset 3 steps | 0.5 | 3.16 / 3.32 | 2.76 / 2.88 | 3.03 / 3.19 | 3.84 / 3.99 |
  | | 1 | 1.68 / 1.90 | 2.11 / 2.29 | 2.50 / 2.71 | 3.49 / 3.70 |
  | | 2 | 1.29 / 1.54 | 2.11 / 2.31 | 2.51 / 2.75 | 3.49 / 3.73 |
  | **B: x13/16, soft bits x4 inside** | 0.5 | 1.47 / 1.89 | 2.08 / 2.27 | 2.47 / 2.68 | 3.47 / 3.69 |
  | | 1 | 1.41 / 1.82 | 2.09 / 2.28 | 2.48 / 2.67 | 3.46 / 3.69 |
  | | 2 | 1.39 / 1.77 | 2.09 / 2.27 | 2.48 / 2.70 | 3.46 / 3.67 |
  | Sum-product, float, 50 iterations | 0.5 | 1.72 / 1.84 | 2.60 / 2.71 | 2.95 / 3.05 | 3.82 / 3.94 |
  | | 1 | 1.13 / 1.41 | 1.96 / 2.13 | 2.37 / 2.61 | 3.43 / 3.68 |
  | | 2 | 1.42 / 1.66 | 2.25 / 2.43 | 2.61 / 2.76 | 3.53 / 3.77 |

  A2 with the soft bits multiplied by 4 inside (offset 8) gives exactly A2's results: offset min-sum
  scales exactly, so up-scaling buys it nothing, and integer A2 at scale 1 (1.34 dB) equals its float
  model (1.33 dB). Frames that converged to a wrong codeword (every check satisfied, information wrong;
  CRC-32C catches them), summed over the sweep: none for any decoder on codes 2 and 3; on `robust` 1
  for A1 (scale 1), A2 and A3 (scale 2 each), none for B, M1 and sum-product; on `fast`, at high error
  rates, 5-7 per scale for every min-sum decoder including M1 and B (0 for A3 at scale 0.5), and 0-1 for sum-product.

  **Choice: B, one factor for all codes.** At scale 1 it keeps codes 1-3 within 0.02 dB of M1 at FER
  1e-2 and is no slower (above). **It does not meet the hard requirement "no worse than M1 at FER
  1e-3" strictly.** A paired comparison (`TestPairedM1B`, the same 400,000 frames through both
  decoders, McNemar's z over the frames only one of them gets wrong, positive meaning B worse) gives:

  | Code | Eb/N0 | M1 FER | B FER | Only M1 wrong | Only B wrong | z |
  | --- | --- | --- | --- | --- | --- | --- |
  | `robust` | 1.7 dB | 8.62e-2 | 1.42e-3 | 33,925 | 5 | -184.1 |
  | `robust` | 1.9 dB | 4.10e-2 | 4.38e-4 | 16,236 | 0 | -127.4 |
  | 3 | 2.2 dB | 2.39e-3 | 2.71e-3 | 283 | 411 | +4.9 |
  | 3 | 2.3 dB | 7.60e-4 | 7.72e-4 | 113 | 118 | +0.3 |
  | `normal` | 2.6 dB | 2.43e-3 | 2.79e-3 | 196 | 338 | +6.1 |
  | `normal` | 2.7 dB | 7.10e-4 | 7.88e-4 | 67 | 98 | +2.4 |
  | `fast` | 3.6 dB | 2.85e-3 | 2.22e-3 | 324 | 75 | -12.5 |
  | `fast` | 3.7 dB | 9.45e-4 | 6.75e-4 | 137 | 29 | -8.4 |

  Near FER 1e-3, B is slightly but significantly worse than M1 on code 3 and on `normal`, and
  clearly better on `fast` and on `robust`. The size of the loss, read from the local slope of each
  curve (FER falls by a factor of 3.1 per 0.1 dB on code 3 and 3.4 on `normal` here), is 0.011 dB on
  code 3 at 2.2 dB (0.001 dB, not significant, at 2.3 dB), 0.011 dB on `normal` at 2.6 dB and 0.008 dB at 2.7 dB. **The designer accepted
  this trade with an explicit tolerance: at FER 1e-3 the decoder must be within 0.02 dB of the
  previous decoder on every code**, which B meets, in return for 0.87 dB on `robust` at scale 1. It has the smallest worst case over the
  three scales (1.47 dB, against 1.50 for A1, which also fails code 2 by 0.11 dB, 2.20 for A2 and 3.16
  for A3): offset min-sum depends on the soft-bit scale, normalised min-sum does not. `robust` buys its
  3.1 dB of Es/N0 over code 3 with 56% of the payload per sent bit.
- Codeword bits are spread over the whole frame by a pseudo-random permutation with a per-frame rotation,
  so glare in one corner costs every codeword a little instead of a few codewords everything.
- No mature Go library does soft-decision LDPC, so this is written in the repository. The DVB-S2
  short-frame code (16,200 bits) would give about 0.5 dB more and can be added later behind the same
  interface.

**Across frames: Reed-Solomon.** The outer code is Leopard Reed-Solomon over GF(2^16) from
`klauspost/reedsolomon`, one shard per LDPC codeword.

- Up to 32,768 data shards per block (2-6 MB), all blocks the same size, default 20% parity.
- Shards are sent in a pseudo-random order that interleaves all blocks across the whole loop. A lost
  frame costs each block at most one shard once there are at least as many blocks as codewords per frame.
- With 20% parity, any 83% of the loop is enough. `--parity` accepts 5 to 100.

Why not a fountain code: the loop is a fixed set of frames, so an endless supply of new symbols is no
use without top-up videos. Reed-Solomon recovers a block from any sufficient subset with zero overhead,
and the Go library is mature where the fountain libraries are months old. Repeat passes still help,
through soft-bit summing, which a fountain code would not give.

**Memory.** One Reed-Solomon worker holds one block: at most about 13 MB plus scratch, bounded at 32 MB.
Shards live in a temporary file of (1 + parity) times the stream size, on both the encode and the decode
side. The file (`rs.Store`) adds 8 bytes per shard (a marker and a CRC-32C, so a write torn by a crash
reads back as absent), is created sparse (on Windows marked sparse with `FSCTL_SET_SPARSE` first, since
NTFS would otherwise allocate the whole size; on FAT32 it occupies its full size at once), and is
refused for a plan that holds a stream longer than 64 GiB (`rs.MaxStreamSize`, SECURITY.md section 5).
`rs.StoreSize` gives its size for the caller's free-space check. qrvt's own memory, not counting engine instances, is targeted at 600 MB at 1080p and 1.5 GB at 4K.
Each engine instance adds its linear memory, which spike S1 measured at 155 MB (8-bit) and 252 MB
(10-bit) when decoding 4K HEVC and 140-240 MB when encoding 4K, within a reserved limit of 512 MiB per
instance. Process memory for one 4K decoding instance was 319-436 MB in 16 of the 21 runs where it
was recorded, and 685-920 MB in the other 5 (920 MB when the whole reservation became resident). The default worker count is the CPU count, reduced so that the workers, each counted at the
worst measured engine figure, 920 MB, stay within half of the machine's physical memory. Each
decoding instance runs in its own worker process (section 12), which the operating system schedules,
so the worker count is not reduced below the CPU count: a decoding worker spends about 300 ms of engine
time per 4K frame, against a few milliseconds of qrvt's own work on the same frame in the parent
(the frame's copy through the pipe, 10-37 ms at 4K, overlaps the next frame's decoding), so one
worker per core keeps every core busy, and vision on the same cores only fills the gaps. A worker's
peak resident memory measured 190 MB (1080p H.264), 310 MB (4K HEVC 8-bit) and 403 MB (4K HEVC
10-bit), on one machine (the S1 development machine, spike S1 section 13), not on the CI runners;
920 MB per worker stays the conservative count, because the whole 512 MiB reservation can
become resident (spike S1). On a machine with 16 GB and 16 cores that allows 8 workers.
`internal/video` enforces that count itself, as a cap on concurrent worker processes
(`video.WorkerProcesses()`: GOMAXPROCS at start-up, which honours a container's CPU quota, and the
memory this process may use: Linux `sysinfo`, or the cgroup's limit when smaller (v2 `memory.max`,
v1 `memory.limit_in_bytes`), macOS `hw.memsize`, Windows `GlobalMemoryStatusEx`; GOMAXPROCS alone
when the memory is unknown), so every caller and every test gets it. A job waiting for a turn is
waiting, not stalled: the wait counts against no bound but its context. PR #15 left worker
processes uncapped, reasoning that the operating system schedules them; that is withdrawn, since
uncapped workers can oversubscribe the CPUs. It was prompted by a probe of a small clip, about a
second's work, that exceeded the then 15 s `EngineProbeTime` on the 4-vCPU macos-26-intel runner
under the full test load (run 43629256993); the cause is believed to be CPU starvation, but was not
shown. The cap limits starvation from this process's own workers only, not from other processes on
the machine, and it did not remove the effect: a capped run on that runner still recorded a probe
of 13 s (run 43633299696). The probe bound is now 60 s for that reason (SECURITY.md section 5).
Instances in
qrvt's own process (encoding, `Concat`, and every instance when no worker process can be started) are capped
at `video.EngineInstances()`, one fewer than GOMAXPROCS (at least one). The cap is a real defence:
uncapped, stops were up to 8 times late on a CI runner (section 12). `internal/video` enforces it
itself. Under either cap, further jobs wait their turn with no limit but the context, so a worker
must not hold more decoders open than the cap without reading them (`TestHoldAndWait`). The opt-in
HEVC fast path of section 12 is not counted: its memory is not bounded against a crafted stream, which
is why it is opt-in and only for recordings the user made themselves.

## 9. Payload

1. **Pack.** A JSON manifest (path, size, mode, time and SHA-256 of every file) followed by a tar stream.
   Only regular files and directories are packed; links and special files are skipped with a warning.
   Each input is stored under its base name. Two inputs with the same name, or a name the path rules
   forbid, stop the encode with an error; nothing is renamed silently.
2. **Compress.** zstd at its strongest pure-Go setting by default; `--compress xz` for the best ratio;
   stored as-is when a sample shows the data does not compress. Every megabyte saved is seconds of filming.
3. **Encrypt** (optional). The age format with a passphrase.
4. **Sign** (optional). An Ed25519 signature over the header and body, with the public key alongside.
5. **Stream.** A 24-byte header, the body, and the signature block.

The manifest lets the decoder validate every path and the total size before writing anything, and lets
unpacking show exact progress.

## 10. Decoder

For each capture:

1. **Detect.** On brightness downscaled to at most 1280 pixels wide, scan for the finder signature. To
   stay independent of what surrounds a finder, match the inner light, dark (3), light pattern and
   require only that the flanks are dark for at least half a module (inverted for the fourth finder).
   Choose four candidates with consistent module size. Track from the previous capture when possible.
   As built: a pixel is dark when it is below lo + 0.7 (hi - lo), lo and hi being the minimum and
   maximum of a window about a twentieth of the downscaled width across; a local mean failed beside
   the dark surround of the screen. The threshold sits at about half the light in linear terms, not
   at the code-value midrange (about a fifth of it): blur acts on linear light, and at the midrange
   it widened the light rings and erased the thin outer dark ring at 4 to 5 pixels per module. For
   the same reason the flanks need only a quarter module, not half. A row hit is confirmed along its
   column and, loosely, both diagonals (every line through concentric squares crosses them in the
   same ratios), and each candidate's ring is verified at full resolution, where its centre is
   refined from the edges of ring 2, found midway between the extremes of rings 2 and 3, along seven
   rows and seven columns. The four are chosen as a convex quad in clockwise order on the image, with
   module sizes within a factor of 3 (25 degrees of tilt gives about 2) and left and right sides of
   126 modules within a factor of 1/0.65. Data cells mimic finders at the finder's own scale (on a
   grid of 135 rows or fewer a module is at most one cell; on a 240 x 135 grid 1 to 4% of captures
   gave a wrong quad), so the six best quads are tried in turn and a quad is reported only when its
   header decodes (step 2) and the anchors agree with every finder. The decoded grid must imply at
   least 1.5 camera pixels per cell between the finders, which bounds the layout built for it by the
   image's size; when the copies decode headers with different grids (a false CRC pass, or crafted
   content), each grid is tried, the one more copies give first; layouts are cached by grid and at most two
   distinct grids are used per capture, on the three-finder path too. With that grid the anchors are located as in step 3, giving up after 64 tried with
   fewer than eight found (a header claiming the largest grid the gate allows at 4K then costs about
   19 MB and about 200 ms per capture at 4K, 3.5 times the cost reference of SECURITY.md section 9.1); at least eight, and a quarter of those inside the capture, must be
   found, and each finder in turn must lie within half a finder module of where a model fitted to
   the located anchors and the other three finders puts it. The check is not there to catch a real
   finder slightly misplaced: the detector locates a real finder's centre to about a pixel (on the
   S2 laptop recording, the cluster sat within a pixel of the drawn finder's centre while the
   anchors' model put it 2.5 cells away). It is there to catch a different, finder-like pattern
   standing in for the finder, and two finder-like patterns cannot both have their centres within
   half a module of the same point; a visible finder more than half a module from the truth is
   also what makes a quad wrong. On fine grids that leaves no margin below the wrong-quad line: a
   finder-like pattern just beyond half a module from a hidden finder's place, standing in for it,
   could be accepted, and such a quad then relies on the header's CRC and the codewords' CRCs. In cells this is looser on fine grids (1 cell at 1080p with
   4-pixel cells, where it was already 1; 1.85 cells on an 800 x 500 grid, where it was 1) and
   tighter on coarse ones. The S2 recordings motivated revisiting it: until then a finder had to lie
   within the smaller of one cell and half a module, and on rescaled playback the corner finders,
   beyond the anchors' reach, were rejected at 0.55-0.78 cell (most of that came from the k1-only
   lens model, step 3). The three-finder path fits its leave-one-out model with k1 alone: with one
   finder only predicted, k2's freedom let a decoy among the visible three bend the model until the
   real finder beside it disagreed too, and the narrow fix below then left that real finder out.
   One copy can decode with one finder wrong (it happened once in 200
   poses, with a finder 20 cells off), since a copy is placed mostly by the finders nearest it. An
   earlier rule, requiring one of the two anchors next to each finder, rejected 17 of 200 real harsh
   captures whose anchors there were unreadable. A capture whose four copies all fail is not located
   (section 7, rule 1); on the simulator's presets that never happened (step 2's 1,000 of 1,000).
   **Three finders.** When no four confirm (a finder under glare or an overlay), the code is located
   from three, whichever corner is hidden, the inverted one included. The hidden centre is predicted
   from the other three and their module sizes: under a homography a point is N/w with N and w
   affine in the plane, and lengths scale as w^(-3/2), so w at each visible finder follows from its
   module size and w and N at the fourth from the parallelogram rule. (The parallelogram alone was up
   to 385 pixels off at 4K; this, within about 50. Module sizes are taken as the mean of the ring's
   inner and outer spans, which blur moves oppositely, so normal and inverted finders agree.) A
   header copy must then decode alone with the prediction or a point within 2.5% of the diagonal of
   it; the anchors are located from the three visible finders and move the hidden centre twice to
   where they and the three finders put it; and the quad must pass the four-finder checks above
   (header, anchors, each visible finder agreeing within the tolerance), with at least four anchors located
   in the quarter of the grid nearest the hidden finder. A quad is never accepted on three finders
   alone; with two hidden, nothing is located. To bound the cost on hostile frames the three-finder
   path runs on the last scan only and tries three candidate quads, built without the four finders of
   a rejected four-finder quad whose header decoded a grid failing the 1.5-pixel gate; a gate
   failure thus counts against its own quad, not against another code in the same capture. A
   finder that disagreed with the anchors in the four-finder check stays available: it may be a
   real finder damaged by an overlapping decoy. A finder is left out only within the three-finder
   path, after a candidate built on it was rejected because it disagreed with the anchors, so that
   quads built on a decoy beside a real finder do not take all three tries. Measured on two decoy
   studies, long tests on a 480 x 270 code that never give a wrong quad (designer's rule,
   2026-11-15: keep this only if neither study gets worse than before):

   | Study | Cases | Not located: finders excluded after the four-finder check (round 2) | none excluded (round 3) | this rule | this rule with the S2 geometry fix |
   | --- | --- | --- | --- | --- | --- |
   | `TestDecoyMatrix`: every finder visible, a copy of one finder (with or without its separator, either polarity) 0 to 16 cells inward horizontally, vertically or diagonally | 816 | 30 | 20 | 18 | 14 |
   | `TestDecoyMatrixReview`: a copy with its separator (either polarity) 1 to 8 cells left, right, up or down, the real finder covered or visible | 512 | 24 | 30 | 10 | 3 |

   A known limit, left to M5: the cases not located before the S2 geometry fix were decoys of normal polarity 4 to 6
   cells diagonally or vertically inward at the bottom-left and top-right, 7 or 8 cells right of a
   covered top-left finder, 6 to 8 cells below the top-right finder, covered or visible, and 10 cells
   right of the top-left finder or diagonally in from the top-right; and inverted decoys 7 or 8 cells
   beside a top finder. All fail safe, not located.
   The measured limit below (the table of codes located, at commit 2ec594f) predates this change.
   The hidden centre is an estimate. The tests judge
   quads by the designer's line: a visible finder more than half a module from the truth makes the
   quad wrong; only the hidden finder may be up to one module off, and only when the header reads,
   the mesh fits and the capture's cell-centre error is at most 0.15 cell, which makes it imprecise
   (reported, and asserted at most 3% of the located quads). With a glare patch of 2% of the code
   area on each finder in turn, 200 handheld 4K poses each: 200 of 200 located and read, none
   imprecise, no wrong quad or header, cell-centre error outside the patch 0.019 cell RMS
   (four-finder captures: 0.019).
   **Measured limit** (`TestDetectModuleSweep`, measured at commit 2ec594f): a 240 x 135 grid,
   whose finder module is one cell, filmed at 1920 x 1080 with each preset's own blur, 200 poses per
   size (seeds 7000 to 7199). Codes located, exact or imprecise, by untilted camera pixels per cell,
   with the wrong quads in brackets where there were any:

   | Preset (blur) | 2.8 | 3.2 | 3.6 | 4.0 | 4.4 | 4.8 | 6.0 | 7.2 |
   | --- | --- | --- | --- | --- | --- | --- | --- | --- |
   | tripod (1.0) | 200 | 200 | 200 | 200 | 200 | 200 | 200 | 200 |
   | handheld (1.5) | 19 (2) | 186 (4) | 199 (1) | 200 | 200 | 200 | 200 | 200 |
   | budget-android (1.5) | 19 | 191 | 200 | 200 | 200 | 200 | 200 | 200 |
   | iphone-hdr (1.5, 10-bit HLG) | 0 | 76 (1) | 158 (1) | 194 | 200 | 200 | 200 | 200 |
   | harsh (2.0, tilt 25, glare 2%) | 0 | 0 | 1 | 17 | 65 | 101 (1) | 169 | 158 |

   At most 1 of a column's located quads was imprecise (harsh at 6.0 and 7.2). The wrong quads were the
   code with a centre between half a module and about 0.75 module off (their headers read
   correctly), counted wrong by the line above. The cell-centre error at 4.0 pixels per cell was
   0.044 (tripod), 0.086 (handheld), 0.076 (budget-android) and 0.124 (iphone-hdr) cell RMS.
   **Limit (accepted trade-off):** the three-finder path's cost limit (it runs on the last scan only) located fewer codes below the
   reliable sizes than before them, most for harsh at 1080p (184 and 181 at 6.0 and 7.2 before, 169
   and 158 now); harsh at 4K is unchanged at 997 of 1,000. The
   smallest cells at which the code is reliably located (at least 199 of 200, none wrong), against
   the planning point of 5 camera pixels per cell (section 11):

   | Preset | Smallest reliable, camera pixels per cell | Margin at 5 |
   | --- | --- | --- |
   | tripod | below 2.8 | over 1.8 times |
   | handheld | 4.0 (3.6 gave 199 with 1 wrong) | 1.25 times |
   | budget-android | 3.6 | 1.4 times |
   | iphone-hdr | 4.4 | 1.1 times |
   | harsh | not reached at 1080p | — |

   **Limit:** harsh is never reliably located at 1080p: at most 169 of 200, at 6 pixels per cell (a
   finder and its surroundings under the glare patch, or the code out of frame at 25 degrees and fill
   0.75 or more). At 4K, 997 of 1,000. Always-on tests assert every pose at 4.0 (handheld) and 4.8
   (iphone-hdr) (`TestDetectModuleLimit`). On grids of 270 rows or more a finder module is two cells
   or more, so there the limit on cells comes from the anchors and the sampling, not the finders.
   **Departure from "at most 1280 pixels wide", accepted:** when no quad is found in a downscaled
   capture, the scan is repeated once one step finer (1920 pixels wide for 4K). At 25 degrees of tilt
   a far finder can measure under 3 pixels per module at 1280 pixels wide. On 1,000 simulated 4K poses
   of the handheld preset tilted up to 25 degrees (seeds 10000 to 10999), the 1280-pixel scan alone
   found 997 quads; with the rescan, 1,000. Tripod and handheld found 1,000 of 1,000 either way.
   **Mirrored captures (M5).** A capture mirrored left to right, as a front camera films it, swaps
   the top-right and bottom-left finders, and its quad runs anticlockwise on the image; the inverted
   finder does not reveal it (FORMAT.md section 4.1). When everything above has failed, the clockwise
   quads, the finer scan and the three-finder path, the detector tries the last scan's candidates
   once more as anticlockwise quads, the corners named as the code's, confirmed as above: header,
   anchors and every finder within the tolerance. The header, the mesh and the sampling then read
   through the reflected geometry unchanged. On a grid that is not square the finder rectangle's
   sides (126 and 231 structure units, against the factor 1/0.65 above) tell the two orders apart; on
   a square grid both orders pass and the header decides. The mirrored quads take only what the
   clockwise ones left of the six confirmations on that scan, so the work per scan is bounded as
   before (`TestDetectMirroredHostile4K`: a mirrored code at 4K whose copies claim a grid at the
   gate, a median of 4.18 times the reference's Detect, against the bound of 6; the four hostile-cost
   ratios of section 17 measured 0.42, 3.48, 8.41 and 3.19 times before and 0.38, 3.70, 8.23 and
   3.12 after, pinned to 4 CPUs, allocation unchanged); and when none confirms, the
   refusal reported is the one the search before it found. A capture that is not mirrored, located
   or not, therefore gets the quad, header and refusal it got before. `TestDetectMirrorIdentity`
   checks that against a detector without the attempt, on poses where many fail, moustache-lens
   poses with a decoy finder and finder lattices whose quads of both orientations exceed the six,
   and checks on every one that the last scan confirms clockwise quads, then three-finder
   candidates, then mirrored quads, six four-finder quads at most; `TestDetectMirroredBudget`,
   `TestDetectMirroredRefusal` and `TestDetectMirroredAfterThree` pin the budget, the refusal left
   as it was and the order after the three-finder path; each rule removed or reordered makes one of
   them fail (the trace they read is recorded only when a test sets it). Measured before and after
   on `handheld`, `tripod`, `handheld-g1`, `budget-android` and `harsh`: 1,600 Detects, 1,145
   located and 455 not, and every capture of eight filmed recordings through `Scan` and
   `Decode`, results, errors and events, all identical. **Limits:** the three-finder path
   is not tried mirrored, so a mirrored capture with a finder hidden is not located; the mirrored
   attempt runs on the last scan only. Simulated only (`TestDetectMirrored`, `TestDecodeMirrored`:
   16:9 and square grids): **not verified on real footage**, since no mirrored recording exists.
2. **Read the header.** Fit a homography to the four finder centres and sample the header slots at their
   fixed fractions, using the adjacent finder's black and white as references. Soft Viterbi decoding per
   copy, then per pair, then all four.
   As built: barrel distortion bows the frame edges between the finders by more than half a slot
   (about 16 pixels against slots of 13 at 4K with k1 = 0.04), so the homography is fitted after
   radial distortion about the capture's centre, k1 r^2 + k2 r^4 (step 3). The lens is searched
   outwards from no distortion, in steps of 0.02 over [-0.1, 0.1]: k1 with k2 = 0, then k2 with the
   k1 of the highest slot contrast, then k1 again at a quarter and half a step either side; the
   first lens through which the header decodes is taken, and when none does, the one of the
   highest contrast. Preferring the smallest distortion that reads the header matters on damaged
   headers: with two copies blank, a strong k2 bent their slots into data cells and raised the
   contrast above the true lens's. A finder's black and white come from its centre column (ring 0
   and 1 dark, ring 2 light; inverted for the fourth finder), where a module is 1/126 of the finder
   rectangle whatever the grid, measured through the model without a lens (at the finders the
   homography alone is exact, and a lens candidate must not move its own references). The
   three-finder search uses the k1 stage only. Each lens candidate, up to 25, is decoded, which
   widens the exposure to a false header; it is bounded by the header's CRC-16, its validation
   and the eight-anchor confirmation, and the hostile and decoy studies saw no wrong header. Pairs are tried among the copies that did not decode
   alone, and all four only when nothing decoded.
3. **Fit the mesh.** Locate every anchor's checker corner to sub-pixel accuracy, reject outliers, and
   interpolate. This absorbs lens distortion, rolling-shutter shear and stabilisation warping.
   As built: anchors are visited from the finders outwards (at first the finders are the only
   measured points, so prediction is best next to them). Each saddle is predicted from its located
   neighbours on the anchor lattice (2 P1 - P2 along a row or column, or the parallelogram of a
   diagonal), which does not depend on the shape of the lens distortion; with no located
   neighbours, by the model of step 2 plus the displacement of the anchors located nearby. It is
   found by the strongest saddle response within 1.5 cells and refined where the image gradient is
   perpendicular to the direction from the corner; a saddle found from its neighbours must also lie
   within 3 cells of the global model (twice the search radius), a coarser consistency check. The
   global model is refitted to the located anchors at 12 and each time their number doubles. Its
   lens is k1 r^2 + k2 r^4, each within +-0.1 (half capture widths; a statement about consumer
   lenses corrected in the camera, which leave a few per cent at the frame's edge, not a fit to a
   recording). The supported range is that box minus the region where the lens folds the image
   before the frame's corner (1 + 3 k1 r^2 + 5 k2 r^4 <= 0 there, near k1 = k2 = -0.1), which
   the simulator refuses. The S2 recordings motivated k2: on both phones the anchors fitted k1 near -0.07 and
   k2 near +0.06 ("moustache" distortion), 0.2-0.9 pixel RMS, against 0.5-2.2 with k1 alone, whose
   error at the code's left edge put the anchors there outside the search. k1, k2 and the
   homography are estimated together by iterated linear least squares (searching one term at a time
   stalls: over the points the two nearly cancel), and k2 is kept only when the Bayesian information
   criterion favours it over k1 alone (N ln(rss1 / rss2) > ln N, N coordinates); without that, k2
   follows the points' noise and extrapolates worse. The model is refitted to the corners, and a
   corner more than 0.35 cell from its neighbours' median displacement is rejected. The mesh's
   nodes, every 4 cells, are the model plus the corners' residuals interpolated over the anchor
   lattice; finders within half a module of where the anchors alone put them (step 1's rule) are
   measured points of that interpolation too, setting the unknown nodes of the lattice square that
   holds them, so the cells outside the first and last anchor column and row lie between finder and
   anchor rather than beyond the anchors (simulated moustache lens, 4K handheld: 0.0179 to 0.0161
   cell RMS in those columns, 0.0144 elsewhere); cell (x, y) covers
   [x, x+1) x [y, y+1) of the mesh's coordinates. The fit fails unless at least one anchor, and at
   least a quarter of those the model places inside the capture, are located. Once eight anchors are
   located, a finder stays in the global model's fit only while it lies within a quarter cell of
   where the anchors alone put it: a finder half a module to a cell off had pulled the mesh corner
   by up to 0.5 cell with the weight of an anchor, now 0.00 (sampled every third cell, 240 x 135 and
   212 x 120 grids), while accurate finders keep steadying the corners (dropping them all raised
   the cell-centre error at 4.0 pixels per cell by about 7%).
4. **Sample.** Take the mean of the central 60% of each cell's footprint directly from the camera planes.
   The image is never warped whole. As built: a cell is saturated when any of its brightness samples is
   at the bottom or top of the code range; a cell outside the capture is saturated with zero values.
   **Glare.** In limited-range video a sensor-clipped highlight lands near the nominal white (235 at
   8 bits), not the top of the code range, so a cell is also saturated when it is under glare. A
   cell is clipped when at least half of its samples are at or above 231 (the nominal white less 4
   codes; a clipped sample falls below 231 about one time in twenty under the handheld noise, while
   display white exposed at 0.9 of the range, about 225, rarely reaches it). A clipped cell is
   flagged when 90% of the samples over its 3 x 3-cell neighbourhood are clipped too (inside a
   patch), or when at least two of its eight neighbours are such cells (a patch's rim). The decision
   is local: a white data cell at the clip stands among scrambled cells, so it is spared whether the
   display's white reaches the clip over the whole code or over a part of it (an earlier rule
   decided that for the whole capture, and flagged up to 4.8% of cells when the clip covered only
   part of the code). Measured on the simulator's 5% patch (handheld, 4K): 2.4% of the cells it
   turns near-white unflagged, no untouched cell flagged; on the ideal preset 0.00% (four greys) and
   0.3% (black and white) of cells flagged; with white at the clip over part of a rendered code, at
   most 1.7% (black and white) and 0.04% (four greys). **Accepted cost:** on a perfect digital
   frame, whose white is exactly the limited-range white, the rule discards 1.46-2.80% of
   black-and-white cells, mean about 2.1% (white cells among mostly white neighbours; measured over
   seeds 30 to 39 on 212 x 120, 240 x 135 and 480 x 270 grids), at most 0.04% with four greys and none
   with eight colours or levels. The tests allow 3.5% and 0.1% (designer ruling, 2026-11-15: the
   earlier 2% ceiling came from one seed); M3 checks that the digital
   loopback still passes with margin under that loss (section 18). Cells on a patch's soft edge,
   brightened but under the clip, are not flagged here; the equaliser compares them with the
   learned white and the neighbouring tiles (steps 5 and 6). Anchors' Black and White are not
   flagged by this rule.
5. **Calibrate levels.** Per tile of about 32 x 30 cells, keep a centre and variance for each level.
   Start from the palette and the anchors' black and white, refine with two or three rounds of
   expectation-maximisation on the data cells (scrambling makes levels equally likely, and their order
   resolves the labels), and interpolate between tiles. Only cells that the anchors' phase field counts
   are fitted: in M2 the blends of two frames widened the variances, the dark level's most (a blend
   adds far more to a dark cell's code value than it takes from a light one's), and soft bits of clean
   cells came out up to 18 times less confident than they were.
   The equaliser then makes unknown (zero soft bits) the cells that need the learned levels to judge:
   a cell brighter than its tile's lightest level by 5 standard deviations of that level (at least 3
   code values), or one among the 5 x 5 cells around which so many read as the lightest level that
   chance would allow it less than once in a million, as a glare patch makes them; the flagged region
   grows by two rings for a patch's soft edge. Chance is one cell in L, or the median over the tiles
   of their share of cells that read as the lightest level when that is at least 1.5 in L: an
   overexposed capture that clips more than the lightest level makes those levels read lightest
   everywhere, and the rule then erased cells that did not clip (Gray4: 3.9% of them with two levels
   clipped, 93% with three, on a bench where the palette did not clip; under the simulator's own
   overexposure, which clips the palette too, the rule before and after this gives identical
   results); a patch moves few tiles' shares. A known limit: with three of four levels clipped,
   chance is 0.75 and a patch is no longer found. What its cells then carry is little: through the
   geometry pipeline 2 of 2,329 cells under the patch kept soft bits and none of their bits was
   wrong; on the bench every soft bit came out at the lowest confidence (|s| at most 11). Such a
   frame is lost, cleanly. Cells the phase field does not credit never trip the
   brightness margin: they had no stripes removed, and a residual fringe lifted them above white (the M2
   review found 0.1% to 0.2% of credited cells lost that way at fringe amplitude 24). Measured in M2
   with a patch over 5% of the code, counting credited cells only: of those it lifts by more than half a
   level spacing, 0% to 4.6% still give soft bits; of those more than four cells from it, at most 0.007%
   are lost; fringes of amplitude 24 without a patch lose 0.02% of credited cells. With glare and fringes
   of amplitude 24 together, 2.75% (`tripod`) and 0.05% (`handheld`) of the lifted cells keep soft bits,
   bounded at 5% (they were 6% and 26% before the sampler and the rule counted clipped cells, PRs #38
   and #31), and 0.1% to 0.5% of the distant cells are lost, a residual: stripe cancellation answers
   the patch's broad bump with waves across the capture. Through the geometry pipeline the sampler and the equaliser together
   miss 0.037 to 0.038 of the cells under the patch on `tripod` and 0.012 to 0.013 on `handheld`,
   bounded at 0.06 on both (designer's decision of 2026-11-16). That needs the rule to count the cells
   the sampler marks unknown because they clipped (PR #38) among the neighbours that read white: the
   sampler's flag had hidden the patch's core from the rule, and the `tripod` miss rate rose to 0.138
   until it did. Before PR #38 the pipeline missed 0.073 to 0.076 on `tripod`. A missed glare cell is wrong data stated with confidence. The share of a
   cell's footprint near the top of the code range belongs to the sampler.
6. **Cancel stripes.** Subtract each cell's decided level, take a 2-D Fourier transform of what remains,
   remove peaks standing above the noise, and re-estimate. Moire and backlight flicker are a few plane
   waves and show up as such peaks. As built (M2): the cell grid is padded to the next sizes with no prime
   factor above 5, so gaps stay near a tenth of it; a peak is a bin above 20 times the median power, its
   neighbours going with it above 4 times; the estimate is repeated on what is left up to six times with
   the levels decided afresh, and the whole step twice with the levels refitted between. The step
   also measures what it removed (`Field.Stripe`, M5): the RMS of the change to the brightness of
   the cells it fitted, over the tiles' mean span from the darkest level to the lightest. `calibrate
   read` averages it over the located captures and warns of moire above 0.04 (section 13). On the
   simulator (212 x 120 grid, four greys `normal`, 1600 x 900 camera, 3 recordings of 2 captures,
   M5), with cancellation every one of 87 codewords decodes on `handheld` at fringe amplitudes 16,
   24 and 32, where without it 62, 0 and 0 do, and on `handheld-g1` at 32, where without it 5 do
   (at 24 both decode all 87 there); on `tripod` it gains at 32 (84 against 28) and is not needed
   below. At 40 and above at most 20 of the 87 decode either way. The measure is 0.003 to 0.013
   with each preset's own fringes (0 to 2), 0.024 to 0.033 at 8, 0.048 to 0.067 at 16 and 0.073
   to 0.104 at 24. Stripe cancellation, and moire with it, is accepted on the simulator only: G1
   filmed no footage for it, so it is not verified on real footage (section 19).
7. **Soft bits.** For each bit, the difference between the best matching level with that bit 0 and with
   that bit 1, scaled by the variance, as a clipped 8-bit value in units of a quarter nat
   (`modem.LLRScale`). Saturated cells give zero. A cell with phase weight *w* has its variances widened
   by *u*^2 times the variance of the level centres, per plane used and averaged over those planes (Y
   alone for grey modulations), where *u* = 1 - *w* is the share of another frame the cell may hold.
   Measured in M2 on the credited cells that hold some of another frame, pooled over the variants: with
   this size `handheld` is honest (Gray4 bucket 1: 0.0079 observed where 0.0116 is stated); a third of
   it, as first built, left `tripod`'s partly mixed cells up to 9 times overconfident. Three residuals
   remain, accepted by the designer on 2026-11-15 and revisited with the S2 recordings:
   - **`tripod` partly mixed cells are overconfident** in buckets 0 to 2, because the phase field
     overestimates the weight of cells beside narrow blends. At true cell positions (Gray4): 1.7, 4.3
     and 2.7 times the stated rate, about 1% of credited bits. Through the geometry pipeline (detector,
     mesh and sampler), on captures with more mixing, pooled bucket 1 is 9.76 times for the partly
     mixed cells and 8.69 times for the whole bucket at CI size (4.6 times in partly mixed bucket 2),
     and 11.08 and 10.25 times in the long version: a margin of only 1.08 under the bound of 12, to be
     revisited first with S2. One bounded attempt to cap such a cell's soft bits at
     ln(*w* / (1 - *w*)) + 1 nat made them underconfident instead (0.43 and 0.005 times in bucket 1)
     and was reverted. The honesty tests bound the overconfidence at 12 times on `tripod`.
   - **The partly mixed cells cost the decoder** near its margin: through the pipeline, on `tripod`
     at sensor noise 16, scaling their soft bits by 0.6 decodes 1,490 of 1,506 codewords against 1,480
     as produced, about 0.7% of codewords (none at noise 14 and 15). An earlier check at true
     positions and easier settings found no cost; it no longer stands. `TestPipelineMixedCost` bounds
     the cost at 15 codewords.
   - **Clean cells are underconfident**: on `tripod` at true positions (Gray4 bucket 1: 24 errors
     where 167 are expected, 0.14 times; bucket 2: none where 23 are expected), probably because the
     credited but partly mixed cells widen the fitted variances, and down to 0.035 times in the long
     version; on `handheld` down to 0.13 times at true positions and 0.02 times through the pipeline
     (long versions). Underconfidence is the safe direction for the LDPC decoder, but it is lost
     capacity; no lower edge is asserted (designer's ruling of 2026-11-15), and calibrating it is a
     likely gain to look for in the S2 analysis.
   - **Open (S2 interim, 2026-11-17).** In the simulator at 1080p30 on `tripod` (Gray4, 4-pixel cells,
     12 fps display; spikes/pattern `TestAnalyseSimulated`), partly mixed cells are 26 and 74 times
     overconfident, in buckets of 2,850 and 8,871 bits. Those buckets are too small to be judged at
     10,000 bits, so CI does not catch it. The task is radiometry on real data, after the S2 re-run
     (docs/spikes/S2.md); no work on it before then.
   M2 settled the two points the M1 review left open. The omitted log-variance term, (planes / 2) times
   the log of the ratio of two levels' variances, measured under `handheld` up to 1.43 nats for Gray4
   (per-tile variance ratio 17.4, the dark level widest) and 3.41 nats for RGB8 (ratio 9.7, three planes),
   yet confidence measured honest without it (section 15), and `modem.LLR` is unchanged. The 1/12 minimum variance never binds: a
   soft bit is clipped once half the level spacing exceeds 8 times the standard deviation, 2.3 code
   values at that floor, and the narrowest half-spacing of any modulation is 15.6 (Gray8, on the 8-bit
   scale), so the floor costs nothing at 10 bits either.
8. **Assign and sum.** Apply the phase rules of section 7 and add into the code frame's accumulator. The
   phase field is estimated from the anchors alone; estimating per-cell weights from the cells' own
   observations near a boundary is not built (owner's decision of 2026-11-15, section 15).

| Distortion | Handled by |
| --- | --- |
| Perspective, rotation, mirroring | Finders and homography; a mirror image is tried last (step 1; simulated only, not verified on real footage) |
| Lens distortion, shake, stabilisation warping | Anchor mesh, refitted for every capture |
| Moire, backlight flicker | Footprint averaging, scrambling, stripe cancellation |
| Exposure, white balance, tone mapping, vignetting | Per-tile level calibration |
| Glare, reflections, on-screen overlays | Saturated cells become unknown |
| Blur, focus hunting | Variance-weighted summing |
| Mixed frames | Phase field |
| Compression artefacts | Soft-decision LDPC |

**Merging and resuming.** Accumulators and recovered shards are keyed by session and frame index, so
several recordings passed to one `decode` simply add up. With `--state-dir`, recovered shards and
unresolved soft bits persist, and a later run reads only the new recording. Resuming with
`--state-dir` is outside version 1 and not built (owner's decision, 2026-11-30). Merging is
**accepted on the simulator only; not verified on real footage**: G1 filmed no stopped and
restarted pair (section 15, "Two partial recordings", and section 19). On the simulator, a stopped
and restarted pair, three recordings and either order decode where each recording alone falls
short, and a recording of another transfer passed among them is ignored.

**As built (M3, `internal/pipeline`).** Recordings are read one after another, each by one video
decoder whose captures go to a pool of vision workers (one per core, as many as half the decode's
memory budget holds for the probed capture size, each with its own detector and buffers; the grid
stage, from sampling to soft bits, is admitted by a gate sized from the grid, section 19); the workers return each capture's soft bits, descrambled and in codeword order, through a
channel to the one goroutine that owns the accumulators, the shard store and the events, which
applies them in capture order. A phase of the capture is credited to the header's frame with that
phase, else to the frame one step after or before the first header's (wrapping at the seam); two
steps away is skipped (section 7, rule 1 as the S2 analysis did it). The decode locks onto the
first located capture's session, grid, modulation, inner code and frame count; other captures are
counted and ignored (SECURITY.md T2). Soft bits are summed in 8 bits, saturating; a capture of
the frame the previous capture of the same recording also credited adds half (rule 7). Codeword
0 of every frame is summed into one descriptor accumulator, tried after each capture until it
decodes and validates; then the plan and the shard store are made. A frame is attempted once two
captures have passed without it, located or not, and at each recording's end (rule 11). A capture
is read only while fewer than workers + 2 results wait to be applied, so a stalled worker holds
back the reading. Before the shard store is made, the temporary folder's free space less 1 GiB
must hold the store and the stream, and the stream again before it is written (SECURITY.md
section 5 and T3; otherwise a `LimitError`). Reading stops as soon as
every block holds K shards. Beyond `MaxSoftBytes` (256 MB) the frame with the least mean confidence
loses its soft bits first. The stream is then reconstructed block by block, its hash checked, and
`internal/payload` verifies and unpacks it. A state folder is not in version 1: since M8 the
`--state-dir` flag is removed (an unknown flag, exit 2; section 13), and the API refuses
`DecodeOptions.StateDir` with `ErrNotImplemented`. The encoder renders
runs of an even number of frames on one worker each, every run to its own H.264 elementary stream,
joined by `Concat`; parity shards are kept in a file of their own beside the spooled stream.

**Scan and inspect (M4's fourth pull request).** The reading of a recording, the probe, the
workers fitted to the memory budget, the grid-stage gate and the in-order application under
workers + 2 tokens, is one loop that `Decode` and two other callers share. `pipeline.Scan` hands
each capture to a sink in order, recording after recording, summing nothing: whether the finders
were found, the headers read or the strongest refusal, whether it was located, each code frame's
soft bits by bit position (descrambled), the data and clean cells, the camera pixels per cell side
from the fitted mesh (the square root of the image area of the grid's corners over its cells), the
share of the 32 palette patches that clipped, and the presentation time; a sink that stops ends
the reading. It is the calibration's input (M4's fifth and sixth). `pipeline.Inspect` reads one
recording through the same loop and sums codeword 0 only, with `Decode`'s lock onto the first
located transfer, its weights (rule 7) and its descriptor checks; it stops once the descriptor
decodes, never makes the shard store and never checks disk space. Without the descriptor it ends
in the same `ShortError` as `Decode` would, its diagnostics and agreed refusal included. `Decode`'s
behaviour is unchanged: its errors, results, events and memory are those of before, and its tests
pass unchanged.

## 11. Expected performance

Net bytes per frame are fixed by the format: `(C - 1) x shard size x K / (K + M)`, where C is codewords
per frame. At 20% parity:

| Preset | Data cells | `fast` | `normal` | `robust` |
| --- | --- | --- | --- | --- |
| 480p | 22,848 | 3.6 KB | 2.9 KB | 1.5 KB |
| 720p | 51,540 | 8.3 KB | 6.8 KB | 3.4 KB |
| 1080p | 117,112 | 19.1 KB | 15.6 KB | 8.0 KB |
| 1440p | 207,948 | 34.1 KB | 27.9 KB | 14.2 KB |
| 4K | 469,088 | 77.2 KB | 63.2 KB | 32.1 KB |

(Four greys. Black-and-white carries half, colour one and a half times.)

Whether a setting works depends on the camera. All of these must hold (simulated thresholds):

1. Camera frame rate at least twice the display rate, within 1% (`calib.FastEnough`: at least
   0.99 x 2 x the display rate). A phone's "60 fps" records at 59.94 or 59.96 fps, and its "30
   fps" at 29.97, about 0.1% short of twice 30 and 15; without the allowance every 30 fps setting
   was refused for a real phone's 59.96 fps recording (G1). A real shortfall, such as 50 fps
   against 30, is far larger than 1%.
2. Camera pixels per cell `s = fill x camera width / GridX` at least the mode's minimum, with fill 0.80
   handheld and 0.90 on a tripod. For four greys under the handheld blur (Gaussian sigma 1.5 camera
   pixels, applied in linear light before the camera's tone curve), the minimum is 4.8 for `robust`
   and 6 for `normal` (re-derived on 2026-11-18, simulated). For `fast` it is **not established**:
   - The simulator decodes 99.6% of `fast` codewords at 7.25.
   - S2's real four-grey segments give 0.815 and 0.837 bits per sent bit at 7.2-7.8 camera pixels
     per cell, below the about 0.89 `fast` needs, then 0.879 at 6.4 and 0.949 at 10.1. A segment at
     0.937 had only 27 of its 239 captures located, so it is selection-biased.
   - Planning uses 10 provisionally. G1's one phone passed and decoded `fast` at 6.8 (below,
     "Measured on real footage (G1)"), which does not establish it. The simulator's
   `budget-android` at 1080p decodes, per capture through the vision pipeline, every `robust`
   codeword at 4.8, and 9.5% of `normal` codewords at 4.8 against 99% at 5.4. It decodes 11% of
   `fast` codewords at 6.4 against 99.6% at 7.25. S2's real recordings decode `normal` from 6.4
   (docs/spikes/S2.md, section 1.4; its conservative setting is 6 or more). The more conservative
   figure is taken. On a tripod (sigma 1.0) the steady figure stays at 3.5 (section 4): `normal` was
   re-checked at 3.6, with 99.7% of codewords decoding, and `fast` and `robust` were not
   re-derived. Earlier this condition said 4.5 for
   four greys handheld, from section 4's simulation, which blurred code values and modelled neither
   gamma nor sharpening; with blur in linear light the same model's symbol error rate at 4.8 pixels
   per cell is 0.21 instead of 0.10. Geometry alone (finders, header, mesh; section 10 step 1, measured
   on the simulator with a finder module of one cell) is reliable from 4.0 camera pixels per cell
   under the handheld blur (3.6 for budget-android) and 4.4 under the 10-bit HLG preset, so the
   planning point of 5 leaves a margin of about 1.25 and 1.1 times; at 5 the cell-centre error is
   about 0.05 cell RMS.
   **The geometry floor is part of the condition.** For every mode the minimum is the larger of
   the mode-and-code minimum and the camera's geometry floor: 4.0 handheld, 3.6 on
   `budget-android`, 4.4 under 10-bit HLG.
   **Black and white** (re-derived 2026-11-28, replacing section 4's 3.4 from code-value blur):
   `normal` 4.8 and `robust` at the floor (4.0 handheld, 3.6 on `budget-android`), not settled by
   G1's one phone; `fast` is not established. The simulator's `budget-android` at 1080p decodes, per
   capture through the vision pipeline (the method of the four-grey figures, 24 captures at
   12 fps, every capture located), every `robust` codeword from 3.0, `normal` 97.2% at 3.0 and
   every one from 3.2, and `fast` 17.3% at 3.2, 94.8% at 3.4 and every one from 3.6: simulator
   minima of `robust` at most 3.0, `normal` 3.2 and `fast` 3.6. S2's real Gray2 passes `normal`'s
   0.78 bits per sent bit at 3.0, 3.6 and 6.4 and is inconclusive at 4.0, where most captures
   failed to locate (below). G1's one phone did not settle the values: black and white decoded
   100% there at 3.4 on 4-pixel cells at 30 fps, below the floor, which stays 4.0 ("Measured on
   real footage (G1)", below).
   **Condition 2's `normal` minimum leaves no glare margin.** At 6.0 camera pixels per cell on
   `handheld`, four greys `normal` decodes without glare but with a specular patch over 5% of the
   code at 0 or 1 of 4 patch positions (short, where it fails, by 4 to 54 of the 259 shards
   needed, 0.79 to 0.98 of them); at 6.4 it decodes at all four (simulated, 2026-11-19; section 15, glare row). A setting that must tolerate glare
   needs that margin, or `robust`. Both margins were measured on a 212 x 120 grid and do not carry
   over to the smallest grids: on a 120 x 120 grid `normal` with a 5% patch at 6.4 and `robust`
   with 20% each decoded at 3 of 4 patch positions (section 19).
3. Recorder bits per cell per code frame `q = 0.9 x bitrate / (rate x cells)` at least 9 for `fast`,
   5.5 for `normal`, 2.5 for `robust` with HEVC; 1.4 times those with H.264.
4. The display video's bitrate, `bits x cells x rate` with the mode's display bits per cell of
   section 5 (black and white 7.3, four greys 8.4, colour 28), stays within 131 Mbit/s, four
   greys at 4K30: four greys gives 33 Mbit/s for 1080p30 and 58 for 1440p30. A mode without a
   section 5 figure is not planned.

Planning figures are the simulated single-pass rate derated by 40% for everything not simulated. All
of them are simulated. The main figures are **handheld** (fill 0.80, the four-grey condition of
condition 2: `robust` 4.8, `normal` 6, `fast` 10 provisionally). **The planning rule:** each row
takes the setting of highest planning rate that conditions 1 to 4 allow (`internal/calib`,
`Best`); only an exact tie goes to the larger condition-2 margin, then to the simpler mode (black
and white, then four greys, then colour). The 1080p30 row is the one exception, held unchanged
pending G1 (note a). A planning row may use a setting only if the simulator and real recordings
both support it, wherever real recordings exist for that modulation; otherwise the setting is
labelled not established and is not used for planning. The settings established handheld are
black and white and four greys, each `robust` and `normal`; every `fast` and every colour
setting is not established.

**Black and white at 4.8 camera pixels per cell.** `normal` is established: real recordings reach the
0.78 bits per sent bit it needs from 3.0. `fast` is not established, and was not settled by
G1's one phone:
- The simulator decoded 513 of 513 `fast` codewords at 4.8.
- S2's real black-and-white segments with the camera at least twice the display rate give, in bits per
  sent bit against the about 0.89 `fast` needs: 0.858 at 3.0 camera pixels per cell; 0.862 at 3.6
  (92 of 324 captures located); 0.562 at 4.0 (5 of 178 located); 0.705 at 4.0 (48 of 348
  located); and 0.975 at 6.4.
- There are none at 4.8.

So the 1080p30 row uses black and white `normal`, which is also the always-on CI row for this camera
class.

| Camera (handheld) | Recommended | s | Planning rate | 10 MB | 1 GB (not verified, outside v1) |
| --- | --- | --- | --- | --- | --- |
| 1080p30 (older Android, webcam) | 720p at 12 fps, black and white, `normal` (provisional, pending G1; notes a and b) | 4.8 | about 25 KB/s | about 7 min | about 11 h, impractical |
| 4K30 | 1080p at 12 fps, four greys, `normal` | 6.4 | about 112 KB/s | about 1.5 min | about 2.5 h |
| 4K60 (with a 1080p or larger monitor) | 1080p at 30 fps, four greys, `normal` | 6.4 | about 280 KB/s | about 36 s | about 1 h |
| 4K120 | 1080p at 60 fps, four greys, `normal` | 6.4 | about 560 KB/s | about 18 s | about 30 min |

Notes on the 1080p30 row:
- (a) Four greys `robust` at the same density (720p at 12 fps, s 4.8, exactly its minimum) is
  about 3% faster: about 24.75 against 24.0 KiB/s. The planning rule picks it; the row keeps
  black and white `normal` until G1, and `calibrate` may recommend either.
- (b) The row assumes a 720p video scaled to the screen. The calibration ladder at a native
  1920 x 1080 monitor cannot produce that grid (320 x 180 needs 6-pixel cells there); on that
  ladder the rule gives 12 fps, 8-pixel cells, four greys `normal` (240 x 135 grid, s 6.4, about
  27.8 KiB/s), which is the expectation of M4's exit test for `budget-android`.

At a 4K camera, 1440p gives 4.8 camera pixels per cell handheld. That allows four greys `robust`, at
about 255 KB/s at 30 fps, or black and white `normal`, at about 251 KB/s; both are below 1080p
`normal`. Four greys `fast` is not used in any handheld row, since it needs 10 provisionally. Colour
`normal` is not chosen on the 4K rows, for two reasons: their q of 12-13 is below the about 15 above
which section 5 favours colour, and colour's camera-pixels-per-cell figure was never re-derived under
linear-light blur.

**On a tripod** (fill 0.90; the steady four-grey figure of 3.5 from section 4, with `normal`
re-checked at 3.6 and `fast` and `robust` not re-derived). This table is **simulated only and
indicative**:
- S2 has no tripod take.
- The handheld real recordings are a lower bound for tripod use and do not establish any tripod-only
  setting.
- It is not used for recommendations. G1 filmed no tripod take, so the table stays simulated,
  indicative and not measured (section 19, after v1).
- Four greys `fast` is not established on a tripod either, so no row uses it.

| Camera (tripod) | Recommended | s | Planning rate | 10 MB | 1 GB (not verified, outside v1) |
| --- | --- | --- | --- | --- | --- |
| 1080p30 | 720p at 12 fps, four greys, `normal` | 5.4 | about 50 KB/s | about 3.5 min | about 5.5 h, impractical |
| 4K30 | 1440p at 12 fps, four greys, `normal` | 5.4 | about 200 KB/s | about 50 s | about 80 min |
| 4K60 with a 1080p monitor | 1080p at 30 fps, four greys, `normal` | 7.2 | about 280 KB/s | about 37 s | about 1 h |
| 4K60 | 1440p at 30 fps, four greys, `normal` | 5.4 | about 500 KB/s | about 20 s | about 32 min |
| 4K120 | 1440p at 30-60 fps, four greys, `normal` | 5.4 | 0.6-1.0 MB/s | 10-16 s | 16-26 min |

**As built (M4).** `calibrate read` applies these conditions and this rule to what a recording
measures (section 13): the rows above are what the rule gives from the camera's figures, and a
user's own recording replaces them for that user, a setting not established being recommended only
when its step passed with margin ("measured on your device"), never below the camera's geometry
floor, and shown beside the fastest setting established in general.

Assumed recording bitrates: 1080p30 at 8 Mbit/s HEVC or 17 H.264; 4K30 at 23; 4K60 at 53; 4K120 at about
110. For comparison, libcimbar reports about 106 KB/s.

Costs a user should expect:

- The video is about 8 times the size of the compressed payload at `normal`: 10 MB becomes about 85 MB,
  1 GB about 8.5 GB. The phone's recording of a 1 GB transfer is about 13 GB. The 1 GB figures
  are not verified, outside v1.
- A full 4K grid at 60 fps is impractical: its video would need about 260 Mbit/s, beyond what stock
  players sustain, and no phone records enough bits to resolve it. 4K output remains available with
  larger cells, where it carries what 1080p does.
- Decoding with the embedded engine, the default for every codec, is expected to take about 2.8 to 3.6
  times the recording's duration for 4K60 HEVC on 8 cores (spike S1: 21.8 fps for 8-bit and 16.8 fps
  for 10-bit with 8 instances on a 16-thread laptop), and about half that for 4K30. That is roughly 25
  to 40% slower per core than the opt-in HEVC fast path (spike S1, same session: 26% slower for 8-bit,
  37% for 10-bit). The two speed-ups, both outside the sandbox and both for recordings the user made
  themselves, are `--ffmpeg system`, which should bring decoding near real time, and the HEVC
  fast-path flag `--unsandboxed-hevc` of section 12.

### Measured on real footage (G1)

These are measurements, kept apart from the planning rows above, which stay simulated. They come
from one phone, handheld (Phone A): a 4K60 camera (3840 x 2160 HEVC at 59.96 fps) filming a
3200 x 2000 display. G1 filmed nothing else (section 19); a second phone, a tripod take and a
budget-class camera were not filmed and are not verified on real footage.

| Setting (handheld, one phone) | s | Calibration | Real transfer of 18.7 MiB (11.7 MiB stream) | Decode time, embedded engine |
| --- | --- | --- | --- | --- |
| 30 fps, cell 8, four greys `normal` | 6.8 | passed; the fastest established step, 215.6 KiB/s | decoded: enough after 1,859 of 2,131 captures; 895 of 1,000 frames seen | about 10 min 41 s under the real-device harness (11 min 22 s as first measured) |
| 30 fps, cell 8, four greys `fast` | 6.8 | passed with margin; recommended as measured on the device, 262.4 KiB/s | decoded: enough after 1,503 of 1,798 captures; 703 of 816 frames seen | about 8 min 3 s under the real-device harness (9 min 42 s as first measured) |

- **Four greys `fast` at 6.8 is measured on one phone and is not established.** Condition 2
  keeps `fast` at 10 provisionally, and no planning row uses it. Promoting it needs more devices,
  which is after v1 (section 19).
- **60 fps display on a 60 fps camera is not recommended**: condition 1 needs the camera at
  twice the display rate. On this phone, at 8-pixel cells (6.7 camera pixels per cell) black and
  white and four greys failed: four greys saw 166 of 240 frames and decoded 0% at every
  protection, and black and white decoded `fast` 0%, `normal` 15% and `robust` 56%. At 16-pixel
  cells black and white mostly failed (`fast` 24%, `normal` 32%, `robust` 90%), while four greys
  and colour passed with all 240 frames seen (about 13.4). This is evidence of an unreliable
  regime, not a usable setting.
- **Colour** `fast` and `normal` failed at 6.8 (`fast` 0%; `normal` 61% at 12 fps and 17% at
  30 fps), while `robust` passed with margin. All three passed with margin at about 13.5
  (13.3-13.7). The thresholds for `fast` and `normal` lie between those two figures and are not
  known. Colour is not planned below about 13.5, `robust` included: one phone's pass establishes
  nothing (section 5, "Colour on a real phone (G1)").
- **Black and white** on 4-pixel cells, at 3.4 camera pixels per cell, decoded 100% at 30 fps.
  This is evidence only: the handheld geometry floor stays 4.0.

## 12. Video engine

`codeberg.org/gruf/go-ffmpreg` packages ffmpeg 5.1 with x264 as a WebAssembly module, run by `wazero`.

- **Writing.** x264, intra-only, CABAC, quantiser about 32, BT.709 limited range, with `-preset
  veryfast` and `no-deblock=1:aq-mode=0:psy=0:trellis=0:partitions=i4x4:no-8x8dct=1` (spike S1: 8.7 fps
  at 1080p and 1.7 fps at 4K per instance, 6.1 bits per cell, no cell errors; `medium` gives 2.4-3.0
  and 0.63 fps). Without the 8x8 transform the stream is Main profile. Workers each encode a run of
  frames to an elementary stream; all-intra streams with identical parameter sets concatenate validly,
  and one final copy pass wraps them in MP4. Each run has an even number of frames, because x264
  alternates `idr_pic_id` between 0 and 1 and consecutive IDR pictures must differ in it. In
  `internal/video` an encoder writes an MP4 (`-use_editlist 0`) or, for a run, an H.264 elementary
  stream (`.h264`) whose `Close` refuses an odd frame count (`ErrOddRun`); `Concat` wraps the runs
  into the MP4 with `-c copy`. The caller builds the `yuv420p` planes; input and output are tagged
  BT.709 limited range, so ffmpeg converts nothing.
- **Reading.** Each worker decodes its own time slice to raw frames, without auto-rotation, brightness
  only for grey modes. Captures identify themselves, so slices overlap freely and order does not matter.
  Every codec, HEVC included, is decoded by the embedded engine inside the sandbox. That is the
  owner's decision for version 1.
  - *How a slice is read* (M1). Decoding starts 1 s before the slice (`-noaccurate_seek -ss`, with
    `-copyts`) and frames before it are dropped by qrvt: ffmpeg seeks to the random access point whose
    decode time precedes the target, and at an open-GOP point (an HEVC CRA picture) the leading
    pictures before it in display order cannot be decoded, which in the HEVC test clip lost frames
    after the target. Each frame's timestamp is read from the `showinfo` filter's log line
    (`checksum=0`) in the stream's time base, so slices that partition the duration decode every frame
    exactly once, and decoding stops at the slice's end. `-fps_mode passthrough`: ffmpeg's default
    for raw output would duplicate frames to fill gaps in the timestamps. Output is in the source's
    own pixel format (`yuv420p`, `yuvj420p`, `yuv420p10le`) or its Y plane alone (`gray`,
    `gray10le`, through `extractplanes=y`), so ffmpeg converts neither range nor depth; other formats
    are read as brightness only, 10-bit output needs a 10-bit source, and more than 10 bits is
    refused. The picture may be at most 8K UHD in either orientation (longer side 7,680, shorter
    side 4,320). Every frame must keep the probed size; a change mid-stream stops the decode. A
    `showinfo` line is recognised only at the start of a line (`[Parsed_showinfo_N @ address] n:`),
    which keeps out container metadata (printed indented) but not every text from the file: an
    unknown Matroska CodecID is logged from the start of a line and may hold a newline. So frame
    lines must also number 0, 1, 2 ... after each configuration line, and one out of sequence fails
    the decode; more timestamp lines than frames, at the end of the file or of a slice, is refused. Frames are read straight into the caller's planes through a 256 KiB buffer,
    with no frame-sized buffer of the decoder's own. An odd width or height is refused from the
    probe, since 4:2:0 chroma would be mis-framed.
  - *Engine speed at 4K HEVC* (spike S1, one instance, luma only, medians of five runs): 8-bit 3.9 fps,
    or 4.5 with `-skip_loop_filter all`; 10-bit 3.6 fps, or 3.35 with it. The 4 fps target is not met
    without skipping the loop filter; with it, it is met for 8-bit only, narrowly (3.8-4.7). Skipping
    the loop filter stays off by default until the S2 or G1 recordings show it costs no cells.
  - *HEVC fast path, opt-in.* With the HEVC fast-path flag `--unsandboxed-hevc`, HEVC is decoded instead by
    `github.com/gen2brain/h265` (v0.2.5) in the qrvt process, outside the sandbox: 4.7 fps (8-bit) and
    5.0 fps (10-bit) per core at 4K without its assembly, with luma byte-identical to the engine's. It
    is in the same trust class as `--ffmpeg system`; the help text, section 13 and SECURITY.md say that
    it is for recordings the user made themselves, that it runs outside the sandbox, and that its
    memory is not bounded against a crafted stream: the decoder never checks a slice's reference
    picture set against `sps_max_dec_pic_buffering_minus1`, and for every reference the set names that
    is missing, `generateUnavailable` (`hevc/dpb.go`) allocates a full-size picture, up to 16 + 16
    short-term and 32 long-term, about 6.5 GB at 7680 x 4320 or 1.6 GB at 3840 x 2160 (10 bits).
  - *Protections of the fast path.* They reduce risk; they do not establish a bound. For version 1
    there is no patch, no vendored copy and no slice-header parser.
    - Exactly `Threads(1)`. With any other value, including 0, which means GOMAXPROCS, the decoder runs
      wavefront rows and loop-filter bands on goroutines it starts itself, whose panics no caller can
      recover. Parallelism comes only from qrvt's own time slices, each inside its own `recover`
      boundary.
    - Before decoding, every sequence parameter set is checked, and the slice goes to the engine unless
      the stream is 4:2:0 (`hevc.SPSFormat`) at 8 or 10 bits, at most 7680 x 4320 luma samples (also
      set as `FrameSizeLimit`), and `sps_max_dec_pic_buffering_minus1[i] + 1 <= 6` for every sub-layer
      i, parsed by qrvt (the decoder keeps only the last sub-layer's value). Six is the HEVC maximum
      (Annex A.4.2, `maxDpbPicBuf`) for any picture larger than three quarters of its level's
      `MaxLumaPs`, which covers phone recordings: 3840 x 2160 at level 5.1 (8,294,400 > 6,684,672
      samples), 7680 x 4320 at level 6.2 (33,177,600 > 26,738,688) and 1920 x 1080 at level 4.1
      (2,073,600 > 1,671,168). The x265 test clips have one sub-layer with
      `sps_max_dec_pic_buffering_minus1[0] = 4`, a buffer of 5. A change of picture size, bit depth or
      chroma format starts a new decoder.
    - The engine's `-c copy` of the slice to an Annex B stream runs before decoding, as its own engine
      instance writing to the temporary directory, and finishes before the decoder starts, so a worker
      never holds both; its memory counts as an engine instance.
    - 10 s per picture. The decoder cannot be cancelled, so at the first picture that exceeds it the
      whole decode stops with an error naming the limit; no abandoned decoder is left running while work
      continues.
    - On any error, panic or refused stream the rest of the slice is decoded by the engine (from just
      after the last frame returned). CI decodes the test clips with both and requires identical
      output (`TestFastPathMatchesEngine`, whole and in slices, 8 and 10 bits).
    - *As built in M1.* The fast path is compiled only with the build tag `unsandboxedhevc` (tests:
      `-tags unsandboxedhevc,noasm`); other builds, releases included, refuse `--unsandboxed-hevc`
      (`video.ErrUnsupported`). The tag goes once the assembly question below is settled. A
      parameter set that declares a size, chroma format or bit depth other than the probed one sends
      the slice to the engine rather than starting a new decoder. The copy instance also writes each
      packet's timestamps (`framemd5`), and each picture is tagged with its access unit's index, so
      the fast path's timestamps equal the engine's. The time limit runs from a picture's first slice
      on a single decoder goroutine; at the limit that goroutine is abandoned and the decode fails.
      The copy instance's temporary directory may hold at most twice the input's size plus 64 MiB
      (`video.FastPathCopySize`, checked once a second). When the engine takes over, the old decoder
      is abandoned without a flush. A CI step runs the package's tests with
      `-tags unsandboxedhevc,noasm,nounsafe` on all five runners, and `tools/dev fuzz` adds the tag, so
      `FuzzFastPathNAL` is fuzzed.
    - The decoder's assembly is excluded, and the flag does not ship until it can be. Its `noasm` build
      tag is global: `klauspost/reedsolomon` and
      `klauspost/compress` also honour it (and `klauspost/cpuid`, which then reports no CPU features).
      M1 measures the whole release built with `-tags noasm` and accepts it only if Reed-Solomon and
      zstd each stay above about 50 MB/s per core; otherwise the fast path needs a package-specific
      tag upstream. This concerns the fast path and those libraries only, not the default path's
      safety.
    - Measured in M1 (stream B; one goroutine pinned to one core of a Core Ultra 9 285H under WSL2,
      shared with other jobs, so single runs varied by up to 4x; median of 5 runs interleaved across
      tag sets, MB/s of uncompressed data or of data shards; Reed-Solomon over GF(2^16), 128-byte
      shards; zstd from `klauspost/compress` v1.20.4 on 16 MiB of Go source and 16 MiB of random
      bytes):

      | Operation | Default | `noasm` | `nounsafe` | `noasm,nounsafe` |
      | --- | --- | --- | --- | --- |
      | RS encode, K 32,768, M 6,554 | 2,138 | 129 | 2,204 | 138 |
      | RS encode, K 100, M 20 | 5,943 | 610 | 6,148 | 663 |
      | RS reconstruct, K 32,768, M data shards lost | 300 | 45 | 354 | 49 |
      | RS reconstruct, K 32,768, M/10 data shards lost | 340 | 57 | 372 | 53 |
      | RS reconstruct, K 100, M 20 lost | 20 | 20 | 26 | 20 |
      | zstd decompress, text (default level) | 1,504 | 858 | 1,744 | 861 |
      | zstd decompress, text (`SpeedBestCompression`) | 1,742 | 1,002 | 1,995 | 1,122 |
      | zstd decompress, random | 4,217 | 4,301 | 5,232 | 4,947 |
      | zstd compress, text, default level | 341 | 355 | 374 | 301 |
      | zstd compress, text, `SpeedBestCompression` | 34 | 35 | 38 | 37 |
      | zstd compress, random, default / best | 1,931 / 338 | 2,117 / 291 | 1,966 / 310 | 1,994 / 293 |

      Decision: **the whole release can be built with `-tags noasm,nounsafe`**. That removes the
      assembly and `unsafe` of `klauspost/reedsolomon`, `klauspost/compress` (which comes in through
      `internal/payload`) and `klauspost/cpuid`, and nothing else: wazero (the sandbox itself),
      `golang.org/x/sys` and go-ffmpreg keep their `unsafe` and assembly whatever the tags, so the
      claim is only that those three libraries run no assembly or `unsafe` on decoded data. On the
      decode side zstd stays far above the bar (860 MB/s and more). Reed-Solomon reconstruction of a
      full block with `noasm` measured **45-49 MB/s per core in the worst case** (a block that has lost
      all the M data shards it can; 53-57 MB/s at a tenth of that), **below the stated bar of about
      50 MB/s**. The tags are accepted anyway because Reed-Solomon is never the bottleneck: at 45 MB/s
      one core reconstructs 30-50 times faster than one core decodes LDPC (10-14 Mbit/s of sent bits,
      about 1 MB/s of shards at the `normal` rate), and reconstructing a 1 GB transfer (about 1.2 GB of
      shards at 20% parity) takes about 27 s on one core, a few seconds over the workers, against the
      hours of video decoding the same transfer needs (section 11: a 32-minute 4K60 recording decoded
      at 2.8 to 3.6 times its duration). The cost is on the encode side: Reed-Solomon encoding falls from about 2 GB/s to about
      130 MB/s per core. `nounsafe` costs nothing measurable. Two numbers do not depend on the tags: reconstruction costs at least about 0.5-1 ms per block
      whatever its size (part of the work is a transform over the whole GF(2^16) field, so a block of
      100 shards runs at about 20 MB/s; a stream has blocks of fewer than 16,385 shards only when it is
      a single block of under 2-6 MB, so this is about a millisecond per stream), and zstd at `SpeedBestCompression` compresses text at about 35 MB/s per core with or
      without assembly, which is the encoder's own input and outside this question. Stream G sets the
      release build's tags; until it does, the default path keeps the libraries' assembly.
- **Backends.** One interface with three implementations: embedded (default), an external `ffmpeg`
  process for `--ffmpeg system`, and a raw-frame file backend for tests (`video.New`,
  `NewEmbedded`, `NewSystem`, `NewRaw`). The native backend runs the same arguments, with paths given
  as `file:` URLs, and takes `ffprobe` from beside the chosen `ffmpeg`, else from `PATH`.
- **Start-up.** The compiled module is cached on disk, so only the first run pays for compilation
  (spike S1: 7-9 s first, under 3 s cached).
- **Loading.** `go-ffmpreg/embed` decompresses the module in its `init`, costing 0.25 s and about 70 MB
  at every start, even for `--help`. `internal/video` loads the compressed module itself, on first use,
  and passes it to `go-ffmpreg/wasm`: it embeds the repository's own rebuild (below, "Rebuild"),
  `ffmpreg.wasm.gz` (7.8 MB), checks the SHA-256 of the decompressed module
  (`52c58d29…359aa`, `video.EngineSHA256`) before compiling it, and keeps one compiled module per
  process. `TestEngineModuleHash` pins that hash and the `.gz`'s own (`1beece82…30512`); until
  M8's engine swap the embedded file was a byte-for-byte copy of go-ffmpreg v0.6.22's
  `embed/ffmpreg.wasm.gz` (`357dd97d…bc766`). The compilation cache is
  `qrvt/wazero` under `os.UserCacheDir()`.
- **Rebuild (M8).** `tools/ffmpreg` rebuilds the module from source with the same library set as
  go-ffmpreg v0.6.22: its build scripts, vendored and changed only where a pin replaces a clone or an
  unchecked download, its `ffmpeg.patch` unchanged, and its LICENSE. `tools/ffmpreg/pins` pins every
  input: the `wasi-sdk-33` base image by digest, binaryen, LAME and opus's DNN model (which opus's
  `autogen.sh` would download) by SHA-256, and ffmpeg, x264, zlib, libpng, libwebp, opus, libvpx
  and aom by commit (x264 at the head of its stable branch, b35605ac…, on 2026-12-09: upstream
  clones master unpinned, and go-ffmpreg's own module's revision cannot be read from it). `fetch-sources.sh` fetches and checks
  every source and builds nothing: each git input becomes a plain archive of its commit (no
  `.git`), with opus's `package_version` and ffmpeg's `VERSION` written in from the pinned version,
  pinned by the SHA-256 of its uncompressed tar stream and the git version that recorded it; an
  existing archive is re-checked by that hash without running git, and a different git's tar
  fails closed (re-derive with `-r` after confirming the commit). With `-b` it writes a source
  bundle `qrvt_<version>_ffmpreg-source.tar.gz` (fixed times, owners and order; it carries the
  pins). A release does not carry it: NOTICE and each release's notes carry a written offer of the
  module's complete corresponding source for at least three years, requested through the
  repository's issue tracker (owner's answer, 2026-12-09). `check-dist`, which runs after
  GoReleaser has published, fails the release workflow when an archive's NOTICE lacks the offer;
  the gate before publication is `TestRepositoryOffer` and `TestReleaseOfferGuard`, which run in
  the tag commit's CI, which the verify job's `ci-result` requires. The owner fulfils a request
  with `-b`. **The hosted bundle** (the owner's answer, 2026-12-10): the bundle is also published
  once for each engine version, as the one asset of the release `engine-source-<the first 8 hex
  digits of EngineSHA256>`, now `engine-source-52c58d29` with
  `qrvt_engine-source-52c58d29_ffmpreg-source.tar.gz`, which NOTICE and the offer link. The offer
  covers the source of ffmpeg and of every library pinned in `tools/ffmpreg/pins`, with the build
  scripts and the pins; the toolchain's runtime libraries in the module (wasi-libc, libc++ and
  compiler-rt) come from wasi-sdk 33, whose project publishes their source. `tools/dev`'s
  `enginesource.go` records the bundle's SHA-256, `4bc826430672d4a42a52074cb975b54395db3d0a3204c182a69051030c3c78b4`
  (292,001,416 bytes, from `tools/ffmpreg` at f601b85 with GNU tar 1.35, gzip 1.12 and git 2.43.0;
  two clean runs gave the same bytes), and the digest of the `tools/ffmpreg` files it holds, read
  from `fetch-sources.sh`'s own copy (`TestEngineSourceInputsUnchanged`, a tripwire that says what
  to redo when they change), outside `tools/ffmpreg`, since recording them there would change the
  bundle. `TestEngineSourceTagFollowsEngine` ties the tag to `EngineSHA256`; the verify job's
  `check-engine-source` downloads the asset and requires that SHA-256, with the job's token, and
  check-pins refuses while it is a placeholder; CI on pull requests and main never calls it. The
  engine-source release's notes, for the owner to use verbatim:

  > The complete corresponding source of the ffmpeg WebAssembly module that qrvt embeds: the
  > source of ffmpeg and of every library pinned in tools/ffmpreg/pins, with the build scripts and
  > the pins. It matches the engine whose decompressed module has SHA-256
  > 52c58d29157b646a78542e1db56d3afcd1d80dd60a966fed64c9f72a1a6359aa (EngineSHA256), built from the
  > pins at the commit this release is tagged at. To verify it, run
  > tools/ffmpreg/fetch-sources.sh -b at that commit with GNU tar 1.35, gzip 1.12 and git 2.43.0,
  > the tools that made it, and compare the two SHA-256s; with other versions the bytes can differ,
  > so instead unpack it and check each archive against its pin in tools/ffmpreg/pins.

  `build.sh [-o dir] [-s sources]` fetches, or checks the sources in `-s`, then builds in a container whose steps after the package install
  have no network; it writes to `dist/ffmpreg` by default and refuses, before creating anything,
  an output under `internal/video` or a symbolic link. The reproducible identity of a build is the
  decompressed module's SHA-256 (`video.EngineSHA256`): two builds gave the same module in
  different `.gz` files, because the vendored `build_ffmpeg.sh` runs `gzip -9` without `-n`, so
  `build.sh` recompresses its output with `gzip -9n` (no name, time 0); the `.gz` is
  byte-identical only with the same gzip implementation and version. No build script runs wget, curl or git:
  `ffmpeg.patch` is applied with `patch`, and a build fails unless it applies completely (the first
  builds, on 2026-12-10, applied it). binaryen is the x86_64 release, and the base image is pinned by the digest
  of its linux/amd64 manifest (resolved on 2026-12-10 from the multi-platform index, designer's
  ruling, option ii), so `build.sh` builds with `--platform linux/amd64` and an arm64 host builds
  under emulation. Every input is pinned (the sources on 2026-12-09, the image on 2026-12-10). The
  `ffmpreg-rebuild` workflow, started by hand only, builds and runs `TestCandidateEngine` against the
  result (`QRVT_ENGINE_CANDIDATE`): it requires the same imports, exports and memories
  (`interfaceDiff`, as lists) and `-buildconf`, no unlisted codec or format list difference, and a
  `-version` naming the pinned ffmpeg version (the version strings are a known, intended difference
  from upstream's module); runs the behaviour and sandbox tests on the candidate; requires the
  committed test videos to decode to the same frames at the same timestamps (the first 48 frames of
  each; with `QRVT_ENGINE_CANDIDATE_ALL_FRAMES=1`, a local switch, every frame of every clip but
  `skip.mkv`, whose full decode is the hostile case and does not finish in ten minutes); and
  reports sizes and x264 output. `go run ./tools/dev ffmpreg-pins -dir <folder outside the
  repository>` downloads the download pins over https only and prints each one's SHA-256 and size,
  compared with a recorded pin and with a checksum file upstream publishes; `-git` fetches a git
  input at its pin for reading.
  **The engine swap (M8, 2026-12-10).** The owner allowed local container builds (2026-12-09). Two
  clean builds on the development machine (Docker 29.10.1, base image manifest
  `sha256:737535e2…6d795`, 11 min 39 s and 11 min 57 s) gave the same decompressed module, SHA-256
  `52c58d29157b646a78542e1db56d3afcd1d80dd60a966fed64c9f72a1a6359aa`, in different raw `.gz` files
  (`8ee14095cecb98623431fbc46286e2903a2f8a7607f0b0f0b0cd554f853bc2be` and
  `79f7672da27081b37005379d1aa4b920cd84ba9ad71ae1f3552ac1acb6181f33`, before `build.sh`
  recompressed with `-n`). The committed `ffmpreg.wasm.gz` is that module through GNU gzip 1.12
  `-9n`: 7,767,237 bytes, SHA-256 `1beece82b6d13959d0e7ede9ab701785526b2e95536ac6c906b2b17284330512`.
  The decompressed module is 29 bytes larger than go-ffmpreg v0.6.22's. `TestCandidateEngine`
  against it: the interface and all four codec and format lists (`-encoders`, `-decoders`,
  `-demuxers`, `-muxers`) identical; every behaviour subtest passed; every compared frame
  byte-identical (hevc10hlg 24 frames, hevc444 4, hevc8 24, skip1080 100; `skip.mkv` excluded, its
  full decode being the hostile case that does not finish in ten minutes); and the x264 output
  byte-identical, 60,630 bytes, SHA-256 `786e33cb…`, "core 165". With the module swapped in, the
  whole `internal/video` package ran in 190.1 s (the previous module, at b8f5a86 on the same
  machine and tags: 201.2 s), and `test -long -pkg ./internal/video` in 182.6 s (the previous
  module's last two long runs, at dc72434 and 343e33b: 185.4 s and 189.4 s), within the
  designer's bound of about 20%. `EngineSHA256` is now `52c58d29…` and `TestEngineModuleHash` pins
  both hashes; `TestEngineVersionPinned` ties `-version` to the pinned ffmpeg version and the x264
  SEI to NOTICE's "core 165". **S1 not re-measured.** Spike S1's figures in this document (the
  engine's memory per instance, decode and encode speeds, compile time, reservation and resident
  memory) were measured on go-ffmpreg's module, `357dd97d…bc766`, and were not re-measured for the
  rebuild, by the owner's standing instruction (the whole path working end to end first,
  optimisation later). The evidence that they still hold: byte-identical decoding of every
  compared frame, byte-identical x264 output, a module 29 bytes larger, and the run times above,
  slightly faster than the previous module's. Release prerequisite
  (SECURITY.md section 8): no `v*` tag is made before the script has run, its module has been
  compared, and the written offer covers the module the release embeds; the first two are met
  (2026-12-10). A further named prerequisite (engine-swap review): no `v*` tag before every
  archive and package carries the licence notice texts NOTICE promises, checked by a test (section
  19, M8 exit checklist); met by M8's licence-notices pull request, which ships them from
  `third_party/engine-notices`. Unedited upstream licence and copyright texts under
  `third_party/engine-notices`, each pinned by its SHA-256 in `tools/dev`'s `engineNotices`, are
  shipped as upstream publishes them, e-mail addresses included (zlib's LICENSE names its
  authors' addresses); no other committed file may carry one. `TestEngineNotices` enforces this
  for NOTICE and `third_party/engine-notices` only (an @ only in a row marked for it, none in
  NOTICE, and no file in the folder that is not on the table); for the rest of the repository it
  is a rule, which no test checks.
- **Memory.** Each instance's linear memory is reserved at its limit, 512 MiB for decoding and
  encoding, which is also its ceiling (SECURITY.md section 5): `WithMemoryLimitPages(8192)` with
  `WithMemoryCapacityFromMax`, never grown by reallocation, since otherwise the discarded copies double
  the resident memory (spike S1). A 1 GiB reservation raised the worst-case process memory from 920 MB
  to 1,434 MB, so the limit stays at 512 MiB.
- **Sandbox.** When decoding, the module sees only the input file, read-only, through an `fs.FS`
  wrapper mounted with `FSConfig.WithFSMount` that exposes that one file and counts its reads. When
  encoding it sees one output directory. The instance that copies an HEVC stream out of its container
  for the fast path sees the input the same way, read-only, and one temporary directory, writable, where
  its output file goes; nothing else. It has no network and a memory ceiling. Every job that reads a
  recording passes `-protocol_whitelist file,pipe` and
  `-format_whitelist mov,mp4,m4a,3gp,3g2,mj2,matroska,webm,mpegts,h264,hevc`, ffmpeg 5.1's names for
  the demuxers of MP4 and MOV, Matroska and WebM, MPEG-TS and the H.264 and HEVC elementary streams
  (a test checks them against the engine's list); the native backend gets the same. ffmpeg detects an
  HLS playlist whatever the extension, and a 110-byte live playlist named `.mp4` held ffprobe for more
  than 8 minutes, rereading it every 29 s with each read counting as progress. A probe is also bounded
  at 60 s of running time and 4 x the file's size + 16 MiB of reads (SECURITY.md section 5); probes of
  the S1 and S2 files took at most 1.2 s and read at most 1.07 times the file, but one probe under
  the full CI test load took 13 s, and the time bound is a backstop sized at about four times that.
- **Watchdog.** qrvt creates the wazero runtime and passes it to go-ffmpreg, with
  `RuntimeConfig.WithCloseOnContextDone(true)`: without it, cancelling a context cannot interrupt
  running Wasm. An instance that makes no progress for 30 s is cancelled and the decode stops with an
  error naming the limit (SECURITY.md section 5, `EngineStallTimeout`). Progress is a complete output
  frame with its `showinfo` timestamp when decoding, counted by the reader; input read through the counting `fs.FS` view when probing, so one mechanism gives both
  the narrow view and the progress signal; and growth of the output file when copying. The watchdog
  bounds stalls, not total time: `MaxDecodedPixelsPerInputByte` (10,000) refuses a file whose probe
  promises more decoded pixels per input byte than that, before decoding starts, and stops a decode
  that exceeds it later in case the probe was lied to. Spike S1 measured at most 75.5 pixels per byte
  on its clips and the S2 pattern files. The option adds periodic checks to the
  compiled code, so M1 stream D re-runs the S1 decode and encode figures with it on and records both;
  a cost above about 10% goes to the owner. Measured (spike S1 report, section 10): **75-91%**, far
  above that: decoding 1080p H.264 22.3 -> 5.6 fps, 4K HEVC 8-bit 3.08 -> 0.28 fps, 10-bit
  3.02 -> 0.29 fps; encoding 1080p 7.7 -> 0.87 fps, 4K 2.1 -> 0.22 fps (one instance, medians of
  three). Reported to the owner, who chose **worker processes** instead; the option is now used only
  when no worker can be started (below).
  wazero v1.12.0 implements the option by calling a check through a trampoline at every loop
  back-edge (`internal/engine/wazevo/frontend/lower.go`, `OpcodeLoop` with `ensureTermination`),
  so the cost depends on the work: a crafted stream whose decoding is mostly picture-filling loops ran
  13 times slower (1.1-1.3 s off, 15-17 s on). The watchdog
  ticks once a second, and while an instance waits on qrvt (a full output pipe, an empty input pipe,
  its turn, the module's first compilation) it is not stalled, unless qrvt is itself waiting on it for
  a frame's timestamp; that wait also ends at the stall limit or at cancellation, and cancelling a
  decode closes its pipe (`context.AfterFunc`), so an instance blocked writing a frame stops too.
  Nor is an instance stalled until its 512 MiB of linear memory has been reserved, which happens
  before any guest code runs: the stall clock starts at the reservation, on this path and in a
  worker, and `video.EngineLoadLimit` bounds the time from the instance's turn to it (the instance is
  cancelled after 10 minutes). Two reservations took 30 s on macos-26-intel and were stopped as
  stalls (CI run 43693218308; the cause there was not established, and parallel reservations under a
  memory limit reproduce it locally).
  Encoding and `Concat` instances are not stopped by the watchdog (below). At most GOMAXPROCS - 1 instances run at once
  (`video.EngineInstances()`, at least one), and an instance waiting for its turn is not stalled. The
  cap was added after a 30 s stall on the 4-vCPU CI runners stopped after 79 s, reasoning that compiled
  Wasm cannot be preempted. That reasoning does not hold while close-on-cancel is on: wazero then
  returns to Go at every loop back-edge for its check (done in Go so that it can be preempted,
  `call_engine.go`, `ExitCodeCheckModuleExitCode`), and without the cap the watchdog still stops
  every instance, but not promptly: uncapped, stops were up to 8 times late on a CI runner
  (macos-26-intel, GOMAXPROCS + 1 spinning instances, 16.8 s against a 2 s limit), while the capped
  run stayed within its bound; on a 16-thread development machine GOMAXPROCS + 2 uncapped instances
  were stopped on time (`TestWatchdogUnderLoad` asserts, in the capped case, that each instance is cancelled at most 5 s after its memory reservation plus the limit, with or without the race detector, and that every one stops; it logs the time from each turn to its reservation and how long each took to return after its cancellation, and logs the uncapped case. The time from the turn to the reservation is bounded separately by `video.EngineLoadLimit` (10 minutes): `TestReservationLoadLimit` asserts that an instance still reserving when the limit runs out is cancelled with that limit's error and its slot is released. A hostile file cannot stretch that phase, because no guest code runs and no input is read before the reservation. The test counted from the turn until main's push run at df8e9b5 (CI run 44400775718) failed it on macos-26-intel at 6.0 s against 5 s, where the reservation is inferred to have taken 5 to 6 s; section 19).
  The cap stays as a real defence. Its hazard: waiting for a turn has no limit but the
  context, so a caller holding that many decoders open without reading them waits for ever on the next
  (`TestHoldAndWait`). This cap applies to instances in qrvt's own process (section 8).
- **Worker processes.** Every decoding and probing instance (and the fast path's copy instance) runs
  in a child process: qrvt re-executes its own binary with the reserved first argument
  `__qrvt-engine-worker`, which the root package's `EngineWorker` hook recognises first thing in main,
  before any flag parsing, so help, completion and the man page never see it. The worker's runtime
  has close-on-cancel **off**, so it runs at full speed; the parent's watchdog and cancellation kill
  the process and wait for it. The job (program, arguments, input path, output directory, cache
  directory, an output bound) travels over the worker's standard input as one length-prefixed JSON
  message, never in its arguments or environment, and the worker validates it as untrusted input. The
  job carries the protocol's version; a worker refuses any other (the executable on disk may have been
  replaced by another release while qrvt runs). The worker sends its ready message before any guest
  code runs, so the parent treats anything other than that message as the worker's first (that
  refusal, any other exit, a broken or early message, the worker ending) as a failure to start,
  passes on nothing the worker sent, and runs the job in process (*Fallback*, below). The
  program's standard input, if any, is sent only once the worker reports the engine loaded. The
  worker keeps every control: the read-only single-file counting view, the 512 MiB ceiling, and
  `MaxDecodedPixelsPerInputByte` as a bound on its output. Results come back as typed, length-prefixed
  messages (output, log, progress, exit status; the progress message carries the bytes counted as a
  probe's progress, the input's bytes and read calls, and the time from readiness to the first read,
  to the linear memory being reserved and to the input being opened, for the breakdown a time-bound
  error carries, SECURITY.md section 5) that the parent bounds before allocating and sanitises
  before printing; a lying worker can end a job, not make the parent allocate. The worker
  gets an empty environment (on Windows only `SYSTEMROOT`, `TEMP`, `TMP`), its working directory in the
  temporary directory, and no descriptors or handles but its three standard ones: on Unix it closes,
  as it starts, every descriptor above 2 without close-on-exec (any one qrvt itself inherited, which
  exec passes on; Go opens its own with the flag), and on Windows Go passes a child only the handles
  it names. It exits by itself the moment its
  standard input closes, which happens when the parent exits or dies, and runs with GOMAXPROCS of at
  least 2 so that the goroutine watching the pipe can run while the engine occupies a core; on Windows
  it is also placed in a kill-on-close Job Object: it is created suspended and resumed only once it is
  in the job, so it never runs outside it (if it cannot be assigned it runs without one); on Linux it
  is started with SIGKILL as its parent-death signal, from a thread held until it has been waited
  for (the signal fires when the starting thread exits). That exit is best effort: with close-on-cancel off
  a spinning guest never returns to Go, and it also blocks Go's stop-the-world garbage collection, so
  while it spins the worker's own timers and goroutines cannot be trusted. The parent's kill is the
  control. Loading and compiling the engine, which on a first run
  of a slow machine takes longer than 30 s, is not a stall, nor is reserving the instance's 512 MiB:
  the worker sends a ready message once the engine is loaded and reports the reservation in a
  progress message sent by the goroutine that made it, both before any guest code runs (a periodic
  report could be held back for good: once the guest spins, a garbage collection the reservation
  started stops every other goroutine of the worker), and the parent never takes the reported time
  as later than the message's arrival; the watchdog counts from the reservation, and
  the phase from the worker's start to it is bounded by `video.EngineLoadLimit`, 10 minutes, after
  which the worker is killed.
  Compiling in qrvt's own process is not a stall either and has no limit but the context. Measured on
  one machine (the S1 development machine, spike S1 section 13), not on the CI runners, against the
  engine in process with the option off: 1080p H.264 decoding 9% slower (most of it the 0.42-0.50 s
  start-up on a 13 s run), 4K HEVC 8-bit 2% faster and 10-bit 6% slower, all within 10%; a second
  run after the PR #9 merge gave 5%, 2% and 4% slower, with a start-up of 0.27-0.29 s.
  - *Encoding and `Concat` stay in process* with close-on-cancel off: through a worker encoding cost
    11-15% (above the 5% bar), and their input is qrvt's own frames and runs, not a file from outside.
    They have no forced stop: neither the watchdog nor cancellation can interrupt their guest.
    Cancelling closes their input (`context.AfterFunc`), which stops them at their next read, within a
    frame. While their guest computes it delays qrvt's own stop-the-world garbage collection (up to
    about 0.5 s for a 4K frame), and a guest that spun would stall it, and with it the whole process;
    that matters to a host that encodes and decodes in one process (SECURITY.md T1).
  - *Fallback.* When the host never called the hook, its executable cannot be found or a worker
    cannot be started or fails before its ready message, the instance runs in qrvt's process with close-on-cancel on, under the
    `EngineInstances()` cap: the same guarantees, 4 to 11 times slower. Two calls report it.
    `(*video.Embedded).InProcess` is per backend: it returns the first reason any job of that backend
    ran in process, and keeps returning it. The pipeline makes one backend per decode, asks it at the
    decode's end, and warns once for that job (`WarnEngineInProcess`). `video.WorkerStatus` is the
    process's current state: it returns the reason while no worker can be used, or after a failed
    start until a worker next reaches ready (a failed start may be passing, such as a worker killed
    under memory pressure).
  - *Not claimed.* A worker is the same binary with the same privileges as qrvt; worker processes
    bound hangs and memory and keep a stuck engine from blocking qrvt, but they are not an operating
    system sandbox. The WebAssembly sandbox is still what confines the decoder.
  - *Compilation cache.* wazero writes each cache file to a temporary name and renames it, so workers
    compiling at the same time on first use are safe on Linux and macOS; on Windows a rename over a
    file in use can fail, and a failed cache write now means compiling again without the cache.

Rejected as a foundation: the pure-Go H.264 stack (`oops1/go.264`, `go-avkit/*`). An independent check
found it is one author's 2.5-month-old project that links glibc on Linux through purego and silently
switches to hardware codecs on Windows unless built with special tags, and that `go-avkit/avkit` loads
every sample of a file into memory.

Fallbacks if the spike shows the embedded engine is too slow:

- *Encode*: a small in-repository H.264 writer. Because every cell is exactly one 4x4 block of constant
  value, only DC coefficients are needed. `Eyevinn/hi264` demonstrates the approach for 8- and 16-pixel
  blocks.
- *Decode*: `gen2brain/h265`, a pure-Go HEVC decoder with outside contributors and conformance tests.
  Measured faster than the engine but not bounded in memory, it is only the opt-in HEVC fast path (see
  "Reading"). The engine decodes HEVC at 3.1-3.9 fps per instance at 4K (spike S1), below the 4 fps
  target, and that is accepted for version 1.

## 13. Command line

```
qrvt encode <path>... -o out.mp4
qrvt decode <recording>... -o dir
qrvt calibrate make -o cal.mp4
qrvt calibrate read <recording>
qrvt inspect <video|recording>
qrvt keygen -o name
qrvt profiles | version | completion | man
```

| Flag | Command | Default | Meaning |
| --- | --- | --- | --- |
| `--resolution` | encode, calibrate make | `1080p` | Preset (`480p`, `720p`, `1080p`, `1440p`, `4k` or `2160p`) or `WxH`. For `calibrate make`, the monitor's resolution. `encode` refuses a grid below 120 x 67 cells, the smallest the decoder is known to locate, as a usage error naming a smaller `--cell` or a larger `--resolution` that works (section 19, "Small grids"). Both commands refuse a portrait size, taller than wide, before anything is rendered, as a usage error with an advice line to give the monitor's landscape resolution (designer's ruling Q4, M8, a behaviour change before v1: 31 portrait settings were not located on the rendered frame itself, section 19, "Portrait grids not located"); a square size is allowed, as every square setting encode accepts is located |
| `--fps` | encode | `12` | Display frame rate, 1-240 |
| `--mode` | encode | `gray4` | `gray4`, `bw` or `color` |
| `--protection` | encode | `normal` | `fast`, `normal` or `robust` |
| `--parity` | encode | `20` | Parity shards as a percentage of data shards, 5-100 |
| `--cell` | encode | `4` | Cell size in pixels: 4, 8, 12 or 16. The video size is reduced to a multiple of it, and the size used is reported |
| `--compress` | encode | `auto` | `auto`, `zstd`, `xz` or `none` |
| `--encrypt` | encode | off | Encrypt with a passphrase, prompted for unless `--passphrase-file` is given |
| `--sign-key` | encode | none | Sign with this private key |
| `--dry-run` | encode | off | Print video length, file size and expected filming time, then stop |
| `--passphrase-file` | encode, decode | none | Read the passphrase from the first line of a file instead of prompting. On encode it needs `--encrypt` |
| `--verify-key` | decode | none | Trusted public key, as a key file or the key line itself; may be repeated. When given, the transfer must be signed by one of them |
| `--max-size` | decode | 16 GiB | Largest total size that may be unpacked, with a unit: `B`, `K`/`KiB`, `M`/`MiB`, `G`/`GiB`, `T`/`TiB` (binary) or `kB`, `MB`, `GB`, `TB` (decimal) |
| `--max-entries` | decode | 100,000 (`DefaultMaxEntries`), with a manifest of at most 6,710,886 bytes (`DefaultMaxManifestBytes`, 64 MiB / 10) | Largest number of manifest entries that may be unpacked, 1-1,000,000; the manifest may then hold N x 64 MiB / 1,000,000 bytes, rounded down, at most 64 MiB. A manifest over either limit fails with guidance naming this flag, unless the limits are already the format limits, which nothing raises. The size limit usually binds before the entry limit: a manifest entry takes about 150 bytes plus its path, so about 40,000 typical entries fit at the defaults (the widest manifest measured at them, empty files with names of one to four characters, held 43,026). The flag reaches extraction in M3, through the pipeline, which passes it to `internal/payload` as `UnpackOptions.MaxEntries` |
| `--overwrite` | decode | off | Allow existing files in the output folder to be replaced |
| `--report` | decode | none | Write a JSON report of the decode |
| `--ffmpeg` | all | `embedded` | `embedded`, `system` (`ffmpeg` and `ffprobe` from `PATH`) or the path of an `ffmpeg` (its `ffprobe` beside it, else from `PATH`). `system` and a path run outside the sandbox: for recordings the user made themselves. The help text says both |
| HEVC fast-path flag `--unsandboxed-hevc` | decode, inspect, calibrate read | off | Decode HEVC with the pure-Go `gen2brain/h265` (section 12). For recordings the user made themselves; it runs outside the sandbox, and its memory is not bounded against a crafted stream. The help text says all three. Present only in builds with the `unsandboxedhevc` tag until the decoder's assembly can be excluded; other builds refuse it |
| `--jobs` | all | CPU count | Worker count, 0-1024; 0 is the CPU count, reduced to fit memory |
| `--json`, `--plain`, `--quiet`, `--verbose` | all | | Output style. `--json` excludes `--plain` and `--quiet`; `--quiet` excludes `--verbose` |

- **Not in version 1 (M8).** Eight greys in a 10-bit video and a decode's state folder for
  resuming are not built. The command line no longer offers them: `encode --hdr` and
  `decode --state-dir` are unknown flags (exit 2), in no help text, man page or `qrvt profiles`.
  The root API keeps `Gray8` and `DecodeOptions.StateDir`, which it refuses with
  `ErrNotImplemented`.
- **Dashboard.** Built with Charm v2 (bubbletea, bubbles, lipgloss): source, video and signal panels, one
  bar per stage, rate and time remaining, and on decode a block map that fills in. When output is not a
  terminal it prints plain lines; `--json` prints one JSON event per line. Plain progress lines and
  warnings go to standard error and the summary to standard output, each warning once: as its event
  arrives, and after the summary only when no event carried it (M5); `--json` writes only to
  standard output, a start line, every event, then a summary or an error line, following the
  committed schema `internal/cli/ui/events.schema.json`, with nothing on standard error; a failure
  before the job starts, such as a usage error, is a single error line, and warnings are events. A
  hidden `qrvt demo` command plays a recorded decode through any of the three, for trying the
  display without a recording.
- **Filming time and the margin (M5).** `encode`'s summary gives the filming time as two loops,
  and `calibrate read`'s recommendation says the same of the video its command makes (a
  `Filming` field), each with the reason and the floor: one loop left a thin margin on real
  footage, where a real phone recording had enough after 1,859 of its 2,131 captures, and one and
  a half loops is the least to plan for (designer's ruling, M5; before M5 encode said "one full
  loop is the least that can work"). `decode`'s summary says how much it had to spare in
  one `Margin` field, after `Frames`: the captures it applied before it had enough, of those the
  recordings it opened hold as their probes announce them (`DecodeReport.CapturesRecorded`, an
  additive field, 0 when a probe did not know its frame count), and the code frames seen of F,
  each with its share: "had enough after 1859 of 2131 captures (87.2%); 895 of 1000 code frames
  seen (89.5%)" for that recording. Decode stops reading once it has enough and opens no recording
  after that one, so with several recordings it reads "had enough after N of the M captures in
  the recordings opened (p%)"; the total is left out when it is not known or the probes
  announced fewer captures than were read.
  It is a summary field, so in the JSON summary as well; the JSON report (`--report`) gains
  `CapturesRecorded`, and the events schema is unchanged.
- **Output folder and inputs.** `-o` is required by every command that writes. Inputs, recordings, key
  files and `--ffmpeg` paths are checked before any work starts; every bad flag is a usage error naming
  the flag, the value and the accepted range. A key file follows SECURITY.md section 6 exactly: at
  most 4 KiB, the key line and at most one line ending, LF or CRLF, checked by the parser the root
  package uses (M7, review 5). `--report` may not be inside the output folder, as written or through
  a symbolic link, where it could replace a decoded file, nor an existing file without
  `--overwrite`; both are usage errors before the decode, and root `Decode` checks the same again
  when it writes the report (`ErrReportPath`, which exits 2 as well; M7, review 5; a behaviour
  change of the root API, section 14). The path is resolved as the kernel will resolve it: its
  folder, as written, with symbolic links followed before any lexical cleaning, so `link/..` is the
  parent of the link's target, and the report is written at that resolved path; `..` itself is
  allowed (`--report ../reports/run.json`), and a base name of `.` or `..`, or a trailing
  separator, is a usage error. Links are resolved at the time of the check; one changed before the
  write, on the user's own machine, is out of scope. A usage error met before `--json` is parsed is the JSON
  error line for every spelling pflag reads as true (`--json`, `--json=1`, `t`, `T`, `true`, `TRUE`,
  `True`; M7, review 5).
- **Exit codes.** 0 success; 1 other failure; 2 bad command line; 3 not enough data yet (record more
  and try again); 4 wrong passphrase, an encrypted transfer with no passphrase given (no
  `--passphrase-file` and no terminal; exit 1 before M8, a behaviour change before v1), or a bad
  or missing signature; 5 input refused (unsafe archive, a
  limit, the video engine's limits of SECURITY.md section 5 included since M7, an unsupported version,
  a recording whose video codec is not H.264 or HEVC since M7); 130 stopped by the user. A refused
  codec's guidance names the codec found, says qrvt reads H.264 and HEVC recordings only and says to
  change the camera's recording format.
- **Help.** Each flag has a long description, default, range and example. `--help`, the man page and the
  website are generated from one definition (cobra with fang), so they cannot drift.
- **Failure guidance.** A decode that falls short says what is missing, with its numbers, in one
  sentence and what to do in another, for example "2.1% short: 21 shards missing in 1 of 1 blocks
  (96 of 96 code frames seen). Record one more loop and pass both files to qrvt decode." The
  decoder counts what the captures showed (`NotEnoughDataError`: captures, captures in which the
  code's finders were found, a header tried whether or not it was read (`Located`), headers read,
  captures of another transfer than the one decoded or, when none was decoded, the one read most
  often (`Other`), code frames seen and total, whether the stream descriptor was read) and the
  guidance follows the first class that fits (M4, `internal/cli`): no code found in
  any capture (film the whole code, in focus and filling most of the picture); finders but no
  header read (film closer and steadier, and check that the video was made by qrvt); at least 3
  captures of another transfer and no blocks known (decode each transfer's recordings
  separately; beside a blocks shortfall the other transfer is a clause of the shortfall's
  sentence); headers but no stream descriptor, and blocks short (record one more loop). The
  guidance is the JSON error line's `guidance`; the events schema is unchanged. **Disagreeing
  header copies (M7, additive).** A capture whose frame-header copies on the confirmed grid name
  different transfers is not used and is counted (`NotEnoughDataError.Disagreed`, added beside the
  other counts; the `--json` error line's key `disagreed`, present only when not 0, added to the
  events schema; neither changes anything else). When those captures are a majority of the
  captures read, a class of its own comes first: the copies of the frame header disagree in N of M
  captures, the recording is damaged or altered, nothing was written, and filming again will not
  help if the video itself is at fault; no advice on framing, focus or glare; exit 3. Below a
  majority the guidance is the other classes' and `--verbose` adds the count. **Agreed
  refusal.** When no header was read, each capture reports the strongest refusal among the
  headers its detector tried (`vision.SlotReader.ReadReason`: a `Validate` failure, which passed
  the CRC and names a value, over a CRC failure, over no soft bits or no contrast). A refusal
  counts only when at least 3 captures, and at least half of those whose finders were found, give
  the same reason with the same value, in headers naming at least two frame indices: noise can
  pass the CRC-16 by chance, then fail `Validate` with a random value, but not with the same value
  in most captures, and a still frame repeating one false pass names one index. An agreed
  unsupported format version, modulation or inner code is an `UnsupportedVersionError` naming the
  value (exit 5, FORMAT.md section 14), another agreed refusal is named in the guidance. **Grid
  cells (M7).** A capture whose header claims more grid cells than any encode writes (2,073,600,
  1920 x 1080: the video frame cap at 4-pixel cells; SECURITY.md section 5) is refused before any
  layout is built for its grid, counted by the same rule as a refused header, and never located or
  locked onto; an agreed one is a `LimitError` "grid cells" naming the cells claimed and the limit
  (exit 5), whose guidance says the recording is damaged or hostile, that nothing was written and
  that no flag raises the limit. It is not a `frame.HeaderError` reason (FORMAT.md is unchanged).
  `inspect` and `calibrate read` (whose `NoHeader` case it replaces) end the same. A crafted
  video can therefore turn a decode's "not enough data" (exit 3) into a refusal (exit 5), which
  writes nothing either (SECURITY.md section 4, T2). **Locked rate.** When the camera is locked to
  the display rate, every pass repeats the same frame mixing (section 15), so the shortfall's
  action becomes a camera at least twice the display rate (section 11, condition 1) instead of one
  more loop. The decoder tells it from the captures of the transfer decoded: a pass over a code
  frame is a run of consecutive captures whose first header names that frame, and its value is
  the best clean fraction of the run. For each frame seen in more than one pass (every frame of a
  loop up to 4,096 frames, else every ceil(F / 4,096)th), each later pass is compared with the
  first; the camera is locked when there are at least 4 comparisons, the later passes' values
  differ from the first's by at most 0.12 in magnitude on average, and the first passes' mean is
  under 0.9 (part of every capture is mixed; above it, more passes still add clean data). The
  magnitude, not the signed difference: a camera whose phase rotates from pass to pass changes
  every frame's clean fraction, though not their mean (a signed rule flagged a 24 fps camera
  against a 30 fps display; review of M4's third pull request). Measured (2026-11-27, simulated,
  2 or 4 passes): the 27 locked recordings of `TestLockedRateSafety` that fall short averaged
  0.004 to 0.038; frame-periodic cameras, whose every pass repeats too (25 and 40 fps against 30,
  F = 12), up to 0.068, and are flagged; a 24 fps camera (F = 12) 0.24 to 0.63. One pass cannot
  tell, and gets the generic action. A camera that drifts slowly against the display (29.97
  against 30 fps on a short loop) moves the mixing too little over a few passes and reads as
  locked: the advice, condition 1, holds for it too. A camera at twice the display rate or more
  shows each frame clean in one capture of its pass, so its best is near 1.
- **A refused stream descriptor.** When codeword 0 decodes but the descriptor it holds is refused
  (its CRC-32C, or a field against the frame header; FORMAT.md section 10), decode and inspect
  stop with the error wrapping `frame.ErrDescriptor`, exit 1, as before (designer's ruling, M5:
  guidance only, the error is unchanged). The guidance says that the stream descriptor was read but
  is not one qrvt can read, that the video was made by another program or a newer qrvt, or was
  altered, and that nothing was written, then to check that the video playing is one `qrvt
  encode` wrote, and to update qrvt if a newer one made it. Noise does not produce it: the inner
  code's own check passed on codeword 0.
- **Long exposure (`ExposureTooLong`, decode and inspect; M5).** Judged at the end of each
  recording by `calibrate read`'s criterion (below): the recording's frame rate, from its probe,
  films the display rate the stream descriptor gives (condition 1 of section 11, within its 1%),
  fewer than 90% of the transfer's code frames have been seen, by this recording or an earlier
  one, and more than half of this recording's captures of the transfer show no single code frame
  (data cells, none credited to one frame). It is raised once per decode, with the text it had
  before. Inspect judges the captures it read before the descriptor decoded, so few frames are
  seen and the other two conditions decide. **Unknown values never warn**: a probe without a frame
  rate, a descriptor not read, so no display rate, or a display rate of 0 (unknown, FORMAT.md
  section 10). The warning is advice and nothing else depends on it, so a false alarm costs more
  than a miss: without condition 1 it tells a camera at the display rate, every capture of which
  spans two code frames whatever the exposure, that its exposure is too long, and a decode that
  falls short for want of a descriptor gets the failure guidance instead, which names a camera
  locked to the display rate. The frame total is the frame header's, known once a capture of the
  transfer is located; before that there is nothing to judge. Before M5 decode warned at the first
  capture with no clean cell, whatever the camera's rate: a real phone recording at twice the
  display rate, with 895 of 1,000 code frames seen and 90.5% of each capture clean on average,
  decoded and was warned. The criterion is `internal/pipeline` `ExposureBlends`;
  `TestExposureMatchesCalibrate` checks it against `internal/calib`'s thresholds.
- **inspect.** Reads the recording as `decode` does (section 10, "Scan and inspect"), stops as soon
  as the stream descriptor decodes, and prints the header's and the descriptor's fields: session,
  video size, grid, mode, protection, frames and the display rate (descriptor byte 37, FORMAT.md
  section 10), the stream's length and hash, the shard size and the blocks. It makes no shard store,
  checks no disk space and writes nothing of its own; as for decode, the embedded engine may fill
  its compiled-module cache in the user cache folder (section 12). A recording that ends first
  falls short as a decode does,
  with the same diagnostics and guidance (exit 3): when a frame header was read, the header's fields
  are printed first as a partial summary, titled as such (`StreamInfo.Descriptor` false); with
  `--json` only the error line is printed, the events schema allowing one summary or error line,
  and the header's frame count is in the `stats` events. An agreed unsupported format version,
  modulation or inner code is an `UnsupportedVersionError` (exit 5), and an agreed grid over the
  grid-cell limit a `LimitError` (exit 5), by the same rule as `decode`. The guidance follows decode's failure classes with inspect's own actions: record at least one
  whole loop in one recording and run `qrvt inspect` on it, run `qrvt inspect` again, and, for
  another transfer, film one transfer at a time; it never asks to pass recordings to `qrvt
  decode`. The disagreeing-header-copies class and the `Disagreed` count (M7, additive) apply to
  inspect as to decode.
- **calibrate.** `make` writes a test video stepping through modes, densities and display rates. `read`
  measures each step in a recording and prints a table with the recommended `encode` command, plus
  warnings for clipping, dropped frames, exposure, a scaled video, a re-compressed copy and moire
  (M5; accepted on the simulator only, not verified on real footage, section 19).
  - **Making it** (`calib.Make`, root `CalibrationVideo`). Before any work `calibrate make` prints
    the steps, the video's length and the expected time to make it (`qrvt.PlanCalibration`:
    `calib.EncodeCost`, 0.073 worker-seconds per million pixels of video frame with the embedded
    engine, measured, section 19), then shows progress. A resolution no step fits is a usage
    error naming `--resolution`. Workers each render and encode whole segments to files of their
    own in a temporary folder, removed on return; the runs are joined beside the output and
    renamed into place, so a cancelled or failed make leaves neither temporary files nor a
    partial video.
  - **The plan** (`internal/calib`). The video is at 60 fps; a display rate r shows each code
    frame for 60 / r video frames. Its code frames follow fixed slots: for each display rate 12,
    30 and 60, each cell size 4, 8, 12 and 16 pixels, each mode (black and white, four greys,
    colour), a slot of r x 4 code frames, 4 seconds. Every slot's frame indices are reserved
    whatever the video's size, so F is 4,896 for every size, a multiple of 4, and a frame's
    index alone names its slot. The video shows a slot as a segment only where its cell divides
    the width and height, the grid is at least 120 x 90 (smaller grids are not located
    reliably) and within FORMAT.md's limits, and condition 4 of section 11 holds; the other
    slots' frames are not shown. Lengths: 480p 36 s, 720p 72 s, 1080p 104 s, 1440p 100 s, 4K
    120 s.
  - **Its frames** follow S2's convention (spikes/pattern): FORMAT.md code frames, version 1,
    session 0x5332, inner code 2, whose data cells hold their scramble bits alone (every codeword
    bit zero), so there is no stream descriptor. Every header field is within FORMAT.md's valid
    ranges, and an ordinary decoder needs no value of the convention: `decode` reads the headers
    and never a descriptor (codeword 0 is the all-zero codeword, whose CRC fails), so it falls
    short with nothing known, as for any recording without a descriptor.
  - **Telling a calibration video from a transfer** needs no reserved value. A header is a
    calibration frame's when `calib.Recover` accepts it: session 0x5332, inner code 2, F 4,896,
    the mode of the slot its index names, and a grid that, times the slot's cell, gives a video
    size whose plan shows that slot with that grid. Recovery is unique, since the index names
    one slot and grid x cell one size. A transfer meets all of these only by chance (its session's
    low 16 bits, a stream of exactly 4,896 frames, the default inner code and a matching grid),
    and its codewords never decode to zero. A codeword counts as decoded (`Measurement.Decoded`)
    only when it decodes to the calibration's all-zero codeword (the coset of the all-zero
    shard, as the real-device check), never merely when the inner code converges, so such a
    transfer, whether or not its descriptor decodes, reads as a calibration in which no segment
    passes, so no recommendation is made, and the guidance names a transfer as well as a poor
    recording. Headers that recover to more than one video size are not a calibration video: a
    transfer's fixed grid recovers to a different size in each slot of another cell, where a
    calibration recording's headers all recover to one; `read` stops at the second size.
  - **The exit test's distance** between two settings is the sum, over display rate (12 < 30 <
    60), cell size (16 < 12 < 8 < 4), mode (black and white < four greys < colour) and protection
    (`robust` < `normal` < `fast`), of the difference of their ranks; "within one step" is a
    distance of at most 1.
  - **The recommendation** is the highest-rate setting among the segments that pass, decoded
    with each inner code (at least 92% of the codewords on the summed frames decode to the
    calibration's all-zero codeword and at least 90% of the code frames are seen; provisional,
    pending G1), that conditions 1, 3 and 4
    allow and that is established at condition 2's minimum (section 11). Its rate is the planning
    rate scaled by the share of the segment's codewords decoded, so worse measurements never give
    a faster setting. A setting not established, or established only on a tripod, is recommended
    only when its segment passed with margin (half the shortfall the pass allows: 96% and 95%,
    provisional, pending G1), and is labelled "measured on your device"; that holds for that
    user's recommendation only.
  - **Reading it** (`calib.Analyze` on `pipeline.Scan`, root `AnalyzeCalibration`). Every capture's
    first header must recover (`calib.Recover`), all to one size; a code frame of another segment
    than its header's is dropped. Each code frame's soft bits are summed across the captures that
    show it, adjacent captures at half weight (section 7, rule 7), gathered with the interleaver of
    each inner code, `fast`, `normal` and `robust`, and decoded once two captures have passed
    without it. The summed soft bits held, with the frame mappings, stay within the decode's 256 MB
    cap, the frame seen longest ago decoded first. The mappings, one per segment and inner code,
    count as built, 4 bytes per bit position and 8 KiB each, and stay counted (M7). Their tables
    are at most 106.0 MiB, for the plan of 8016 x 2592; within the 8K capture limit, 105.6 MiB at
    6768 x 3072; 81 MiB at 7680 x 4320, 69 MiB at 4K and 29 MiB at 1080p. The grid-cell limit of
    2,073,600 cells (section 19, "Resource limits stated") does not bind here: condition 4 caps
    a segment first, at about 1.5 million cells, and the worst plan's largest has 1.3 million.
    Counted, the worst plan's mappings are at most half the cap, leaving about 149 MiB for soft
    bits; no real plan's open frames fill that (at most 12 frames open, 81.1 MiB of soft bits at
    the worst plan; `TestRealPlansSoftRoom`), so no frame is decoded early. A frame decoded early,
    under a smaller cap in the tests, is decoded as it comes, without its captures summed; seen
    again, it is decoded again, and a codeword counts once it decodes in any (`TestAnalyzeEarly`).
    Read's memory is the cap and the vision workers' budget, both in the process figure of
    SECURITY.md section 9.5. Several recordings add up: a frame counts as seen, and a codeword as
    decoded, once any recording gives it. The camera is the recordings' lowest frame rate and bitrate
    (file size over duration), H.264 if any is, and the geometry floor of 10-bit HLG when any is
    HLG. Warnings: `ExposureTooLong`, naming the step's display rate, for a step
    whose display rate the camera films (condition 1; at the camera's own rate every capture spans
    two code frames whatever the exposure), of whose code frames fewer than 90% (the pass's share)
    were seen, and more than half of whose captures show no single code frame. A capture that
    straddles a frame change is normal, about one in five with the camera at five times the display
    rate, so a step whose frames were all seen never raises it (designer's ruling, G1: a real 59.96
    fps recording saw every frame of its 12 fps steps and was warned);
    `Clipping` when over 5% of the palette patches clip on average, `FramesDropped` when a
    recording's presentation times span over 1% more frames than it has, `Downscaled` when
    4-pixel cells fail with every code where 8-pixel cells pass at the same rate and mode with
    the camera pixels `robust` needs, and `Recompressed` (added at G1), one warning naming every
    recording that is smaller than 1920 x 1080, either way round, or whose bitrate is known and
    below 4 Mbit/s, half of section 11's lowest assumed recording bitrate (1080p30 at 8 Mbit/s
    HEVC), so that a phone's own 1080p30 file at 6 to 8 Mbit/s does not warn: "this may be a
    re-compressed copy; if so, copy the original file from the phone"; and `Moire` (added in M5)
    when the stripes stripe cancellation removed (section 10, step 6; `pipeline.Capture.Stripe`)
    average over 0.04 of the black-to-white span over the located captures (`calib.MoireWarn`),
    advising the user to move the phone a little closer or further, or tilt it, and record again.
    The threshold is simulator-derived and not established: on `handheld` captures with the
    preset's own fringes measure about 0.012, and fringes of amplitude 16, where decoding without
    cancellation starts to fail, about 0.05. It is not checked on real footage, and moire is
    accepted on the simulator only (section 19). The
    warnings also ride on a `CalibrationError` (`Warnings`), and its guidance ends with them, so
    that a step's failure shows what may explain it in the final output. `calibrate read` prints
    each recording's size, frame rate and bitrate first (`Recommendation.Recordings`, added at G1;
    a summary field, so in the JSON summary as well), then the recommended command and settings,
    the label, and one summary field per step with each protection level's share of codewords
    decoded, labelled "passed with margin" or "passed", either followed by "not established" when
    the setting is not established at the camera pixels per cell measured (M5: the margin is shown
    whether or not the setting is established, so that two steps that decoded 100% read alike but
    for that); the events schema is unchanged. When it can recommend
    nothing it returns a `CalibrationError`: no code (film the whole screen) or no header read (film
    closer), exit 3; a transfer, or headers of more than one size (decode it with `qrvt decode`),
    exit 1; no step passed (film again or, if it is a transfer, decode it), exit 3.
  - **The best established step.** Beside the recommendation, read reports the fastest step
    established in general that passed and is feasible (`Recommendation.BestEstablished`); when
    the recommendation is measured on the user's device, `calibrate read` prints both ("fastest
    setting established in general: ..."). Whether a first calibration should recommend a
    measured setting such as colour `fast` from one recording is the owner's question, settled
    at G1; until then the output shows both.
  - **The geometry floor is a hard limit** (designer's ruling, M4's exit). "Measured on your
    device" may lift a setting past the mode-and-code minimum, or past "not established", but
    never below the camera's geometry floor, nor past conditions 1, 3 or 4. Read applies 4.0, or
    4.4 for a 10-bit HLG recording: it cannot tell a `budget-android` camera, whose 3.6 is a
    planning figure of section 11 only. The floor is about locating the code under hand
    movement, which one 4-second segment cannot establish. A sub-floor step that passes with
    margin is still listed among the steps, never recommended (on `budget-android` it would have
    gained 3%: black and white `robust` on 4-pixel cells at 3.06 camera pixels per cell).
  - **M4's exit criterion** (`TestCalibrationRecommends`): on each simulated device filming the
    1920 x 1080 video, the best established step is within one step of section 11's setting for
    that camera, and the recommendation, measured or not, decodes a transfer end to end.
  - **`decode` given the calibration video**, or a recording of it, falls short as any
    recording without a descriptor does (exit 3); `NotEnoughDataError.Calibration` is set when
    the headers it read (the first of up to 16 captures, `pipeline.ShortError.Headers`) all
    recover to one size, and the guidance says to measure it with `qrvt calibrate read`. `inspect`
    does the same. Decode's behaviour on transfers is unchanged.

## 14. Architecture

```
qrvt (module root)   Public API
cmd/qrvt             main only
internal/cli         cobra commands and flags; ui/ holds dashboard, plain and NDJSON renderers
internal/payload     manifest, tar, compression, age, keys and signing, stream format, safe extraction
internal/fec         interfaces, block plan, transmission order
internal/fec/ldpc    inner code
internal/fec/conv    header code: convolutional encoder and Viterbi decoder
internal/fec/rs      Reed-Solomon codec, disk-backed shard store
internal/frame       layout geometry, header and descriptor wire formats, bits-to-cells mapping
internal/modem       constellations, bit mapping, soft bits
internal/render      code frame to image planes
internal/vision      detector, rectifier, sampler, equaliser, phase estimator
internal/video       ffwasm, ffsys and rawvid backends
internal/channel     simulated camera and metrics
internal/pipeline    orchestration, worker pools, soft-bit store
internal/calib       calibration video, analysis, recommendation
tools/dev            task runner behind the scripts
```

Only the root package is public. It is named `qrvt` although the module path ends in `qrvideotransfer`;
that is intended. Its surface:

```go
package qrvt

func Encode(ctx context.Context, o EncodeOptions) (*EncodeReport, error)
func Decode(ctx context.Context, o DecodeOptions) (*DecodeReport, error)
func CalibrationVideo(ctx context.Context, o CalibrationOptions) error
func AnalyzeCalibration(ctx context.Context, o AnalyzeOptions) (*Recommendation, error)
func Inspect(ctx context.Context, o InspectOptions) (*StreamInfo, error)
func GenerateKey() (public, private []byte, err error)

type Profile struct {
    Width, Height int        // video pixels
    Cell          int        // 4, 8, 12 or 16
    FPS           int
    Modulation    Modulation // Gray4, Gray2, RGB8; Gray8 is not in version 1: refused with ErrNotImplemented
    Protection    Protection // Fast, Normal, Robust
    ParityPercent int        // 5..100
}

type EncodeOptions struct {
    Inputs      []string
    Output      string
    Profile     Profile
    Compression Compression            // CompressAuto, CompressZstd, CompressXZ, CompressNone
    Passphrase  func() (string, error) // nil: no encryption
    SignKey     []byte                 // nil: unsigned
    DryRun      bool
    Backend     string                 // "embedded", "system" or a path
    Workers     int
    TempDir     string
    Progress    func(Event)            // called from one goroutine; nil allowed
}

type DecodeOptions struct {
    Recordings       []string
    OutputDir        string
    StateDir         string   // not in version 1: refused with ErrNotImplemented unless ""
    Passphrase       func() (string, error)
    VerifyKeys       [][]byte // non-empty: the transfer must be signed by one of these
    MaxSize          int64
    MaxEntries       int      // manifest entries that may be unpacked (flag --max-entries); 0: DefaultMaxEntries (100,000) and DefaultMaxManifestBytes (6,710,886); N: N x 64 MiB / 1,000,000 bytes of manifest, rounded down; at most 1,000,000 and 64 MiB
    Overwrite        bool
    Report           string   // optional path for a JSON report; not inside OutputDir, not an existing file unless Overwrite (M7: ErrReportPath)
    Backend          string
    UnsandboxedHEVC  bool     // opt-in pure-Go HEVC decoding outside the sandbox
    Workers          int
    Progress         func(Event)
}

type Event struct {
    Time        time.Time
    Stage       Stage     // StagePack, StageProtect, StageRender, StageEncodeVideo, StageDecodeVideo, StageDemodulate, StageRepair, StageVerify, StageUnpack
    Kind        EventKind // KindStarted, KindProgress, KindFinished, KindStats, KindWarning
    Done, Total int64
    Unit        Unit      // UnitBytes, UnitFrames, UnitBlocks
    Stats       *Stats    // captures, frames seen and total, clean fraction, raw bit error rate, codewords ok, blocks ready
    Warn        *Warning  // code and text: ExposureTooLong, Clipping, FramesDropped, ...
}
```

Errors are typed so a caller can act on them: not enough data (with the shortfall per block), wrong
passphrase, bad or missing signature, unsafe archive, limit exceeded, unsupported version.

**M7, security review 5 (additive, and one ruled behaviour change).** A limit of the video engine
(SECURITY.md section 5) is a `*LimitError` too: its name, the value rounded up and the limit rounded
down, no `Flag`, and the engine's `video.LimitError` wrapped (an unexported field and `Unwrap`), whose
message it keeps; before, it was returned as the engine's own error. The new sentinel
`ErrReportPath` is wrapped by the refusal of a report path; since M8 the refusal of a path that names
no file also wraps the internal resolver's `payload.ErrNotAFileName`, its text unchanged (additive,
designer's ruling). **Behaviour change, ruled by the
designer:** `Decode` refuses a `Report` path inside `OutputDir` (resolved as the kernel resolves it,
symbolic links followed before `..` is applied: `payload.ResolveBeside`), an existing folder, an
existing file unless `Overwrite` is set, or a base name of `.` or `..` or a trailing separator,
before any work and again when it writes the report, which it creates exclusively or, with
`Overwrite`, renames over the old file, at the resolved path. A `Report` path whose folder does not
exist is refused the same way, before any decoding (the re-review's N1, a small behaviour change:
before, `Decode` decoded and the write failed afterwards, and `missing/../r.json` was written as
`r.json`). Before, it wrote the report over whatever was there after
extraction, which could replace a decoded, hash-checked file. A refusal at write time comes after the
files were placed; they stay. A recording whose video codec is not H.264 or HEVC is an
`*UnsupportedCodecError` (additive; `Codec`, the name the probe reported, and the engine's
`video.UnsupportedCodecError` wrapped, so it is still `video.ErrUnsupported`; build it with keyed
fields), from `Decode`, `Inspect` and `AnalyzeCalibration`.

Key internal interfaces. The signatures below fix the shape. The field lists of the types they name are
written in milestone M0 and may still grow, by the orchestrator's decision only, until the end of M2;
after that they are frozen.

```go
// internal/fec
type InnerCode interface {
    ID() uint8
    ShardSize() int                  // bytes
    N() int                          // sent bits
    Encode(dst []byte, shard []byte) // appends CRC, shortens, packs bits
    Decode(shard []byte, llr []int8) (iters int, ok bool)
}
func Shape(streamLen int64, shardSize int) (blocks, k int, err error) // FORMAT.md section 11
func DefaultM(k, parityPercent int) int
type Plan struct{ Blocks, K, M, ShardSize int; Packets int64; Seed uint32 } // and an unexported cache of the shard order
func NewPlan(streamLen int64, shardSize, m int, seed uint32) (Plan, error)
func (p Plan) Locate(packet int64) (block, shard int)
func (p Plan) Frames(codewordsPerFrame int) int
func (p Plan) CheckFrames(codewordsPerFrame int) (int, error) // Frames, or an error above MaxFrames
type ShardStore interface {
    Put(block, shard int, b []byte) error
    Get(block, shard int, b []byte) (bool, error)
    Have(block int) int
    Close() error
}

// internal/frame
func HeaderSlot(copy, i, r int) PointF // fractions of the finder rectangle; needs no grid
func PalettePatch(copy, k int) RectF   // likewise
func NewLayout(gridX, gridY int) (*Layout, error)
func (l *Layout) DataCells() []Cell
func (l *Layout) Anchors() []Anchor
func (h Header) Encode() [236]bool
func DecodeHeader(soft []int8) (Header, bool)
func NewMapping(h Header) (*Mapping, error)                 // FORMAT.md section 9
func (m *Mapping) CodewordsPerFrame() int
func (m *Mapping) Position(frame uint32, codeword, bit int) int
func (m *Mapping) ScrambleBit(frame uint32, position int) uint8

// internal/modem
type Modem interface {
    ID() uint8
    BitsPerCell() int
    Planes() PlaneMask
    Map(symbol uint8) Sample
    LLR(dst []int8, obs Obs, st *LocalStats, weight float32)
}

// internal/vision
type Detector interface { Detect(f *video.Frame, prev *Quad) (Quad, bool) }
type HeaderReader interface { Read(f *video.Frame, q Quad) ([]frame.Header, bool) } // one per distinct frame index seen
type Rectifier interface { Fit(f *video.Frame, q Quad, l *frame.Layout) (*Mesh, []AnchorObs, error) }
type Sampler interface { Sample(dst []modem.Obs, f *video.Frame, m *Mesh, cells []frame.Cell) }
type Equaliser interface { Fit(obs []modem.Obs, palette []modem.Obs, l *frame.Layout, a []AnchorObs) *Field }
type PhaseEstimator interface { Estimate(a []AnchorObs, l *frame.Layout) PhaseField }

// internal/video
type Frame struct {
    W, H      int
    Y, Cb, Cr []uint16 // 8- or 10-bit samples; Cb and Cr nil for brightness-only
    Bits      uint8
    Index     int
    PTS       time.Duration
}
type Encoder interface { WriteFrame(*Frame) error; Close() error }
type Decoder interface { Info() ClipInfo; Next(*Frame) error; Close() error } // io.EOF at the end
type Backend interface {
    Probe(ctx context.Context, path string) (ClipInfo, error)
    NewEncoder(ctx context.Context, path string, c EncodeConfig) (Encoder, error)
    NewDecoder(ctx context.Context, path string, c DecodeConfig) (Decoder, error)
}
```

Added beside the frozen list, which it leaves unchanged (M4):

```go
// internal/frame
func DecodeHeaderReason(soft []int8) (Header, HeaderReason) // DecodeHeader with the reason for a refusal
type HeaderError struct{ Reason HeaderReason; Header Header } // Validate's error; wraps ErrHeader
type HeaderReason uint8 // HeaderOK, HeaderLength, HeaderCRC, HeaderReserved, HeaderVersion,
                        // HeaderFrameCount, HeaderFrameIndex, HeaderModulation, HeaderInner, HeaderGrid
var ErrHeader error     // wrapped by every HeaderError
```

`DecodeHeader` is `DecodeHeaderReason` with the reason dropped. The reasons are the length, the CRC,
and Validate's checks in their order (reserved bits, version, frame count, frame index, modulation,
inner code, grid); `HeaderError`'s text names the refused value (FORMAT.md section 14).
`DecodeHeaderReason` builds no error value, so it allocates no more than `DecodeHeader` in the
detector's lens loop.

```go
// internal/vision (M4, failure diagnostics)
// Read, with the strongest refusal met when no header was read
func (SlotReader) ReadReason(f *video.Frame, q Quad) ([]frame.Header, frame.HeaderError)
// what the last Detect saw: a quad's header read, and its strongest refusal
func (d *FinderDetector) Refusal() (finders bool, reject frame.HeaderError)
```

`Read` is `ReadReason` with the refusal dropped. The strongest refusal is a `Validate` failure,
then a CRC failure, then `HeaderLength` for no soft bits (no contrast, or a quad that cannot be
sampled); the detector keeps the strongest among the quads whose header it read, and reports it
only when it located nothing. Recording it allocates nothing (`TestRefusalAllocs`); `Read`, the
lens loop and `Detect` allocated 20, 576 and 6,308 times on the test frames before and after.

What the named types carry:

| Type | Package | Carries |
| --- | --- | --- |
| `Cell`, `Anchor` | frame | Grid coordinates of a cell; of an anchor's top-left cell |
| `PointF`, `RectF` | frame | A point or rectangle as fractions of the finder-centre rectangle |
| `Header`, `Descriptor` | frame | The fields of FORMAT.md sections 6 and 10 |
| `Sample` | modem | Y', Cb, Cr code values and their bit depth |
| `PlaneMask` | modem | Which planes a modulation uses |
| `Obs` | modem | One cell's mean value per plane, and whether it is saturated |
| `LocalStats` | modem | A centre and a variance per level, for one tile |
| `Quad` | vision | Four finder centres in image coordinates, and the module size |
| `Mesh` | vision | The mapping from cell coordinates to image coordinates |
| `AnchorObs` | vision | An anchor's located corner, its black and white references, its four phase intensities |
| `Field` | vision | `LocalStats` per tile, with interpolation |
| `PhaseField` | vision | For each cell, a weight for each of the four phase values |
| `ClipInfo` | video | Codec, size, bit depth, frame rate, duration, rotation, transfer function |
| `EncodeConfig`, `DecodeConfig` | video | Size, rate, quantiser, bit depth, and a bitrate (M3, for the simulated recorder only; 0 keeps the constant quantiser, and the public API does not reach it; refused with a quantiser and by the raw-frame backend; its MP4 is written like the display video's, without an edit list, since the recorder uses no B-frames, section 15); time slice and brightness-only for decoding |
| `StreamInfo`, reports, `Stats`, `Warning` | root | What `inspect`, `--report` and the dashboard show |

**GUI readiness** rests on three rules. The core does no terminal I/O and never exits the process. All
progress is typed events delivered to a callback. Cancellation is by `context`. A Go GUI links the root
package directly; any other GUI runs the binary with `--json` and reads events. One exception, by
design: `func EngineWorker()` must be the first call in every host's `main`. In an ordinary process it
returns at once, having enabled engine worker processes (section 12); in a process started as a worker
it runs that worker's job and exits the process. A host that does not call it still works, with the
engine in process and slower, and decodes report a warning.

**Concurrency rule.** Workers share no mutable state. Each owns its engine instance and buffers, and
passes results through channels to a single goroutine that owns the accumulators and stores.

## 15. Testing

- **Test first.** Each task lands as a commit of failing tests followed by a commit that makes them pass.
- **Coverage.** At least 95% of statements in every package, enforced on each pull request. Excluded:
  `cmd/qrvt/main.go`, generated tables, `tools/` and `spikes/`. Runs of a coverage-instrumented binary
  count.
- **Golden vectors** freeze the format; see FORMAT.md section 13.
- **Fuzzing and hostile inputs**: SECURITY.md.
- **Real recordings**, on the owner's machine only: the real-device harness, `go run ./tools/dev
  realdevice`, decodes each transfer and reads each calibration a local manifest lists and checks
  them against their expected outcomes (section 17); the S2 pattern checks, `QRVT_RECORDINGS=<dir>
  go test -tags realdevice ./internal/pipeline ./internal/video`.
- **Calibration (M4).** `TestCalibrationRecommends` (root, long only) makes the 1920 x 1080
  calibration video with the embedded engine and films it with each preset's own camera, segment
  by segment through one loop, through a test video backend that simulates each capture as the
  read asks for it (no 4K recording is stored; the stand-in recorder's bitrate is the preset's,
  given by a sparse placeholder file; budget-android records with x264 at its 17 Mbit/s). Its
  literals are section 11's settings, written by hand: 30 fps, 4-pixel cells, four greys
  `normal` for `ideal`, `tripod`, `handheld` and `iphone-hdr`; 12 fps, 8-pixel cells, four greys
  `normal` for `budget-android` (note b); `harsh` logged only. The whole matrix runs only with
  `QRVT_CAL_MATRIX=1` (section 17). Failure guidance is asserted end
  to end by `internal/cli`'s `TestFailureGuidanceEndToEnd` (long only), one recording per class
  decoded through the command line and the root API.

### Simulated camera

`internal/channel` is a chain of pure functions, each with explicit parameters and a seed:

1. **Display**: real or stand-in H.264, player scaling, gamma, black level, panel response, backlight
   flicker, scan-out timing, optional sub-pixel structure.
2. **Timing**: camera frame rate, jitter, exposure, rolling readout, dropped frames, a freeze at the seam.
3. **Geometry**: pose, hand-shake random walk, rolling-shutter shear, radial distortion.
4. **Optics**: defocus and motion blur, vignetting, veiling and specular glare.
5. **Sensor and processing**: white balance, colour matrix, tone curve, interference fringes, noise,
   sharpening, colour noise reduction, clipping, 4:2:0. Fringes are applied here rather than in the
   optics because their amplitude is given in code values.
6. **Recorder codec**: in integration tests, x264 through the embedded engine (the engine has no HEVC
   encoder) at the bitrates below, which are the HEVC figures of section 11 times 1.4; in unit tests, a
   pure-Go quantiser stand-in. x264 stands in for the phone's HEVC recorder: an approximation of a
   real phone, not a measurement of one. As built (M3): `video.EncodeConfig.Bitrate` selects x264's
   defaults at `veryfast`, a GOP of one second at the camera's rate, single-pass average bitrate
   capped at the bitrate with a two-second buffer, BT.709 tags, High 10 for 10-bit captures
   (`TestRoundTripMatrixX264`), except two settings: no lookahead and no B-frames
   (`rc-lookahead=0:bframes=0`). Those are forced by the engine's 512 MiB memory bound
   (SECURITY.md section 5), and were chosen before any row's result at 4K was known (designer's
   ruling, 2026-11-18): x264's defaults could not encode a 4K capture inside it. Measured at
   3840 x 2160, 30 frames at 74 Mbit/s:

   | x264 settings | 8-bit | 10-bit |
   | --- | --- | --- |
   | defaults (`veryfast`: lookahead 10, 3 B-frames) | fails at frame 13 (an allocation of 44,008,576 bytes) | fails at frame 6 (48,303,424) |
   | `rc-lookahead=5` | fails | fails |
   | `rc-lookahead=5:bframes=1` | fits | fails |
   | `rc-lookahead=10:bframes=0` | fits | fails |
   | `rc-lookahead=0:bframes=0` | fits | fits |

   Without B-frames the MP4 needs no edit list, so the recorder writes the display video's
   container; with them, and no edit list, the reader lost a clip's first frame.

The presets below are starting values chosen to bracket the simulated cases of section 4. Measurements
from steps S2 and G1 replace them. The one fitted so far is `handheld-g1`, fitted to one phone and
provisional ("Fitted to one phone", below).

| | `ideal` | `tripod` | `handheld` | `handheld-g1` | `budget-android` | `iphone-hdr` | `harsh` |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Camera | 4K60 | 4K60 | 4K60 | 4K60 | 1080p30 | 4K60, 10-bit HLG | 4K30 |
| Screen fills, of frame width | 0.90 | 0.90 | 0.80 | 0.80 | 0.80 | 0.80 | 0.70 |
| Tilt up to, degrees | 0 | 5 | 15 | 15 | 15 | 15 | 25 |
| Shake, pixels RMS per capture | 0 | 0 | 3 | 3 | 3 | 3 | 8 |
| Lens distortion k1 | 0 | 0.02 | 0.04 | 0.04 | 0.06 | 0.04 | 0.08 |
| Blur sigma, camera pixels | 0.5 | 1.0 | 1.5 | 0.8 | 1.5 | 1.5 | 2.0 |
| Noise sigma, 8-bit code values | 0 | 2 | 4 | 4 | 6 | 4 | 8 |
| Exposure / readout, ms | 1 / 0 | 4 / 8 | 8 / 8 | 8 / 8 | 16 / 25 | 8 / 8 | 16 / 25 |
| Gamma error | 0 | 0.1 | 0.2 | 0.2 | 0.2 | 0.2 | 0.3 |
| White-balance shift | 0 | 2% | 5% | 5% | 5% | 5% | 10% |
| Corner vignetting | 0 | 5% | 10% | 10% | 15% | 10% | 25% |
| Sharpening amount | 0 | 0.3 | 0.5 | 0.5 | 0.8 | 0.5 | 1.0 |
| Fringe / flicker amplitude | 0 | 0 | 2 codes / 2% | 2 codes / 2% | 2 codes / 2% | 2 codes / 2% | 6 codes / 6% |
| Glare patch, share of code area | 0 | 0 | 0 | 0 | 0 | 0 | 2% |
| Dropped captures | 0 | 0 | 0.5% | 0.5% | 1% | 0.5% | 3% |
| Recorder bitrate, Mbit/s | lossless | 74 | 74 | 74 | 17 | 74 | 32 |

The table above does not name every parameter the stages need. These complete the presets:

| | `ideal` | `tripod` | `handheld` | `handheld-g1` | `budget-android` | `iphone-hdr` | `harsh` |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Panel black, share of white | 0 | 0.1% | 0.1% | 0.1% | 0.2% | 0.1% | 0.5% |
| Panel response, ms | 0 | 4 | 4 | 4 | 4 | 4 | 8 |
| Capture-time jitter, ms RMS | 0 | 0.2 | 0.5 | 0.5 | 0.5 | 0.5 | 1 |
| Exposure gain, linear signal of display white | 1 | 0.9 | 0.9 | 0.9 | 0.9 | 0.265 | 0.9 |
| Colour matrix saturation boost | 0 | 0.1 | 0.2 | 0.2 | 0.3 | 0.2 | 0.3 |
| Colour noise reduction, share | 0 | 0.5 | 0.5 | 0.5 | 1 | 0.5 | 1 |
| Colour blur sigma, camera pixels | 0 | 0 | 0 | 4 | 0 | 0 | 0 |
| Veiling glare, share of white | 0 | 0 | 1% | 1% | 2% | 1% | 3% |

How the parameters are read, and the values every preset shares:

- *Display.* The panel has the video's size unless set otherwise; the player scales bilinearly to fit,
  with black bars. Panel drive is 8-bit; light is black + (1 - black) V^(2.4 + gamma error). The panel
  refreshes in 1/60 s, top to bottom unless a scan rotation of 90, 180 or 270 degrees makes it run
  right to left, bottom to top or left to right (0 in every preset); a pixel's change is a linear
  ramp over the response time. Player tearing is not modelled. The backlight flickers at 240 Hz with
  the given relative amplitude. Sub-pixel stripes are off unless a test turns them on. The player may
  hold the last frame longer at the seam; every preset sets 0.
- *Timing.* A drop starts with the given probability per capture and loses one capture (bursts are a
  parameter, 1 in every preset). The readout is the time over which the rows' exposures start: row
  *y* of *H* (centre *y* + 0.5) starts at start + ((y + 0.5) / H) readout and is exposed for the
  exposure time. Capture-time jitter is Gaussian, clipped at 4 times its RMS.
- *Geometry.* A pinhole camera with focal length W / 1.4 pixels (70.0 degrees across) looks at
  the screen from the distance at which the untilted screen fills the given share of the frame width.
  The screen is tilted by an angle drawn uniformly up to the maximum, about an axis in its plane at a
  uniform direction; in-plane roll and mirroring are parameters, 0 in every preset. Shake is a random
  walk with one step per camera frame, steps of the given RMS in pixels (split evenly between x and
  y), pulled back by a factor 0.95 per step, plus a rotation whose steps move the frame's edge by
  about half as much; the pose is linear between steps, so a moving camera shears the rows of a
  rolling shutter. Distortion maps a capture point p, relative to the centre in units of half the
  frame width, to the pinhole point p (1 + k1 |p|^2 + k2 |p|^4); positive k1 is barrel. The presets
  have k2 = 0. The tests' moustache variant (k1 = -0.05, k2 = +0.05: -1.2% at r = 0.7, +2.1% in a
  16:9 corner) is a plausible corrected phone lens; the S2 recordings motivated adding the term,
  and the simulator stays uncalibrated.
- *Optics.* Defocus is a Gaussian; motion during the exposure widens it along x and y by the motion's
  length over the square root of 12. Corner vignetting falls off with the squared distance from the
  centre. Veiling glare is added light; the specular patch is a disc at 1.5 times white, at a random
  place on the code, with a smooth edge out to 1.25 times its radius.
- *Sensor.* Display white gives the exposure gain as linear signal, clipped at 1. White balance
  multiplies red by 1 + s and blue by 1 - s. The tone curve is gamma 1/2.4 into BT.709 limited range,
  or for `iphone-hdr` the BT.2087 BT.709-to-BT.2020 primaries matrix in linear light, then the
  BT.2100 HLG curve into 10-bit BT.2020 limited range. Fringes are a plane wave with a random period
  of 8 to 32 pixels and random direction. Noise is Gaussian (exact, tails included) and independent
  per colour channel. Noise sigma and fringe amplitude are in 8-bit full-range units of each R'G'B'
  channel, added after the tone curve; in limited-range brightness codes they come to about 0.64 and
  0.86 times the table's value (219/255 times the length of the BT.709 luma weights for independent
  noise, 219/255 for fringes, which are equal in the three channels). For 10-bit output they scale
  by 4. Sharpening is an unsharp mask of brightness against a 3 x 3 binomial blur;
  colour noise reduction mixes the 4:2:0 colour planes with a 5 x 5 binomial blur of themselves.
  Colour blur, after it, is a Gaussian of the given sigma in camera pixels, 0 to 20 (0 is none;
  half that in colour samples), on the colour planes alone. It is an effective, lumped term for
  the camera's colour resolution being below its brightness resolution, covering demosaicing,
  4:2:0 and the recorder's colour compression together; it is fitted, not a measured optical blur,
  and its sigma is not a literal lens or sensor property. Every preset but `handheld-g1` sets 0.
- *Recorder stand-in.* 8 x 8 DCT blocks with a uniform step of 3 / *b* code values, where *b* is the
  bitrate in bits per camera pixel per frame; the step is about 20 for `tripod`, 11 for
  `budget-android` and 23 for `harsh`. It is not calibrated against x264; it only lets unit tests exercise a lossy recorder.

**Fitted to one phone (`handheld-g1`): fitted to one phone, handheld (G1); provisional.** It is
`handheld` with blur 0.8 instead of 1.5 and colour blur 4 instead of 0, and everything else equal
(colour blur from M5's colour diagnosis, below). `handheld` itself is unchanged,
and so is everything measured on it: section 11's minima under its sigma 1.5, the radiometry
references, the yield floors and the glare and stripe margins (designer's ruling, M5).
- *Method.* Simulated calibration of Phone A's plan, its 3200 x 2000 display filmed by a 3840 x
  2160 camera at 60 fps, read by `calibrate read`'s analysis (`internal/calib`'s
  `TestHandheldFitsPhoneA`, long only, about 4 minutes). The screen fills 0.708 of the frame
  width, so that 8-pixel cells give Phone A's 6.8 camera pixels per cell untilted (measured 3.3,
  6.6 and 13.2 on 4-, 8- and 16-pixel cells). That is the user's distance, not the camera's, so
  the preset keeps the fill of 0.80. Each segment shows 6 code frames, filmed for its real share
  of the camera's captures (60 / rate per frame), with the stand-in recorder. Each step's pass or
  fail is the analysis's own (at least 92% of codewords and 90% of frames).
- *Steps fitted.* The 12 and 30 fps steps: 15 segments, each decoded with `fast`, `normal` and
  `robust`, 45 steps. Two exclusions:
  - the 12 fps, 4-pixel, black-and-white step, because the recording began during it (17 of 48
    frames seen, every codeword of those decoded);
  - every 60 fps step, because the simulator's camera at 60 fps is locked to the display, while
    the real camera ran at 59.96 fps and drifted against it; condition 1 does not hold there
    either.
- *Tolerance, fixed before the sweep.* At most 4 of the 45 fitted steps may pass in one and fail
  in the other, each one recorded as a mismatch.
- *The one sweep, run once* (`TestHandheldFitSweep`, long only, `QRVT_FIT_SWEEP=1`, 41 minutes).
  Blur and colour noise reduction (0.5 and 1) were varied, the rest kept as `handheld`. The point
  with the fewest differing steps wins; a tie goes to the larger blur, then the smaller noise
  reduction. Colour noise reduction changed no step's outcome:

  | Blur | 1.5 (`handheld`) | 1.2 | 1.0 | 0.8 | 0.6 |
  | --- | --- | --- | --- | --- | --- |
  | Fitted steps differing | 10 | 6 | 6 | 4 | 5 |

  Chosen: blur 0.8, colour noise reduction 0.5.
- *How the chosen point compares.* Every fitted brightness step agrees. Four greys on 4-pixel
  cells (3.3): `fast` fails, and `normal` and `robust` pass (real: `fast` 29% and 0%, `normal` 100%
  and 93%). At 1.5 `normal` and `robust` failed there, and four greys `fast` failed on 8-pixel
  cells (88% and 70%, where the phone decoded 100% and 99%).
- *The 4 mismatches, at blur 0.8 alone.* Colour `fast` and `normal` on 8-pixel cells (6.8), at 12
  and 30 fps: the simulator decoded 100%, where the phone decoded `fast` 0% and `normal` 61% and
  17%. They used the whole tolerance. M5's colour diagnosis removed them (below).
- *Colour blur, from M5's colour diagnosis.* One diagnosis pass read the real recording's colour
  steps and the same steps simulated through the same vision code, stage by stage (section 19,
  "Real colour fails where the simulator passes"). They diverged at the cell-scale colour swing:
  the share of a cell's nominal colour difference that its observation keeps. On 8-pixel cells
  (6.8) the phone kept 0.36 (Cb 0.376 and 0.364, Cr 0.349 and 0.343, at 12 and 30 fps), the
  simulator 0.79; on 16-pixel cells (13.7) 0.80 and 0.96. Brightness kept 0.71 and 0.90. A
  Gaussian softening of colour alone of sigma about 3 camera pixels predicts both ratios. The
  parameter added for it, colour blur, is that Gaussian on the 4:2:0 colour planes: an effective,
  lumped term for the camera's colour resolution being below its brightness resolution
  (demosaicing, 4:2:0 and the recorder's colour compression together), fitted to one phone and not
  a measured optical blur. Its sigma of 4 camera pixels is not a literal lens or sensor property.
  One sweep, fixed before it ran and run once (`TestColourBlurSweep`, long only,
  `QRVT_COLOUR_SWEEP=1`, about 19 minutes), varied it on `handheld-g1` with everything else
  unchanged. The point with the fewest
  differing steps wins; a tie goes to the smaller blur. The tolerance stayed at 4 of 45:

  | Colour blur, camera pixels | 0 (blur 0.8 alone) | 2 | 3 | 4 |
  | --- | --- | --- | --- | --- |
  | Fitted steps differing | 4 | 4 | 2 | 0 |

  Chosen: 4, the edge of the sweep; larger values were not tried. Colour on 8-pixel cells now decodes `fast` 0%, `normal` 43%
  and 33% and `robust` 100% at 12 and 30 fps (the phone: 0%, 61% and 17%, 100%), and colour on
  16-pixel cells still passes. No other step's outcome changed. At 4 the simulator keeps 0.26 of
  the colour swing at 6.6 and 0.66 at 13.2, less than the phone's 0.36 and 0.80, but 8.2% of the
  raw colour bits are wrong at 6.6, as on the phone (7.8% and 8.3%): the phone also loses
  brightness swing on colour cells (0.71 against 0.79 on four greys), which colour blur does not
  model. Fitted to one phone, like the rest of the preset.
- *60 fps, not fitted.* On 8-pixel cells the simulator fails every protection, as the phone did.
  On 16-pixel cells it fails four greys and colour, which the phone passed (section 19).

| Impairment | Asserted property |
| --- | --- |
| Perspective to 25 degrees, lens distortion, rolling shear | Cell-centre error at most 0.15 cell RMS; finders found in at least 99.9% of 1,000 random poses; the header read in at least 99.5% of captures on `handheld` |
| Blur, noise, recorder quantiser | Raw bit error rate never rises as a parameter improves by more than counting noise, and stays within 10% of reference values stored at the M3 exit (2026-11-19); the M2 stages are unchanged since M2 merged. A rise fails when the better point's rate exceeds the worse one's by more than twice the standard deviation of the difference, each error count taken as Poisson, between any two points of a sweep. Measured at true positions on the radiometry bench (render, simulator, the bench's sampler, phase field, equaliser, `SoftBits`): four greys, 212 x 120 grid, 1600 x 900 camera, 4 captures per point, on `tripod` and `handheld`, sweeping blur 3 to 0.5, noise 16 to 0 and the stand-in quantiser step 60 to 0 (lossless). **Long only:** both properties, all 36 points against `internal/vision/testdata/rawber.json` (`TestRawBERSweeps`). **Always on:** a regression check only, `tripod`'s own point filmed for one capture within 10% of its own stored one-capture count (`TestRawBERReference`, 64 errors in 30,456 bits); it asserts no monotonicity. The references are integer counts of wrong and credited bits, the 4-capture ones identical at the last M2 merge (973c897), where the only non-test changes since to the stages measured are the simulator's k2 lens term, inactive at k2 = 0. Every stored point has at least 64 errors, so the 10% band also covers the few bits by which arm64's fused multiply-adds may change a count. Black and white (Gray2) is excluded: 0 or 1 errors at most points. Reversals measured, within counting noise: `handheld` noise 4, 2 and 0 give 0.06903, 0.06940 and 0.06952; with one capture per point there are more (`tripod` noise 2 to 0 and step 10 to 0, `handheld` noise 8 to 0 and step 20 to 10), so each point uses four. |
| Gamma, white balance, tone curve, vignetting | Confidence is honest: with soft bits grouped into ten buckets by stated confidence, the observed error rate of every bucket holding at least 10,000 bits is at most twice the stated rate. A bucket passes when its error count is consistent, at the 0.1% level of a Poisson test, with that rate; in the tables pooled over the variants, wherever at least 100 errors are expected, the observed rate itself must also be at most twice the stated one. Credited cells that are wholly one frame and those that hold some of another are also pooled and judged apart, so that errors in opposite directions cannot cancel. Only overconfidence is asserted: by the designer's ruling of 2026-11-15 no lower edge is asserted anywhere, at true positions or through the pipeline, and underconfidence is logged. Met in M2 on `tripod` and `handheld` for Gray4, Gray2 and RGB8 under gamma error +-0.3, white balance +-0.10 and vignetting 0.25, each case alone and pooled, at true cell positions; and through the geometry pipeline (detector, mesh fitter and sampler; Gray4, 480 x 270 grid, 4K cameras; the preset and two variants, gamma error +0.3 and white balance -0.10, in CI, the preset and five variants in the long version). The one exception is `tripod`'s partly mixed cells, bounded at 12 times (through the pipeline, pooled bucket 1: 9.76 times for the partly mixed cells and 8.69 for the whole table at CI size, 11.08 and 10.25 in the long version, a margin of only 1.08; an open residual for S2, section 10 step 7). Underconfidence measured in the long versions (480 x 270 grid, 4K cameras): `handheld` down to 0.13 times the stated rate (Gray4 pooled bucket 2: 31 errors where 239 are expected; RGB8 down to 0.10 times in one case), `tripod`'s clean cells down to 0.035 times (Gray4 pooled bucket 1: 4 errors where 115 are expected), and through the pipeline `handheld` down to 0.02 times. On clean captures the soft bits are therefore several times more cautious than the measured error rate justifies, which costs capacity: the LDPC decoder is given less confidence than it could use. Calibrating it is a likely gain to look for in the S2 analysis, where real noise replaces the simulator's |
| Moire fringes, flicker bands | Decoding succeeds with stripe cancellation on at an amplitude where it fails with it off. Met in M2: on `handheld`, Gray4 with `normal`, at fringe amplitude 24 every codeword decodes with it on and none with it off, for three fringe periods and directions. On `handheld-g1` amplitude 24 decodes with it off too (section 19), so M5 asserts it there at 32: with it on 29 of 29 codewords, with it off 0 (CI: one recording of 2 captures; the long version films three of 6, and the other two seeds at 2 captures gave 1 and 4 with it off). `calibrate read`'s `Moire` warning: the stripe measure is under 0.02 on `handheld`'s own fringes and over 0.06 at 24 (`TestStripeMeasure`), a striped capture carries it through `pipeline.Scan` (`TestScanCaptures`), and a filmed calibration with fringes of 24 warns where the same without fringes does not (`TestAnalyzeFilmedMoire`, `TestAnalyzeFilmed`). Accepted on the simulator only; not verified on real footage |
| Frame mixing, any boundary direction | No soft bit is ever credited to the wrong code frame; every credited cell's true weight is at least 0.80; per preset, the share of truly clean cells (true weight at least 0.92) that are credited is at least its measured value less 0.02 and never under 0.96 (M2, CI and long version: `tripod` 0.9843 and 0.9863, floors 0.964 and 0.966; `handheld` 0.9930 and 0.9904, floors 0.973 and 0.970); as a regression check, the phase weight error is at most 0.09 at cells interpolated between four observed anchors and 0.16 beyond the outermost anchors and beside the finders. CI runs `handheld` with the panel scanning left to right at roll 60, which reaches 0.082 inner error; the smallest credited true weight, 0.802, and the pocket error closest to its bound, 0.149 against 0.16 (the tightest margin), occur only in the long run. The cost of this accepted phase accuracy is the clean-cell yield: of the cells that truly show one frame (weight at least 0.92), 0.99 are credited on `handheld` (0.9930 CI, 0.9904 long) and 0.986 on `tripod` (0.9843 CI, 0.9863 long); the designer accepted it on 2026-11-15. These replace "phase weight error at most 0.05" by the owner's decision of 2026-11-15, after five estimators were measured on `tripod` and `handheld` (largest error, inner / pockets): weights divided by the anchor's white with bilinear interpolation and nearest-neighbour fill, 0.13 / 0.44 on a 212 x 120 grid; the same with linear prediction of missing anchors, 0.07 / 0.15 on the 480 x 270 grid with 4K cameras; bicubic Catmull-Rom interpolation, no gain and worse at a sharp ramp's kinks; weights divided by the quadrants' own total, as built, 0.082 / 0.149; a boundary model fitted to all anchors at once (a quadratic surface of display time and the blur of exposure and panel response), 0.01-0.04 where the anchors see the blend but 0.067 / 0.15 where it lies beyond them, not adopted. None credited a cell to the wrong frame. The residual error comes from blends the anchors cannot locate (opposite scan directions, blends beyond the outermost anchors); per-cell estimation from the cells' own observations is not built, and the question is revisited in M5 only if the S2 or G1 recordings show that the cells it discards matter. Through the geometry pipeline (Gray4, 480 x 270 grid, 4K cameras; the long version all directions at rolls 0, 30 and 60, 191 captures, every one found and fitted): no wrong credit; the smallest credited true weight 0.8668 (CI) and 0.8018 (long); yield 0.9730 and 0.9864 on `tripod`, 0.9975 and 0.9894 on `handheld`, the CI `tripod` figure 0.009 above its floor of 0.964 (0.013 above 0.96); the phase weight error up to 0.058 inner and 0.139 in the pockets in CI, and 0.1105 and 0.1724 in the long version, set by `handheld` scanning left to right at roll 60, where the rectifier's anchors are less exact than the true positions. The pipeline's regression bounds are therefore 0.12 inner and 0.19 in the pockets, beside the 0.09 and 0.16 at true positions; the owner's floors (no wrong credit, credited weight at least 0.80, yield at least 0.96) are unchanged. The weight floor is met with almost no margin: 0.8018 against 0.80 in the long version, on one pose, both at true positions and through the pipeline. It passes, but not comfortably, and S2 checks it on real captures |
| Camera at twice the display rate, any phase offset | One pass succeeds for every offset. Met (2026-11-19): 96 of 96 cases decode from one pass (2F captures): black and white, four greys and colour, `normal` and `robust`, on `tripod` (4 ms exposure, 8 ms readout) and `handheld` (8 and 8), at 8 offsets spread over one display period; a 480p code at 30 fps filmed at 60 by a 1600 x 900 camera. **Long only:** the 96 cases (`TestCameraTwiceDisplay`). **Always on:** four greys `normal` on `tripod` at offset 1/8 on the smallest setting, a 480 x 480 code (120 x 120 grid, 500 bytes, F = 4) filmed at 908 x 908 (6.8 camera pixels per cell), where every offset decoded when measured |
| Camera equal to the display rate | Locked equal rates are not a supported or recommended setting: section 11's condition 1 asks for a camera at least twice the display rate, and `calibrate` (M4) recommends one. With the camera locked to the display (30 against 30 fps, 4 or 8 ms exposure, 8 ms readout), some phase offsets never decode, because every pass repeats the same frame mixing. **Always on:** a locked recording that does not decode (four greys `normal`, 500 bytes, offset 1/8, one pass) ends, through the public `Decode`, in the typed `NotEnoughDataError` and writes nothing (`TestLockedRateNotEnoughData`); the guidance sentence the command line adds to that error is asserted in `internal/cli` (`TestGuidance`, `TestDecodeFailureGuidance`, `TestFailureClasses`). The locked rate is recognised (section 13, failure guidance), so that the guidance asks for a faster camera. **Always on:** the rule's cases with stubbed captures (`internal/pipeline`'s `TestLockedRateRule`: locked, noisy, one pass, a moving clean fraction, a phase that rotates each pass, a clean one and a camera at twice the rate) and the guidance with and without the locked rate (`internal/cli`'s `TestLockedRateGuidanceText`). **Long only** (designer's ruling on the CI budget, 2026-11-20): a 480 x 480 four greys `normal` code filmed locked at 908 x 908, offset 1/8, for 2 passes ends short with `ShortError.LockedRate` set (`TestLockedRateGuidance`); a 24 fps camera against the 30 fps display (F = 12, `tripod` at 1600 x 900, 16/8 ms, 2 passes, 4 offsets) falls short and is not flagged, a 25 fps one, whose every pass repeats, is (`TestLockedRateRuleFilmed`). **Long only:** every locked case below must give the files or the not-enough-data error, never a wrong result, and every one that falls short must report the locked rate (`internal/pipeline`'s `TestLockedRateSafety`: 69 of 96 decoded and 27 did not, as measured; all 27 reported the locked rate, 2026-11-20), and the drift assertion below. Measured (2026-11-19, simulated: a 480p code at 30 fps, `tripod` timing, a 1600 x 900 camera, 8 offsets over one display period, up to 4 passes; black and white, four greys and colour alike): `normal` decodes at 5 of 8 offsets at both exposures, `robust` at 7 of 8 at 4 ms and 6 of 8 at 8 ms, each in one pass except `normal` at 8 ms and offset 7/8 in black and white and four greys (two); at the failing offsets the clean fraction stays at 0.23 to 0.73 pass after pass and the codewords decoded reach at most 0.88 of those needed after 4 passes (0.73 of all codewords: colour `normal`, 8 ms, offset 2/8, 227 of 311). A camera that drifts against the display, 29.97 against 30 fps, carries the mixed band across the code: `robust` then decodes at every offset within 8 passes (the slowest 7, colour at 8 ms; 4 in black and white, 6 in four greys, with F = 24, so a longer loop drifts further per pass), asserted as best effort, long only (`TestDriftBestEffort`: every modulation, both exposures and offsets; where the locked rate fails, the drift needs 30 to 40 captures, too many for an always-on case). `normal` decodes within 4 passes at 5 or 6 of 8 offsets, totals equal to or better than locked: the drift gains offset 2/8 except colour at 4 ms, but at 8 ms black and white and four greys `normal` lose offset 7/8, which the locked rate decoded in 2 passes (measured). With 1 ms RMS capture jitter at locked rates instead, `normal` decodes within 4 passes at 5 of 8 offsets at 4 ms and 6 of 8 at 8 ms, and `robust` within 8 passes at every offset at 4 ms but at 7 of 8 (black and white, colour) and 6 of 8 (four greys) at 8 ms; recorded, not asserted. |
| Dropped frames, bursts, mid-loop start | With parity 20, whose budget is 16.7% of frames: succeeds at 14.7% random loss; at 18.7% reports which blocks are short and writes nothing |
| Glare patches, overlays | `robust` succeeds with a patch over 20% of the code; `normal` with a patch over 5% at settings with a margin over section 11's condition 2. Measured (2026-11-19; 480p at 30 fps filmed at 60 for one pass, 4 patch positions): `robust` at 20% decodes at every position in black and white, four greys and colour on `tripod` and `handheld` at 1600 x 900; `normal` at 5% decodes at every position for every modulation on `tripod` (6.8 camera pixels per cell) and for black and white and colour on `handheld` (6.0), but four greys `normal` on `handheld` at 6.0, condition 2's minimum, where it decodes without the patch, is short, where it fails, by 4 to 54 of the 259 shards needed (0.79 to 0.98 of them) over six transfers; at 6.0 it decoded at 0 of 4 patch positions in four of them and at 1 of 4 in two, since the transfer's bytes then varied from run to run with the files' modification times, which the manifest records (the tests now fix them: that transfer decodes at position 2 and is short by 16, 24 and 28 at the others); at 6.4 it decodes at all four, so it is asserted there. **Always on:** four greys `normal` at 6.4 on `handheld` with a 5% patch, one patch position, 500 bytes, on the measured 212 x 120 grid (`TestGlareDecode`). **Long only:** every case above at 4 positions, `robust` at 20% included. These margins were measured on the 212 x 120 grid and do not carry over to the smallest grids: on a 120 x 120 grid (a 480 x 480 code, 500 bytes) four greys `normal` with a 5% patch at 6.4 (960 x 960) and `robust` with 20% (900 x 900) each decoded at 3 of 4 patch positions (measured, not asserted). The patch is the same share of the code there, but the cells the glare rule gives up around it are a fixed number of cells (section 10, step 5), a larger share of a small code: a likely cause, not traced (section 19). M2 measured the cells under a patch over 5% of the code that keep soft bits (section 10, step 5): at true positions 0% to 4.6%, bounded at 0.05; through the geometry pipeline, where the sampler's clipping flag and the equaliser's rule act together, 0.037 to 0.038 on `tripod` and 0.012 to 0.013 on `handheld`, bounded at 0.06 |
| Two partial recordings | Each alone fails; together they succeed. **Accepted on the simulator only; not verified on real footage** (G1 filmed no stopped and restarted pair, section 19). Digital, always on, under the race detector too: two recordings of 60% of a loop's frames, from either end (`TestPartialRecordingsAddUp`). Filmed (M5, `merge_test.go`; four greys `normal` at 30 fps, parity 20, filmed at 60 fps, each loop sized so that the share of frames a recording misses is the share of shards it misses; skipped under the race detector): a stopped and restarted pair, a recording of 60% of the loop and a second started 0.9 loop periods after the first stopped, mid-loop, for another 60%, each short alone, decode together in either order; a pass of another transfer passed between them is ignored, and with the first alone the error stays the same `ShortError`, naming the same blocks, the other transfer counted in `Other` (`TestMergeStopRestart`); three recordings of 40% each, from 0, 1.3 and 2.65 loop periods, each alone and each pair short, decode together in either order (`TestMergeThree`). Measured (2026-12-02). **Always on:** the pair on `handheld-g1`, a 480 x 480 code (F = 12) filmed at 1020 x 1020, each alone and together in one order: each alone 15 captures, 8 of 12 frames seen; together decoded after 25 of the 30 captures (11 frames seen); 2.8 s locally (4 CPUs). Measured, now long only at that size: the other order decoded after 27 captures (12 frames seen), and with the other transfer between them after 38 of 43. **Long only:** the other order, the other transfer and three recordings, on `handheld`, `tripod` and `handheld-g1`, an 848 x 480 code (F = 40) filmed at 1600 x 900: the pair, each alone 49 captures, 25 or 26 of 40 frames seen, decoded together after 77 to 80 of 98 captures (34 to 37 frames seen); with the other transfer between them, decoded after 118 of 139, and the first with it short at 90 captures, 25 frames; three recordings, each alone 32 or 33 captures (17 or 18 frames), each pair 65 or 66 (29 to 32 frames), decoded together after 79 to 83 of 98 or 99 (34 to 36 frames) |
| Whole system | SHA-256 round trip for every row of the matrix below; identical raw frame hashes on every platform |

Round-trip matrix. `--hdr` output is outside version 1 and does not join it.

| Preset | Video | Modes | Protection |
| --- | --- | --- | --- |
| `ideal` | 480p at 12 fps | bw, gray4, color | fast, normal, robust |
| `tripod` | 1080p at 30 fps | gray4 | fast, normal |
| `tripod` | 1080p at 30 fps | color | normal |
| `handheld` | 1080p at 30 fps | bw, gray4 | normal, robust |
| `budget-android` | 720p at 12 fps | bw | normal, robust |
| `budget-android` | 720p at 12 fps | gray4 | robust |
| `iphone-hdr` | 1080p at 30 fps | gray4 | normal |
| `harsh` | 720p at 12 fps | bw | robust |

These thresholds and this matrix are untested estimates. A cell that fails is a defect unless the
feasibility conditions of section 11 say it should not have passed, in which case it is removed with a
note in this document.

`budget-android` at 720p, four greys, `normal` was removed on 2026-11-18 as infeasible. It films 4.8
camera pixels per cell, against the 6 that section 11's condition 2 now requires, and its
recommended setting is black and white. `TestMatrixFeasible` checks every four-grey row
against that condition, at the preset's camera and, for the rows CI runs, at the short version's
camera.

`iphone-hdr` four greys `normal` is asserted in CI below the condition by design. At the short
version's 3008 x 1692 camera it films 5.0 camera pixels per cell, against the 6 required, and it
passes because the stand-in recorder gives two captures per code frame. It is the test's one
exemption (section 19). At the preset's 4K camera, 6.4, it meets the condition.

### Test videos

| Kind | Produced by | Use |
| --- | --- | --- |
| To film | `qrvt calibrate make` | Steps through every mode, density and display rate on a real screen |
| Synthetic "as filmed" | `tools/dev testvideos` (M5), from fixed inputs and seeds | One clip per simulator preset and one per single impairment, deterministic; nine are committed to `testdata/testvideos/` and the other fourteen are generated at test time (below). Every clip must decode to its payload |
| Reference | Committed once per format version: `testdata/golden/reference-v1.mp4` (96,041 bytes), generated by `tools/dev format-vectors` from fixed inputs and regenerated only while FORMAT.md changes before v1 (FORMAT.md section 13) | Every later release must still decode it: `TestReferenceVideo` decodes the committed file through the public API with the default backend, always on, and checks the file's SHA-256 and signer |

**Synthetic "as filmed" clips (M5).** Each clip films one fixed transfer: a 500-byte file of
pseudo-random bytes with a fixed modification time and mode, encoded uncompressed from a fixed
session and outer order seed to a 480 x 480 code of 4-pixel cells (120 x 120) through the public
API with the embedded engine and one worker. The display video's frames are filmed by the simulated
camera (seed fixed, output independent of the worker count) from 0.6 of a display frame into code
frame 1, so every clip also starts mid-loop, for one pass of the loop and 2 captures (three passes
on `harsh`), on a square camera, and recorded by x264 through the embedded engine as the phone's
recorder stand-in (section 15, recorder codec), at the preset's bits per camera pixel and frame
(`channel.Config.Resize`); `ideal`, whose recorder is lossless, and the impairment clips record at
`tripod`'s. The clips (`testvideos_test.go`'s `clipSpecs`; the manifest
`testdata/testvideos/manifest.json` lists each one's settings, captures, size and SHA-256):

| Clips | Settings | Committed |
| --- | --- | --- |
| `ideal`, `tripod` | four greys `normal`, 30 fps, 908 x 908 camera (6.8 camera pixels per cell) | yes |
| `handheld`, `handheld-g1` | four greys `normal`, 30 fps, 1020 x 1020 (6.8) | yes |
| `iphone-hdr` | four greys `normal`, 30 fps, 1020 x 1020, 10-bit HLG | no: 10-bit recordings are outside version 1 |
| `budget-android` | black and white `normal`, 12 fps, 1020 x 1020 (6.8) | no: 675,279 bytes |
| `harsh` | black and white `robust`, 12 fps, 1168 x 1168 (6.8), three passes | no: 1,646,454 bytes |
| `ideal` with one impairment: a mirror image, tilt to 25 degrees, a 16 ms exposure, 10% dropped captures, a glare patch over 5% of the code | four greys `normal`, 30 fps, 908 x 908 | yes |
| `ideal` with one impairment: lens k1 0.08, shake 8 pixels, a 25 ms readout, blur 1.5, noise 8, gamma error 0.3, white balance 10%, vignetting 25%, veil 3%, fringes 6 codes, flicker 6% | the same | no: the budget |

The impairments take `harsh`'s value but three: the glare patch the 5% this section asserts;
blur `handheld`'s 1.5, since at `harsh`'s 2.0 the clip falls short by 8 shards; and 10% dropped
captures, so that the clip's 10 slots lose one. **Budget** (designer's
ruling, 2026-11-30): at most 300 KB a committed clip and 2 MB in all, in decimal units. Every
clip but `budget-android`'s and `harsh`'s fits 300 KB, but all of them would not fit 2 MB
(about 190 KB each), so the committed set is the four 8-bit presets that film at 60 fps and the
impairments that exercise the decoder's own paths beyond the soft bits: 1,810,332 bytes, the
largest 234,820. The others are generated at test time. **Tests** (root package):
`TestTestVideosManifest`, always on, checks that the manifest lists exactly the clips
`clipSpecs` defines, with the same settings, that each committed clip has the size and SHA-256 the
manifest pins and nothing else is in the folder, and the two budgets with `withinBudget`, the
check `TestClipBudget` tests; `TestTestVideosDecode` decodes `handheld-g1`'s committed clip
through the public `Decode` with the default backend, always on (about 2 s), and checks the file
against the payload's SHA-256; its long version decodes every clip, generating the fourteen
others first; `TestTestVideosRegenerate`, long only, regenerates every clip, committed or not,
and compares its size and SHA-256 with the manifest's (about 100 s). `go run ./tools/dev
testvideos` rewrites the committed clips and the manifest; with `-o <folder>` it writes every
clip there instead and checks each against the manifest. The regenerated bytes were identical
across runs, at 1 and 16 worker threads on linux/amd64, and on linux/arm64 under emulation
(section 16). The bytes depend on the embedded engine's x264 and muxer, so a change to the engine
regenerates the clips, as does any change to the encoder, the simulator or the settings.

## 16. Scripts

| | macOS and Linux | Windows | Does |
| --- | --- | --- | --- |
| Setup | `scripts/setup.sh` | `scripts/setup.ps1` | Installs or verifies pinned Go from the official go.dev archive (SHA-256 pinned in the script), git through Homebrew, apt, dnf, pacman or winget, and the pinned development tools through `tools/dev install-tools`. Native ffmpeg and wasmtime (`--spike`), zig and qemu (`--cross`) are optional |
| Build | `scripts/build.sh` | `scripts/build.ps1` | Static build for the host, or all five targets |
| Test | `scripts/test.sh` | `scripts/test.ps1` | Unit and integration tests with the coverage gate; options for fuzzing, the simulator matrix and real recordings |

The setup scripts stand alone, because Go may not be installed yet: they install or verify Go itself and
then run `go run ./tools/dev install-tools`. Go comes from the go.dev release archive rather than a
package manager, because distributions lag and cannot pin a patch release; the archive's SHA-256 is
pinned in the script, and `GOTOOLCHAIN=local` stops an older Go from fetching a toolchain on its own.
With `--spike` they also install the two tools only spike S1 needs: a native ffmpeg with an HEVC encoder
(libx265, from the package manager or winget) and the wasmtime command-line runner (from its release
archive, SHA-256 pinned). With `--cross` (`-Cross` on Windows) they install what `tools/dev platforms`
needs: zig 0.17.1 from its release archive (SHA-256 pinned) and, on Linux, `qemu-user-static` from the
package manager; without root or sudo the script says that qemu is missing and goes on. They print
what they are about to install, and ask, before installing anything. Every package-manager
command (apt-get, dnf, pacman, brew, winget) has a limit, 30 minutes for an install and 5 for
`apt-get update` (`QRVT_PM_TIMEOUT` sets it in seconds, 0 for none), after which it is stopped and
the script fails, saying that a mirror may be slow or stalled; apt-get also gives up on a
connection silent for 30 s and retries a download 3 times, and the release archives' downloads
stop on a stall (curl: under 1 KiB/s for a minute, retried 3 times; PowerShell: a 300 s
timeout). The build and test scripts are thin wrappers around
`go run ./tools/dev <task>`, so that logic exists once. CI calls the same scripts on all three systems.

`install-tools` downloads golangci-lint, GoReleaser, syft (the SBOM generator) and actionlint as
release archives whose SHA-256 is pinned in `tools/dev/tools.go`, and builds go-licenses and
govulncheck, which publish no binaries, with `go install`; `-only` installs a subset. Building golangci-lint and
GoReleaser from source took 2-5 minutes per CI runner and once hung for 55 minutes; a checked download
takes seconds. Other `tools/dev` tasks: `licenses` (licence compatibility), `vulncheck` (govulncheck
over the release build), `check-workflows` (the
action-pinning and permissions policy, then actionlint), `release-snapshot` (the whole release without
publishing, then a check that every target and package format was produced; a local run must
fetch the tags first, `git fetch --tags`, so that GoReleaser sees the same tags as CI and its
`git.ignore_tags`, section 19, applies to them), `sign-windows` (called
by GoReleaser), `signing-mode` (the release workflow's signing modes, section 17), `format-vectors` (regenerates the frame vectors and the reference video, FORMAT.md
section 13), `fuzz-corpus` (builds the committed fuzz corpora, SECURITY.md section 9.1) and
`testvideos` (regenerates the committed synthetic "as filmed" clips and their
manifest, or with `-o` writes every clip to a folder; section 15, test videos). Only the long
`TestTestVideosRegenerate` compares regenerated clips with pinned hashes; the always-on tests hash
the committed files as stored, and the long decode checks the generated clips by their payload's
SHA-256 alone. Regeneration has no architecture guard: every float that reaches a clip's bytes
comes from the simulator, whose arithmetic avoids fused multiply-adds and uses its own
transcendental functions (`internal/channel`'s `dmath.go`; its golden hashes are checked on all
five runners), or from the embedded engine's WebAssembly, whose floating point is deterministic.
Checked on 2026-12-02: all 23 clips regenerated byte for byte on linux/arm64 under qemu, as on
linux/amd64. darwin/arm64 and Windows were not run.

## 17. CI and release

- **Targets.** Five: linux/amd64, linux/arm64, darwin/arm64, windows/amd64 and windows/arm64.
  **macOS Intel (darwin/amd64) is not supported** (owner's decision, 2026-12-01): no build,
  release archive, Homebrew artefact or CI runner for it. Measurements below taken on the
  macos-26-intel runner before then stay as measured.
- **Each pull request** (`ci.yml`): lint; tests on Linux and Windows for amd64 and arm64 and on
  macOS for arm64; race detector; coverage gate; vulnerability scan; static-build check for all five
  targets; release snapshot; licence-compatibility check; workflow policy and actionlint; short
  fuzz runs (10 s per target); docs build once the website exists (M8). Builds and ordinary tests
  run with `CGO_ENABLED=0`. The race detector needs cgo on most systems and does not support
  windows/arm64, so race tests run with cgo on the other four runners. Tests, the coverage gate,
  race tests and fuzzing are built with the release build tags (`RELEASE_TAGS`), so CI tests what
  ships; one amd64 runner also tests the untagged build.
  Lint runs on both builds. The setup scripts run with `--spike` on Linux, macOS and Windows runners,
  and `setup.sh` without it in Fedora and Arch Linux containers, so that every package-manager path and
  the Go download are exercised. The container images are pinned by digest and refreshed by hand at the
  start of each milestone, and Fedora's also when a new release comes out (spring and autumn); the
  checkout is mounted read-only and the containers run with `no-new-privileges`. One step runs the
  `internal/video` tests with `-tags unsandboxedhevc,noasm,nounsafe` on every runner, since only that
  tag compiles the HEVC fast path; the fuzz task adds the tag, so `FuzzFastPathNAL` is fuzzed with the
  others. Every job and every long step has a timeout. A newer push to a pull request cancels that
  pull request's older `ci` and `codeql` runs; their runs on main, and codeql's weekly runs, have a
  group of their own (the commit SHA) and are never cancelled. The workflow policy test allows
  `cancel-in-progress` only as a bare `false` or the pull-request condition, in block or flow style,
  and with the latter requires a group holding both the pull request number and the commit SHA.
  **Documents-only pull requests**: a first `changes` job lists the files a pull request changes
  against its merge base, with their status (full history fetched; renames counted as a deletion
  and an addition). If every change adds or modifies a file on an allow-list of files that no test,
  build, script, workflow or release configuration reads (`tools/dev/changes.go`: `docs/FORMAT.md`,
  `docs/IMPLEMENTATION_PROMPT.md`, the Markdown files directly in `docs/spikes/`, and the
  change-log entries in `docs/changes/<document>/`), the per-runner checks, release snapshot, setup
  scripts and short fuzzing are skipped; the workflow and licence checks and CodeQL still run.
  Every other event, every deletion, and any other changed file runs everything: code, tests,
  fixtures, golden files, build and release configuration, LICENSE, NOTICE, README,
  `docs/DESIGN.md` (whose preset tables `internal/channel`'s tests read), `docs/SECURITY.md` (whose
  section 9.1 bounds `internal/vision`'s tests read; off the list since M7's third pull request),
  and any Go file, `go.mod`, `go.sum`, `.gitattributes` or `testdata/` path wherever it sits. Only
  a pull request into the default branch can skip: a stacked one, whose base is another branch,
  runs everything, because a later retarget to main would otherwise leave its green result standing
  for code never tested. That rule alone closes the retarget hole, so the `pull_request`
  trigger keeps its default types: with `edited`, every title or body edit would cost a full run. A
  test keeps the allow-list honest by failing if a Go string literal or `//go:embed` pattern reaches
  a listed file or the spike directory, if any Go file sits under `docs/`, or if a workflow, script
  or the GoReleaser configuration names a listed path. An aggregate `ci result` job waits for every
  job and fails on any failure or cancellation, on a `code` output other than `true` or `false`, or
  on a skipped job unless `code` is `false`; it is the check to require from `ci.yml`, because a
  skipped matrix job does not report under its expanded names. The test, race and coverage tasks run
  `internal/video` on its own, after the other packages have finished, not in parallel with them:
  the worker cap and the watchdog's stop latency are properties of one process on a machine that
  other test binaries are not oversubscribing, and the package's tests assert wall-clock bounds
  (`EngineProbeTime`, stall stops) that held alone and failed on 4-vCPU runners when the other
  packages' test binaries ran beside it. CI tests them under that condition (`tools/dev`,
  `isolatedRuns`). The cost, accepted by the owner, is longer coverage and race steps on the then
  slowest runner (macos-26-intel, since dropped); the figures first given here could not be tied to
  a run that retested the packages and are dropped.
  Under the race detector `internal/vision` runs a smoke subset: every code path and goroutine
  boundary, with one or two poses or captures each and its concurrency tests in full, while its
  statistical assertions run only in the non-race test step (`raceEnabled`, `raceSize` and
  `raceSkipStatistics` in its tests); its budget under race is about 3 minutes on a developer
  machine. With it, on macos-26-intel, `internal/vision` took 125 s under race, down from 959 s, which
  had pushed the race step past its timeout. In a run that retested every package (run 43774194055,
  no cache restored) the race step took 15 min 53 s, `internal/video` 528 s and `internal/vision`
  187 s; an earlier 13 min 26 s (run 43769482359) restored cached results for `internal/fec/conv`,
  `internal/fec/rs` and `internal/modem` and is not comparable. The race tests now run as two CI
  steps, each with its own limit: every package but `internal/video`, the root package and
  `internal/pipeline` ("Race tests, other packages", `tools/dev test -race -part others`), then
  those three each alone ("Race tests, isolated packages", `-part isolated`, named so since PR #47
  moved the two end-to-end packages there), which runs even when the first step failed. Both pass
  `-count=1`: setup-go restores Go's test cache across runs, for every
  package unchanged since the cache was saved, and a cached race pass reuses one old run's luck for
  the nondeterministic tests (`internal/fec/conv`'s parallel test, `internal/fec/rs`'s subprocess
  test). That costs 0-3 minutes per run on macos-26-intel, nothing when nothing would have been
  cached. The coverage tests run as two steps in the same way, so that `internal/video` has a limit
  of its own (designer's ruling, 2026-11-19): every package but `internal/video` ("Tests with
  coverage, other packages", `tools/dev cover -part rest`, which keeps its merged profile as
  `coverage.out.rest`), then `internal/video` ("Tests with coverage gate, internal/video", `-part
  video`, which merges that profile with its own and applies the gate, so the gate and CI's
  go-test-coverage step see every package); the second runs even when the first failed. The isolated
  packages' race step and `internal/video`'s coverage step do not run alone after an earlier failure
  skipped the step before them.
  **Step limits** (designer's ruling, 2026-11-19). Each step of the `check` job has a limit of
  the larger of twice its median on the runner where that median is largest and 1.3 times the
  largest passing time on any runner, rounded up to a whole minute, and never below 5 minutes.
  **A step whose time depends on a build cache is sized from its cold case** (designer's ruling,
  M4's exit). The sample is the six passing runs of 2026-11-19 (UTC, 06:48 to 22:50): 44474815418,
  44479932125, 44581210423 (attempt 2), 44595183829, 44619325521 and 44627182924, each on all
  six runners; the two coverage parts are timed from the job logs of the step they were then
  together in. Minutes:

  | Step | Slowest median (runner) | Max, any runner | 2 x median | 1.3 x max | Limit |
  | --- | --- | --- | --- | --- | --- |
  | Coverage, other packages | 8.53 (macos-26-intel, unchanged) | 16.68 | 17.06 | 21.68 | 22 |
  | Coverage gate, `internal/video` | 3.49 (macos-26-intel) | 4.25 | 6.98 | 5.52 | 7 |
  | Tests without the release tags | 8.13 (ubuntu-24.04, its only runner) | 8.43 | 16.27 | 10.96 | 17 |
  | HEVC fast path | 3.62 (macos-26-intel) | 4.48 | 7.25 | 5.83 | 8 |
  | Race, other packages | 7.47 (macos-26-intel) | 8.95 | 14.95 | 11.63 | 20 (ruled, below) |
  | Race, isolated packages | 10.20 (macos-26-intel) | 14.58 | 20.40 | 18.96 | 21 |
  | Static build | 1.76 (ubuntu-24.04) | 2.53 (windows-2025) | 3.52 | 3.29 | 10 (cold cache, below) |
  | Lint | 1.05 (macos-26-intel) | 1.35 | 2.10 | 1.75 | 10 (cold cache, below) |
  | Vulnerability scan | 1.08 (windows-2025) | 1.20 | 2.17 | 1.56 | 5 |
  | Hostile-cost ratios | 0.63 (macos-26-intel) | 0.78 | 1.27 | 1.02 | 5 |
  | Install the linter, import rule | under 0.1 | 0.63 | | | 5 |

  The coverage step of the other packages has a sample of eight runs (M4's second pull request):
  the six above and two that ran it as a step of its own, PR #55's run 44665974408 (attempt 2)
  and main's run 44676072194 at fe7731c. On macos-26-intel they took 16.68 and 7.17 minutes
  (16.7 minutes, 03:53:23 to 04:10:04, in the first: a new largest passing time, against 13.23),
  so 1.3 times the largest gives 21.68 and the limit rose from 18 to 22, on Unix and Windows. With
  one added time below the six runs' median and one above, the eight runs' median is the six
  runs' 8.53, unchanged. **When a new largest passing time would raise a step's limit a second time, the
  step is trimmed or split instead, and the matter goes to the designer** (designer's ruling,
  2026-11-20); this step's limit has now been raised once.
  The lint and static-build figures above come from runs whose build and module caches setup-go
  restored warm. A cold cache, as after a `go.sum` change such as a Dependabot update, failed main
  at 39f440f: on macos-26-intel the static build of the six targets took 40 to 63 s each and 5.1
  minutes in all, its last binary written 40 ms before the 5-minute limit. Both limits are now
  sized for a cold cache: about 6.3 minutes for the static build on the slowest runner (63 s for
  each of six targets), times 1.3, 8.2, deliberately rounded up to 10 minutes, on Unix and
  Windows; lint, never measured cold on the runners (locally,
  pinned to 4 cores, a cold `build -all` took 61 s and a cold lint 39 s), 10 minutes as well. The
  coverage step's 20 minutes, which one slow host passed in attempt 1 of run
  44581210423 (every package about twice its usual time, section 19), became 18 + 7; that host's
  other packages took 16.3 minutes. **The job's limit** is 100 minutes: the two race steps a
  runner runs, 20 + 21, plus 58 for every other step (`tools/dev` `fixedStepsBudget`, checked by a
  test against all four race steps) make 99, rounded up to a multiple of 5 (95 from 15 + 21 + 58
  until the other packages' race step rose, below; the designer confirmed the 100). The 58 is the
  48 of the steps' rule, twice the largest median of the non-race steps on any runner,
  ubuntu-24.04's 23.6 minutes (47.2, rounded up; macos-26-intel's is 21.2, 17.8 to 28.0), plus the
  5 + 5 minutes the lint and static-build limits gained for a cold cache. The whole job on
  macos-26-intel took 38.9 minutes (median; 32.8 to 51.5), and 100 is about 2.6 times that. **Not
  covered, by design:** a host more than about 2.6 times as slow as the median job, on every step
  at once, can stay inside each step's limit and still fail at the job's 100 minutes. The 100 is
  the race pair's limits plus a median-based budget of 58 that includes the 10 cold-cache minutes;
  it is not an expected run time, and the govulncheck install step was added after the budget was
  measured. The next rise of the job's limit goes to the designer (designer's ruling, M4's exit).
  **The other packages' race step, from 15 to 20 minutes** (designer's ruling, 2026-11-30, on
  Unix and Windows). Main's push run at 7047ce1 was stopped at that step's 15 minutes on
  macos-26-intel with no test failed: `internal/payload`'s race run alone took 528 s there. The
  step's four recent times on that runner (Unix): 9m36s (main after PR #67), 11m48s (PR #67,
  attempt 2), 12m04s (PR #68) and over 15 minutes (main at 7047ce1, timed out). The rule above
  already gave 16 from the 12m04s pass (1.3 x 12.07 = 15.7); the run that timed out is a data point
  above 15, and 1.3 times that is about 20. The step has grown from 9.6 to over 15 minutes on the
  slowest runner; if it grows again, the remedy is to move the heaviest package into the isolated
  step or to trim its always-on race cost, not another raise (section 19, M8). No test was removed
  or made long-only for it.
  **macos-26-intel dropped (owner's decision, 2026-12-01).** The figures and limits above were
  derived with that runner present; no limit was changed when it left.
  **Re-derived from the five runners (M8's CI hygiene, 2026-12-08)** by the same rule, from the
  six green push runs on main 47493406017 (44f0120), 47521226449 (18f222e), 47545585672
  (71c1a35), 48075821131 (efb3e14), 48116729467 (afbb039) and 48153816134 (a5dcf31), each on all
  five runners, with step times from the API's step start and end (whole seconds). A Unix step
  and its Windows twin are one step, so "any runner" spans both. Minutes:

  | Step | Slowest median (runner) | Max, any runner | 2 x median | 1.3 x max | Limit (was) |
  | --- | --- | --- | --- | --- | --- |
  | Coverage, other packages | 8.12 (macos-26) | 9.75 (macos-26) | 16.24 | 12.68 | 17 (22) |
  | Coverage gate, `internal/video` | 3.38 (macos-26) | 3.63 | 6.76 | 4.72 | 7 (7) |
  | Tests without the release tags | 9.19 (ubuntu-24.04, its only runner) | 11.50 | 18.38 | 14.95 | 19 (17) |
  | HEVC fast path | 3.64 (macos-26) | 4.07 | 7.28 | 5.29 | 8 (8) |
  | Race, other packages | 10.32 (macos-26) | 17.97 (macos-26) | 20.64 | 23.36 | 24 (20) |
  | Race, isolated packages | 12.68 (macos-26) | 13.50 | 25.36 | 17.55 | 26 (21) |
  | Static build | 2.05 (windows-2025) | 2.45 | 4.10 | 3.19 | 10 (10, cold cache) |
  | Lint | 1.07 (windows-11-arm) | 1.22 | 2.14 | 1.59 | 10 (10, cold cache) |
  | Hostile-cost ratios | 1.17 (macos-26) | 2.03 | 2.34 | 2.64 | 5 (5) |
  | Install the linter or govulncheck, import rule, vulnerability scan | under 0.4 | 0.43 | | | 5 (5) |

  The race steps rise on macos-26, now the slowest runner, whose other packages' race step took
  17.97 minutes once against its 20-minute limit; the coverage step of the other packages falls,
  its 16.68-minute macos-26-intel outlier gone. Lint and the static build keep their cold-cache
  10 minutes: the sample's caches were warm. **The job's limit** is 110 minutes: the race pair
  24 + 26 plus 59 for every other step (`fixedStepsBudget`), 109, rounded up to a multiple of 5.
  The 59 is twice ubuntu-24.04's median of the job's non-race time, the largest of any runner
  (24.34 minutes, at most 30.40; it alone runs the untagged tests), 48.7, rounded up to 49, plus
  the same 5 + 5 cold-cache minutes. The whole job took at most 54.8 minutes (macos-26; median
  42.8). Only the `check` job, the one that runs on every runner, was re-derived; the other jobs'
  limits were set on ubuntu-24.04 or by the setup scripts' own bounds, which macos-26-intel's
  departure did not touch.
  **The other packages' race step at 24 minutes: a recorded exception (designer's ruling, M8's
  CI hygiene).** 2026-11-30's ruling (above) made the next rise of that step a split, not a
  raise; the designer approved this second raise as an exception, since it follows the stated
  rule on the current five runners (macos-26's median 10.32 minutes, largest 17.97) and the split
  would not help. Moving `internal/payload`, the heaviest package, into the isolated race step is
  not a list edit: `tools/dev`'s `endToEnd` list drives every split command, so `internal/payload`
  would also move in the coverage steps and the untagged tests. Estimated with a long-pole model
  (each run of a step as long as its slowest package) from the per-package lines of the six green
  runs above; `internal/payload`'s race medians: macos-26 212 s, ubuntu-24.04 222,
  ubuntu-24.04-arm 134, windows-2025 224. Minutes:

  | Step | Slowest median | Max | By the rule |
  |---|---|---|---|
  | Race others, as run | 10.32 | 17.97 | 24 |
  | Race others, payload moved (est.) | 9.03 | 15.98 | 21 |
  | Race isolated, as run | 12.68 | 13.50 | 26 |
  | Race isolated, payload moved (est.) | 16.14 | 19.52 | 33 (job 115) |
  | Coverage, other packages, payload alone (est.) | 9.39 | 10.81 | 19 (against 17) |

  By the rule the split would lower the other packages' race limit by 3 minutes and raise the
  isolated one's by 7, the job's from 110 to 115 and the coverage step's from 17 to 19 (payload
  alone after the other packages). So the steps stay at 24 and 26 and the job at 110 (`tools/dev`
  `TestSplitSteps` and `TestCheckJobLimit`). Why macos-26's race step varies between 10 and 18
  minutes is an After v1 item (section 19).
  **The vulnerability scan** installs the pinned govulncheck (`tools/dev` `install-tools -only
  govulncheck`, v1.9.0, on the manual-update list of `tools.go`) and runs it over the default
  build (`tools/dev vulncheck -default`), in place of golang/govulncheck-action v1.1.0, which
  installs govulncheck at @latest and has no input for its version; a rerun of main at 39f440f
  failed when that install timed out resolving proxy.golang.org. The workflow policy now refuses
  any run line, or any action known to do so, that installs a tool at @latest, and any run line
  that uses `go install`, `go run` or `go get` at anything other than an exact vX.Y.Z or a
  pseudo-version. Pinning removes the unpinned tool, not the network: the step still downloads
  the pinned module (checked by the module checksum database) and the vulnerability database,
  which stays current, as the scan needs. Its limit stays 5 minutes (locally 3.2 s warm).
  The detector's hostile-cost tests (`TestDetectThreeHostile` 16 times, `TestDetectThreeHostile4K`
  6, `TestDetectHostileGrid4K` 10 since M7's sixth pull request (8 from its third), `TestDetectHostileGrid` 2,
  `TestDetectMirroredHostile4K` 8 since M7's sixth (6 before); SECURITY.md section 9.1) bound a ratio to a real code's Detect in the same process and run
  serially; under emulation (`QRVT_EMULATED=1`) the ratio is logged, not asserted. The ratio is
  the median, over 15 hostile runs, of each run's time against the mean of the real-code runs
  either side of it. It was the ratio of the two kinds' fastest runs until CI run 43967374482,
  where macos-26-intel's coverage step read 16.7 times under load: the short real-code run finds
  quiet moments the long hostile one does not. The estimator changed, the bound did not. Quiet, on
  one machine, the noise case reads 12.6 times (12.9 at most) by either estimator; when the bound
  was set it read 11.1, and the rise came from #38's three-candidate path (the hostile Detect from
  260 to 295 ms, the real one unchanged at 23 ms). **Residual for the security pass (M7):** the
  16-times bound had about 24% of quiet headroom (16 against 12.9), against the reference of that
  time. **Corrected in M7's sixth pull request:** against today's cost reference (since the S2
  geometry fix) the noise case reads 8.4 to 8.5 times pinned to 4 CPUs, so 16 has about 1.9 times
  of headroom, and it stays; any detector change that adds hostile cost re-measures it. The same
  pull request re-examined every bound against a sweep of 4K claims (SECURITY.md section 9.1): the
  4K tests now cycle the costliest claim of their own path, `TestDetectHostileGrid4K` 1600 x 720
  under 10, `TestDetectMirroredHostile4K` 1600 x 720 under 8, `TestDetectThreeHostile4K` 1600 x 900
  under 6, each at least about 1.45 times its path's worst native median (6.55, 5.20 and 4.01), and
  `TestDetectHostileGrid` adds a case refused by the 1.5-pixel gate alone (1000 x 565 at 848 x
  480). A further test, the 1600 x 720 claim against a legitimate mirrored handheld 4K capture
  under a bound of 2, read medians of 1.06, 1.07 and 1.06 in three local runs but took 17 s alone,
  more than the 15 s allowed for the step, so it was left out.
  Re-measured for M4's failure diagnostics, which read the refusal reason in the detector
  (2026-11-20, pinned to 4 CPUs, before and after): the noise case 8.89 and 8.92 times (bound
  16), `TestDetectHostileGrid4K` 3.46 and 3.36 (6), `TestDetectThreeHostile4K` 3.20 and 3.16 (6),
  `TestDetectHostileGrid` 0.38 and 0.37 (2).
  A step of the `check` job ("Hostile-cost ratios") runs the five tests verbosely and keeps
  their ratio lines, so that every runner's figures, a near miss included, can be read from the job
  log on a pass too; it fails unless all five ran and passed. Until M7's sixth pull request it ran
  four: `TestDetectMirroredHostile4K` was asserted by no CI step. `tools/dev`'s
  `TestHostileCostStep` now requires the step to run exactly the tests of `internal/vision` that
  call `geomCostRatio`, to count that many passes and to keep its 5-minute limit. The five took
  40.7 s together on the development machine, unpinned (the mirrored test 7.8 s of it), and 42.6 s
  with the costlier claims and the gate case of the same pull request; in #82's CI run the four
  took 31 to 49 s per runner. Since the vision test trim (2026-11-18) that step, without coverage, is where
  CI asserts them on every runner: they skip under the race detector and in a coverage build
  (`geomCostSkip`), whose instrumentation slows the two runs of a pair unevenly (pinned to 4 CPUs
  the noise case read 8.52 and 8.61 times under coverage against 8.99 and 8.92 without), and they
  still run in every plain `go test`, the untagged step and `tools/dev test` included. The release
  build tags select no different file in `internal/vision` or any package it imports, so the
  untagged step measures the shipped detector.
  **`internal/vision` in the coverage step.** The coverage counters of the code under test are
  shared memory, and goroutines on several cores writing them at once contend for their cache
  lines: pinned to 4 CPUs, `TestGeometryPresetsSmall` took 57 CPU seconds (13.7 s) under coverage
  against 15 (3.7 s) without, and `TestDetectConcurrent`, run alone, 34 CPU seconds against 2.3.
  So in a coverage build the
  pose sweeps (`geomSweep`, `geomDetectRate`) film their poses in parallel, the simulator not being
  instrumented, and run the vision code on them one at a time (`geomVisionLock`); what they assert
  is unchanged. The concurrency tests keep their goroutines, as the race step needs them. The
  always-on sizes are in section 19.
  **Always on, at the largest accepted size (M7's video review fix, designer's ruling).**
  `internal/video`'s `TestLargestCaptureDecodes` runs in every `go test`, not in the long run: one
  H.264 frame at 4320 x 7680, the largest size the probe accepts, made with the embedded encoder,
  probed, past the size check and the codec whitelist, and decoded within the existing limits, each
  step's time logged and none asserted (about 4 s on the development machine: encode 1.9 s, probe
  0.7 s, decode 1.5 s). It is the only check that a frame at that size decodes; `TestCaptureLimits`
  checks the size limit on uncompressed clips, which the probe refuses for their codec.
  **The whole long run (`QRVT_LONG_TESTS=1`, `go run ./tools/dev test -long`) runs in no CI
  job. Since M8 the nightly runs its security part**: the job "long-only security tests
  (ubuntu-24.04)" runs the eight long-only security tests of SECURITY.md section 9
  (`TestInspectNoiseResources`, `TestEvictionLoopCost`, `TestHostileRecordingResources`,
  `TestLocatedRecordingResources`, `TestTamperedStreamEndToEnd` and `TestInterleavedSessions` in
  `internal/pipeline`, `TestAnalyzeNoiseResources` in `internal/calib` and
  `TestFoldersWorstCaseLong` in `internal/payload`) with `QRVT_LONG_TESTS=1`, verbosely, and fails
  on any skip and unless all eight pass (`tools/dev` `TestNightlyLongSecurityStep` pins the
  selection, as `TestHostileCostStep` pins the hostile-cost step's). On Linux only: macOS and
  Windows run the always-on set in the `check` job. The nightly's three placeholder jobs (full
  simulator matrix, 1 GB loopback with memory assertions, benchmarks with regression alerts) were
  removed in M8 and are After v1 notes (section 19). The rest of the long run is checked locally,
  by the per-pull-request rule and at each milestone exit (below), and by no CI job. **The
  nightly's length** was estimated before its first run, as an upper bound, from the local
  long-run figures of the whole packages (the development machine, 16 threads), since the eight
  tests were not timed alone: the long `internal/pipeline` package about 1,000 s, of which the six
  are a part; `internal/calib` 872 s, `TestAnalyzeNoiseResources` within it;
  `TestFoldersWorstCaseLong`, one extraction and a folder walk, minutes at most. Together at most
  about 31 minutes of the development machine. On the 4-vCPU ubuntu-24.04 runner, if all of it
  were CPU-bound and parallel, at most four times that, about 2 hours; the eight are a part of
  those packages, so the expected figure is well under that, about 30 to 60 minutes. The job's
  limit, 120 minutes (the step 110, `go test` 105), caps it at the two hours allowed. The fuzz job,
  in parallel, takes 5 minutes for each of the 14 targets, about 70 to 75 minutes with its builds
  (300-minute limit, unchanged). So the nightly should end within about 75 minutes, and never
  run past two hours on the long-only job's account; the first nightly run's real figures replace
  this estimate. The fuzz job's 70 to 75 minutes and the nightly's about 75 are estimates too,
  until the first nightly on main with the fourteenth target gives a measured time. The limits
  keep ample room for that target, and neither changes: the nightly's fuzz step, 5 minutes for
  each of the 14 targets, about 70 minutes plus builds, is about a quarter of its 280-minute limit
  (the job 300); the pull request's short fuzz step, 10 s each, about 2.3 minutes, is far within
  its 25-minute limit (the job 30), and the whole fuzz (short) job took 3 min 35 s with 13 targets
  in PR #93's CI run.
  Every test that reads
  `QRVT_LONG_TESTS` (directly, or through `geomLong`, `geomLongSize`, `longTests`, `rateLong` or LDPC's `long`),
  with what only its long version asserts:
  - root package: `TestRoundTripMatrix`, every row with each preset's own camera and
    `matrixSessions` sessions (PR #47); `TestRoundTripMatrixX264`, its long rows with
    `x264Sessions` sessions; `TestSigningEndToEnd`, the unsigned recording (PR #49);
    `TestCalibrationVideoEmbedded`, the whole 848 x 480 calibration video made with the embedded
    engine and read back (M4's sixth pull request); `TestRealDevice`, the real-device harness,
    which also needs `QRVT_REALDEVICE=1` and `QRVT_RECORDINGS` and so runs only on the owner's
    machine (below); `TestTestVideosRegenerate`, every synthetic clip regenerated and its SHA-256
    compared with the manifest's, and `TestTestVideosDecode`, every clip decoded, the fourteen not
    committed generated first (M5; section 15, test videos; always on: the manifest, the hashes
    and the budgets, and one committed clip decoded).
  - root package, M4's exit: `TestCalibrationRecommends` is not in the per-pull-request long
    suite. The whole matrix needs `QRVT_CAL_MATRIX=1` besides `QRVT_LONG_TESTS=1` (or one preset
    with `QRVT_CAL_PRESET`) and runs at milestone exits; M8's nightly, which runs only the
    long-only security tests (above), does not run it: at M4's exit
    `ideal` 28.5 minutes, `tripod` 34, `handheld` 37, `iphone-hdr` 36, `budget-android` 51 (x264
    recorder) and `harsh` 11, about 3.5 hours on 16 threads with the video made once (1 minute).
  - `internal/cli`: `TestFailureGuidanceEndToEnd`, each failure class end to end through the
    command line and the root API (M4's exit), and a refused stream descriptor (M5's first pull
    request).
  - `internal/calib`: `TestAnalyzeFilmedLong`, the larger filmed run (a 1280 x 720 monitor's 30 fps
    steps of 4- and 8-pixel cells, 4 code frames each, 34 captures by `ideal` at 1920 x 1080;
    always: `TestAnalyzeFilmed`, an 848 x 480 monitor's cell-4 steps, 2 code frames each, 10
    captures at 1280 x 720); `TestAnalyzeNoiseResources`, calibrate read on noise, 16 frames at 848
    x 480 and 32 at 3840 x 2160 with GOMAXPROCS 16 and 32, **a SECURITY.md section 9.5 resource
    bound** (always: the root package's `TestAnalyzeCalibrationNoise`, 3 noise captures at 480 x
    480).
  - `internal/pipeline`: `TestHostileRecordingResources`, 32 frames at 3840 x 2160 with GOMAXPROCS
    16 and 32, **a SECURITY.md section 9.5 resource bound** (always: 16 frames at 848 x 480);
    `TestLocatedRecordingResources` at 4K and `TestTamperedStreamEndToEnd`'s full tamper matrix
    and `TestInterleavedSessions`' second order (PR #49); `TestEvictionLoopCost` (long only);
    `TestFrameLoss` at 100 frames and `TestLoopback`'s nine pairs (PR #47); the frame-rate and
    glare rows of section 15 at full size (M3 exit): `TestCameraTwiceDisplay`'s 96 cases,
    `TestLockedRateSafety`'s 96 locked cases (long only), `TestDriftBestEffort`'s 48 drifting
    `robust` cases (long only: the drift best-effort assertion) and `TestGlareDecode`'s every case
    and patch position, `robust` with a 20% patch included; `TestInspectNoiseResources` (long
    only, M4's fourth pull request), inspect on noise, 16 frames at 848 x 480 and 32 at 3840 x 2160
    with GOMAXPROCS 16 and 32, **a SECURITY.md section 9.5 resource bound** (always: the root
    package's `TestInspectNoise`, 3 noise captures at 480 x 480, with nothing written in the
    temporary folder or beside the recording and an allocation ceiling); `TestInspectStopsEarly`
    (long only), a filmed recording that inspect stops
    reading once its descriptor decodes; the filmed merging tests (M5, section 15, "Two partial
    recordings"; accepted on the simulator only, not verified on real footage):
    `TestMergeStopRestart` on `handheld`, `tripod` and `handheld-g1` at 1600 x 900 with both
    orders and another transfer between them (always: `handheld-g1` at 1020 x 1020, each alone and
    the pair in one order) and `TestMergeThree` (long only), about 2 minutes together locally (4
    CPUs).
  - `internal/vision`, long only: `TestGeometryPresetsLong`, `TestGeometryHarshLong`,
    `TestGeometryHarshRegression`, `TestDetectModuleSweep`, `TestGlareStudy`, `TestDecoyMatrix`,
    `TestDecoyMatrixReview`, `TestPipelineMixedCost`, `TestRawBERSweeps` (section 15's blur,
    noise and quantiser row, M3 exit: the full sweeps and the monotonicity claim); long sizes: `TestHonestConfidence`,
    `TestPipelineHonesty`, `TestPhaseWeights`, `TestPipelinePhase`, `TestPipelineGlare`,
    `TestGlareUnknown`, `TestStripeCancellation`, and the eight the vision test trim moved
    (section 19).
  - `internal/fec/ldpc`, long only: `TestErrorRateCurves`, `TestPairedM1B`,
    `TestDecoderCandidates`, `TestSoftBitUnits`, `TestMinSumVariants`; long sizes: `TestErrorRate`
    (20,000 frames per rate) and `TestShortenedErrorRate` (20,000 frames per check).
  - `internal/fec/conv`: `TestCorrectsThreeErrors`, exhaustive over three errors.
  - `spikes/pattern`: `TestAnalyseSimulated` at 96 captures.
  - `tools/dev`: none since M8. `TestSetupShBoundedCleansUp`, long only from M5's exit, is always
    on again: its flake was a TERM lost by the watchdog's just-forked sleep, fixed in `setup.sh`
    (section 19, M8, "The setup-script test's flake").
  Race-step timings are quoted only from runs that retested the packages, never from output that
  shows them as `(cached)`.
- **The real-device harness (M5's second pull request; the owner's machine only, never in CI).**
  `go run ./tools/dev realdevice [-dir recordings] [-run entry]` runs the root package's
  `TestRealDevice` alone, uncached, with no time limit, with the release build's tags,
  `QRVT_LONG_TESTS=1`, `QRVT_REALDEVICE=1` and `QRVT_RECORDINGS` naming the folder. The test
  skips unless all three are set, when `GITHUB_ACTIONS` is `true`, and when the folder holds no
  manifest; `QRVT_REALDEVICE` is set only by the task, so a long run with `QRVT_RECORDINGS`
  exported (the S2 pattern checks of section 15 read it too) does not pick up the harness. The
  task refuses to run when `GITHUB_ACTIONS` is `true`, and `check-workflows` refuses a workflow or
  action that names `QRVT_RECORDINGS` outside a comment. The folder, by default the git-ignored
  `recordings/`, holds the manifest, `realdevice.json`, and the recordings it lists. Neither is
  committed, and nothing from them (frames, crops, file names, devices, local paths, or a hash tied
  to a recording) appears in commits, pull requests or docs, which name a recording "Phone A,
  recording N" at most. Each entry is a subtest named after it, and runs through `Decode` or
  `AnalyzeCalibration`, as `qrvt decode` and `qrvt calibrate read` do, with the embedded engine and
  its worker processes. The manifest is JSON, version 1, and unknown fields are refused, so a
  misspelt expectation cannot pass unchecked:

  ```json
  {"version": 1,
   "entries": [
    {"name": "Phone A, recording 2", "kind": "transfer", "recordings": ["t.mov"],
     "sha256": "<64 lower-case hex digits>"},
    {"name": "Phone A, recording 1", "kind": "calibration", "recordings": ["c.mov"],
     "recommendation": {"fps": 30, "cell": 8, "mode": "gray4", "protection": "fast",
                        "kib_per_sec": 262.4, "measured": true},
     "established": {"fps": 30, "cell": 8, "mode": "gray4", "protection": "normal",
                     "kib_per_sec": 215.6}}]}
  ```

  - `backend` (optional, top level): the video backend of every entry, as `--ffmpeg`; empty or
    absent, the embedded engine.
  - `name`: a generic label, shown in the results, holding no `/`, and unique once spaces count
    as underscores (the subtest's name). `kind`: `transfer` or `calibration`.
    `recordings`: one or more, given to one call in order (so a split recording is one entry),
    relative to the manifest's folder or absolute.
  - A transfer's `sha256` is that of its output: of the one file decoded, as `sha256sum` prints
    it; when the transfer holds several files, of their `sha256sum` listing (`<hex>  <path>` and a
    line feed per file, by slash-separated path relative to the output folder, in byte order). It
    passes when the decode succeeds and the hash matches.
  - A calibration's `recommendation` (`mode` `bw`, `gray4` or `color`; `protection` `fast`,
    `normal` or `robust`; `kib_per_sec` the planning rate; `measured`) and, optionally,
    `established`, the best established setting (never `measured`). It passes when `calibrate
    read` recommends that setting, every field equal and the planning rate within 0.05 KiB/s, and,
    when `established` is given, its best established setting is that one in the same way; it has
    "none" when it has none. Data after the manifest's JSON value is refused.

  Each entry reports one row: pass or fail, and why; the wall time; the code frames seen of F (for
  a calibration, summed over the video's steps); the clean fraction (a transfer's); the captures
  applied of those the recordings' probes announced; for a transfer, the time from the last
  capture applied to the repair's start and the captures read ahead and dropped in that time
  ("tail", an upper bound on the vision a decode runs after it has enough, since it includes
  closing the video decoder and the last pending code-frame attempts, `flush`); a passing
  transfer's detail ends with the report's margin, the captures applied of those recorded
  (`DecodeReport.Captures` and `CapturesRecorded`, section 13); and the warnings. The unit tests
  (`realdevice_unit_test.go`, always on) run the same code on simulator-made recordings with a
  temporary manifest: a 500-byte transfer filmed by `tripod` at 1600 x 900 passes and stops early,
  a wrong hash and a noise recording fail, and a canned calibration analysis passes or names each
  setting that differs. The results of the runs on G1's recordings are in section 19 ("The
  real-device harness").
- **Nightly** (`nightly.yml`, also startable by hand): long fuzzing (5 minutes per target by default),
  keeping the grown corpus in the Actions cache between nights and uploading any failing input; and,
  since M8, the long-only security tests of SECURITY.md section 9 on ubuntu-24.04 (above, "The long
  run"). Its three placeholder jobs (full simulator matrix, 1 GB loopback with memory assertions,
  benchmarks with regression alerts), which only skipped with a notice, were removed in M8 and are
  After v1 notes (section 19). **Extraction worst case** (`extraction-worst-case.yml`, started by
  hand only, no schedule; until M8 a nightly job behind a dispatch input): times
  `BenchmarkExtractWorstCase` once on each of the five runners (SECURITY.md section 5, "Extraction
  work").
- **Fuzz corpora** (M7's first pull request): every Fuzz target has a committed corpus, within 64
  KiB per target and 1 MiB in all (`TestFuzzCorpusBudget`); 14 corpora, 37,300 bytes, since M8
  added `FuzzViterbi`'s 296 (13 and 37,004 at M7). They are
  built and rebuilt with `tools/dev fuzz-corpus` (SECURITY.md section 9.1). They run as seeds in
  every test step: measured locally, pinned to 4 CPUs, they add about 5.3 s to `internal/pipeline`
  (17 entries of `FuzzDecode`, a whole decode each, about 0.3 s; skipped under race as before), and
  under 0.5 s to every other package; `FuzzDecodeSoft`, the second whole-decode target, and its
  test add about 1.3 s, most of it encoding their shared transfer once. Under race: about 10 s for
  `FuzzDecodeSoft` and its test in `internal/pipeline`, and 2 s for `FuzzGeometry`'s 151 entries in
  `internal/vision`. In the fuzz step the corpus is the fuzzer's baseline, run
  inside each target's 10 s, so the corpora add nothing there; the new target adds one run, about 12
  s. The whole fuzz task took 2 min 42 s locally, pinned, against the step's 25-minute limit.
- **Security**: CodeQL (`codeql.yml`, security-extended queries, on pull requests, on main and weekly);
  Dependabot for Go modules and actions, except wazero and go-ffmpreg: every engine speed, memory and
  sandbox figure of spike S1 was measured on their pinned versions, so they are updated by hand, with
  stream D re-running the S1 measurements, before the final security pass (M7) so that the pass
  covers the shipped engine. An advisory for either module, whether from a GitHub alert or from the CI
  vulnerability scan, is fixed by hand straight away, with the S1 measurements re-run. govulncheck over
  the default build (the
  action, on all five runners) and over the release build (`tools/dev vulncheck`, for linux, darwin and
  windows). Every action is pinned by a full commit SHA with a
  version comment, every workflow declares top-level permissions (jobs widen them only where needed),
  and nothing runs on `pull_request_target`; a `tools/dev` test enforces this and CI also checks each
  comment's tag against the pinned commit. Since M7's security review of CI and release the same
  policy (`tools/dev` `workflows.go`, SECURITY.md section 8) also requires a sha256 digest on every
  job container and service image and an exact `version` for goreleaser-action (which no workflow
  uses since M8), and refuses an apt install without an exact version, a job-level `read-all` or
  `write-all`, and the triggers that
  run with the repository's secrets on an event any user or fork can cause (`workflow_run`,
  `issue_comment`, `issues`, `discussion`, `discussion_comment`, `fork`, `watch`). It joins a
  command split by a line continuation or a folded run scalar before checking it, reads a quoted
  `uses` key, and sees `pull_request_target` in a flow mapping. It stays a line-based check of
  workflows in this repository's style, not a YAML parser. Since M8 it also refuses a step's `if`
  that reads `env.X` (or `env['X']`) where only that step's own `env` defines X: GitHub evaluates
  the `if` before the step's env exists, so it always reads empty there. release.yml's
  osslsigncode step read one, and would, as far as GitHub documents the evaluation order, have
  seen it empty; not observed. Since M8's release PR 2b it refuses a `${{ }}` expression in a run
  script, its comment lines included: GitHub writes the value into the script's text before the
  shell reads it, so values reach scripts through `env`; no workflow held one when the rule was
  added. release.yml installs osslsigncode, which signs with the
  Authenticode certificate, from Ubuntu 24.04's package (2.8-2) downloaded from
  Launchpad and checked against its pinned SHA-256, with dpkg, which fetches nothing else. The
  pinned developer tools are used only as `install-tools` installed them: it records beside each
  tool in GOBIN the pin and the installed binary's SHA-256 (`<tool>.qrvt-pin`), and every task
  that runs a tool hashes it against that record first; PATH is no longer searched. Every machine
  needs `go run ./tools/dev install-tools` once after this change; it installs only the project's
  pinned tools, stamped; with GOBIN set, it installs there and lint must be given the same GOBIN
  (agents set GOBIN to a scratchpad folder and pass it to install-tools, lint, check-tools and
  vulncheck; no agent writes to the shared `~/go/bin`; designer's ruling). The cost: a few
  seconds of downloads for that one run, and each use hashes the
  binary (about 0.1 s for GoReleaser's 126 MB, the largest, on the development machine). The
  licence check (go-licenses) allows only licences whose
  code may be distributed under GPL-3.0-or-later; GPL-2.0 is not on the list, because the tool cannot
  tell GPL-2.0-only from GPL-2.0-or-later. Vulnerabilities are reported privately (SECURITY.md section
  11).
- **Release**: release-please (`release-please.yml`) keeps the changelog and version from conventional
  commits; merging its pull request creates the `v*` tag and the GitHub release. It stays off until the
  owner enables it. release.yml runs GoReleaser (`.goreleaser.yaml`) for a `v*` tag: tar.gz archives (zip
  on Windows) holding the binary, LICENSE, NOTICE and README; checksums; a keyless cosign signature of
  the checksum file; an SPDX SBOM per archive; build provenance (`actions/attest`) for every file in
  the checksum file; Homebrew cask, Scoop manifest and winget pull request; deb, rpm and apk packages;
  macOS notarisation and Windows signing. Steps whose secrets are absent are skipped. **Signing
  modes (M8, designer's ruling).** Each signing channel is all or none: release.yml's step
  "Signing mode" (`id: signing`, no `if`, every signing secret in its env) runs `go run
  ./tools/dev signing-mode`, which turns Windows on only when `WINDOWS_SIGN_PFX_BASE64` and
  `WINDOWS_SIGN_PASSWORD` are both set and macOS only when all five `MACOS_*` secrets are, prints
  both modes, and writes `windows=on|off` and `macos=on|off` to `$GITHUB_OUTPUT`; a partial set
  is a `::error::` naming the missing secrets, never a value, and fails the release before
  anything is built. The osslsigncode install runs on `steps.signing.outputs.windows == 'on'`
  and receives no secret; GoReleaser gets `SIGN_WINDOWS=1` and `SIGN_MACOS=1` only when on, and
  `.goreleaser.yaml`'s Windows post-hook and macOS notarisation test those, not the secrets'
  names. `release-snapshot` sets both empty, so a snapshot never signs. The release
  build's Go build tags are defined once, as `RELEASE_TAGS` in `.goreleaser.yaml` (`noasm,nounsafe`),
  and `tools/dev build` uses the same set.
  **How release.yml starts (M8, R6 F11, designer's option (a)).** One path: a pushed `v*` tag.
  release-please's token is exactly `${{ secrets.RELEASE_PLEASE_TOKEN }}`, with no fallback to
  the default token, whose tag would start no workflow, and no secret was added; the job's first
  step fails with "RELEASE_PLEASE_TOKEN is not set; release-please would create a release that
  starts no workflow" when it is absent, reading the token through its env in the script. The tag
  release-please pushes with that token starts release.yml, as a tag pushed by hand does.
  release.yml's triggers are that push alone (`TestReleaseTriggers` pins both workflows' `on`
  blocks). M8's release PR 2b first had release-please call release.yml as a reusable workflow
  as well; the independent review found that every release-please release then ran release.yml
  twice, once by the call and once by the tag's push, and the designer reversed that ruling as
  their own error: the call, its tag input, its named secrets and the checks grant are gone. Every
  job checks out `refs/tags/${{ github.ref_name }}`, the full ref, so that a branch of the same name
  is never checked out; the on-main check reads that tag's commit; the concurrency group is one
  per tag and `GORELEASER_CURRENT_TAG` is the tag. release-please tags `v<version>` without a
  component prefix: `include-component-in-tag: false` in `release-please-config.json`, which had
  no such setting, so its default would have tagged `qrvt-v<version>`, which the `v*` trigger does
  not match (`TestReleasePleaseTagFormat`). `RELEASE_PLEASE_ENABLED` still decides whether
  release-please runs at all; enabling it, the `release` environment's protection and the `v*` tag
  ruleset are the owner's decisions, and M8 changes none of them. For the owner, the `release`
  environment should require a reviewer's approval before the goreleaser job runs, hold the
  signing and publishing secrets as environment secrets rather than repository ones, and limit
  its deployments to `v*` tags.
  **The release tools (M8, R6 F12).** release.yml uses no tool-installing action: one step runs
  `go run ./tools/dev install-tools -only goreleaser,syft,cosign`, each release asset checked
  against its pinned SHA-256 and stamped, and the GoReleaser step runs `go run ./tools/dev
  release`, which finds GoReleaser by its stamp (as check-workflows finds actionlint and
  shellcheck), puts the stamped syft's and cosign's folders first on PATH, where GoReleaser runs
  them, and runs `goreleaser release --clean`. cosign 3.1.4 is pinned in `tools/dev` from its
  release's binaries (not archives; windows/arm64 takes the amd64 binary, under emulation), as a
  release tool that `install-tools` and `check-tools` take only when `-only` names it, so no
  developer's install needs it. Its five checksums were the placeholder `TO-BE-PINNED` until they
  were fetched and checked on a machine with the network (filled on 2026-12-09, each matching
  cosign's published `cosign_checksums.txt`; whether a windows-arm64 binary exists was not
  checked). A placeholder is handled so: the always-on pin test accepts 64 hex
  digits or exactly that placeholder, `TestToolPinsComplete` skips while one remains and lists
  them, `install-tools` refuses to download under one, and a copy stamped under one is never used.
  They are recorded by one run of the pinned-asset check (`TestPinnedAssetHashes` with
  `QRVT_FETCH_PINNED_ASSETS=cosign`), which logs each download's SHA-256 against its pin and,
  since cosign names its release's `cosign_checksums.txt`, each asset's upstream line
  (`<asset> upstream=<hex> match|MISMATCH|absent`); a download is capped at 512 MiB and a
  checksums file at 1 MiB, refused beyond.
  **The verify job (M8, RA).** The goreleaser job `needs: verify`. verify runs on ubuntu-24.04
  with contents and checks read, no secret and no environment. It checks out the tag; refuses a tag
  that is not `v<major>.<minor>.<patch>` with an optional pre-release suffix (`go run ./tools/dev
  check-tag`, L3); requires the latest attempt of the tag's commit's `ci result` check run
  (ci.yml's one required check), among those GitHub Actions made (app `github-actions`; another
  app's run of that name neither passes nor blocks, L2), to have concluded `success`, nothing else
  passing, not `neutral` or `skipped` (M1), read through the REST API with the job's token (`go
  run ./tools/dev ci-result -sha <commit> -wait 120m`; a refusal names the commit, the conclusion
  or that none came within the wait, and what to do next; ci runs on the same push to main as
  release-please's tag, so the task waits
  while the check run is missing or running, up to ci's longest job limit, 110 minutes, plus the
  result job's 5 and a margin, and stops at once on any other conclusion; the step's limit is 125
  minutes); refuses while any pin is `TO-BE-PINNED` (`check-pins`: the tool checksums, and every
  line of `tools/ffmpreg/pins` once M8's next pull request adds it; an absent file passes); and
  runs `go run ./tools/dev test -short`, the tests with the release tags, as a smoke run under a
  20-minute limit, the size of CI's coverage steps on that runner, to be re-derived from the
  first releases' timings. After GoReleaser, `go run ./tools/dev check-dist dist` runs
  release-snapshot's `checkDist` over the real release's files, and checks `.goreleaser.yaml`'s
  release footer to be the written offer of the engine's source with `mode: append` (section 19,
  M8). It runs after publication, so a failure fails the release workflow but cannot refuse the
  release; the offer's gate before publication is `TestRepositoryOffer` and
  `TestReleaseOfferGuard` in the tag commit's CI, which `ci-result` requires. GoReleaser appends the footer to release-please's notes on every run: after a re-run,
  remove the repeated offer paragraph from the release notes by hand. **The identity that signs**
  (R6 F13) is stated in SECURITY.md section 8: the keyless cosign certificate names release.yml at
  `refs/tags/<tag>`, the one form now that a tag push is the one path, expected until the first
  release's or dry run's certificate confirms it. A request that fails, a 5xx among them, ends
  ci-result at once rather than being retried (review N2): it fails closed, and the release is
  re-run.
- **Change logs**: every change to DESIGN, FORMAT, SECURITY or IMPLEMENTATION_PROMPT is recorded in
  a file of its own, `docs/changes/<document>/YYYY-MM-DD-<topic>.md` (`go run ./tools/dev changelog
  add <document> <topic> "<text>"`), so two branches never edit the same lines and no change-log
  entry touches a document that tests read. The date is UTC (the tool uses the UTC date). Read in
  name order the files are the log (`changelog show`), dated to the day and ordered by topic within
  a day; each directory starts with the document's earlier table, moved there unchanged. A topic
  best starts with the stream, so names do not collide, and several entries from one pull request
  on one day take a number after the stream to keep their order (`m2-radiometry-1-gain`,
  `m2-radiometry-2-noise`).
- **Local checks before every push** (the owner's standing instruction, from 2026-11-16 on): one
  stream at a time; the independent review runs on the pushed branch before any pull request is
  opened; and a pull request gets one CI run at the end, a second only when a CI runner finds what
  the local checks cannot. Before every push, besides `test`, `cover`, `lint`, `test -race` and
  `build -all`, the developer runs `go run ./tools/dev platforms`. That routine run leaves out the
  linux/arm64 step (about 14 minutes on the machine below). Once per pull request, immediately
  before the push that opens it, `go run ./tools/dev platforms -full` runs every step and fails if
  any step could not run, and it takes no `-skip` (`-strict` fails on steps that could not run
  alone; `-skip` leaves named steps out of a routine run and refuses unknown names). A step that
  could not run is reported as NOT RUN with its reason, never as a pass. **The long tests**, which
  no CI job runs (see the coverage-step paragraph above): at the same point, once per pull request,
  the developer runs them for the packages the pull request changes, and also for the root package
  and `internal/pipeline` whenever the non-test code of any internal package changes; a docs-only
  pull request runs none; a pull request changing only tests runs the long tests of those packages
  only. `go run ./tools/dev test -long -pkg ./internal/vision,./internal/fec/ldpc` runs the listed
  packages through the test task's isolation split, as `./...` is run: the other packages in one
  `go test` run, side by side, then the root package, `internal/pipeline` and `internal/video`, those
  listed, each in a run of its own (`-pkg ./internal/vision,.,./internal/pipeline,./internal/video`
  makes four runs); `-part` needs the whole module and is refused with `-pkg`. The result goes in
  the pull request's text:
  wall time, pass or fail per package, and what was skipped. The full long run, every package
  (`go run ./tools/dev test -long`), runs once at each milestone exit, locally, and its result goes in the exit check.
  The task gives each package 120 minutes (`-timeout=120m`; given with `-race` too, it comes after
  and replaces the race task's 18 minutes), so that a hang fails: at go test's
  default of 10 minutes the root package (in `TestRoundTripMatrix`), `internal/fec/ldpc`
  (`TestDecoderCandidates`) and `internal/vision` (`TestDetectModuleSweep`) panicked with the rest
  of their tests unrun, and the slowest package takes 54 minutes. With no limit, at the vision test
  trim's head on the machine below, the long run passed every package in
  90 min 51 s: `internal/vision` 3,249 s and `internal/fec/ldpc` 3,141 s side by side, then the
  root package 1,617 s, `internal/pipeline` 163 s and `internal/video` 155 s each alone; the only
  skips were the two helper tests that run only as a child process (`TestWorkerCountChild`,
  `TestStoreWriterProcess`). It is longer than `platforms -full` (about 48 minutes) on its own, so
  folding it into that task would take the pair past two hours; that run counts as the vision test
  trim's long run.
  - *compile*: `go vet` and `go test -c` of every package for all five targets, `CGO_ENABLED=0`, with
    no tags, the release build tags, and the release tags with the HEVC fast path's
    `unsandboxedhevc` (the set of CI's "HEVC fast-path tests" step). This catches build-constraint files, signature changes and
    code that compiles only on some systems.
  - *lint*: golangci-lint with `GOOS` linux, darwin and windows, each with and without the tags.
  - *race*: race-enabled test binaries built with zig 0.17.1 as the C cross-compiler (`CC="zig cc
    -target …"`, `CGO_ENABLED=1`; found through `ZIG` or `PATH`, installed by `scripts/setup.sh
    --cross`). They build for linux/arm64, windows/amd64 (with the import library of
    `WaitOnAddress` and a low image base, without which the race runtime cannot map its shadow
    memory) and darwin/arm64. windows/arm64 has no race detector, and linux/amd64 is the test
    task's own `-race`. The darwin binaries are only built, and so are the linux/arm64 ones:
    they need an aarch64 C library to run. The release stays pure Go with `CGO_ENABLED=0`.
  - *windows*: the windows/amd64 test binaries run through WSL interop, plain and race, each from
    its package directory in a copy of the module's files (tracked, and untracked but not ignored;
    never `recordings/`) under the Windows user's `%TEMP%`. They run through `cmd.exe` with full
    Windows paths, so that tests which start themselves again (engine workers, Job Objects) find
    their binary. `internal/video` also runs a third time, built with the HEVC fast path's tag set,
    as CI's fast-path step does: run 1 of the pull request that added this task failed in that step
    on windows-2025, which the local run had not built (a timing check in `TestReservationLoadLimit`
    read 9 µs under its 2 s bound, between wall-clock readings and the monotonic timer; the engine's
    meter now records monotonic offsets from a fixed base and the test asserts the bound exactly). The Windows-only tests run there (Job Object, sparse files, path rules);
    `internal/video`'s race tests do not, because its race-enabled engine workers cannot allocate
    ThreadSanitizer memory under the zig-linked race runtime; the task reports them as CI-ONLY,
    which `-full` accepts. Outside WSL the step reports NOT RUN.
  - *arm64*: the linux/arm64 test binaries run natively on an arm64 Linux host, else under user-mode
    emulation through an enabled binfmt entry for aarch64 (`qemu-user-static`, installed by
    `scripts/setup.sh --cross` where the script has usable root rights), with `QRVT_EMULATED=1` and
    a 90-minute limit per test binary; `internal/video` runs with the fast-path tag set too. qemu without binfmt is reported as NOT RUN, because tests
    that start their own binary again need binfmt. Under emulation `internal/video`'s
    `TestHostileFiles` logs instead of asserting its time threshold per hostile file (`nostsd.mp4` took
    65 s), `TestSkipPictures` its 60 s bound on the lying file's decode (about 14 s emulated against
    2.2 s natively; its limit error, frame count, heap and resident memory stay asserted; M7's
    sixth pull request), and `internal/vision`'s hostile cost-ratio tests (every caller of `geomCostRatio`:
    `TestDetectHostileGrid`, `TestDetectHostileGrid4K`, `TestDetectThreeHostile`,
    `TestDetectThreeHostile4K`, `TestDetectMirroredHostile4K`) log instead of asserting their ratio,
    which emulation distorts (the former 4K header claim, 2047 x 1012 alternating with 2046 x 1012,
    read 7.3 to 7.7 under emulation against 4.5 to 5.0 natively in the same three-run diagnostic),
    while their allocation bounds and refusals stay asserted (M7's third pull request); the step
    prints that list and every bound it logged. Every other test asserts as it does natively.
  - An interrupt (Ctrl-C, SIGTERM) stops the running command, kills a Windows test binary and its
    engine workers by the binary's full path in this run's directory (never by image name, which
    would match another run's), reports the interruption once as INTERRUPTED, which fails the run
    in every mode, and removes the temporary directories; directories that an earlier run left
    behind more than six hours ago are removed at the start.
  - **A failing test binary's whole output is kept** (M7's sixth pull request): the task prints
    its last 30 lines, as before, and writes all of it to a file named after the run and the
    package in the log folder, which the failure names (or says why the file could not be
    written). The log folder is `-log-dir`, by default `qrvt/platforms/<UTC start time>` under the
    user's cache folder (`os.UserCacheDir`), outside the temporary directories, so it survives the
    task's exit; nothing removes it. The 30 lines alone lost failure messages, among them
    `TestSkipPictures`' at M7's fourth pull request (section 19). Passing output is not kept.
  - The task prints, per package, the time, the tests passed and the tests skipped. On the
    developer machine of spike S1 (16 threads, WSL2) a `-full` run took 48 min 09 s with the build
    cache warm: compile (three tag sets) 35 s, lint 29 s, race builds 8 s, Windows 13 min 13 s
    (plain, fast path and race), and linux/arm64 under emulation 33 min 43 s (with its fast-path run
    of `internal/video`, 6 min 28 s); the routine run is the same without linux/arm64, about 14
    minutes. A first run with a cold build cache took
    49 min 40 s (compile 51 s, lint 45 s, race builds 1 min 23 s).
  - **Not covered locally**, accepted as CI-only, so a CI run can still find something: running
    anything on macOS (amd64 or arm64), running the windows/arm64 binaries, native arm64 timing on
    the arm runners, race runs on linux/arm64 and darwin, and `internal/video`'s race tests on
    Windows. The task prints this list.
- **Docs**: a website built from the user guide (`docs/guide/`) and a landing page (`docs/site/`)
  by `go run ./tools/dev site`, linking to this design, the format specification and the security
  document on GitHub. `site.yml` builds the site on manual dispatch only, with read-only
  permissions, and publishes nothing. Publication to GitHub Pages (`pages.yml`) is off until the
  owner enables it.

GoReleaser was chosen because it covers every channel above in one configuration; the alternative is
writing each package format by hand.

## 18. Build plan in brief

| Step | Content |
| --- | --- |
| M0 | Repository, scripts, CI skeleton, frozen interfaces, the arithmetic of the format; spikes S1 (engine speed, streaming, six targets, wazero against wasmtime) and S3 (LDPC speed) |
| S2 | The owner films a test pattern on each device; the real channel is measured and the default mode confirmed or changed. Does not block M1-M3 |
| M1 | Building blocks in parallel, including keys and signing |
| M2 | Vision, including header reading and stripe cancellation |
| M3 | Pipeline, public API, merging of recordings, hostile-input suite; check that the digital loopback still passes with margin when the glare rule discards 1.46-2.80% of black-and-white cells of a perfect frame, mean about 2.1% (section 10, step 4). `tools/dev testvideos` and the committed "as filmed" clips moved to M5, and the fuzz corpora to M7 (designer's ruling, 2026-11-19) |
| M4 | `calibrate`, `inspect`, profiles, failure guidance; seven sequential pull requests, listed in IMPLEMENTATION_PROMPT.md (M4) |
| G1 | Done (2026-11-30). Filmed: one phone; one handheld calibration recording; two handheld sample transfers of one payload of about 19 MiB, at two settings (four greys `normal` and four greys `fast`), both decoded. Not filmed, so not verified on real footage: a tripod take, a shaky take, a stopped and restarted pair, the 1 MB and 10 MB samples, a 50 MB sample, a second phone, a deliberate mid-loop start |
| M5 | Done (2026-12-03; the exit check is in section 19, "M5's exit"). Every G1 recording decodes on the real-device harness; merging, stripe cancellation, moire detection and mirrored recordings are done on the simulator only, not verified on real footage. Real-device tuning of every mode; merging and stripe cancellation, accepted on the simulator only (merging done, simulated only, section 19); moire detection and distance advice in `calibrate read` (done, simulated only, section 19); inferring the frame index of a capture whose header copies all fail, from the last index and the phase markers with the quad carried by tracking (deferred from M2, section 7 rule 1; closed in M5 as after v1, measured on real footage, section 19); mirrored recordings (FORMAT.md section 4.1; done, simulated only, section 19); `tools/dev testvideos` and the committed synthetic "as filmed" clips (section 15, test videos), moved from M3 because M5 is where they are used (done: nine clips committed within the ruled budget of 300 KB a clip and 2 MB in all, the rest generated at test time; section 19) |
| M7 | Done (2026-12-08; the exit check is in section 19, "M7's exit"; the review's findings, fixes and deferrals are in `docs/security/REVIEW.md`). Final security pass; committed corpora for the 9 fuzz targets that have none (SECURITY.md section 9.1), moved from M3 to be built alongside `FuzzDecode`'s reach (section 19; done in M7's first pull request, with a second, cheaper whole-decode target); every parked security bound, a bound that cannot be met becoming a stated limit in SECURITY.md with its refusal behaviour |
| M8 | Done (2026-12-11; the exit check is in section 19, "M8's exit"). Website, packaging, signing, release dry run; the nightly long-test job; the release-surface cleanup of the flags and entry points that return `ErrNotImplemented`; an honest statement of the tested range (up to about 19 MiB on a real phone, larger only by simulation or loopback) and of the measured decode time; then a release candidate tag, only with the owner's go-ahead at the time. The delta security review of everything since M7 was removed by the owner's decision of 2026-12-11 (section 19, "M8's exit"); M7's pass at f59bc12 is the last independent security pass. Its pull requests: #93 (f491ba3), CI hygiene: the setup-script flake fixed, the nightly long-security job, CI limits re-derived, shellcheck pinned, SC2312 on; #94 (4d35eb2), code tidies; #95 (f40d7de), release surface part a: unimplemented flags removed, signing per channel, NOTICE lists every linked library; #96 (4ac8802), the user guide, honest statements, the website's build (publication off); #97 (2970ef4), release surface part b: one tag-push path, pinned release tools, the verify job, the signer named; #99 (a4b02af), release surface part c: the ffmpeg rebuild script, its pins, the candidate comparison; #100 (8369090), the repository's own ffmpeg rebuild embedded (`EngineSHA256` 52c58d29…), the written offer, the hosted source bundle (release `engine-source-52c58d29`, uploaded 2026-12-10 on the owner's go-ahead); #101 (85083c9), licence notices in every archive and package, engine-source tags hidden from GoReleaser; #102 (fb23b0c), the open questions' rulings (exit 4 without a passphrase, portrait frames refused, the whitelist guidance), tidies, and Go 1.27.5 for four standard-library advisories (GO-2026-7052, GO-2026-7051, GO-2026-7049, GO-2026-7038) |

The owner removed M6 (1 GB scale, resuming with `--state-dir`, experimental `--hdr`) and G2 (one
large transfer filmed) on 2026-11-30. The other milestones keep their names and are not renumbered.
Outside version 1, and not built: 1 GB scale work; sliced parallel encode and decode; resuming with
`--state-dir`; `--hdr` output; 10-bit recordings; decode and analysis speed work. Cheap wins found
in M5 may still land. Every parked security bound goes to M7, and the nightly long-test job and the
release surface to M8; section 19 lists each item under M5, M7, M8 or "after v1".

Thresholds, fallbacks, ownership and exit tests are in IMPLEMENTATION_PROMPT.md.

## 19. Risks

| Risk | Mitigation | How it would show |
| --- | --- | --- |
| Real phone processing is worse than simulated; grey levels merge or clip | S2 before the default is frozen; pluggable modes; black-and-white fallback; clipping warning | S2 measurements; real-clip regression set |
| Embedded engine too slow, deadlocks on pipes, or fails on a target | S1 thresholds with named fallbacks (not re-measured for the M8 rebuild; section 12); per-core slicing; native ffmpeg option | S1 benchmarks on every CI runner |
| Frame mixing worse than modelled | 2-D phase field; conservative default rate; clean-fraction readout | Simulator phase sweep; S2 clips |
| Player drops frames or processes the picture | 4-pixel cells keep bitrate low; bitrate caps per preset; `calibrate` counts frame-index gaps | Gap statistics from real playback |
| Sub-pixel registration fails under shake or stabilisation | Anchors every 30 cells; outlier rejection | Position-error assertion |
| Glare, exposure and focus hunting | Constant mean brightness; saturated cells erased; capture guidance | Glare and exposure-step simulator cases |
| Moire when display and camera pixels nearly match | Stripe cancellation; `calibrate` detects moire and advises a change of distance (M5; accepted on the simulator only, not verified on real footage, section 19) | Fringe simulator cases (section 15); the simulator's sub-pixel stripes are off in every preset and no test films them |
| Miscalibrated confidence or a wrong LDPC table | Honest-confidence test; published-threshold test | Both tests in M1 and M2 |
| 1 GB scale: 8.5 GB video, 13 GB recording, hours of processing, clip-length limits on phones (not verified, outside v1) | Streaming stages, disk stores, resume, merging split recordings; resume and the scale work are outside v1 | Nightly 1 GB run, not built (outside v1) |
| One maintainer behind go-ffmpreg; GPL source obligations for the embedded binary | The module is the repository's own rebuild from pinned sources (M8); build script and licence notice in the repository; a written offer of the source in NOTICE and the release notes | Release checklist; `check-dist` |

### Open issues

The open issues are grouped by the milestone that holds their remaining work: M5, M7 and M8, and
"after v1" for work outside version 1, kept as notes. The owner removed M6 and G2 on 2026-11-30
(section 18), and their items moved by the designer's dispositions. An item whose work is done
stays, as a record, under the milestone its subject belongs to: real devices, vision and
calibration under M5; security bounds under M7; CI, tooling and test infrastructure under M8;
performance and scale under "after v1".

#### M5: real devices

G1 is done (2026-11-30), and its real footage is final: one phone; one handheld calibration
recording; two handheld sample transfers of one payload of about 19 MiB, at two settings (four
greys `normal` and four greys `fast`), both decoded. Not filmed, and so **not verified on real
footage**: a tripod take, a shaky take, a stopped and restarted pair, the 1 MB and 10 MB samples, a
50 MB sample, a second phone and a deliberate mid-loop start. M5 uses the
simulator for them; merging, stripe cancellation and moire are accepted on the simulator only.
"Every G1 recording decodes", at M5's exit, means the three recordings that exist.

- **The laptop recordings' corners (S2).** When the code fills the frame to its corners, as on the
  S2 laptop recordings (a 3200 x 2000 screen filmed by two phones), the corner finders lie beyond
  every anchor, where the phones' distortion departs from the k1 + k2 lens model (section 10, step
  3) by up to a finder module; the leave-one-out check then rejects a real finder, and the frame is
  not located. A third lens term, or a tolerance wider than half a module, were ruled out
  (2026-11-17). Located captures before (M2 at de1d1c4) and after the S2 geometry fix, and the
  left finders' offsets from the anchors' prediction on 30 frames:

  | Recording | Located before | Located after | Left finders' offsets |
  | --- | --- | --- | --- |
  | Phone A, recording 3 (4K60) | 459 of 4,674 | 352 | 3.6 and 2.2 cells (1.0 and 0.6 module) |
  | Phone B, recording 4 (1080p30) | 0 of 2,326 | 883 | 2.3-2.6 and 1.3-1.4 cells (0.65 and 0.35 module) |
  | Phone B, recording 5 (4K30) | 4 of 2,257 | 34 | not sampled |
  | Phone B, recording 6 (4K60, 8-bit) | 3 of 4,797 | 814 | 1.1 and 0.5 cells (0.6 and 0.27 module) |

  Over all six recordings (the full S2 analysis, captures located before and after; recording 3
  regressed and is on record here, not yet diagnosed):

  | Recording | Before | After | Captures |
  | --- | --- | --- | --- |
  | Phone A, recording 1 (rescaled playback) | 889 | 3,255 | 3,372 |
  | Phone A, recording 2 | 2,836 | 2,947 | 3,422 |
  | Phone A, recording 3 (laptop) | 459 | 352 | 4,674 |
  | Phone B, recording 4 (laptop) | 0 | 883 | 2,326 |
  | Phone B, recording 5 (laptop) | 4 | 34 | 2,257 |
  | Phone B, recording 6 (laptop) | 3 | 814 | 4,797 |
  | All | 4,191 | 8,285 | 20,848 |

  With the check disabled locally, recording 3 was located in 4,290 captures and its left 10% of
  columns fell from 40-49% confident errors to 2-8%. Candidate fix, to evaluate once the
  end-to-end path works: locate from the anchor lattice and a decoded header; treat a corner
  finder that fails the confirmation as absent; mark the cells outside the anchors' hull at that
  corner unknown instead of rejecting the frame. `TestGeometryMoustacheCorner` is skipped until
  then: the simulator's lens is the detector's own model, which extrapolates correctly.
  **Recording 3's regression is assigned to M5** (designer's ruling, 2026-11-19), with the
  real-device tuning that diagnoses it.

  **Deferred in M5's leftovers pull request, both the corners and recording 3's regression:**
  after v1. Recording 3 and the other laptop recordings are S2's, not G1's; G1's three recordings,
  which M5's exit requires to decode, are located and decode (the real-device harness, below), so
  neither item is on version 1's path. The regression is the corners issue on one recording (the
  check rejects a real corner finder), and diagnosing it means evaluating the candidate fix above,
  a detector change with its own measurements: an investigation, which M5 does not open (the
  owner's end-to-end-first rule). Both stay recorded here with their figures.
- **The acceptance measure is not met on rescaled playback (S2, Phone A, recording 1).** After the
  S2 geometry fix, the confident-error rate (bits with |s| of 39 and more) at the code's edges
  improved but does not match the interior. By segment, the left 10% of columns went from
  0.5-8% to 0-1.1e-2 in the Gray2 and Gray4 segments, and in RGB8 to up to 4.4e-2 at 4-pixel
  cells and at most 4.1e-3 at 8 and 12; the right 10% went from 1.2-22% to 0-3.3e-2 in Gray2 and
  Gray4 (for example rate 30, 12-pixel cells, Gray4: 7.8e-3 against 1.8e-5 inside; rate 60, 12-pixel
  cells, Gray4: 3.3e-2 against 2.9e-5) and up to 7.6e-2 in RGB8. The interior's 60% of columns holds
  4e-7 to 4.7e-3. Recording 2's edges match its interior. This does not block the fix; M3's decode
  attempt on the real recording will decide whether it matters.
- **Wrong quads below the reliable sizes.** In the long `TestDetectModuleSweep` (200 poses per
  preset and size), wrong quads occur only below the reliable sizes of section 10, step 1, on
  M2 (de1d1c4) as on the S2 geometry fix, and the fix has more of them in some cells:

  | Preset, camera pixels per cell | Wrong quads, M2 | Wrong quads, S2 fix |
  | --- | --- | --- |
  | handheld, 2.8 | 2 | 2 |
  | handheld, 3.2 | 4 | 3 |
  | handheld, 3.6 | 1 | 1 |
  | budget-android, 2.8 | 0 | 3 |
  | budget-android, 3.2 | 0 | 3 |
  | iphone-hdr, 3.2 | 2 | 6 |
  | iphone-hdr, 3.6 | 1 | 2 |
  | harsh, 4.8 | 1 | 1 |

  None of their headers was wrong. The located counts there fell slightly too (budget-android at
  3.2: 192 to 186; iphone-hdr at 3.2: 81 to 71). A wrong quad below the reliable sizes relies on the
  header's CRC and, downstream, on each codeword's CRC to keep wrong cells out of the payload.
  Nothing is tuned to move these numbers. **Assigned to M5** (designer's ruling, 2026-11-19).

  **Deferred in M5's leftovers pull request, after v1, as a camera-pixels-per-cell issue.** The
  wrong quads occur at 2.8 to 4.8 camera pixels per cell, below the reliable sizes of section 10,
  step 1, and so below the geometry floor that section 11 builds into condition 2 (4.0 handheld,
  3.6 on `budget-android`, 4.4 under 10-bit HLG), which `calibrate read` never recommends under.
  They depend on how many camera pixels a cell gets, not on the grid's size, so `qrvt encode`'s
  refusal of grids below 120 x 67 (the "Small grids" entry, below) does not cover them. No header
  was wrong, and the header's and each codeword's CRC keep a wrong quad's cells out of the
  payload; M7 checks that side ("Overconfident soft bits and wrong output"). Reducing them would
  mean tuning the detector below its floor, which nothing in version 1 needs.
- **Infeasible, not a defect (designer's ruling, 2026-11-18): `budget-android` 720p12 Gray4
  `normal`.** The row decoded in 1 of 5 sessions with the stand-in and 0 of 3 with x264 (sessions
  with fixed seeds, but whose transfers changed from run to run until the M3 exit fixed the inputs'
  modification times; see below). It was traced in one bounded pass with the simulator's truth, on
  the row's own setting (320 x 180 grid, 1080p30 camera, 12 fps display, 4.62 measured camera
  pixels per cell).

  **How the figures were produced.** A throwaway diagnostic test in `internal/vision`, not in the
  tree, built on the radiometry bench:
  - The bench session is `newRadSession` with 12 code frames carrying inner-code codewords (seed
    0xb0d6).
  - It is filmed by the preset at 12 fps for 24 captures (simulator seed 0x77; 12 or 36 for the
    ablations), with the grid varied to vary the camera pixels per cell.
  - Every capture goes through Detect, the mesh fitter, the footprint sampler, `SamplePalette`, the
    phase field, the equaliser with stripe cancellation and `SoftBits`.
  - For each credited phase, the frame's codewords are decoded as the stripe test does
    (`decodeFrame`: codewords with at least 90% of bits stated).
  - The inner code is switched for `fast` and `robust` by a temporary change to the bench's header.
  - **Not a vision defect.** The raw bit error rate is 0.107 at true positions and 0.109 through
    the pipeline. The mesh is within 0.037 cell RMS. Per-tile oracle levels taken from the truth
    still give 0.102. Cells wholly one frame and partly mixed ones are alike (0.108 and 0.112).
  - **Systematic.** 81-90% of the cells wrong once are wrong in every capture of their frame.
  - **Cause: the optical blur.** Without it the pipeline's bit error rate falls to 0.0024. Without
    noise, shake, rolling-shutter readout or the recorder quantiser it does not move. A cell's four
    neighbours leak into it at 0.51 of its own weight.
  - **The blur chain** matches section 4's model in units (sigma in camera pixels) and order. It
    differs in applying the blur in linear light before the tone curve, which is physically right,
    and in sharpening. A scalar model of both gives a symbol error rate of 0.21 at 4.8 pixels per
    cell, against 0.10 when blurring code values as section 4 did.
  - **Decodability.** Per capture through the pipeline, 9.5% of `normal` codewords decode at 4.62
    measured pixels per cell (4.8 nominal), against 99% at 5.20 (5.4 nominal). A hard-decision
    oracle bound gives 0.73 bits per sent bit against the 0.78 `normal` needs. Soft decoding does
    better than that bound, so the codeword figures are the evidence.

  Section 11's condition 2 is re-derived accordingly, and the row is removed from the matrix
  (section 15). That is this row's M3 exit. The other `budget-android` rows decode in all sessions:
  5 of 5 with the stand-in and 3 of 3 with x264 for black and white `normal` and `robust` and for
  four greys `robust`.
- **The handheld planning rates are simulated (section 11, 2026-11-18).** They await the G1
  recordings. S2's real net rate, about 3.3% of the recording's bitrate at a setting decodable with
  margin, remains the more pessimistic evidence for the 4K rows. At the assumed bitrates it gives
  about 95 KB/s for 4K30 (23 Mbit/s) and 220 KB/s for 4K60 (53), against the handheld table's 112
  and 280.
- **Candidate for M5: neighbour-aware equalisation.** On the row above, at true positions on clean
  cells, a per-capture fit of each cell's level against its edge and diagonal neighbours' mean
  levels, with one round of decision feedback, lowers the four-grey symbol error rate from 0.226 to
  about 0.11 (0.108 with centre-point sampling). An oracle that knows the true neighbours and keeps
  one template per own level and neighbour configuration reaches 0.094. Not built: it would be a new
  step in section 10, and it widens the blur any setting tolerates without changing the conditions
  above.
- **Bench defect: the radiometry bench's true-position sampler.** With the simulator's blur off
  (`budget-android`, 320 x 180 grid, 1080p30), observations taken at true positions through
  `radCapture.region` give a bit error rate of 0.098, where the pipeline gives 0.0024. Oracle levels
  on the same bench samples give 0.0001, and mapping every cell corner exactly (`nodeStep` 1)
  changes nothing. So the fault is in what the bench feeds the equaliser (its palette or anchor
  sampling), not in its cell sampling. Not a few-line fix, so not fixed. Results that use the bench
  with blur off should not be trusted until it is. **Assigned to M5** (designer's ruling,
  2026-11-19). **Deferred in M5's leftovers pull request, after v1:** finding the fault means
  tracing the bench's palette and anchor sampling, an investigation, not a small fix. No M5 result
  rests on the bench with blur off (M5's colour diagnosis ran with the blur on), and the warning
  above stands until it is fixed.
- **Coverage margins (M3 part 2).** PR #48's first run failed the coverage gate on windows-11-arm
  alone: `internal/pipeline` at 95.0% (95.2 to 95.4% on the other runners; the error paths of the
  repair, the shard store and the hash check were never covered, and two cancellation returns
  only sometimes). Deterministic tests of those paths bring it to 96.5% (measured over three runs,
  with the defensive guard in `attemptDue` kept uncovered). `internal/video` stood at 95.8%
  (windows-2025) and 95.6% (windows-11-arm) in that run: a margin item for the next pull request
  that changes `internal/video`, not fixed in this one. **Assigned to M5** (designer's ruling,
  2026-11-19). **Deferred in M5's leftovers pull request, a candidate for M8** (CI and test
  infrastructure): no M5 pull request has changed `internal/video`'s code, and the shortfall
  showed only on the Windows runners, whose coverage is measured in CI alone, so a fix could not
  be checked locally within this pull request. The gate fails loudly if the margin is lost.
- **Round-trip matrix (M3): one row fails.** `TestRoundTripMatrix` with `QRVT_LONG_TESTS=1` runs
  every row of section 15 through the public API with five sessions each (fixed session ids and
  seeds; repeatable since the M3 exit, which fixed the inputs' modification times, below): the
  files (6.5 KB) are encoded to an MP4 by the embedded engine, decoded, filmed for two passes (three
  on `harsh`) by the preset's camera with the pure-Go recorder stand-in, not x264 at the preset's
  bitrate, and decoded. 21 of the 22 rows decode in all five sessions. `budget-android`, 720p at 12
  fps, Gray4 `normal` decodes in 1 of 5 (short by 1 to 6 shards of one block), and in 1 of 8 further
  random sessions with 3 passes. The cause is the channel, not the summing: each capture shows a raw
  bit error rate of about 0.10 (4.8 camera pixels per cell, blur 1.5, sharpening 0.8, quantiser step
  about 11), and the errors repeat between captures of a frame, so summing them gains little. The
  row meets section 11's feasibility conditions (camera at 2.5 times the display rate, 4.8 pixels
  per cell against 4.5, q = 22 against 7.7), so it was a defect to trace in vision or the simulator.
  It was traced on 2026-11-18, and the condition was found wrong: the row is infeasible and was
  removed (the entry above). CI runs one row per preset (Gray2 `normal` for `budget-android`), one
  session each. The matrix's payload is small (F 4 to 12), so it does not exercise many blocks.
  **The matrix does not yet use x264 at the preset's bitrate** as section 15 asks
  (`video.EncodeConfig` has a quantiser, no bitrate); the next M3 piece adds it (designer's ruling,
  2026-11-17; section 15 unchanged). Burst loss is tested on a perfect recording only (14.7% of the
  frames lost in one run decodes), with one block, where a burst and scattered loss cost the same.
- **Vision under strong simulated noise (M3).** Before the inner code fails, location and the
  crediting of cells do. On a perfect 480p Gray4 capture with Gaussian noise added per pixel, the
  credited share is 0.92 at sigma 10 and 0.22 at 12 with no bit error, and nothing at 15; the
  phase field returns zero weights once anchor quadrants hold a sample at 0 or 255. The `ideal`
  preset with sensor noise 12 (camera 1080p) credits nothing; `tripod` at 1080p holds to noise
  12 and fails at 16. With noise on the data cells only, detection fails first. So
  `TestSoftBitsAddUp` gives the decoder soft bits from a BPSK channel directly instead of a
  filmed recording. A decode-level version was tried with the whole capture's contrast reduced
  to 0.3 and noise on the data cells only: at sigma 14 each recording decodes 3 or 4 of 4
  frames, and from sigma 16 location fails, so no setting isolates the summing; not added.
- **Real recordings through the decode path (M3, `-tags realdevice`).** The S2 pattern carries
  no codewords, so the public decode finds no descriptor (recording 1: no blocks known, after
  255 s) and the check decodes each frame's summed soft bits against the all-zero codeword with
  the inner code and its CRC (the coset of the all-zero shard; `internal/pipeline`
  `realdevice_test.go`), with `normal` and, through `robust`'s interleaver, `robust`. Over the
  six recordings no codeword decoded to anything but zeros. At the settings S2 calls
  conservative: `normal` at a 12 fps display with Gray2 or Gray4 at 6 or more camera pixels per
  cell decoded every codeword tried on recordings 1 and 2; at a 30 fps display filmed at 60 fps
  (recording 6, 7.8 pixels per cell) Gray2 6,786 of 6,842 and Gray4 11,252 of 11,252; `robust` at
  a 30 fps display filmed at 30 fps decoded 93-100% on recording 1 (Gray4 at 4-pixel cells 13,860
  of 14,630) and on recording 2 Gray2 at 4-pixel cells 8,827 of 8,932 but Gray4 only 5,381 of
  18,018 (the 29.98 fps camera beating against the display). RGB8 at 4-pixel cells decoded
  nothing with `normal` anywhere. Laptop recordings 3 to 5 are limited by location (the corners
  issue above). No margin recordings exist yet.
- **Colour on simulated handheld (M4's exit; for G1 and M5).** At 12 and 30 fps on 4-pixel cells
  (about 6.2 camera pixels per cell), colour decodes every codeword with `fast`, `normal` and
  `robust`, while four greys `fast` decodes 13%; colour is not established (never re-derived
  under linear-light blur, section 11), so `calibrate read` recommends colour `fast` as measured
  on the device, beside four greys `normal`, the best established step. To be checked against
  the G1 recordings.
- **Decode exits 1 without guidance when codeword 0 decodes but the descriptor's CRC fails (for
  M5).** Reproduction: 3 frames of a 212 x 120 transfer whose every codeword is a valid codeword
  of random shards (codeword 0 included): `qrvt decode` stops with "invalid stream descriptor:
  CRC mismatch", exit 1, no guidance. Making it a guided shortfall changes Decode's error class.
  **Done in M5's first pull request:** the error and exit 1 stay, and guidance is added for decode
  and inspect (section 13, "A refused stream descriptor"; designer's ruling, M5); the reproduction
  is a case of the long `TestFailureGuidanceEndToEnd`.
- **Steps that decode on simulated `budget-android` beyond the expected one (M4's exit; G1
  evidence).** Its best established, feasible step is the expected 12 fps, 8-pixel cells, four
  greys `normal`, but steps of a higher planning rate also decode, in three groups: not
  established, black and white on 4-pixel cells at about 3.06 camera pixels per cell, below the
  floor (3.6 in planning, 4.0 as read applies it; `robust` with margin, `normal` without), and
  colour on 8-pixel cells at 12 fps; established but infeasible by condition 1, the 30 fps steps
  of four greys `normal` and `robust` on 8- and 12-pixel cells and black and white on 8-pixel
  cells, which decode though the camera runs only at the display rate; and not established at
  30 fps, `fast` and colour on 12-pixel cells. To be compared with the G1 recordings.
- **The first real recordings (G1, Phone A, recording 1).** A real phone recording of the 1920 x
  1080 calibration video, 3840 x 2160 HEVC at 59.96 fps and 64 Mbit/s (5,282 frames, 88 s),
  measured 6.8 camera pixels per cell on 8-pixel cells. Four greys `normal` decoded 100% at 12
  and 30 fps with every frame seen, `fast` 100% and 99%; read recommended 12 fps, four greys
  `fast`, measured, and no 30 fps setting, because condition 1 refused 59.96 fps against twice 30
  (fixed: a 1% allowance, section 11). An earlier file was a re-compressed copy, 1280 x 720 at 30
  fps and 4.5 Mbit/s, which measured 4.6 camera pixels per cell on 16-pixel cells and gave colour
  `fast` with nothing saying it was a copy (fixed: `Recompressed`, section 13). Records:
  - **Analysis time (performance, after v1).** Reading the 88 s 4K60 recording took 46 minutes 24 s.
  - **Real colour fails where the simulator passes (M5).** On 8-pixel cells at 6.8 camera pixels
    per cell, colour `fast` decoded 0% and `normal` 61% and 17%, where the simulator decodes
    colour fully at about 6.2 (the colour item above). That answers part of the colour question:
    colour stays not established. **Localised by M5's colour diagnosis** (one pass; the real
    recording's colour and four-grey 8-pixel steps and its 12 fps colour 16-pixel step, about 5
    minutes of reads, against the same steps simulated on `handheld-g1` at blur 0.8, through the
    same detector, mesh, sampler, equaliser and soft bits, with every cell's true level known).
    Per stage, real against simulated, on 8-pixel cells:
    - *Palette read.* The palette's large patches agree with their nominal colours on both (blue's
      Cb 237.6 real, 237.7 simulated, against 240): not the stage.
    - *White balance.* Palette white reads (218.9, 127.4, 131.6) on the phone and (225.6, 124.5,
      130.8) simulated: a few codes either way, not the stage.
    - *Colour at the cell scale (4:2:0 and beyond).* Diverges. The data cells keep 0.36 of their
      nominal colour swing on the phone and 0.79 simulated (0.80 and 0.96 at 13.7). Brightness keeps
      0.71 and 0.90 on colour cells (0.79 and 0.80 on four greys, which match). The eight colours
      collapse in pairs that differ only in blue (black and blue, green and cyan, red and magenta,
      yellow and white): the nearest level is wrong for 22% to 24% of the cells on the phone and
      none simulated, and 7.8% and 8.3% of the raw bits are wrong, against 0.0006% simulated.
    - *Equaliser.* It follows the merged clusters: its centres miss the true levels' means by up
      to 12 codes in brightness and 9 in Cb on the phone (under 1 simulated), and the levels'
      spread is 7 to 23 codes (2 to 13 simulated). A consequence of the stage above, not its own
      divergence.
    - *Soft bits.* Overconfident on the phone's colour: bucket 1 (|s| 12 to 24) shows 0.054
      observed against 0.013 stated, 4.3 times (2.8 times simulated, on few bits).

    Colour blur 4, the camera's colour resolution below its brightness resolution, now reproduces
    the failure in `handheld-g1` (section 15, "Fitted to one phone"). The phone's own colour
    threshold between 6.8 and 13.5 is still not measured, so colour stays not planned below about
    13.5 (section 5).
  - **`handheld-g1`'s soft bits are overconfident; the real phone's decoded with margin.** Found
    in M5 and localised by M5's colour diagnosis; not in M5 and not on version 1's critical path
    (designer's ruling, M5). Kept, with its localisation, under "After v1" ("Overconfident soft
    bits").
  - **60 fps on 16-pixel cells (G1 evidence).** The simulator's camera rate is locked to the
    display (60 against 60), so it cannot reproduce the phone's passes there, where the real camera
    ran at 59.96 fps: four greys and colour passed on the phone and fail in `handheld-g1`.
  - **Black and white below the floor (G1 evidence).** Black and white on 4-pixel cells, at 3.4
    camera pixels per cell, decoded 100% at 30 fps on a real phone, below the handheld floor of
    4.0. The floor is unchanged.
  - **The labels (wording, M5).** "passed" and "passed with margin" read inconsistently on steps
    that decoded 100%. **Done in M5's first pull request:** a step that passed with margin says so
    whether or not its setting is established, with "not established" beside it when it is not
    (section 13).
  - **Frames seen.** At 12 fps, 4-pixel cells, black and white, the step showed "17 of 48 frames
    seen" beside 100% decoded.
  - **ExposureTooLong printed twice (wording, M5).** In `calibrate read`'s plain output a
    warning, `ExposureTooLong` among them, is printed once live and again after the summary.
    **Done in M5's first pull request:** plain output prints each warning once, after the summary
    only when no event carried it (section 13); decode had the same repetition.
  - **Decode's ExposureTooLong (for M5).** Decode and inspect raise `ExposureTooLong` when a
    capture shows no single code frame, whatever the camera's rate, so a camera at the display
    rate, where every capture spans two code frames, gets the same false warning `calibrate read`
    gave on its 60 fps steps (read now raises it only under section 13's criterion). Decode is not
    changed here. **Done in M5's first pull request:** decode and inspect apply `calibrate read`'s
    criterion, judged per recording, and stay silent when the camera's rate or the display rate is
    not known (section 13); only when the warning is raised changed (designer's ruling, M5).
- **The real-device harness (M5).** "Add each G1 recording as a local regression clip".
  **Done in M5's second pull request:** `go run ./tools/dev realdevice` and its local manifest
  (section 17). Its first run, on G1's three recordings at the second pull request's head, one at a
  time on the 16-thread machine of section 17, with the embedded engine:

  | Recording | Result | Wall | Frames seen | Clean | Captures applied | Tail | Warnings |
  | --- | --- | --- | --- | --- | --- | --- | --- |
  | Phone A, sample 1 (four greys `normal`) | pass, output SHA-256 as expected | 10 min 41 s | 895 of 1,000 | 90.5% | 1,859 of 2,131 | 0.48 s, 1 capture ahead | none |
  | Phone A, sample 2 (four greys `fast`) | pass, output SHA-256 as expected | 8 min 3 s | 703 of 816 | 81.8% | 1,503 of 1,798 | 0.02 s, none ahead | none |
  | Phone A, calibration | pass, the expected recommendation and best established setting | 39 min 48 s | 2,434 of 2,544 (over the steps) | | 5,282 of 5,282 | | none |

  The expected hash of both samples is that of the payload, the project's linux/amd64 binary built
  at 5cf67c0 by `tools/dev build`, which rebuilds byte for byte (in a tree with an untracked file,
  as the payload's build records a modified tree). The calibration's expected setting is G1's:
  30 fps, 8-pixel cells, four greys `fast`, 262.4 KiB/s, measured; best established, four greys
  `normal`, 215.6 KiB/s. `ExposureTooLong` no longer fires on either sample (M5's first pull
  request). The calibration read took 39 min 48 s, against G1's 46 min 24 s ("Analysis time",
  above), reading every capture; a calibration has no early stop. **Since M5's third pull
  request** decode reports the margin itself (section 13, `Margin`,
  `DecodeReport.CapturesRecorded`), and `encode` and `calibrate read` advise filming two loops,
  one and a half at the least, as sample 1's 1,859 of 2,131 captures left a thin margin.
- **Does decode run the vision chain after it has enough? (M5, designer's ruling (f)).** No.
  Decode stops reading at the capture that completes the last block (`decoder.complete`, checked
  after every capture applied) and drops the results still on their way; the harness's "tail",
  from the last capture applied to the repair's start, measured 0.48 s on sample 1 (1 capture read
  ahead and dropped) and 0.02 s on sample 2 (none), under 0.1% of either decode. Nothing to fix.
  Of the captures the samples did not need (272 and 295), all but about one are never decoded:
  the recordings ran on past the point where the decoder had enough. Why so few captures are read
  ahead: the video decoder, not the vision chain, bounds a 4K decode. Through both samples the
  engine's worker process ran at one core, and the test process, the vision workers included, at
  about one and a half (sampled with `ps` and `top`) of the 16 threads, so the vision workers wait
  for captures and the read-ahead stays near empty; the decode speed is the embedded engine's HEVC
  decoding (after v1, "4K decode time on real recordings").
- **Stripe cancellation and moire detection (M4, done in M5 on the simulator only).** M4 left
  `Moire` never raised: the vision chain cancelled stripes without reporting them. **Done in M5:**
  the equaliser measures the stripes it removes (`Field.Stripe`), `pipeline.Scan` passes the
  measure on, and `calibrate read` raises `Moire` above 0.04 of the black-to-white span on average,
  advising a change of distance (section 13); an additive warning on the existing code, with no
  change to Decode's results. Stripe cancellation is asserted on `handheld` at fringe amplitude 24
  and, since at blur 0.8 amplitude 24 decodes every codeword with it off, on `handheld-g1` at 32
  (section 10, step 6, and section 15, with the figures). **Accepted on the simulator only; not
  verified on real footage:** G1 filmed no tripod or shaky take, and nothing is known of moire in
  the one handheld calibration recording. The 0.04 threshold is simulator-derived, not
  established and not checked on real footage: `handheld` with its own fringes measures about
  0.012, and fringes of amplitude 16 about 0.05. A real phone's sharpening, noise reduction or a
  glare patch (which stripe cancellation answers with waves, section 10, step 5) may measure
  differently. The simulator's fringes are plane waves of one period; real moire of several
  beats, and the sub-pixel stripes the simulator can draw, are not tested.
  **A false `Moire` warning on a real recording is possible and unmeasured.** It is to be looked
  at when the real recordings are next run at M5's exit, if the owner permits that run. **At M5's
  exit** (below) the owner permitted it, and no `Moire` warning was raised on Phone A's
  calibration recording; the threshold stays simulator-derived, not checked on real moire.
- **Merging several recordings (M3, done in M5 on the simulator only).** Built in M3 (section 10,
  "Merging and resuming"; section 7, rule 7): recordings are read in order into one decode's
  accumulators and shard store, keyed by session and frame index, and the capture count jumps by
  two between recordings so that no capture of one is taken as adjacent to a capture of another.
  **Done in M5:** filmed tests pin what this section claims, with no change to the decoder
  (section 15, "Two partial recordings", with the figures): a stopped and restarted pair, the
  second started mid-loop after a gap; three recordings; either order; and a recording of another
  transfer passed between them, which is ignored and leaves the `ShortError` and its blocks as
  they were. No defect was found. **Accepted on the simulator only; not verified on real
  footage:** G1 filmed no stopped and restarted pair, and the optional check of cutting a real
  recording into two files was ruled out for this item (the real recordings were not read).
  Limits, as built and not changed: the decode keeps to the transfer of its first located capture
  across all its recordings (SECURITY.md T2), so with a recording of another transfer passed
  first, that transfer is the one decoded (its files, when its recordings suffice) and the
  intended recordings' captures are counted as another transfer; on a shortfall the failure
  guidance asks to decode each transfer's recordings separately (section 13). And reading stops
  once every block can be rebuilt, so a later recording may be read in part or not at all.
- **Glare margin against grid size (M3 exit, 2026-11-19).** Section 15's glare margins were
  measured on a 212 x 120 grid (`normal` with a 5% patch decodes at 6.4 camera pixels per cell,
  `robust` with 20% at 1600 x 900) and do not carry over to the smallest grids: on a 120 x 120 grid
  each decoded at 3 of 4 patch positions. The likely cause, not traced, is that the cells the glare
  rule gives up around a patch are a fixed number of cells, a larger share of a small code.
  **Assigned to M5:** characterise the glare margin against grid size. No small-grid assertion is
  made until then. **Deferred in M5's leftovers pull request, after v1:** characterising it is a
  sweep of grid sizes, patch sizes and positions with a cause to trace, an investigation, not a
  small fix. Section 15's glare margins stay stated for the 212 x 120 grid they were measured on;
  the smallest grid `qrvt encode` now writes, 120 x 67, is smaller than the 120 x 120 that lost a
  patch position, so no glare margin is claimed for small grids.
- **Small grids.** The confirmation needs eight located anchors (section 10, step 1), and the
  anchor lattice (every 32 columns and 30 rows) gives small grids fewer, so they are never located,
  even on a perfect capture where the header reads and every anchor is found:

  | Grid | Presets | Anchors | Located |
  | --- | --- | --- | --- |
  | 53 x 30 | 480p at 16-pixel cells | 2 | no |
  | 80 x 45 | 720p at 16 | 2 | no |
  | 80 x 60 | a 960 x 720 test plan at 12 | 4 | no |
  | 106 x 60 | 480p at 8, 720p at 12 | 6 | no |
  | 120 x 67 | 1080p at 16 | 8 | yes |
  | 120 x 90 | | 12 | yes |

  A finder module is H/135 pixels whatever the cell, so the finders and the header are large
  enough; the fix is a denser anchor lattice for small grids, a FORMAT change with its own pull
  request. `TestDetectSmallGrids` characterises today's behaviour (120 x 67 added in M5's
  leftovers pull request, located on its one run). **Done in M5's leftovers pull request
  (designer's rulings, 2026-11-30 and 2026-12-02): `qrvt encode` refuses a grid below 120 x 67**,
  the smallest grid the vision tests locate, so 1080p at `--cell 16` is accepted. The bound is
  taken from the tested points only (not from the eight-anchor rule), and is tested on both sides:
  120 x 67 is accepted, 119 x 67 and 120 x 66 are refused. The refusal is a usage error (exit 2)
  naming the grid, the minimum and one fix: the largest smaller `--cell` that works or, when none
  does, the smallest `--resolution` that works at the cell given, for example "--resolution
  848x480: 106 x 60 cells at --cell 8; the decoder locates grids of at least 120 x 67: use --cell
  4". It is encode-side validation in the command line (`fitCell`), with no FORMAT change.
  `calibrate make`'s own minimum of 120 x 90 (section 13) is unchanged and is the more
  conservative figure. **The root API does not refuse small grids; a GUI or library caller must
  apply the same minimum** (a candidate for M8 or after v1); the same holds for portrait frames
  since M8 (after v1, "Portrait grids"). The lattice change that would make
  the smaller grids locatable is after v1 ("Small grids: the denser anchor lattice", below).
- **Mirrored recordings (M5; FORMAT.md section 4.1). Done, simulated only.** Deferred from M2. The
  detector tries a mirror image last, within the six confirmations per scan (section 10, step 1);
  FORMAT.md section 4.1 now says that the finders do not reveal a mirror image and that the header
  decides on a square grid (decoder guidance only, no layout change, format version unchanged).
  Ordinary captures get the quad and result they got before. **Not verified on real footage**: no
  mirrored recording exists. **Limit:** a mirrored capture with a finder hidden is not located (no
  mirrored three-finder path).
- **Synthetic "as filmed" clips (M5; section 15, test videos). Done.** Moved from M3 (designer's
  ruling, 2026-11-19); budget ruled 2026-11-30: at most 300 KB a committed clip and 2 MB in all,
  and a useful clip that cannot fit is generated at test time. `go run ./tools/dev testvideos`
  makes one clip per simulator preset (7) and one per single impairment on `ideal` (16) from
  fixed inputs and seeds. Nine are committed, 1,810,332 bytes; `budget-android` (675,279 bytes)
  and `harsh` (1,646,454) exceed 300 KB, `iphone-hdr`'s 10-bit clip is outside version 1, and
  eleven impairment clips do not fit the 2 MB, so those fourteen are generated at test time.
  Every clip decodes to its payload (long run, 2026-12-02). Always on: the manifest, the
  committed clips' hashes and the budgets, and one clip decoded (about 2 s locally); long only:
  every clip regenerated and compared byte for byte, and every clip decoded. Synthetic only:
  nothing in them comes from a real recording. Regeneration gave the same bytes on linux/amd64 and
  on linux/arm64 under emulation (section 16); darwin/arm64 and Windows were not compared, and no
  CI job regenerates (the always-on tests hash and decode the committed bytes). Under the race
  detector the always-on decode is skipped (13.5 s there, 1.9 s without).
- **M5's exit (2026-12-03, on main at 62c9f05). Done.** Three steps, run one after the other on
  the 16-thread development machine, uncached:
  1. **The full long run** (`go run ./tools/dev test -long`, section 17). Every package passed
     except one `tools/dev` test, `TestSetupShBoundedCleansUp/sh`, which reported "a watchdog's
     sleep ... outlived bounded by 5 s" (the test's log also read "0 interrupts met the residual
     window before the trap", which is not a failure). By the designer's ruling the step counts as
     passed with the failure recorded; the test is now long only, out of CI (section 19, M8,
     "The setup-script test's flake"). Per package:

     | Package | Time | Package | Time |
     | --- | --- | --- | --- |
     | root | 2,289.5 s | `internal/frame` | 1.1 s |
     | `internal/calib` | 665.9 s | `internal/modem` | 0.01 s |
     | `internal/channel` | 0.2 s | `internal/payload` | 74.3 s |
     | `internal/cli` | 63.8 s | `internal/pipeline` | 901.1 s |
     | `internal/cli/ui` | 1.4 s | `internal/prng` | 0.01 s |
     | `internal/fec` | 0.5 s | `internal/render` | 1.3 s |
     | `internal/fec/conv` | 36.1 s | `internal/video` | 174.8 s |
     | `internal/fec/ldpc` | 2,487.0 s | `internal/vision` | 2,673.2 s |
     | `internal/fec/rs` | 1.2 s | `spikes/pattern` | 78.6 s |

  2. **The calibration exit matrix** (`TestCalibrationRecommends` with `QRVT_CAL_MATRIX=1`,
     section 13, M4's exit criterion): passed in 12,260 s, the calibration video made in 63 s. On
     every preset but `harsh` the best established step is section 11's setting itself (distance
     0); `harsh` is logged only:

     | Preset | Time | Best established | Primary recommendation |
     | --- | --- | --- | --- |
     | `ideal` | 1,755 s | 30 fps, 4-pixel cells, four greys `normal`, 288,000 B/s | 30 fps, 4-pixel cells, colour `fast`, measured, distance 2 |
     | `tripod` | 2,016 s | as `ideal` | as `ideal` |
     | `handheld` | 2,202 s | as `ideal` | as `ideal` |
     | `iphone-hdr` | 2,200 s | 30 fps, 4-pixel cells, four greys `normal` | as `ideal` |
     | `budget-android` | 3,316 s | 12 fps, 8-pixel cells, four greys `normal`, 28,416 B/s | the same setting, not measured |
     | `harsh` | 706 s | logged only | logged only |

     Simulated only: the matrix films the simulator's presets, not a real camera.
  3. **The real-device harness** (`go run ./tools/dev realdevice`, section 17), the one run the
     owner approved, read-only on the recordings: passed in 3,910 s. All three entries pass with
     no warning of any kind, `Moire` included, so the false `Moire` warning left open above was
     not raised on Phone A's calibration recording. The margins are identical to the first run's
     (2026-11-30, "The real-device harness", above); the wall times are this run's:

     | Recording | Result | Wall | Frames seen | Clean | Captures applied | Tail | Warnings |
     | --- | --- | --- | --- | --- | --- | --- | --- |
     | Phone A, sample 1 | pass, output SHA-256 as expected | 11 min 32 s | 895 of 1,000 | 90.5% | 1,859 of 2,131 | 533 ms, 1 capture ahead | none |
     | Phone A, sample 2 | pass, output SHA-256 as expected | 9 min 24 s | 703 of 816 | 81.8% | 1,503 of 1,798 | 29 ms, none ahead | none |
     | Phone A, calibration | pass, the expected recommendation and best established setting | 44 min 15 s | 2,434 of 2,544 (over the steps) | | 5,282 of 5,282 | | none |

     The calibration recommends 30 fps, 8-pixel cells, four greys `fast`, 262.4 KiB/s, measured;
     best established, four greys `normal`, 215.6 KiB/s, as on 2026-11-30.

  What M5's exit rests on the simulator only, not on real footage: merging several recordings,
  stripe cancellation, moire detection and its 0.04 threshold, mirrored recordings, and every
  G1 take that was not filmed (the opening of this group). No planning figure changed at the exit.

#### M7: final security pass

The plan (owner's decision, 2026-11-30): M7 takes every parked security bound, among them the
hostile-input memory and time bounds, the 4K and 8K cases and the largest grid, calibrate read's
frame mappings outside the cap, the engine's 512 MiB and the fuzz corpora. A bound that cannot be
met becomes a stated limit in SECURITY.md, with its refusal behaviour.

- **For M7: overconfident soft bits and wrong output.** Confirm that overconfident soft values
  (section 19, "After v1", "Overconfident soft bits") cannot make the decoder emit wrong output
  rather than an error. The CRC and the stream hash should already guarantee it; M7 checks it.
  **Checked in M7's sixth pull request** (`internal/pipeline` `TestOverconfidentSoftBits`, always
  on, 0.65 s run alone, making `FuzzDecodeSoft`'s shared transfer included): every code frame shown once with
  every soft bit at the decoder's full confidence, 127, and one data-shard codeword forged from its
  frame's true codewords. The inner code and the CRC-32C at the end of each codeword's information
  are linear but for the CRC's constant, so the sum of two codewords satisfies every parity check
  and fails only its CRC: it is never stored, the outer code rebuilds the shard, and the transfer
  decodes exactly. The sum of three satisfies the parity checks and the CRC with a wrong shard:
  only the stream hash refuses it, `ErrStreamHash`, nothing written. The true codewords negated
  end in a `ShortError`. Each decode's whole folder tree is checked, folders included. Mutants
  that drop the CRC from the inner code's acceptance or the stream-hash check fail the test
  (without the stream hash the file's own SHA-256 in the manifest refuses it, but an empty output
  folder is left behind).
- **For M7: calibrate read's frame mappings sat outside its soft-bit count (`held`).** The figure
  given, about 81 MiB for the largest plan a header can recover to (7680 x 4320), was not the
  largest: M7's fifth pull request found 106.0 MiB of tables at 8016 x 2592, and 105.6 MiB within
  the 8K capture limit at 6768 x 3072 (an upper-bound sweep of every recoverable size, then exact
  figures). The grid-cell limit of M7's third pull request does not bind here, since condition 4
  caps a segment first.
  **Done in M7's fifth pull request (designer's ruling, proposal A):** every mapping built counts in
  `held`, 4 bytes per bit position and 8 KiB, never subtracted; the cap stays 256 MiB, and nothing
  is refused. The worst plan counts 106.6 MiB, at most half the cap (`TestWorstPlanMappings`; the
  long-only `TestPlanMappingsBound` sweeps every recoverable size's upper bound against it); real
  plans never decode a frame early (`TestRealPlansSoftRoom`, `TestAnalyzeFilmed`), and a run forced
  to, with a small cap, reports the same steps and recommendation (`TestAnalyzeEarly`; section 13).
  Bounding the sizes a header may recover to was not taken. **Caveat, accepted without a warning
  (designer's ruling):** with a cap below the mappings, frames are decoded as they arrive instead
  of after their captures are summed, which on noisy captures can understate the decoded counts,
  with no warning; an understated count errs on the safe side for a recommendation, and if the cap
  were ever reached that would be the only effect. No real plan reaches it: `TestRealPlansSoftRoom`
  checks the sizes it lists, mappings and 12 open frames of the largest segment within the cap,
  and `early == 0` holds in `TestAnalyzeFilmed`; `TestPlanMappingsBound` bounds the mappings alone.
  **A hostile recording cannot hold more open frames,** because the bound of 12 is structural: a
  capture yields at most one frame per phase, 4 in all (`captureWorker.see`); `Scan` hands
  captures to the sink strictly in order, their indices consecutive (`scanRun.recording`); and
  `Analyze` decodes every frame whose last capture is two or more behind (`analysis.finalise`),
  a new recording starting three indices on. So at most 8 frames stay open between captures and
  12 while one is added; the worst listed plan, 8016 x 2592, holds 106.6 MiB of mappings and
  81.1 MiB of open frames, under the 256 MiB cap.
- **M7's security review of CI and release (2026-12-05).** An independent review of the workflows,
  the release job and `tools/dev`'s tool handling. Fixed, each with a regression test that failed
  first (`tools/dev` `workflows_policy_test.go`, `TestFindRefusesUnverifiedPATH`); not every test
  came first: `TestVerifiedTool` came in with the F10 fix and `TestCommandFailure` with the
  fuzz-listing fix (below), and the fix PR's independent review found two gaps, closed by
  `TestFindChecksTheStamp` (find no longer calling `verifiedTool` passed every test) and
  `TestOsslsigncodeStepVerifiesTheHash` (deleting the `sha256sum -c` line passed every test), each
  shown failing with its mutant. release.yml
  installed osslsigncode, which receives the Authenticode certificate, from the runner's apt,
  unpinned (now Ubuntu 24.04's 2.8-2 package from Launchpad, SHA-256 checked, installed with
  dpkg); SECURITY.md section 8 claimed the ffmpeg rebuild script is in the repository, which it is
  not (now a release prerequisite: no `v*` tag before it exists; M8: see SECURITY.md section 8); `tools/dev`'s `find` took any
  executable on PATH that printed the pinned version (now only the copy `install-tools` installed,
  its SHA-256 checked at each use); and the workflow policy missed `pull_request_target` as a flow
  mapping, the triggers that run with secrets on events any user or fork can cause, job-level
  `read-all` and `write-all`, a `go install` split over lines, a quoted `uses` key, goreleaser-action
  at latest or a range, and unpinned job container and service images (section 17). No existing
  workflow's behaviour changed but the osslsigncode step's. **Deferred to M8:** release-please's
  fallback to `github.token` (a tag it creates does not start release.yml); the hash of the
  GoReleaser binary that goreleaser-action downloads; naming the release signer's identity in
  SECURITY.md; tests in release.yml, which runs none; and the ffmpeg rebuild script itself.
- **Performance, noted and not tuned (M3).** Decoding reads each recording with one video
  decoder, always with the colour planes, and the owning goroutine runs every LDPC attempt itself;
  the encoder joins runs with one engine instance. Eviction rescanned every frame's soft bits each
  time the cap was exceeded, O(frames x C x sent bits) per eviction, until PR B of M3 part 2
  (below). Per-frame bookkeeping was outside the 256 MB cap: each frame seen (at most F; a capture
  can credit up to four frames, three from one header's phases and a fourth from a second header)
  keeps C `done` flags and C slice headers, about 25 C bytes: 3.8 KB at C = 151 (250 MB at F =
  67,112), and about 200 KB at the largest grid's C, so a long recording claiming that grid could
  have held gigabytes. **Under the cap since M3 part 2:** a record counts 96 + 25 C bytes beside the
  soft bits; over the cap the least confident frame's soft bits go first, then the record of the
  frame seen least recently; the frames seen are counted in a bitset of F bits (at most 512 KiB,
  beside the cap). A frame seen again after its record went is decoded again, and its shards,
  already stored, are not counted twice (`TestBookkeepingUnderCap`, `TestDroppedRecordCountsOnce`).
  **Re-examine, for M7:** a hostile or looping recording that keeps the decode at the cap made every
  capture evict, rescan everything held (up to 256 MB) and decode codewords again: 489 ms a capture,
  59 s for 120 of them. Since PR B of M3 part 2 the eviction order lives in two heaps updated
  as soft bits are added (least confident first, then least recently seen, as before): 0.2 ms a
  capture at the full cap, and 200 captures there within the test's time and heap thresholds,
  asserted in the long run (`TestEvictionLoopCost`); the steps per capture do not grow with what is held, nor does a
  capture's time, which tells a rescan from the heaps (`TestEvictionWorkBounded`: 47 times at 1,600
  frames against 40 for the rescan, about 1.1 for the heaps; `TestEvictionCycle`, always).
  Re-decoding a frame whose record went is bounded per capture by the codewords of the frames it
  credits. **Decode memory (PR B):** the vision workers had been one per CPU, about 50 MiB each at
  4K, so a 4K noise recording grew the heap by 836 MiB at 16 CPUs and would reach about 1.2 GiB at 24;
  they are now capped by memory from the probed capture size, at half the decode's 640 MiB budget
  (SECURITY.md section 5: 6 at 4K, 1 at 8K; 360 MiB for 4K noise at 16 and 32 CPUs). That model held
  for noise only (review of PR B): a capture that shows a code runs the grid stage, sampling, the
  tile equaliser with stripe cancellation (about 200 MiB a 4K capture) and the soft bits (about 64
  MiB), whose memory grows with the grid. The reviewer measured the encoder's 4K output in
  modulation 3 (RGB8) before the 256 MB store filled: 510 MiB of heap at 1 worker, 1,224 MiB at 3,
  about 3.5 GiB at 12 (the cap then; 2 GiB even at GOGC=10, so live), and 1,863 MiB at 8K with 3; a
  header can claim about 6 times the cells at 4K. **The grid stage's memory model** (designer's
  ruling (a)): one capture's stage holds 600 bytes a data cell and 16 MiB, from the heap's growth
  over one capture's stage on the encoder's output, modulations 1 to 3 measured (peak live about
  equal at 4K; modulation 3 allocates most); 4 (Gray8) is not produced by the encoder and is
  unmeasured: in modulation 1, 84 MiB for 117,112 cells (1920 x 1080, 4-pixel cells; 71 MiB in a
  second run), 283 MiB for 469,088 (3840 x 2160; 267 MiB in a second run), and modulations 2 and 3
  at 4K 183 and 188 MiB; the frame's size does not enter (the 480 x 270 grid at 3840 x 2160 held 67
  MiB, the 960 x 540 grid at 7680 x 4320 285 MiB). A gate admits the stage at that weight against
  what the workers' captures leave of the budget, at least half, in order of arrival; a stage whose
  weight exceeds the budget takes all of it and runs alone; nothing is refused (a refusal rule is a
  limit change, with its own design). Each capture's weight is its own grid's, so alternating grids
  cannot raise the concurrency (`TestStageGateGridChange`); `TestStageConcurrencyByGrid` asserts
  fewer at once as the grid grows, never fewer than one. The stage's buffers are the capture's, not
  kept by the worker. **Measured in M3 (long run, `TestLocatedRecordingResources`), corrected in
  M7:** M3 recorded 24 captures of the 4K output at 3840 x 2160, 834 MiB of heap growth at
  GOMAXPROCS 16 and 883 at 32 in 12.3 and 12.6 s, as a recording within the bounds. That transfer
  completed at its third capture, so the figures are an early completion's, not 24 captures'; M7's
  measurements (below) found an ordinary 4K-preset recording that falls short at 112 s and 1,294
  MiB. Also measured in M3: the same decode with 256 MiB held to stand for a full store, 1,121 MiB
  of growth at GOMAXPROCS 16 and 1,106 at 32 besides the store (reviewer's measurement); 8 captures
  at 7680 x 4320 of the 4K grid, one worker, 1,096 MiB (1,114 in a first run: the reader's three
  capture buffers at 99.5 MB each and the GC's headroom over them; the memory model therefore counts
  three captures a worker, not two, as measured; the code's estimate, 6 x width x height, is
  unchanged); 6 captures at 3840 x 2160 of a 2,047 x 1,393 grid (2,567,107 cells, a model weight
  of 1,484 MiB, so alone), 1,799 MiB and 107 s, about 18 s a capture alone; and noise (848 x 480:
  0.3 s, 126 MiB; 3840 x 2160: 1.7 s, 360 MiB). M3 added no refusal and no time limit (designer's
  ruling). **Settled in M7's third pull request:** a grid-cell limit refuses a header claiming more
  than any encode writes (2,073,600 cells), which a 2,047 x 1,393 grid does, and the time and memory
  are stated limits, not bounds: per capture and linear in captures, and about 2.1 GiB of heap with
  a full store (the vision workers' caches added by M7's review fixes),
  the soft-bit store counting in that figure and not in the 640 MiB model (SECURITY.md sections 5 and
  9.5; "Resource limits stated", below). Outside the gate besides: each capture's soft bits per phase wait to be applied, at most
  workers + 2 results of up to four phases of the frame's bits, about 2 MB a phase at the 4K grid in
  modulation 1 and up to 7.7 MB at the largest grid in modulation 3; detection and fitting before
  the gate, about 46 MiB live and 85 MiB allocated for a capture of the largest grid; and each
  worker's geometry cache, up to two geometries of 22 MiB each at the largest grid (reviewer's
  measurements). **After v1, scale work (designer's ruling (b); outside version 1 since the owner's
  decision of 2026-11-30, which removed M6):** cut the stripe cancellation's allocations, about 200
  MiB a 4K capture (reviewer's figures above), which would let more captures share the stage.
  **Throughput (a note, not a merge condition):** 60 captures of the 4K output, 16 CPUs, decoded in
  13.0 s with 2,870 MiB of heap growth before the gate (12 workers, the stage unbounded) and in 27.3
  s with 861 MiB after (6 workers, one capture in the stage at a time). **Engine memory:** the
  budget assumes the engine decodes in its worker processes; a job that falls back to running in
  process puts its 512 MiB reservation in the Go heap besides (SECURITY.md section 5), not
  re-budgeted; M7 measured the probe's and the decoding instance live together, 1,027 to 1,541 MiB
  (median 1,054), and states when the fallback happens (SECURITY.md section 5, "Vision workers per
  decode"). **`FuzzDecode`, for M7:** slow and of limited reach as built: 46 executions in 45 s
  on the development machine, each a whole decode of four 480p frames; it patches only the
  brightness plane; it had no committed corpus beyond its seeds. **Done in M7's first pull
  request:** every target's corpus is committed (section 17). `FuzzDecode`, unchanged, measured
  now: 136 executions counted in a 5-minute run with 4 workers (the fuzzer does not count the ones
  that minimise a new input), 17 inputs kept for new coverage; as a plain test, about 0.3 s an input
  pinned to 4 CPUs. `FuzzDecodeSoft` is a second, cheaper whole-decode target with the same
  must-holds (SECURITY.md section 9.1): arbitrary soft bits for up to 64 captures, the vision chain
  replaced, the rest as `Decode` runs it; 30,450 executions in 60 s with 4 workers, about 500 a
  second, 69 inputs kept. The colour planes and the vision chain on arbitrary frames remain
  `FuzzDecode`'s and `FuzzGeometry`'s alone. **Frame headers:**
  `frame.DecodeHeader` refuses a header without saying why (a CRC or a `Validate` failure); the
  reason is a candidate for M4's `inspect`, its first consumer (designer's ruling). **Done in M4's
  second pull request:** `frame.DecodeHeaderReason` returns the reason (section 14); its consumers
  come in M4's later pull requests. **The decoder's consumer, done in M4's third pull request:** a
  capture whose header is refused reports the strongest reason (`vision.SlotReader.ReadReason`,
  `FinderDetector.Refusal`), and a refusal agreed by the captures reaches the failure guidance, an
  unsupported version as `UnsupportedVersionError` (section 13); **`inspect`, done in M4's fourth
  pull request**, ends with the same diagnostics and the same agreed refusal (section 13,
  "inspect"). The real-device check took 210-500 s per recording (about 2,300-4,800 captures at up
  to 4K, 16 threads; the public decode of recording 1, 255 s); a round-trip matrix row takes 3-14 s
  alone.
- **Nightly red at 71c1a35: the fuzz-target listing (2026-12-07).** Main's nightly run failed in
  the "fuzz (long)" job, step "Fuzz every target" (`scripts/test.sh fuzz -time "$FUZZTIME"`,
  FUZZTIME 5m), about 85 s after it started. The step's whole output:

  ```
  dev: listing fuzz targets: exit status 1
  exit status 1
  ##[error]Process completed with exit code 1.
  ```

  The same commit, 71c1a35, passed the night before. The cause is unknown: `tools/dev` listed the
  targets with `go test -list` and discarded that command's error output, reporting only its exit
  status. Fixed on the CI review's branch (m7/review-ci): the fuzz and fuzz-corpus tasks now report
  the listing's exit status and the last 4 KiB of its error output, control characters shown as
  `?` (`TestFuzzListingFailureShowsStderr`), so a recurrence names its cause.
- **check-workflows red from a shellcheck upgrade (2026-12-08).** `install-tools` pins actionlint
  (1.7.12) but not shellcheck, which actionlint runs on each `run:` script from whatever is on
  PATH, the development machine's or the runner image's. The development machine's shellcheck
  was upgraded to 0.12.0 on 2026-12-08, and `go run ./tools/dev check-workflows` turned red on
  main's unchanged ci.yml, with no change of ours: SC2337 twice in the setup-scripts job's "Check
  the installed versions (Unix)" step (ci.yml line 279), `ffmpeg -hide_banner -encoders | grep -q
  libx265` and `wasmtime --version | grep -q ' 50\.0\.1'`. Under bash's pipefail grep -q can exit
  at its first match and the writer's SIGPIPE fail the step, so the race was real. Fixed on the CI
  review's branch (m7/review-ci): each output is captured into a variable and grep reads it with
  `<<<`; a failing ffmpeg or wasmtime still fails the step (the assignment fails under `-e`), and
  so does a missing match. **For M8:** decide whether to pin shellcheck (and confirm actionlint's
  pin covers what it runs), so a runner or machine update cannot turn check-workflows red.
  **Guarded by review only:** the captured form at ci.yml lines 288 to 291 (an assignment from the command,
  then `grep -q ... <<<`, never the inline `<<< "$(cmd)"`, which would let a failing ffmpeg or
  wasmtime pass) is kept by review alone. No unit test can see it, default shellcheck does not
  flag the inline form (SC2312 is optional), and the setup-scripts jobs only run the passing path
  on a healthy runner. **Guarded by check-workflows since M8's CI hygiene:** it runs actionlint
  with the pinned shellcheck 0.12.0 and SC2312 on (`SHELLCHECK_OPTS=--enable=check-extra-masked-returns`),
  which refuses the inline form in every workflow (section 19, M8, "Enable shellcheck's optional
  SC2312?"; `TestShellcheckMaskedReturns` shows it refused), in CI in the repo-checks job.
- **Main red at df8e9b5: `TestWatchdogUnderLoad` (2026-11-18).** Main's push run 44400775718 failed
  in the check job on macos-26-intel, step "Race tests, isolated packages (Unix)": in the capped
  case (5 instances in 3 slots) one instance was cancelled 6.0008 s after its turn plus the 2 s
  limit, against 5 s. The pull request behind the run changed nothing in `internal/video`. Cause:
  the test measured from the instance's turn, while the stall clock starts when the instance's
  512 MiB of linear memory has been reserved (section 12), so the turn-to-reservation phase counted
  against the margin. Every instance returned at most 75 ms after its cancellation (observed). The
  figure, a whole number of seconds plus under 1 ms, is consistent with a cancellation within 1 ms
  of a tick after a reservation of 5 to 6 s; that split, and the tick timing, are inferred, since
  the run logged no per-instance breakdown. Locally, pinned to 4 and 2 CPUs with and without the
  race detector and background load (165 runs of the test), the overshoot measured from the turn was
  always the turn-to-reservation time plus up to one 1 s tick; the timers were on time in the capped
  case (median 1 ms late) and wazero reached its cancellation check within 23 ms. The test now
  measures from the reservation, with the same 5 s for race and non-race builds, logs the
  turn-to-reservation time, and logs the instance's breakdown on a late cancellation. The phase
  before the reservation stays bounded by `EngineLoadLimit` (`TestReservationLoadLimit`, which now
  also checks that the slot is released); no guest code runs and no input is read in it, so a
  hostile file cannot stretch it.
- **Performance, noted and not tuned: the reservation tail and the 1 s tick.** The 512 MiB
  reservation (a Go `make`) usually takes 35 to 70 ms, but under contention it reached 4.74 s
  locally (2 CPUs, race, background load, in the uncapped case) and 4.4 s in the capped case (4
  CPUs, non-race, other loads running), and it is inferred at 5 to 6 s on macos-26-intel in run
  44400775718; the inferred figure is unverified until the first CI run that logs the breakdown.
  The cause of the tail is not established (stop-the-world pauses were at most 1 ms in a traced
  run). With the 1 s watchdog tick and a stall clock that starts at the reservation, which is not
  aligned to a tick, an instance is cancelled between the limit and the limit plus 1 s after its
  reservation.
- **`TestConcatCancel` failed once in CI (PR #67, M5's first pull request).** On macos-26-intel,
  in the isolated race step's run of `internal/video` (539 s for the package), it reported "Concat
  still runs 15 s after its cancellation". The one rerun passed (520 s). The cause is not
  established. A bounded code reading found the cancel path sound and the same on every platform:
  `Concat` feeds the engine through an in-memory pipe and closes it when the context is cancelled
  (`internal/video/ff.go:197-202`), which ends the guest's read of its input at once; no file on
  the path has a build tag. The reading found two cancellability gaps, judged in M7's fourth pull
  request:
  - (a) `loadEngine` took the global engines lock and compiled while holding it, without
    honouring the context. **Closed:** the lock now guards only the map of engines; the first
    caller starts the compilation in its own goroutine, and each caller waits for it or for its
    own context. A cancelled caller returns at once (under 1 ms; `TestLoadEngineCancel` asserts
    1 s), engines of other keys compile alongside, an abandoned compilation is kept for the next
    caller (`TestLoadEngineAbandoned`) and a failed one is not (`TestLoadEngineFailureNotKept`).
    There is no shutdown to tie the compilation to: engines are process-global and never closed,
    so a compilation that hangs for ever leaves one goroutine, where before the change it hung
    every caller under the lock.
  - (b) Engine instantiation and start-up cannot be interrupted: `exec`, then `wasm.Run`, and the
    512 MiB allocation of linear memory. **Stated, not fixed** (SECURITY.md section 5, "Engine
    load", and section 9.5). Measured with `TestMeasureCancelBeforeFrames` (run on request,
    `QRVT_CANCEL_MEASURE=1`, in no CI job), cancelling across start-up to just past the first
    frame, on the development machine. Under load (4 or 2 CPUs pinned, race detector on, four
    goroutines allocating 64 MiB buffers alongside, 30 cancellations per path): a worker decode
    returned at worst 774 ms (4 CPUs) and 967 ms (2 CPUs) after its cancellation; an in-process
    instance cancelled during its reservation and module set-up, 958 ms and 3.68 s (guarded) and
    1.28 s and 2.98 s (trusted, fed as `Concat` is); after the reservation, at most 737 ms and
    871 ms. Unloaded (4 CPUs pinned, no race detector, 15 per path): about 10 ms for a worker,
    705 ms worst for an in-process instance, all of it in the reservation. No guest code runs and
    no input is read in that window, so a recording cannot lengthen it, and `EngineLoadLimit`
    bounds it formally. Returning early instead, while the instance finishes in the background,
    was rejected: it would hold the memory and the slot after the caller returned, and a trusted
    guest could still write to a folder its caller is removing. **Fixed alongside:** a caller
    whose context had already ended could still start an instance or a worker, because the select
    that takes a slot picks a free slot as readily as an ended context (in one sample of 50 worker
    calls, 14 started a process; 14 to 26 of 50 were seen across runs); both now check the context
    first (`TestExecCancelledStartsNoInstance`, `TestWorkerCancelledStartsNoProcess`).

  **`TestConcatCancel` keeps its 15 s**, now derived from that bound. The 3.7 s is the worst
  reservation tail in `TestMeasureCancelBeforeFrames`' own measurement, under its stated
  conditions; with about 0.9 s to exit after it, 4.6 s, and 15 s is about three times that.
  Larger reservation tails are recorded above: 4.74 s locally (2 CPUs, race, background load,
  uncapped) and 5 to 6 s inferred on the Intel macOS runner (run 44400775718), which is no longer
  a target; against 6 s plus 0.9 s, 15 s is about 2.2 times.
- **Resource limits stated (M7's second and third pull requests, 2026-12-04).** M7's second pull
  request measured the decode on the development machine (16 CPUs, 15.4 GiB, Linux under WSL2;
  per capture pinned to 4 CPUs, the warm median of 5; whole decodes at GOMAXPROCS 16, the median of
  3, as `HeapInuse` growth) and stopped with proposals; the designer ruled them, and the third
  pull request implements them.
  - *Findings.* The M3 record of the 4K case was an early completion (above). An ordinary
    4K-preset recording that falls short took 112 s and 1,294 MiB with the store nearly empty,
    1,806 MiB with it full. Vision costs about 8 µs a data cell in modulation 1 and 19 µs in
    modulation 3, single-threaded per capture: 0.16 s a capture at 480p, 0.35 s at 720p, 0.95 s
    at 1080p, 1.81 s at 1440p, 4.06 s at the 4K preset in modulation 1 and 9.05 s in modulation
    3, 13.6 s for the encoder's largest grid at 4K and 25.9 s for 2,047 x 1,393. The LDPC decoder
    is serial: a failing codeword costs 0.5 to 0.56 ms, and a capture 4 x (C - 1) of them, 0.72 s
    at C = 304 and about 2.2 s for the 4K preset in modulation 3, `robust` (C = 928). The
    in-process engine held two or three 512 MiB reservations at once (1,027 to 1,541 MiB, median
    1,054). The 1.5-pixel gate alone admits far more than any encode writes at 4K: 2,047 x 1,439 was
    located (26.7 s a capture) and about 2,047 x 1,542 may be admitted by code reading; grids of
    the encoder's maximum rendered natively at 6,400 x 3,600 and 7,680 x 4,320 were not located.
    Whole decodes: 8K captures of the 4K grid 1,110 MiB (1,436 with a full store); six captures at
    the encoder's largest grid 96 s and 1,381 MiB (1,917); six of 2,047 x 1,393 177 s and 1,976
    MiB (2,596).
  - *Rulings and what was built.* (a) The grid-cell limit, `vision.MaxGridCells` and
    `pipeline.MaxDecodeGridCells`, 2,073,600 cells: the video frame cap at 4-pixel cells, derived
    from its constants (`TestMaxGridCells`, `TestMaxDecodeGridCells`: the encoder accepts that frame
    at 4-pixel cells and nothing finer or larger). It is checked from the header in the detector's
    confirmation, before `layoutFor`, so no layout is built for an over-limit grid on any path
    (four finders, mirrored, three finders; `TestDetectGridLimit`, `TestGridLimitEveryPath`), and
    reported by `FinderDetector.GridLimit`, apart from `Refusal`. The capture is counted as a refused
    header is and never located; an agreed refusal is `ShortError.GridLimit`, the root's
    `LimitError` "grid cells", exit 5, for decode, inspect and calibrate read (section 13). The
    presets and the calibration video at 1080p and 4K are at least 4 times inside it
    (`TestGridLimitMargins`). The vision cost tests at 4K now claim 2,047 x 1,012, the most cells
    within the limit at the widest grid; `TestDetectHostileGrid4K` also claims 960 x 540, the
    costliest in the run of cycled claims (1280 x 720 alternating read highest in the first,
    uncycled run), each case cycling three claims, under a median bound of 8 rather than 6
    (SECURITY.md section 9.1: cost follows the claim's pitch against the real cells, not its cell
    count, and the costlier claims were always admitted, not measured). Alternative B (the 640 MiB
    stage budget, or condition 4's ceiling, as the limit) stays rejected: it would refuse what
    custom encode and calibrate settings write. (b) Memory is a stated limit, about 2.1 GiB of
    heap with a full store (as restated by M7's review fixes), the soft-bit store counting in it and not in the 640 MiB model; nothing new is refused. (c) The
    in-process engine's reservations and when the fallback happens are stated (SECURITY.md section
    5). The time bound is stated per capture and linear in captures (SECURITY.md section 9.5).
    `TestLocatedRecordingResources` asserts each case's applied captures.
- **The 1.5-pixel gate could be bypassed (M7's third pull request, 2026-12-04; found by M7's second
  pull request, checked first in the third, test first).** `captureWorker.see` keyed a capture on
  the first header it read, `hs[0]`, and built the geometry (layout and mapping) and fitted the mesh
  for that header's grid, while `Detect` had confirmed the quad through whichever grid passed the
  gate and agreed with the anchors. Header copies decode in order, copy 0 first, so a forged (or
  falsely CRC-passing) copy 0 chose the grid. `TestSeeConfirmedGrid`: copies 0 and 1 of a 212 x
  120 code at 4 pixels a cell repainted to claim 2,047 x 1,393 (about 0.4 pixel a cell, far under
  the gate, and never located with all four copies claiming it); `Detect` located the code through
  212 x 120 from copies 2 and 3, and `see` built a 2,047 x 1,393 geometry. **Measured effect**
  (848 x 480, pinned to 4 CPUs, one run each): `see` took 0.31 to 0.38 s for forged 2,045 to
  2,047 x 1,393 grids and 0.45 to 0.50 s for 2,045 to 2,047 x 2,047 (the format's largest), against
  0.21 s for the whole vision chain of the plain capture; 51 to 75 MiB allocated a capture when
  the forged grid changed, which three rotating grids made happen every capture past the worker's
  two-geometry cache; about 35 MiB a cached geometry of the format's largest grid, so up to about
  1.1 GiB for 16 workers holding two each; and the real code in the capture was lost, not located.
  So the gate's promise, work in proportion to the image before anything is sized by the grid, did
  not hold past `Detect`. **The fix (designer's ruling):** `Detect` records the grid it confirmed
  the quad through (in `confirms` and on the three-finder path's success), resets it at every
  `Detect`, and reports it as `FinderDetector.Grid`; `see` keys the capture on the first header of
  that grid, which also leads the capture's headers (so `calibrate read` and the diagnostics' sample
  read the same header), and a capture with none is not located. It is not a repeated pitch check.
  An ordinary capture's headers all name the confirmed grid, so it is keyed as before. Tests:
  `TestDetectGrid` (the confirmed grid through the four-finder, mirrored and three-finder paths),
  `TestDetectGridReset` (it does not carry over to a `Detect` that locates nothing),
  `TestDecodeForgedCopy` (a transfer with copy 0 of every frame forged decodes byte-identically
  through all three paths), `TestSeeRotatingForgedGrids` (no geometry for any unconfirmed grid, on
  the worker's cache after every capture). Headers that agree on the grid but differ in another
  field (session, modulation, inner code, frame count) are unchanged by the fix: the capture is
  keyed on the first header of the confirmed grid, whatever its other fields, and only headers with
  exactly that key give phases; work stays bounded by the confirmed grid. **Open M7 item, severity
  LOW:** headers that agree on the grid but differ in session, modulation or inner code can still
  key a capture, a denial of service and never wrong output; a proposal for it is planned in a
  later M7 pull request. **Closed in M7's sixth pull request** (designer's ruling, option 1 of the
  proposal, unanimity, in the pipeline only): every header read of the confirmed grid must name the
  same transfer (session, modulation, inner code and frame count), or the capture is not located;
  the diagnostics count it, reported as `ShortError.Disagreed` by decode and inspect. An ordinary
  capture's headers agree, so it is keyed as before; the pipeline and root long runs are the
  evidence that every preset's ordinary decode is unchanged. Tests: `TestSeeKeyAgreement` (copy 0
  forging each field on the true grid: not located; all four forged: keyed on the forgery, another
  transfer's capture), `TestDecodeKeyForgedMinority` (a forged copy in every fourth frame of a first
  pass, the first capture among them, then a plain pass: decoded byte-identically, locked onto the
  true transfer, the forged captures counted), `TestDecodeKeyForgedEvery`; `TestDecodeForgedCopy`
  and `TestSeeConfirmedGrid` unchanged. **What remains:** a recording with a forged copy in every
  frame still fails to decode (`TestDecodeKeyForgedEvery`: short, nothing written, every capture
  counted as disagreeing). That is a denial of service by whoever made the recording, never wrong
  output. A majority vote among the copies (it would need the vision package to report per-copy
  readings) and a decoder that re-locks onto another transfer were rejected. **Reported to the
  user** (designer's ruling (b), additive only): the root's `NotEnoughDataError.Disagreed` carries
  the count, and the `--json` error line the key `disagreed`, present only when not 0, so every
  other error line is unchanged (`internal/cli/ui/events.schema.json`). When those captures are a
  majority of the captures read, the guidance of decode and inspect says that the copies of the
  frame header disagree in N of M captures, that the recording is damaged or altered, that nothing
  was written, and that filming again will not help if the video itself is at fault; it gives no
  advice on framing, focus or glare. The exit code stays 3. Below a majority the guidance is
  unchanged, and `--verbose` adds the count (`TestDisagreedGuidance`, `TestDisagreedOutput`,
  `TestJSONErrorDisagreed`, and a recording forged in every frame through the command line in
  `TestFailureGuidanceEndToEnd`, long). Of the portrait grids,
  a 270 x 480 code rendered at 4 or 8 pixels a cell is not located even unforged (found while
  writing `TestDetectGridLimit`, which uses 360 x 480); not examined further here.
- **Main red at deda2be: a module download on windows-11-arm (2026-12-04).** Main's push run for
  #81's merge (CI run 47416046956) failed in one job, check (windows-11-arm), so the aggregate ci
  result failed; every other job, the other four check jobs included, succeeded. It failed in step
  "Lint (Windows)": the runner could not download a module, `charm.land/lipgloss/v2@v2.1.0: Get
  "https://proxy.golang.org/charm.land/lipgloss/v2/@v/v2.1.0.zip": dial tcp 142.251.40.113:443:
  bind: An operation on a socket could not be performed because the system lacked sufficient
  buffer space or because a queue was full.`, so the linter's typecheck failed, and lint itself
  reported 0 issues. The same code passed that step on windows-11-arm in #81's own run
  (47408736369), and #81 changed no `go.mod`, `go.sum` or `internal/cli/ui` code. By the
  designer's ruling it was not rerun; M7's fourth pull request's CI run and push run clear main.
- **`TestSkipPictures` failed once under emulation (2026-12-04).** `platforms -full` at M7's fourth
  pull request's head (dfb091a) on the development machine reported one failure, `internal/video`
  under emulated linux/arm64 (8 min 14 s, 91 passed, `TestSkipPictures` failed); the test's
  message was lost, because the task keeps only the last 30 lines. That run took 1 h 58 min
  against the usual 1 h 30 min, and its emulated packages ran slower than in #81's (vision 30 min
  58 s against 24 min 36 s, `internal/video` 8 min 14 s against 5 min 18 s). It was not
  reproduced: the test alone under emulation passed three times (decode 14.3 to 14.7 s against
  the 60 s bound, 20 MiB of heap growth, worker peak resident 257 MiB; natively 2.2 to 2.3 s), and
  the whole package under emulation passed once per tag set (noasm,nounsafe 309 s, unsandboxedhevc
  441 s; decode 14.0 and 14.4 s, heap 22 MiB, resident 257 to 258 MiB). The cause is unknown; the
  candidates are a 60 s wall-clock miss under emulation on a loaded machine (about 4 times the
  measured time), a worker that exits before its first resident-memory sample, heap growth that
  counts other tests' allocations, and a cleanup failure. By the designer's ruling there was no
  second `-full`; the test's emulation-awareness and keeping each failing test's full output in
  the platforms task go to a later M7 pull request. **M7's sixth pull request** keeps the full
  output (section 17) and, by the designer's ruling, logs the test's 60 s decode bound under
  emulation instead of asserting it, for consistency with the other wall-clock bounds (its limit
  error, frame count, heap and resident memory stay asserted, and the 60 s natively). That is
  **not a known fix** for the failure at dfb091a: its cause is still unknown, and the next failure's
  whole output will be kept.
- **The independent security review (M7, at 44f0120).** Six surface reviewers and one whole-tree
  reviewer, each given only SECURITY.md, FORMAT.md and the code; the findings, their tests and
  fixes, the items deferred to M8 and the suspicions are in `docs/security/REVIEW.md`. Five fix pull
  requests follow, one per surface. **The payload surface's**, the first: two LOW findings fixed
  test first. (1) A manifest time outside about the years 1678 to 2262 was set as an unrelated
  time, because `Chtimes` passes nanoseconds in 64 bits, and year 1 was left unset; the encoder's
  own clamp, 9999-12-31T23:59:59Z, was set as 1901 on ext4. Extraction now sets such a time as the
  nearest second within 1677-09-21T00:12:44Z to 2262-04-11T23:47:16Z, files and folders alike,
  which the file system may clamp further to what it stores; nothing is refused, and times within
  the range are set exactly as before (`TestMTimeOutsideUnixNano`). (2) A failed extraction left
  the output folder it had created; it now removes the output folder, and any folders above it
  that it created, when it fails before the files are placed, each only if empty; a folder that
  existed before stays (`TestFailedExtractionLeavesNoOutputFolder`), as SECURITY.md section 9.1's
  whole-decode row states. Two MEDIUM findings, fixed by the designer's rulings on their
  proposals. (3) M1: the archive length was not checked against the output folder's free space
  (T4). `payload.Unpack` now checks it from the stream header after `--max-size`, before the
  passphrase or anything created, against the free space of the output folder or its nearest
  existing parent less `payload.ReserveBytes` (1 GiB; the free-space query and the reserve moved
  there from the pipeline, which passes its test seam as `UnpackOptions.FreeSpace`): `LimitError`
  "free disk space", exit 5, with guidance naming the space needed and available. Accepted as
  visible: a refusal up front, a sparse file counted at its full length, and the space of files
  `--overwrite` replaces not counted; checking while writing was rejected. (4) M2: the parent rule
  compared folded paths while extraction creates folders by their bytes, so a dir entry `A`
  admitted `a/x` and created a folder no entry names; at the default limits 23,836 entries named
  1,197,643 folders. Every folder that holds an entry must now be a dir entry with exactly the
  same bytes (FORMAT.md section 12: it tightens what the decoder accepts and changes no bits and no
  version), so the folders created are at most the dir entries. The encoder's manifests always
  meet it (`TestEncodeShapesPassParentRule`: a single file, nested folders, several roots, empty
  folders, non-ASCII and mixed-case names); the hostile corpus gains three manifests. (5) The
  macOS mode-0 suspicion, assessed by reading (REVIEW.md): the spelling with the dir entry `A` of
  mode 0 and the file `a/x` failed after placing every file, without rollback; M2's rule refuses
  it.
- **The security review's video findings (M7's review fix for the video surface, 2026-12-05; test
  first).**
  *R1 F2, LOW: a stated value too large to use skipped the work check from the probe.*
  `parseProbe` dropped a frame count of 2^40 or more, a duration over 10^9 s and a frame rate over
  1,000 as if unstated, so the files that promise the most work were checked only while decoding,
  where SECURITY.md section 5 says a hostile file is refused from the probe. The probe now keeps
  `probeInfo.Promised`, the frame count the check counts (`promisedFrames`): the probe's frame count
  for a file that states usable values, so an ordinary file sees no change and its `ClipInfo` is
  unchanged; unbounded for a count of 2^40 or more, or, with no usable count, a duration over 10^9
  s, refused as "MaxDecodedPixelsPerInputByte exceeded: unbounded"; and, with no usable count or
  rate, the duration at 1,000 frames a second for a rate over 1,000 (a rate field over 1,000, such
  as an `r_frame_rate` guess, then counts at most 1,000 / fps times an ordinary file's work, which
  for the recordings measured, at most 75 pixels per byte at 60 fps, is at most 1,250 against
  10,000). Tests: `TestProbeWorkPromise` (the review's three files, through `NewDecoder`),
  `TestPromisedFrames`.
  *M3, MEDIUM: the work limit counted pixels, but a frame's cost does not shrink with the frame.*
  A 101,690-byte MP4 whose sample table repeats one chunk of 1,000 2 x 2 frames 10,000 times passed
  both checks at 393 pixels a byte and decoded at about 56 µs a frame, about 9 minutes, 18 times
  SECURITY.md's 5 instance-minutes a megabyte; every frame is progress, so the stall watchdog never
  fired. Measured (H.264 through the engine in a worker, best of three): about 57 µs a frame whatever
  its size, plus 44 to 47 ns a pixel, a fixed part of about 1,250 pixels. **Designer's ruling:** each
  frame counts its pixels plus `video.FrameWorkPixels` = 16,384, about 13 times the measured part, as
  margin for HEVC (not measured), other containers and slower machines; the same LimitError, in all
  four checks (from the probe, while decoding on the engine and on the HEVC fast path, and the
  worker's output bound). The term adds at most 4.1% to a frame of any `--resolution` preset (the
  largest share at the 480p preset) and 7.1% at 640 x 360. Tests:
  `TestTinyFrameWork` (refused from the probe), `TestFrameWork`, `TestFastPathFrameWork` (fast-path
  tag), `TestFrameWorkOrdinary`, `TestPresetFrameWork`. Not counted: packets that cost work but
  yield no frame; aliasing exists only in MP4 and MOV, whose stated sample count the probe checks.
  *Suspicions.* (1) A recording is probed twice, by the scan and by its decoder, so its probes may
  hold a worker 120 s; ruled docs only (SECURITY.md section 5, Probe row), and a cache of the first
  probe goes on M8's performance list. (2) The input view opened a host descriptor per open, with no
  bound: `video.MaxInputOpens`, 16 per instance (`TestInputOpens`). (3) No codec whitelist: every
  ffmpeg job that reads a recording now passes `-codec_whitelist h264,hevc`, and the probe refuses a
  video stream in any other codec with `video.UnsupportedCodecError`, which names the codec
  (sanitised) and is `video.ErrUnsupported` (designer's ruling (b); `TestCodecWhitelist`,
  `TestUnsupportedCodecError`, and `TestUnsupportedCodec` in the pipeline: the codec survives Scan
  and Decode, and no decoding job runs). The probe checks the picture size before the codec, so a
  picture over the capture limit is refused for its size whatever its codec. The ruled
  whitelist could not go on ffprobe, which opens a decoder for every stream, audio included, and
  exits when one is refused: an H.264 clip with AAC audio failed to probe (`TestCodecWhitelistAudio`).
  So the probe's stream analysis can still reach the engine's other decoders, within the probe's
  existing bounds (its time, its read cap and the WebAssembly sandbox); whether to narrow that is a
  question on M8's list. The CLI's exit status and guidance for the typed error come with the CLI's
  fix pull request.
  Decode's help now says which recordings are read. Text left for M8: this document's three statements that
  "every codec" is decoded in the sandbox, its list of the whitelisted demuxers (which should name
  the codec whitelist too), and the mention of ProRes and mirrorless cameras in a bitrate argument,
  which a reader could take as a claim that qrvt reads ProRes. *The temporary folder R1 saw left behind* is not a
  defect: a run that reaches its deadline removes its folders, and the one left came from a larger,
  killed run, whose cleanups never ran.
- **TestSkipPictures' worker memory under the race detector (M7's video review fix, designer's
  ruling).** Under the race detector the whole `internal/video` package failed `TestSkipPictures`:
  its sampler measured a worker at 3,106 MiB and then 3,103 MiB, against the test's 1 GiB bound.
  Measured worker peaks: under race, 450 to 451 MiB with the test alone (the branch, and main's
  video code), 1,398 MiB right after `TestLargestCaptureDecodes`, 940 MiB in main's whole package
  and about 3.1 GiB in the branch's; natively 223 to 227 MiB everywhere (alone, after the 8K test,
  and in the whole package, on the branch and on main). The trigger is `TestLargestCaptureDecodes`,
  and the effect exists only under race. With the test process's own peak now logged beside the
  worker's, two passing race runs measured: `TestLargestCaptureDecodes` then `TestSkipPictures`,
  worker 450 MiB and test process 1,366 MiB; the whole package, worker 462 MiB and test process
  3,103 MiB. So the failing "worker" figures (1,398, 3,103 and 3,106 MiB) equal the test process's
  peak: in those runs the sampler reported the test process's own peak as a worker's. The workers
  themselves measure 450 to 462 MiB under race and 223 to 227 MiB natively. It is intermittent: it
  hit in three runs, not in two. The mechanism is not known; by reading the code a sample before the
  child's exec is unlikely, because the sampler receives a worker's pid only after the exec has
  succeeded. Main's 84 MiB margin under race (940 MiB against 1,024)
  was the same latent flake.
  **Ruling:** under the race detector the bound is logged, with the marker "logged rather than
  asserted under the race detector" (`skipRSSReport`, `skipRSSAsserted` in `race_test.go`); in
  ordinary builds it is asserted exactly as before (`TestSkipRSSReport` checks both, and
  `TestSkipRSSAssertedByBuild` that the switch follows the build). Establishing which process the
  sampler read in a failing run, then fixing the sampler and asserting the bound under race again,
  is on M8's tidy list.
- **The security review's pipeline and vision findings (M7, the review's third fix pull request,
  2026-12-05; each test first).** (M4) The decode budgets its vision workers and grid stage from
  its own probe, and `NewDecoder` opens the recording again: a recording probed as 64 x 64 and
  decoded as 3840 x 2160 reached 16 workers budgeted for 64 x 64. `scanRun.recording` now refuses a
  decoder whose `Info` differs from that probe in size or bit depth, and any capture not of the
  probed size (`video.ErrInvalidVideo`, exit 1; `TestRecordingChangedAfterProbe`). (R3 F2)
  `frameRecordBytes` counted 96 + 25 C bytes; a record held 200 bytes of heap at C = 2 against 146
  counted. It now counts the record, its slice headers and done flags at the allocator's size
  classes, its map entry and its heap and pending-list entries: 264 at C = 2, 944 at C = 29 (885
  held; `TestRecordHeapCounted`). The independent review of this pull request found Go's 8-byte
  malloc header uncounted: the slice headers, which hold pointers, take one size class more when
  24 C bytes is exactly a class above 512 bytes (1,792 bytes at C = 64, counted 1,536); they are now
  counted with it (`allocPtrBytes`), and `TestRecordHeapCounted` checks C from 2 to 2,048, those
  classes among them, at most 1.02 times the count (0.76 to 0.999 measured). By the designer's ruling on the same defect, a codeword's soft
  bits are counted at their allocation's size class, not their sent bits (1,542 to 1,792 with
  `normal`): a store of soft bits held 1.157 times what it counted, 0.998 since
  (`TestSoftHeapCounted`). Noisy ordinary decodes may evict slightly earlier; the long runs are the
  evidence that results do not change. (R3 F1) `fec.Plan.StreamLen`, set by `fec.NewPlan`, from
  which the store's plan comes, holds the shard store to 64 GiB exactly
  (`TestStoreSizeStreamOverLimit`); the descriptor's own plan literal, used only for `Frames`,
  states it too. (R3 F3) The capture that completes the descriptor attempts every codeword the
  store holds (3,780 attempts in 1.9 s at C = 29; about 150,000, 75 to 90 s, at the full store,
  each codeword's soft bits counted at 1,792 bytes with `normal`): stated in SECURITY.md
  section 9.5 rather than bounded, since it comes once a decode, the store bounds it and spreading
  it would change when an ordinary decode completes; the decoder now checks the decode's context
  between frames in `attemptDue` and `flush` (`TestDescriptorBurst`, `TestFlushCancelled`; and
  `TestRecordingChangedNoFrames` refuses through the Info comparison alone). (R2 F2) A worker's caches,
  two geometries and its detector's two layouts, 79.6 MiB at the grid-cell limit, are stated in
  SECURITY.md sections 5 and 9.5, not counted in `workerBytes`: counting them would cut an
  ordinary 4K decode from 6 workers to 2 (`TestWorkerGeometryCache`, its stated 96 MiB read back
  from SECURITY.md by `TestWorkerCacheDocumented`); the process figure is about 2.1 GiB with a full
  store. (R2 F1) A fresh detector's
  first Detect at 4K allocates about 42 MB; SECURITY.md section 9.1 now bounds it at 48 MB and
  every later Detect at 32 MB (`TestFirstDetectAlloc4K`). `calibrate read`'s per-capture LDPC
  attempts, 4 x (C1 + C2 + C3), are stated in section 9.5. The review's decoy-finder cost case (8
  decoys of a 4K preset frame's finder) passed at 6.96 times the cost reference against its bound
  of 10 and took 11.5 s, so it was not kept.
- **Security review 5, the command line and the root package (M7, 2026-12-05).** Five findings of
  the independent review, each with a regression test committed failing first. **F3 and F4
  (MEDIUM, designer's ruling on the proposal):** the decode report was written with `os.WriteFile`
  after extraction, so a `--report` inside `-o` replaced a decoded, hash-checked file of the same
  name, and any existing file was replaced without `--overwrite`. Now a report path inside the
  output folder (as written or through a symbolic link, `payload.WithinFolder`), an existing
  folder, or an existing file without `--overwrite` is refused: by the command line before the
  decode, a usage error (exit 2), and by root `Decode` before any work and again when it writes
  the report, by an exclusive create or, with `--overwrite`, a rename of a new file over the old
  (`ErrReportPath`, which the command line also maps to exit 2); a root API behaviour change
  (section 14). Tests: `TestReportInsideOutput`, `TestReportReplacesExisting`,
  `TestReportRefusedBeforeDecode`, `TestReportOverwrite`, `TestReportFlagRules`,
  `TestWithinFolder`. **F1 (LOW):** the command line read 4,096 bytes of a key file and trimmed
  all white space, so it accepted what SECURITY.md section 6 refuses; it now reads one byte more,
  refuses a larger file, removes one LF or CRLF and checks the line with payload's parser
  (`TestVerifyKeyFileRules`, `TestSignKeyFileRules`, `TestKeyFileLineEndings`). **F2 (LOW):** an
  engine limit reached the command line as `video.LimitError` and exited 1 with no guidance; it is
  now a `qrvt.LimitError` wrapping it (additive), exit 5, with the limit guidance, which for the
  limits on time also names a busy computer (`TestEngineLimitIsLimitError`,
  `TestVideoLimitExitCode`, `TestVideoLimitGuidance`). **F5 (LOW):** a usage error met before
  `--json=t`, `T`, `TRUE` or `True` was parsed was printed as text; every spelling pflag reads as
  true now gives the JSON error line (`TestJSONSpellings`). **Not changed:** the command line's
  warning code `ReadableKey` and payload's `KeyReadable` differ; the first is public in `--json`
  output, so it stays (designer's ruling). **Done in M8:** payload's internal code became
  `ReadableKey` too (M8, "Done: M8's code tidies"). No FORMAT change; no golden changed. **The
  refused codec (designer's ruling (b) on R1 S3, taken by this pull request after the video fix
  merged):** the probe's `video.UnsupportedCodecError` becomes the root's additive `UnsupportedCodecError`
  naming the codec, which wraps it, and the command line refuses it as input it does not read, exit
  5, as an unsupported version is, with guidance that names the codec found (quoted, cut to 32
  bytes), says qrvt reads H.264 and HEVC recordings only, that nothing was written, and to change
  the camera's recording format (`TestUnsupportedCodecConverted` through a fake backend whose probe
  returns the error, `TestUnsupportedCodecRefused` in the plain and `--json` forms). Before, it
  exited 1 with the engine's message and no guidance. **The pull request's own independent review
  (designer's rulings).** *M1, MEDIUM:* with `link -> out/docs/sub`, `--report link/../filea.bin`
  was cleaned as written (`filepath.Abs`) to a path outside the output folder, but the kernel
  resolves it to `out/docs/filea.bin`, and with `--overwrite` the rename replaced the decoded file.
  Now `payload.ResolveBeside`, one helper for the command line's early check and the root's check
  and write, resolves the report's folder as written with symbolic links followed before any
  lexical cleaning, makes it absolute, compares it with the output folder resolved the same way, and
  the report is created or renamed at the resolved folder plus the base name, so the path checked is
  the path written. `..` is not refused (`../reports/run.json` works); a base name of `.` or `..`,
  or a trailing separator, is refused; a folder that does not exist is refused, by the command line
  as before and, since the re-review's N1, by root `Decode` before any decoding (it used to decode
  and fail at the write, and wrote `missing/../r.json` as `r.json`; `TestReportMissingFolder`). On
  Windows a link followed by `..` is now also resolved through the link, the safe direction; that
  is not verified on a Windows machine, as the symbolic-link tests skip on Windows, where the Windows
  legs of `-full` and CI run the tests without links. Links are resolved at the time of each check: a link changed between
  the check and the write, on the user's own machine, is out of scope. Tests:
  `TestWithinFolderLinkThenDotDot`, `TestReportLinkThenDotDot` (with `--overwrite`, the decoded files
  untouched), `TestReportRelativeParent`, `TestReportBadName`, `TestReportFlagLinksAndNames`. *L1,
  LOW:* an unbounded engine limit converted to `math.MinInt64` (`int64(+Inf)` on amd64); the value
  and the limit are now clamped to the int64 range (`TestEngineLimitUnbounded`). *L2 and L3,
  killing tests:* `TestReportCreateExclusive` makes a file appear between the check and the create
  (the hook `testBeforeReportCreate`) and kills a truncating create; `TestUnsupportedCodecRefused`
  gains a short codec name holding an ESC and kills a guidance that quotes the raw name by hand.
  *Re-review, N1, LOW:* root `checkReport` ignored whether the report's folder exists, so a report
  in a missing folder failed only after the decode, and `missing/../r.json` was written as `r.json`,
  the path cleaned as written; root now refuses it before any decoding with `ErrReportPath`, as the
  command line does (`TestReportMissingFolder`). `TestReportWrittenWhereChecked` repoints a link in
  `testBeforeReportCreate` and checks that the `Overwrite` rename goes to the path checked; it kills
  a rename to the raw path.
- **M7's exit (2026-12-08, on main at a5dcf31). Done.** All five of the review's fix pull requests
  merged; the steps below ran on main's head with every fix together.
  1. **The combined long run** (`go run ./tools/dev test -long`, section 17, the 16-thread
     development machine, uncached). Every package passed except one `tools/dev` test,
     `TestSetupShBoundedCleansUp/sh`:

     ```
     --- FAIL: TestSetupShBoundedCleansUp/sh (12.23s)
         setup_test.go:248: sh: a watchdog's sleep 71530390 outlived bounded by 5 s
         setup_test.go:307: sh: 0 interrupts met the residual window before the trap
     ```

     It is the second recurrence of the flake quarantined at M5's exit (M8, "The setup-script
     test's flake"), now on main at a5dcf31: the second failure under sh in a long run, each a
     watchdog's sleep outliving `bounded` (the one dash failure on CI, a `tmp.*` folder in the
     marker folder's place, may be a different fault). The machine was not fully quiet: two reviewers' short
     test runs overlapped the run. No M7 change touched `setup.sh` or the test. By the designer's
     ruling the step counts as passed with the failure recorded; it was not rerun. Per package:

     | Package | Time | Package | Time |
     | --- | --- | --- | --- |
     | root | 2,137 s | `internal/fec/rs` | 1.4 s |
     | `internal/calib` | 872 s | `internal/frame` | 1.8 s |
     | `internal/channel` | 0.2 s | `internal/modem` | 0.02 s |
     | `internal/cli` | 112 s | `internal/payload` | 125 s |
     | `internal/cli/ui` | 1.7 s | `internal/pipeline` | 1,003 s |
     | `internal/fec` | 1.3 s | `internal/prng` | 0.005 s |
     | `internal/fec/conv` | 47 s | `internal/render` | 2.1 s |
     | `internal/fec/ldpc` | 2,766 s | `internal/video` | 185 s |
     | `internal/vision` | 3,035 s | `spikes/pattern` | 164 s |
     | `tools/dev` | 54 s, FAIL (the test above only) | | |

  2. **The race run** (`go run ./tools/dev test -race`): every package passed. `internal/calib`
     53 s, `internal/channel` 2.7 s, `internal/cli` 4.5 s, `internal/cli/ui` 7.6 s, `internal/fec`
     15 s, `internal/fec/conv` 24 s, `internal/fec/ldpc` 11 s, `internal/fec/rs` 25 s,
     `internal/frame` 12 s, `internal/modem` 1 s, `internal/payload` 110 s, `internal/prng` 1 s,
     `internal/render` 17 s, `internal/vision` 279 s, `spikes/pattern` 73 s, `tools/dev` 39 s; in
     the isolated part, the root package 62 s, `internal/pipeline` 126 s and `internal/video` 308 s.
  3. **The coverage gate passed:** every gated package at least 95% (`tools/dev`,
     `spikes/pattern` and `cmd/qrvt` are not gated). The lowest: `internal/fec/rs`
     95.5%, `internal/payload` 95.6%, `errors.go` 95.8%, `internal/pipeline` 95.8%, `qrvt.go`
     96.6%, `convert.go` 96.8% and `internal/video` 97.0%.
  4. **Lint** reported 0 issues with both tag sets, and **check-workflows** 6 files ok. Lint and
     the tool tasks ran with a scratch GOBIN.
  5. **The platform pass** is this pull request's own `-full`: `go run ./tools/dev platforms
     -full` at e27753e passed, 0 failed, 0 interrupted, 0 not run, 1 CI-only, in 1 h 31 min (the
     linux/arm64 leg 1 h 2 min). The only commit after it changes docs and one test comment.
  6. **The REVIEW.md check, by an independent reviewer.** No finding is HIGH. The ten MEDIUM rows
     hold: their tests exist, their fix commits are on main, and the documents agree. Spot checks
     failed on revert as expected: M4 with `scan.go`'s Info and per-capture checks disabled, M2
     with `manifest.go`'s byte-exact parent check disabled, and the CLI pull request's M1 with the
     lexical `Clean` restored before `EvalSymlinks`. Every LOW is fixed or listed. REVIEW.md names
     no machine path, device or recording.
  7. **The limits check** (SECURITY.md section 10's exit). Every value in SECURITY.md section 5
     matches its constant. The pins: `TestLimitsDocumented` (root package, new in M7's exit pull
     request: the exported limits of section 5 read back against `payload`, `rs`, `ldpc`,
     `video`, `frame`, `fec` and `pipeline` constants), `TestManifestLimits` and
     `TestPayloadLimitsMatch`, `TestMaxDecodeGridCells` and `TestGridLimitError`,
     `TestSkipPictures`' 10,000 literal, `TestWorkerCacheDocumented` and
     `TestCostBoundsDocumented`. The limits not pinned go on M8's tidy list: the unexported ones
     (path depth; the grid stage's 600 B and 16 MiB; `fastMaxPixels` and `fastMaxDPB`; the vision
     workers' sentence) and two exported ones that exist only under the `unsandboxedhevc` tag, which
     the root test cannot reach (`video.FastPathCopySize`, `video.FastPathPictureTime`). Section 9.5's legal-manifest item is `TestDeepManifestResources`.
     **Done earlier in M8, found so in M8's rulings-and-tidies pull request:** every one of them is
     pinned in its own package, as SECURITY.md section 5 says after its table: the path depth by
     `TestPathDepthDocumented`, the vision workers' and grid stage's memory model by
     `TestMemoryModelDocumented` (`internal/pipeline`), and the fast path's limits, both exported
     ones included, by `TestFastPathLimitsDocumented` (under the `unsandboxedhevc` tag; with
     `FastPathCopySize` and `FastPathPictureTime` mutated it failed on both). Nothing was changed.
  8. **Section 9's test plan across the three systems.** Every section 9 test that can run on a
     system runs there in CI and passes, with these exceptions:
     - *Long only* (no CI job sets `QRVT_LONG_TESTS`): `TestInspectNoiseResources`,
       `TestAnalyzeNoiseResources`, `TestEvictionLoopCost`; the long parts of
       `TestHostileRecordingResources`, `TestLocatedRecordingResources`,
       `TestTamperedStreamEndToEnd` and `TestInterleavedSessions`; and `TestFoldersWorstCaseLong`.
       These ran in the combined long run above, **on Linux only**.
     - *Measurement only:* `TestMeasureCancelBeforeFrames`.
     - *Specific to a system by design:* Linux, `TestStartProcJob`,
       `TestWorkerParentKilledReserved` and `TestArchiveBeyondFreeSpace` (section 9.2's free-space
       case is still covered on all three by `TestArchiveVersusOutputFreeSpace`); Windows,
       `TestWorkerJobObject`; Unix, `TestWorkerClosesInherited` and `TestConcatCancel`.
       `TestSkipPictures`' worker-memory assertion does not run on Windows, and
       `TestDeepManifestResources`' time limit applies on Linux only.
     - *Fuzzing* runs on ubuntu-24.04 only, for all 13 targets; their seeds and corpora run on
       every system.
     - `BenchmarkExtractWorstCase` runs nightly, on manual dispatch only.
     - The race detector does not run on windows-11-arm, and CodeQL runs on Linux only.
  9. **Real recordings.** M7's decode changes (the grid limit, header-copy agreement, the codec
     whitelist, the store's accounting) are not re-verified on real recordings since M5's exit.
  10. **Left open on purpose:** the five release items deferred to M8 (REVIEW.md, "Deferred to
      M8"); the inline here-string form in ci.yml, guarded by review only ("check-workflows red
      from a shellcheck upgrade", above); the unexplained nightly failure of 2026-12-07, which has
      not recurred ("Nightly red at 71c1a35", above); the race-only `TestSkipPictures` sampler
      question (M8); the Windows behaviour of a report path with a link followed by `..`, not
      verified on Windows; and real footage, as in step 9.

#### M8: documentation, packaging and release

M8 also takes, from M6 (owner's decision, 2026-11-30): the nightly long-test job, as CI plumbing
(the long suite and the calibration and simulator matrices); the release surface, where the flags
and API entry points that return `ErrNotImplemented` (`--hdr`, `--state-dir` and any others) are
removed from help or reported as not available, whichever is additive and safe (done in M8's
PR 2a: removed from the CLI); an honest
statement of the tested range, up to about 19 MiB on a real phone and larger only by simulation or
loopback; and the measured decode time ("4K decode time on real recordings", after v1).

- **Check NOTICE's licences against the fetched sources (designer, M8's PR 2a).** NOTICE's
  library list (go-ffmpreg's codec libraries and the wasi-sdk-33 runtime) states each project's
  published licence, not one read from the source built into the module. When the source bundle
  exists, check each library's licence text against the fetched sources, including whether
  libpng is linked, whether any of libc++ is in the module, and whether opus's DNN model is
  linked (build_opus.sh's configure flags enable none of DRED, deep PLC or OSCE; M8's PR 2c).
  **Done (M8's licence-notices pull request).** Each library's licence and copyright notices are
  shipped unchanged from its source (the exit item on the licence notice texts, below). The
  linking questions, answered from the embedded module's name section (21,592 function names,
  kept by the build's `wasm-opt --debuginfo`; `internal/video`'s `TestEngineNameSection`, which
  fails if a new engine changes the answer): **libpng is not linked**, since the module holds no
  libpng function and its eleven `png_` functions are ffmpeg's own (its PNG decoder, encoder,
  parser and probe; ffmpeg n5.1.10's configure has no libpng option); **no C++ function is in the
  module**, with no `_Z` mangled name and no `__cxa_` runtime function, although environ's
  LDFLAGS put `-lc++` on every link line (NOTICE's libc++ row says "linked by flag; no symbols
  found"; libaom's and libvpx's C++ files go only into libraries ffmpeg does not link, libyuv into
  libaom only with `CONFIG_TUNE_BUTTERAUGLI` and `aom_av1_rc` and `libvpxrc` not at all); and
  **opus's DNN model is not compiled**: opus's `configure.ac` turns DRED and deep PLC off by
  default, its `Makefile.am` adds the model's sources only under `ENABLE_DEEP_PLC`, `ENABLE_DRED`
  or `ENABLE_OSCE`, `build_opus.sh` passes none of their flags, and the module holds no function of
  that code (no `lpcnet_`, `dred_`, `osce_` or `fargan_` name). ffmpeg's LICENSE.md asks
  a program distributed as an executable to credit the IJG (its libjpeg-derived DCT files), so
  NOTICE does (`TestNoticeCreditsIJG`).
- **The source-bundle step in release.yml (designer, M8's PR 2c, option b). Replaced by a written
  offer (owner's answer, 2026-12-09; M8's engine swap).** A release carries no source bundle and
  release.yml has no bundle step. NOTICE, in every archive and package, and each release's notes
  carry a written offer of the embedded module's complete corresponding source for at least three
  years from the release, requested through the repository's issue tracker. `check-dist` no
  longer requires `qrvt_<version>_ffmpreg-source.tar.gz`; it runs after GoReleaser has published,
  so it cannot refuse a release, and fails the release workflow when an archive's NOTICE lacks the
  offer (`tools/dev`'s `sourceOffer`). The gate before publication is `TestRepositoryOffer` and
  `TestReleaseOfferGuard`, which run in the tag commit's CI, which the verify job's `ci-result`
  requires (engine-swap review, finding 4). `TestReleaseOfferGuard`, which replaces
  `TestReleaseBundleGuard`, fails if the wasi-sdk digest is filled while NOTICE lacks it.
  `fetch-sources.sh -b` stays: it is how the owner fulfils a request. The offer's wording lives in
  one place, `sourceOffer`; NOTICE and the release notes are checked against it with white space
  normalised, and `TestRepositoryOffer` ties its references to the pins (the ffmpeg version, the
  `tools/ffmpreg` paths and scripts, the tag form, three years, the issue tracker as its one URL,
  no `@` and no `{{`). The release notes (designer's ruling): release-please writes them, and
  `.goreleaser.yaml`'s `release.mode: append` adds a folded `footer:` holding the offer after them
  (GoReleaser v2.20.2 applies the footer in every mode, and append joins it to the existing body
  after a blank line; the footer is a Go template). `check-dist` fails the release workflow
  unless mode is append and the footer holds the offer, read from the tag's `.goreleaser.yaml`;
  `TestRepositoryOffer` checks the same before publication. **Known limit, no guard:** a re-run of the
  release job appends the footer again; after a re-run, remove the repeated offer paragraph from
  the release notes by hand.
- **check-dist re-hashing the source bundle's archives (from PR 2c's review addendum, A6).
  Dropped (M8's engine swap):** the written offer replaces the bundle, so `check-dist` has no
  bundle to re-hash. A bundle made for a request is checked by `fetch-sources.sh` itself, which
  re-checks every archive and download against the pins as it writes it.
- **M8 exit checklist: the source bundles behind the offer (M8's engine swap).** The owner keeps,
  or can regenerate with `fetch-sources.sh -b`, the source bundle for each released version for
  the offer's three years.
- **M8 exit checklist: upload the hosted bundle (the owner's answer of 2026-12-10; a release
  prerequisite, SECURITY.md section 8).** The owner uploads
  `qrvt_engine-source-52c58d29_ffmpreg-source.tar.gz`, the bundle whose SHA-256 `tools/dev`
  records, as the one asset of the release `engine-source-52c58d29`, with the notes in section 12.
  It is a publishing act, done only on the owner's go-ahead at the time, and waits until this pull
  request is merged and main is green, with the release's target (`--target`) set to that merge
  commit. The `v*` tag ruleset must not block `engine-source-*` tags; release.yml's `v*` trigger
  does not fire on them (`TestReleaseTriggerSkipsEngineSource`). Until the upload, a `v*` tag
  fails at the verify job's `check-engine-source`. A new engine needs a new bundle, tag and offer
  URL (`TestEngineSourceTagFollowsEngine`). **Done (2026-12-10):** the `engine-source-52c58d29`
  release holds the asset (292,001,416 bytes), and the digest GitHub shows for it is the SHA-256
  `tools/dev` records. Non-version tags in this repository must be invisible to the release
  tooling. The tag broke the next release snapshot (PR #101's CI): GoReleaser took
  `engine-source-52c58d29`, the nearest tag, as the current one and failed on "current tag is not
  semver". `.goreleaser.yaml`'s `git.ignore_tags` now holds the glob `engine-source-*`, which
  GoReleaser v2.20.2 passes to `git describe` as `--exclude`, and the current tag by name, since it
  filters the tags pointing at a commit by exact name only; `TestGoreleaserIgnoresEngineTags`
  requires both, the name being `tools/dev`'s `engineSourceTag`, so a new engine tag cannot be
  forgotten. In a real `v*` release the current tag comes from `GORELEASER_CURRENT_TAG` (release.yml),
  but the previous tag is found with `git describe`, which could have returned the engine tag; no
  template in `.goreleaser.yaml` uses `.PreviousTag` or `.Tag` and the changelog is disabled, so
  that would only have mislabelled the release, and the glob prevents it too.
- **M8 exit checklist: the offer in the release notes (M8's engine swap, designer's ruling).** The
  M8 release dry run must show the footer, the written offer, in a real snapshot's notes, or say
  plainly that a snapshot cannot show it (release-snapshot runs with `--snapshot`, which publishes
  no release; whether it writes the notes anywhere is not yet established). **Done
  (2026-12-11):** `--snapshot` writes no notes (M8's exit, step 1), and the footer was confirmed
  on `v1.0.0-rc.1`'s real release notes (M8's exit, step 2).
- **M8 exit checklist: the licence notice texts (engine-swap review, finding 3; a release
  prerequisite, SECURITY.md section 8).** No `v*` tag before every archive and package carries the
  licence notice texts NOTICE promises (BSD, MIT, Zlib and the rest), checked by a test. **Done
  (M8's licence-notices pull request).** `third_party/engine-notices` holds 22 files, unchanged
  from their sources, which every archive carries at that path and every Linux package installs
  in `/usr/share/doc/qrvt/engine-notices` (`.goreleaser.yaml`). `check-dist` opens the archives
  only: it requires each file in every archive, with the SHA-256 `engineNotices` records and the
  checkout's bytes; the packages are covered by `TestGoreleaserShipsEngineNotices`, which checks
  their configuration, and by the release-snapshot run, which builds them. `tools/dev`'s
  `engineNotices` pins each file by its SHA-256 (`TestEngineNotices`). Fourteen come from the
  sources in `tools/ffmpreg/pins` (ffmpeg's LICENSE.md, x264's COPYING, libvpx's and libwebp's
  LICENSE or COPYING and PATENTS, libaom's LICENSE and PATENTS, opus's COPYING, LAME's COPYING and
  LICENSE, zlib's LICENSE, and the licences of libaom's fastfeat and vector code, shipped as a
  precaution; not found in the module's names: it holds no `aom_fast9_`, `aom_nonmax_` or
  `aom_vector_` function), and the opt-in
  `TestEngineNoticeSources` (`QRVT_ENGINE_NOTICE_SOURCES`, the source bundle's archives) checks
  each against its pinned archive. Eight are the wasi-sdk-33 runtime's (wasi-libc's three licence
  files, musl's COPYRIGHT, cloudlibc's LICENSE, and LLVM's LICENSE.TXT of compiler-rt, libcxx and
  libcxxabi), at the commits wasi-sdk's `wasi-sdk-33` tag pins as its `src/wasi-libc` and
  `src/llvm-project` submodules (wasi-libc `161b3195…`, llvm-project `4434dabb…`, read from
  GitHub's record of that tag, not from the build image; the SHA-256 pins each file either way),
  fetched once by the new `fetch-notice` task (https only, raw.githubusercontent.com only, a full
  commit, no redirect, 1 MiB at most; `TestCheckNoticeURL`, `TestFetchNoticeCapAndRedirect`, which
  reach no real host). ffmpeg's COPYING.GPLv3 is not shipped: the repository's LICENSE is the GPLv3
  text, and NOTICE says so. The AUTHORS files are not shipped (they list contributors' addresses);
  NOTICE names The WebM Project authors and the Alliance for Open Media, as the licences do, and
  points to each project's AUTHORS file at its pinned version. **A question that was for PR 6's
  delta review, not open work (review N7); moved to "After v1", since that review was removed by
  the owner's decision of 2026-12-11 (M8's exit):** ffmpeg's LICENSE.md says some of its files carry MIT/X11/
  BSD-style licences, and asks that changes to its three IJG-derived files be documented. NOTICE
  says the per-file notices are in ffmpeg's source files, which the hosted bundle and the offer
  cover, and that `libavcodec/jfdctfst.c`, `jfdctint_template.c` and `jrevdct.c` are used
  unmodified from ffmpeg n5.1.10; `TestNoticeFfmpegFiles` ties that to `ffmpeg.patch`'s file list
  (configure and files under `fftools` only). Whether the per-file notices should be collected
  as well is the question.
- **release-please's job-level write grants (from PR 2c's review addendum, A7; a question).**
  The release-please job widens to `contents`, `issues` and `pull-requests: write` while its
  action is given `RELEASE_PLEASE_TOKEN`; with an explicit token those `GITHUB_TOKEN` scopes may be
  unused, and the three `jobPermissionWidenings` entries could go. A question for PR 6's delta
  security review, with no change now; a test that no allow-list entry is stale (each still
  matches a widening) goes with it. **Moved to "After v1" (M8's exit):** PR 6, the delta security
  review, was removed by the owner's decision of 2026-12-11, so both stay open questions there.
- **macOS failures that appear only in CI (to note at M8's exit; no action now).** PR 2c's first
  CI run failed on macos-26 (`fetch-sources.sh -b` used GNU tar's options, which macOS's bsdtar
  lacks), because the local platform pass runs nothing on macOS; #90's first CI run (M7) also
  failed partly on a macOS-only path difference. **Noted at M8's exit, as it stands:** the local
  platform pass still runs nothing on macOS, so a macOS-only fault can still first show in CI.
- **Done: M8's code tidies (M8's third pull request).** Six tidy items from M7, each with its
  test; no FORMAT change, no golden changed, no behaviour changed but the error wrapping in (4).
  (1) **SECURITY.md section 5's unpinned limits are read back** in their own packages, as
  `TestLimitsDocumented` reads the exported ones (0444d41): `TestPathDepthDocumented`
  (`internal/payload`, the 64-component path depth in its row and in "Extraction work");
  `TestMemoryModelDocumented` (`internal/pipeline`: the vision workers' half of 640 MiB at 6 x
  width x height bytes and 4 MiB each, the 6 workers at 3840 x 2160 and 1 at 7680 x 4320, and the
  grid stage's 640 MiB, 600 bytes a data cell and 16 MiB); `TestFastPathLimitsDocumented`
  (`internal/video` under the `unsandboxedhevc` tag: `fastMaxPixels`, 7680 x 4320, `fastMaxDPB`,
  6, `video.FastPathCopySize`, 64 MiB, and `video.FastPathPictureTime`, 10 s). Each failed with
  its documented number changed. (2) **The figures derived from the vision workers' 96 MiB cache
  are checked** (673cee2): `TestWorkerCacheDocumented` checks section 5's 576 MiB (the 4K
  decode's workers times the 96), 480 MiB (those workers times the 79.6 MiB measured, to 10 MiB)
  and 560 MiB (16 workers, which `decodeWorkers` allows at 1920 x 1080, times the 35 MiB
  measured), and section 9.5's 40 MiB (half the 79.6, to 10 MiB), 240 MiB (the 4K workers times
  40) and about 2.1 GiB (the 1,917 MiB measured with a full store at the grid-cell limit plus the
  240, to a tenth of a GiB, the same figure in sections 5 and 9.5). The 79.6 and 35 MiB and the
  1,917 MiB are measurements, not derivable from the 96 MiB: the test reads them as stated, holds
  each worker figure within the 96 and checks what is derived from them. (3) **`FuzzViterbi`**
  (`internal/fec/conv`, 7653e32): arbitrary soft bits, odd lengths included; no panic, len/2
  output bits, each 0 or 1, the last 6 zero, and the decoded message's clean code decodes back to
  it; a committed seed corpus of 4 entries, 296 bytes, within the budget of section 9.1 (no budget
  change). It failed on every seed of two soft bits or more with the traceback started from a state
  other than 0. (4) **`checkReport`'s unreachable case is gone** (ab14ce5, c909d38):
  `payload.ResolveBeside` returns `ErrInsideFolder` or `ErrNotAFileName` only, so every error but
  the first is now refused
  as naming no file, with the same text, wrapping the resolver's error (additive: `errors.Is`
  now also finds `payload.ErrNotAFileName`); the third case, which returned any other resolver
  error unwrapped, is gone, and a new resolver error is still refused
  (`TestCheckReportResolveErrors`). (5) **One rune-boundary cut** (4540926, 35e572a):
  `video.QuoteCodec` quotes a codec name cut to 32 bytes on a character boundary, used by the
  root's `quoteCodec` and the command line's `codecGuidance` (`TestQuoteCodec`; the codec tests
  unchanged). (6) **One readable-key warning code** (6ba853a, 5f051f7; designer's ruling, option
  (ii)): payload's internal `WarnKeyReadable`, `KeyReadable`, became `WarnReadableKey`,
  `ReadableKey`, the code the command line makes public in `--json` (M7's CLI fix review left them
  different). Only payload's own tests call `ReadPrivateKeyFile`, so no output changed, and the
  public code is unchanged (`TestKeyFilePermissions`).
- **Performance, noted and not tuned (from M7's measurements, designer's ruling).** An ordinary
  4K-preset recording that falls short takes 112 s and grows the heap by 1.3 GiB (1,294 MiB); the
  LDPC decoder runs serially on the decode's goroutine (0.5 to 0.56 ms a failing codeword, 4 x (C -
  1) a capture); the vision chain runs single-threaded per capture (about 4 s a 4K-preset capture
  in modulation 1). No optimisation in M7 (M7, "Resource limits stated"). A recording is probed
  twice, by the scan and again when its decoder starts; keeping the first probe's result, keyed on
  the file's identity, would save the second (M7, "The security review's video findings"). Two design questions
  from M7's third pull request, neither changed there: (1) bounding the anchor search once 8
  anchors are located. `rectifyLocate` gives up after 64 tries only while fewer than 8 are found,
  so a hostile claim whose pitch yields 8 or more false saddles early has every anchor of its
  layout tried, which sets the 4K header cost ratio (SECURITY.md section 9.1); a bound there would
  also change what a partly occluded real capture computes, whose later anchors refine its fit.
  (2) The duplicate header lens search per locate: the quad's lens is searched once to read the
  headers (`locate`, through `SlotReader.ReadReason` and `copySoft`, `headerModelLens`) and again
  for every grid tried (`locateGrid`, through `headerModel`). (3) Legitimate mirrored captures cost
  4 to 7 times a clockwise one (M7's sixth pull request: up to 6.1 times the cost reference at 4K
  and 6.8 at 1080p), because the mirrored attempt comes last, after the clockwise and three-finder
  searches have failed. No change now.
- **Narrow what the probe can reach? (a question, from M7's video review fix; not a commitment).**
  Every decoding job passes `-codec_whitelist h264,hevc`, but the probe cannot: ffprobe opens a
  decoder for every stream, audio included, and fails when one is refused, so its stream analysis
  can still run any decoder the engine has, bounded only by the probe's time, its read cap and the
  WebAssembly sandbox (SECURITY.md T1, "What remains"). Should the probe be narrowed, for example by
  probing the video stream alone, by a whitelist that also names the audio codecs phones write, or
  by reading the container's codec from its header before ffprobe runs, and at what cost to
  recordings it now reads? A file whose video is in another codec is then refused, as now, with
  `video.UnsupportedCodecError`. The real answer is a minimal engine build (x264, zlib, the H.264
  and HEVC decoders and the containers only) from `tools/ffmpreg` (section 12, "Rebuild"), which
  would need spike S1 re-measured and every video test run on it (designer's ruling, for PR 4).
  **Answered (designer's ruling Q2, M8): nothing changes before v1.** No new engine before v1, and
  no probe change while it cannot be re-verified on real footage; the question, with both cheaper
  options (probing the video stream alone, reading the container's codec from its header before
  ffprobe), is an After v1 note ("Narrow what the probe can reach").
- **Whitelist native decoder names for `--ffmpeg system`? (a question, from M7's video review
  follow-up; not a commitment).** `-codec_whitelist` matches decoder names, so a native ffmpeg
  without the built-in `h264` or `hevc` decoder (one that decodes H.264 only through an external
  library, for example) fails every decode with "Codec (...) not on whitelist 'h264,hevc'",
  reported as `video.ErrEngine` with the end of ffmpeg's log, exit 1 (SECURITY.md T1). Should the
  whitelist for a native ffmpeg also name such decoders, and which? And should that failure get a
  clear guidance message (what failed, and to use the embedded engine or an ffmpeg with the
  built-in decoders) instead of the raw engine error? Both are questions; nothing is changed now.
  The engine's enforcement of the whitelist is tested by `TestCodecWhitelistEnforced`.
  **Answered (designer's ruling Q3, M8): no new whitelist names; guidance added.** Done in M8's
  rulings-and-tidies pull request ("fix(cli): guidance for a native ffmpeg's \"not on
  whitelist\" failure"): the whitelist stays `h264,hevc`. An engine failure (`video.ErrEngine`)
  whose message holds "not on whitelist" keeps its error line and exit 1 and gets an advice line:
  qrvt lets ffmpeg decode only with its built-in h264 and hevc decoders, and the ffmpeg chosen with
  `--ffmpeg` refused them; use the embedded engine, or an ffmpeg that has those decoders
  (`TestNotOnWhitelistGuidance`; troubleshooting.md quotes it). The embedded engine has both
  decoders, so only a native ffmpeg meets it.
- **Portrait grids not located (from M7's gate-bypass entry, designer's ruling).** Does any
  documented encode setting produce a grid like 270 x 480 that is not located? If so, fix it or
  refuse it at encode before release. **Answered (designer's ruling Q4, M8): yes; portrait frames
  are refused before v1.** Done in M8's rulings-and-tidies pull request ("fix(cli): encode and
  calibrate make refuse portrait frames"). Each `--resolution` preset at each `--cell` in each
  `--mode` that encode accepted, rendered and given to the detector as the rendered frame itself:
  every landscape and every square setting is located, and 31 portrait settings (the preset's
  sides swapped) are not (After v1, "Portrait grids"). encode and calibrate make now refuse a frame
  taller than wide (`TestEncodeSettingsLocated`, `TestEncodePortraitRefused`); the locator is
  unchanged, and decode is untouched: a recording of a portrait video made by an older build
  fails to locate, as before.
- **Pin shellcheck? (from M7's CI review fix).** `install-tools` pins actionlint but not the
  shellcheck it runs from PATH, so a machine's or runner image's shellcheck upgrade turned
  check-workflows red with no change of ours (M7, "check-workflows red from a shellcheck upgrade
  (2026-12-08)"). Decide whether to pin shellcheck (and confirm actionlint's pin covers what it
  runs), so a runner or machine update cannot turn check-workflows red.
  **Done in M8's CI hygiene (designer's approval of the design).** shellcheck 0.12.0 is one of
  `tools/dev`'s pinned tools (`tools.go`), like actionlint: `install-tools` downloads
  koalaman/shellcheck's v0.12.0 release asset for the platform and checks its SHA-256 as GitHub
  publishes it, and `check-tools` and `find` accept only that verified copy. check-workflows runs
  actionlint with `-shellcheck <that path>`, so a shellcheck on PATH is never used, and ci.yml's
  repo-checks job installs it beside actionlint (`TestShellcheckPinned`, `TestActionlintCommand`).
  The release's assets name the architecture x86_64 or aarch64 for Linux and macOS; its one
  Windows zip is x86_64, so windows/arm64 runs that binary under emulation. check-workflows runs
  in CI on Linux only (the repo-checks job, ubuntu-24.04); on the other platforms the pin serves
  a developer's local check-workflows and `check-tools`, which the setup-scripts jobs run. All
  four pinned assets (linux/amd64, linux/arm64, darwin/arm64 and the Windows zip) were confirmed
  on 2026-12-08 by `TestPinnedAssetHashes` with `QRVT_FETCH_PINNED_ASSETS=shellcheck`, which
  downloads each and checks its SHA-256 without extracting or running it (skipped unless that is
  set, so CI never downloads); linux/amd64 was also confirmed by `install-tools -only shellcheck`
  itself.
- **Enable shellcheck's optional SC2312 in the workflow check? (from M7's CI review.)** It would
  flag a command substitution whose failure is masked, such as an inline `<<< "$(cmd)"`, which
  today only review keeps out of ci.yml (M7, "check-workflows red from a shellcheck upgrade").
  **Done in M8's CI hygiene (designer's ruling).** A first try with the pinned actionlint 1.7.12
  and shellcheck 0.12.0 (`SHELLCHECK_OPTS=--enable=check-extra-masked-returns`) flagged three
  lines that pass without it: in ci.yml's "Check the installed versions (Unix)" step, `test "$(go
  env GOVERSION)" = go1.27.4` and `test "$(zig version)" = 0.17.1`, and in nightly.yml's "Locate
  the fuzz cache", `echo "dir=$(go env GOCACHE)/fuzz" >> "$GITHUB_OUTPUT"`. Those three lines now
  assign the output first, then run test or echo on it, with the same checks. check-workflows
  runs actionlint with `SHELLCHECK_OPTS=--enable=check-extra-masked-returns`, which the pinned
  shellcheck reads from the environment actionlint passes on, and passes with it on
  (`TestRunActionlint` checks the command check-workflows itself runs).
  `TestShellcheckMaskedReturns` runs the pinned actionlint as check-workflows does over two
  fixtures in
  `tools/dev/testdata/shellcheck/`: it failed with SC2312 off (`grep -q x <<< "$(date)"`
  accepted) and passes with it on (that line refused with SC2312, the assigned form accepted). It
  needs both tools installed, so it is skipped in the `check` job, which installs neither; the
  repo-checks job's check-workflows run applies the option to the real workflows.
- **The nightly workflow's leftover jobs (from M7). Done in M8's CI hygiene.** The three
  "placeholder (M6)" jobs are removed; the full simulator matrix, the 1 GB loopback with memory
  assertions and the benchmarks with regression alerts are After v1 notes (below). The extraction
  job skipped because its `if:` required a dispatch with the input `extraction_worst_case`, so
  every scheduled run listed it as skipped, and a job skipped before its matrix expands keeps the
  name unexpanded. It is now a workflow of its own, `extraction-worst-case.yml`, started by hand
  only (no schedule, no input), with its matrix and steps unchanged, so its jobs run, and are
  named, whenever it is started. The long-only security tests of SECURITY.md section 9 run in a
  nightly job on ubuntu-24.04 alone (section 17): macOS and Windows run the always-on set, which
  holds the same bounds at the smaller sizes; the long sizes' memory and time are Linux figures
  and `TestFoldersWorstCaseLong` is Linux-only by its build constraint.
- **M8 exit checklist: confirm the release certificate's identity against the first release or dry
  run (from M8's release PR 2b, designer's ruling).** SECURITY.md section 8 names the keyless cosign
  identity of a release as release.yml at `refs/tags/v<version>`, the one form since a tag push is
  the one path to a release; it has not yet been seen on a certificate of this repository and is
  marked expected until then. Read the certificate in the
  first release's (or dry run's) `checksums.txt.sigstore.json`, check its identity and issuer
  against section 8's `cosign verify-blob` command, and correct section 8 if they differ.
  **Done (2026-12-11):** confirmed on `v1.0.0-rc.1`; its certificate names release.yml at
  `refs/tags/v1.0.0-rc.1`, as section 8 states, which now records it as confirmed (M8's exit,
  step 2).
- **M8, low priority: make the references to the owner's recordings generic (from M7's exit).**
  `docs/IMPLEMENTATION_PROMPT.md` line 370 and `docs/spikes/S2-REQUEST.md` line 54 name a phone
  brand in the instructions for what to record. **Done in M8's rulings-and-tidies pull request**
  ("docs: make the references to the owner's recordings generic"): both now say "a phone with an
  HDR video setting"; the recordings' sizes and counts are unchanged.
- **Should `checkSPS` also compare the declared size with the probe? (a question, from M7's
  exit).** The fast path's parameter-set check holds a sequence parameter set's size to the limits
  only; the probed size is enforced on each picture (`emit`), at which the rest of the slice goes
  to the engine (SECURITY.md section 5, "HEVC fast path"). Comparing it up front would hand such a
  stream to the engine before any of it is decoded on the fast path.
  **Answered (designer's ruling Q5, M8): `checkSPS` stays as it is.** The probed size is already
  enforced on each picture in `emit`, so a picture of another size never reaches the caller;
  comparing the declared size up front would only hand such a stream to the engine sooner.
- **M8 tidy: the long-security step keeps only filtered lines of a failing log (from M8's CI
  hygiene review, N2).** The nightly's "Long-only security tests" step prints only the lines its
  grep keeps, so a panic's goroutine dump or a `-timeout`'s list of running tests is lost, and the
  log in the runner's temporary directory is gone when the job ends. Print the whole log, or
  upload it, when the step fails; ci.yml's "Hostile-cost ratios" step has the same pattern.
  **Done in M8's rulings-and-tidies pull request** ("fix(ci): a failing long-security or
  hostile-cost step prints its whole log"): both steps print the grep's lines as before and, on
  any failure (go test's exit, a skip, a wrong count), the whole log in a collapsed group before
  the error. `TestNightlyLongSecurityStepRuns` checks that a line the grep drops appears in each
  failing case (it failed before the fix); check-workflows passes.
- **M8 tidy: SC2312 cannot see inside the container job's `sh -euc` strings (from M8's CI hygiene
  review, N4).** ci.yml's setup-scripts-container job runs its checks in one quoted
  `sh -euc '...'` string, which shellcheck does not read, so its `test "$(go env GOVERSION)"`,
  `export PATH="$(go env GOPATH)/bin:$PATH"` and `test "$(zig version)"` are not checked. They
  cannot pass a wrong version, but SC2312 does not cover every workflow line as long as they stay
  in that string. **Done in M8's rulings-and-tidies pull request** ("fix(ci): the container job's
  script assigns each command substitution first"): the three lines assign the output first
  (`go_version=$(go env GOVERSION)`, `gopath=$(go env GOPATH)`, `zig_version=$(zig version)`),
  whose failure `sh -e` stops on, then test or export it, as the Unix step's lines do since M8's
  CI hygiene. Since shellcheck still cannot read the string, `TestContainerStepSubstitutions`
  holds it to that form: every command substitution in it must be a plain assignment of its own
  (it failed on the three lines before the fix).
- **The Windows race step can fail before any test (from M8's first pull request).** A
  windows/amd64 race binary can stop before running a test with a ThreadSanitizer allocation error
  at a fixed address (error code 487), as `internal/pipeline`'s did on 2026-12-09 (below, "The
  Windows race step failed before any test"). So far it has happened once, in one `-full` pass,
  and the rerun passed. Record further occurrences here.
- **M8 tidy: run `TestNightlyLongSecurityStepRuns`' script under a minimal, explicit environment
  (from the review of M8's first pull request).** The test passes the developer's whole
  environment through (`os.Environ()`), so an exported `status` variable in a developer's shell
  would change the script's `${status:-0}` and could fail the clean case; it can never make a bad
  case pass. Run the script under a minimal, explicit environment instead. No change in that pull
  request (designer's ruling). **Done in M8's rulings-and-tidies pull request** ("fix(dev): run
  the long-security step's script under a minimal environment"): the script gets PATH,
  RUNNER_TEMP and the fake's two variables only; the test exports `status=1` itself, which failed
  the clean case before the fix.
- **M8 tidy: a decoder-independent check in `FuzzViterbi` (from the review of M8's third pull
  request).** Its round trip checks the decoder against its own output, so a traceback fault the
  decoder makes consistently passes once the zero-tail check is gone (the unit tests catch it
  today). A check that holds for any maximum-likelihood decoder: the re-encoded output must
  correlate with the input soft bits at least as well as the all-zero message's codeword does.
  **Done in M8's rulings-and-tidies pull request** ("test(conv): FuzzViterbi checks the decoder
  against the all-zero codeword"): that check is in `FuzzViterbi`. A mutant decoder that ignores
  the soft bits of any pair whose first is over 100 passed the tail and round-trip checks and was
  caught by it within a second of fuzzing (correlation 114 against the all-zero codeword's 654).
- **M8 tidy: the path-depth refusal's text names 64 as a literal (from the same review).**
  `internal/payload/path.go`'s "more than 64 components" is written out, not taken from
  `maxComponents`, so a change of the constant would leave the message wrong; the documented
  number is pinned by `TestPathDepthDocumented`, the message is not. **Done in M8's
  rulings-and-tidies pull request** ("fix(payload): the path-depth refusal takes its number from
  maxComponents"): the message is built from the constant, and `TestPathDepthRefusalNamesTheLimit`
  checks it against `maxComponents` (with the constant mutated to 63 it failed before the fix).
- **M8 tidy: the guide's "transfer is encrypted" message on the real decode path (from the review
  of M8's fifth pull request, A2).** On the real path the error line reads `qrvt: payload: reading
  the passphrase: the transfer is encrypted: …`, with no advice line; troubleshooting.md quotes the
  message without that prefix and does not say that no advice follows, and the CLI test that pins
  its text and exit 1 uses a fake API. **Done in M8's rulings-and-tidies pull request** ("fix(cli):
  an encrypted transfer with no passphrase exits 4 with advice"; designer's ruling, a behaviour
  change before v1): the error line is now `qrvt: the transfer is encrypted and no passphrase was
  given`, without the unpacker's prefix, the advice line `Give the passphrase with
  --passphrase-file, or run qrvt in a terminal to be asked.`, and the exit 4, the passphrase and
  signature class (section 13, "Exit codes"). troubleshooting.md quotes both in its exit-4 table,
  and `TestEncryptedWithoutPassphraseEndToEnd` checks them, the exit and the `--json` line on the
  real decode path (an encode and a decode through the root package); `TestPassphrases` keeps the
  fake API's case.
- **M8 tidy: the site task passes an invalid UTF-8 byte through raw (from the same review, A5).**
  Text is copied a whole rune at a time since that pull request, but an invalid byte in a page is
  written out as it is; refuse it with file:line, as the other refusals are. **Done in M8's
  rulings-and-tidies pull request** ("fix(dev): the site task refuses a byte that is not UTF-8"):
  each page's lines are checked before conversion, so such a byte is refused with file:line and
  the byte's value wherever it is, in text, a table cell, a code span or a fence
  (`TestSiteRefusals`; each case converted before the fix).
- **M8 tidy: `TestGuideQuotesTheCode` reads only troubleshooting.md (from the same review).**
  Quotations on the other guide pages, such as calibrate.md and decode.md, are not tied to the code.
  **Done in M8's rulings-and-tidies pull request** ("test(cli): TestGuideQuotesTheCode reads every
  guide page"): it reads every page of `docs/guide`: the ```text blocks of each, troubleshooting.md's
  one-code-span table cells as before (the other pages' tables hold flags and values), and the
  other pages' prose quotations in double quotes of 16 characters or more, read a paragraph at a
  time; a prose quotation with no placeholder is tied also when it lies within one string of the
  code ("passed with margin"), and `internal/cli/ui` is among the packages read. calibrate.md's
  "measured on your device: …" changed by one word failed it.

- **Re-derive the CI limits from five-runner timings (2026-12-01).** Section 17's step and job
  limits were derived with the macos-26-intel runner present, then the slowest; macOS Intel was
  dropped (owner's decision, 2026-12-01) and the limits stay as they are until re-derived.
  **Done in M8's CI hygiene** (section 17, "Re-derived from the five runners"): the `check` job's
  limit 110 minutes, the race steps 24 and 26, the untagged tests 19, the other packages'
  coverage 17.
- **Re-check `TestRecordHeapCounted`'s size classes and malloc header when the Go toolchain is
  bumped (M7's review fixes).** `allocBytes` and `allocPtrBytes` copy the runtime's size classes
  and its 8-byte malloc header for pointer-holding objects over 512 bytes; a toolchain that changes
  either changes what the soft-bit store's records and soft bits really hold.
- **Main red at a61ce43 (2026-12-02): a setup-script test, not the product.** Main's push run
  46871795577 failed in the race step of the other packages on ubuntu-24.04-arm:
  `TestSetupShBoundedCleansUp/dash` (`tools/dev`) found a `tmp.*` folder where it expected the
  marker folder, at interrupt 3. As far as is known it is a test-timing flake, not a defect of
  `setup.sh` or of qrvt, and it recurred after the test's 2026-11-28 fix (a machine-unique
  watchdog limit). By the designer's ruling it was not rerun or diagnosed; the next pull
  request's single CI run (the synthetic clips, M5) clears main. **M8 tidy:** make or quarantine
  `TestSetupShBoundedCleansUp` so that it cannot flake. **One look in M8's CI hygiene, by reading
  only (designer's ruling): not explained by the lost TERM** of the next item. That fault leaves a
  watchdog's sleep running; it creates nothing. Nor could a lost cleanup trap leave a `tmp.*`
  folder: each interrupt has a fresh marker folder, and the check that failed reads it while the
  command still runs, before any cleanup. A `tmp.` prefix is what GNU `mktemp -d` names a folder
  without a template, and the shell's `TMPDIR` is that folder, so bounded's `mktemp -d` there
  seems to have run the system `mktemp`, not the test's wrapper first on `PATH` (`markIn`),
  which always gives a template and the `qrvt.` prefix. One possible way, not shown: the wrapper
  is written by the test just before the shell starts, with sh, dash and bash in parallel, so
  another subtest's process forked at that moment can hold the file open for writing, and its
  exec then fails with "text file busy"; dash, unlike bash, then tries the next `PATH` entry. **It
  stays unexplained, and this item stays open for it alone**; the test is back in the always-on
  suite (next item), so a recurrence would show again here.
- **The setup-script test's flake: quarantined at M5's exit (2026-12-03), the fix still M8.**
  `TestSetupShBoundedCleansUp` failed a second time, under sh in M5's full long run on the
  development machine: after 20 calls of `bounded` over a command that ends at once, "a watchdog's
  sleep ... outlived bounded by 5 s". The run's other quoted line, "0 interrupts met the residual
  window before the trap", is the test's log, not a failure. By the designer's ruling it got one
  look, at the test and at `setup.sh`'s `bounded` and watchdog path, and no cause was plain from
  reading: each order of the watchdog's TERM against its sleep's fork appears covered by `b_stop`
  and by `pkill -P`, and whether a sleep can still escape (for example a TERM that reaches the
  forked sleep before it starts) would take an investigation, which was not opened; the dash
  failure on the CI runner (a `tmp.*` folder in the marker folder's place) is not explained by
  reading either. So it is not known whether this is a test-timing flake or a small defect of
  `setup.sh` (a watchdog sleep left running after `bounded` returns). **Quarantine:** the test runs
  only with `QRVT_LONG_TESTS=1`, which no CI job sets (section 17), so it no longer runs in CI.
  `setup.sh` is unchanged, and the other `bounded` tests stay always on. tools/dev's long tests at
  `-count=20` after the change passed in 654.5 s locally: the test 20 of 20 times, 60 of 60 under
  sh, dash and bash, with no interrupt meeting the residual window. That does not show the flake
  gone; it was not seen here before either. **M8, still:** find the cause and make the
  test unable to flake, fixing `setup.sh` if a sleep does outlive `bounded`; then return the test
  to the always-on suite. **Recurred at M7's exit (a5dcf31, 2026-12-08)**, under sh in the
  combined long run (M7, "M7's exit"): "a watchdog's sleep 71530390 outlived bounded by 5 s".
  It has failed twice in long runs under sh (M5's exit and M7's exit), each with a watchdog's
  sleep outliving `bounded`; once under dash on CI, differently (a `tmp.*` folder in the marker
  folder's place, above), which may be a different fault; and once on the Intel macOS runner in
  CI's race step, a shell dying of the interrupt before its trap was set, the residual the test
  now retries. Two identical failures under sh are enough for M8 to resolve it before the
  release candidate: find the cause and fix the script, or show that the test is wrong and fix
  the test. **Fixed in M8's CI hygiene: a defect of `setup.sh`.** The watchdog forks `sleep &`
  while its TERM trap is set. Until the child execs `sleep` it is a copy of the watchdog subshell
  holding that trap, and under dash (sh on Debian and Ubuntu) a TERM that reaches it then runs
  the copy's handler, which, with no `b_sleep` of its own, only sets `b_stop`, and is lost: the
  sleep then runs its full limit after `bounded` returns. It is met when bounded's TERM reaches the
  watchdog within microseconds of that fork, so that the watchdog's own kill of the sleep (in its
  trap, or in its stop check after the fork) lands before the exec; load widens the window. The
  previous author's standalone runs: under dash with the trap set and an immediate TERM most
  sleeps survived; with no trap 0 of 50, with the TERM 0.2 s later 0 of 50, with SIGKILL 0 of
  200, and under bash 0 of 50. **The fix:** the watchdog ends its own sleep with SIGKILL, in its
  trap and in both stop checks, which no copy of a trap can catch. bounded's `pkill -P` of the
  watchdog's children (on an interrupt, and after the command ends) can stay SIGTERM: a sleep
  that bounded's TERM misses before its exec is still ended by the watchdog's own trap, which now
  uses SIGKILL and which the `kill "$b_dog"` that follows reaches. The command itself still gets SIGTERM
  first, as before. **Test first:** `tools/dev`'s `TestSetupShWatchdogEndsItsSleep` runs the
  watchdog's own trap and stop check, read from `setup.sh`, through
  `tools/dev/testdata/watchdog_round.sh`, which puts the stop at the exact point, just after the
  fork, either before the sleep's ID is known (the stop check) or just after (the trap), 20 rounds
  each under sh, dash and bash. A unit test that calls `bounded` meets the window only now and
  then, so the test drives the real code into it instead. Before the fix 6 to 17 of each 20 sleeps
  outlived their round under sh and dash (bash none); after it, none at `-count=50` (2,000 rounds
  per path and shell). `TestSetupShBoundedCleansUp` is back in the always-on suite and in CI; at
  `-count=50` it passed 50 of 50 times under sh, dash and bash (148 s). `setup.ps1` has no such
  pattern: `Invoke-Bounded` waits on the process with a timeout and ends it with
  `Process.Kill`, with no forked shell or signal; the other scripts under `scripts/` signal no
  process. **Closed (M8, 2026-12-10).** Since that fix (#93, merged 2026-12-09), which made the
  watchdog end its sleep with SIGKILL and returned `TestSetupShBoundedCleansUp` to the always-on
  suite in CI, every main CI run (the merges of #94, #95, #96, #97, #99, #100 and #101) and the
  nightlies of 2026-12-09 and 2026-12-10 passed. `setup.sh` is not changed again.
- **The Windows race step failed before any test (M8's first pull request, 2026-12-09).** The
  pull request's `-full` platform pass at e8e4d8e had one failure: the windows/amd64 race step of
  `internal/pipeline` stopped after 3 s with 0 tests run, exit status 66. Its whole output was one
  line:
  `==110540==ERROR: ThreadSanitizer failed to allocate 0x000000800000 (8388608) bytes at 0x028000000000 (error code: 487)`.
  It did not count against the pull request: the binary never ran a test, because the race
  runtime could not reserve its shadow memory at a fixed address on the Windows host, and this
  pull request changes no Go code outside `tools/dev`. By the designer's ruling the same race
  build of `internal/pipeline` at e8e4d8e was run once more on the same host in the same way, from
  a copy of the module under the Windows user's temporary folder, through `cmd.exe`: it started
  and passed, 70 tests passed and 28 skipped, with no failure and no data race reported. CI's own
  windows-2025 race job is the check that counts for the merge. The rest of the pass took 1 h 24
  min, with 0 interrupted, 0 not run and 1 CI-only (`internal/video`'s Windows race, as before):
  Windows plain, 19 packages, 920 passed; Windows race, 703 passed in the other 17 packages;
  emulated linux/arm64, 19 packages, 948 passed; compile and lint clean.
- **The other packages' race step keeps growing (2026-11-30).** Beside the nightly-job work: on
  macos-26-intel "Race tests, other packages" took 9m36s, 11m48s and 12m04s in three recent runs,
  then passed its 15-minute limit at 7047ce1 with no test failed (`internal/payload` 528 s), and
  its limit rose to 20 (section 17). The step has grown from 9.6 to over 15 minutes on the slowest
  runner. If it grows again, the remedy is to move the heaviest package into the isolated step or
  to trim its always-on race cost, not another raise. **M8's re-derivation (section 17)**: on
  the five runners its slowest median is 10.32 minutes and its largest passing time 17.97, both on
  macos-26, so the rule gives 24 minutes, its second raise; the raise and the split of the step
  went to the designer. **Closed in M8's CI hygiene: the second raise is a recorded exception
  (designer's ruling).** The step stays at 24 minutes and the `check` job at 110, by the stated
  rule on the current five runners. The split would not help: `internal/payload` cannot move to
  the isolated step by a list edit, since `tools/dev`'s `endToEnd` list drives every split
  command and would move it in the coverage and untagged steps too, and the long-pole estimate
  from the six green runs (section 17, "a recorded exception") puts the other packages' step at
  21 minutes by the rule after the move, the isolated step at 33 (the job 115) and the coverage
  step of the other packages at 19 against its 17. Why macos-26's step varies between 10 and 18
  minutes is an After v1 item (below).
- **`TestCalibrationRecommends`'s cost (M4, performance).** Analysing the 1920 x 1080 video filmed
  by `handheld` (6,240 captures at 3840 x 2160) took about 18 minutes on 16 threads; with the
  noise-doubled variant and the round trip a preset takes 28.5 to 37 minutes on the 4K presets,
  51 minutes on `budget-android` (x264 recording) and 11 on `harsh`; the matrix, about 3.5 hours,
  runs at milestone exits and nightly only (section 17).
- **CI-size suites near the runner's limits (M3, performance, not optimised now).** PR #47's
  first run failed on macos-26-intel only: in the coverage step `internal/vision` reached `go
  test`'s 10-minute default (600.6 s), running beside the two packages M3 adds (root 449.9 s,
  `internal/pipeline` 344.5 s; `internal/payload` 221.9 s, `spikes/pattern` 79.8 s,
  `internal/video` 183.3 s after them). The always-on end-to-end tests were trimmed, with every
  removed row, session and case still asserted with `QRVT_LONG_TESTS=1`: the matrix's short
  version films half a pass, then a pass, and the whole recording only if those fall short (the
  simulator's captures are prefix-stable, `TestFilmPrefix`, and decoding stops once complete, so
  the outcome is the whole recording's); `TestFrameLoss` uses a loop of at least 52 frames (100
  in the long version) with both losses rounded up; `TestLoopback` runs each modulation and
  protection once (all nine pairs in the long version); the tests that feed the decoder directly
  share one encoded transfer; the short matrix films each row with the smallest 16:9 camera, at
  least 1080p, that gives the code 5 camera pixels per cell (section 11's planning point), at the
  preset's rate, timing, blur and shake (ideal 1920 x 1080, tripod 2688 x 1512, handheld and
  iphone-hdr 3008 x 1692, budget-android its own 1920 x 1080, harsh 2304 x 1296); the long
  version keeps each preset's own camera. Measured on the development machine with the coverage
  step pinned to 4 CPUs (`taskset -c 0-3`, GOMAXPROCS 4, uncached), at PR #47's first head and
  after these trims, before isolation: root 80.8 and 47.2 s, `internal/pipeline` 58.5 and 38.8
  s, `internal/vision` 142.7 and 126.4 s, the whole step 313 s after; alone, root about 20 s and
  pipeline about 16 s. The runner took 5.6 and 5.9 times the pinned figures for root and
  pipeline. Two changes follow (designer's ruling on PR #47). **Isolation:** `tools/dev` runs
  the root package and `internal/pipeline` each on its own after the other packages, before
  `internal/video` (`isolatedRuns`; the coverage gate merges every run's profile; under the race
  detector they later moved to the isolated part, below). That adds roughly 3 to 4 minutes on the
  slowest runner, (20 + 16) s x 5.7, against the non-race steps' 30 minutes, of which they took
  about 22 before this pull request; it returns `internal/vision` to its conditions before it, about
  530 s on that runner; and the 5.7-times projection of the whole contended step no longer applies.
  **Timeout:** the coverage step sets `-timeout=15m` per package (`coverArgs`), because go test's
  10-minute default was never a chosen limit; the job's 70 minutes and the 30 for the non-race steps
  are the real guard. `internal/vision`'s cost at CI size is a performance item, not optimised now.
  PR #47's second run (6f18fc7) passed the coverage step in 19 min 22 s, `internal/vision` taking
  662 s under the 15-minute limit, but on that host the race step for the other packages reached its
  20 minutes: the main group took about 12 minutes (`internal/vision` 709 s, `internal/payload` 507
  s, `spikes/pattern` 469 s), the root package then 128 s, and `internal/pipeline` was cut off; the
  job stood at about 58 of its 70 minutes. So (designer's ruling): under the race detector the root
  package and `internal/pipeline` run a subset, as `internal/vision` does (`raceSize`,
  `raceSkipStatistics`): the API's round trip, and every pipeline test that crosses a goroutine
  boundary or guards a limit (two recordings, cancellation, the reorder bound, disk space, hostile
  descriptors, frame loss at 20 frames, where 3 lost are 15% and 4 are 20%, so the levels stay
  honest); the matrix, the typed errors, the prefix property, the mid-loop start and the summed soft
  bits run in the non-race step. PR B of M3 part 2 adds to that step the hostile and located
  recordings' resources, the tampered stream and the interleaved sessions end to end, `FuzzDecode`
  (also in the fuzz step), signing end to end (root package) and the two eviction tests. Five of
  those (the hostile recordings, the tampered stream, the interleaved sessions, `FuzzDecode` and
  signing) and the located recordings run the whole `Decode`; they are skipped for time, not because
  they cross no goroutine. The `Decode` goroutine paths they use stay under the race detector
  through `TestEncodeDecode` (root), the pipeline's loopback and frame-loss tests and
  `TestWorkersClampedWarning`, and the grid stage's gate through `TestStageGateGridChange` (32
  goroutines). And both run in the isolated race part beside `internal/video` (`-part isolated`), so
  the other race step holds what it held before this pull request; the steps stay two, with their
  limits. The CI-size suites and that runner's variance from host to host are an item for later, not
  optimised now. PR #47's third run took 818 s for the coverage step on macos-26-intel, against 334
  s pinned on the development machine: about 2.5 times, so the 5.7 times above, taken from the
  contended step, overstates an uncontended one. The margin is kept anyway, because that runner's
  speed varies from host to host.
- **PR #49's CI runs 2 and 3 (M3 part 2, PR B).** Run 2 failed two steps. (1) CI's
  go-test-coverage step gates a package as a file's path up to its last slash, so each file at the
  module's root is gated on its own; `qrvt.go` stood at 93.9% (62/66) where `tools/dev cover`,
  grouping by directory, passed the root package at 95.4%. Two tests now reach two of its four
  uncovered statements (97.0%; `convert.go` 96.9%, 31 of 32, so one more uncovered statement
  there would take it to about 93.8%, below the per-file gate); the other two, a failure of
  `crypto/rand` in `GenerateKey` and of `json.MarshalIndent` on the report, no test reaches without
  a production change. `tools/dev cover` now groups files as the action does
  (`TestParseProfileGroups`), so the local gate fails where CI's would. (2) The coverage step on
  macos-26-intel reached its 20-minute limit; run 1 on the same code took 18 min 13 s, and package
  times rose from run 1 to run 2 (`internal/vision` 605 to 714 s, the root 149 to 200 s,
  `internal/pipeline` 95 to 119 s). This PR's heavier always-on cases moved to the long run, where
  they still execute, keeping one small case per property always (designer's ruling): the located
  recordings' resources at 4K (always, one pass of the transfer's captures at 848 x 480, decoded
  correctly within its heap threshold and the grid stage's budget, 0.7 s pinned), signing end to end with an
  unsigned recording (`TestTypedErrors` refuses one always), the tampered stream beyond the stream
  as signed, a flipped body bit without a trusted key and a flipped signature bit with one, the
  second order of the interleaved sessions; `TestEvictionCycle` runs 1,000 captures, not 3,000.
  Pinned on 4 CPUs, back to back on the development machine: the coverage step took 365 s at #48 and
  377 s here (before the last trim); the 346 s measured for #48 earlier came from a faster run of
  the same machine, and `internal/vision`, unchanged, moved by 5 s between the two runs. At bce3915,
  back to back: 464 s at #48 and 477 s here (+2.8%; the reviewer's, 455.5 and 470.6 s, +3%), within
  the designer's 5% of #48 back to back, with no always-on security case dropped. **The main margin
  risk for the coverage step was `internal/vision`'s CI-size cost**, 600 to 714 s on macos-26-intel.
  The vision test trim (2026-11-18) cut the package, pinned to 4 CPUs and uncached, back to back on
  the development machine, from 127.7 and 126.8 s to 89.6 and 84.8 s (-31%). On macos-26-intel PR
  #51's CI run (44453075933) measured `internal/vision` at 264.3 s in the coverage step, down from
  600 to 714 s, about -60% (the projection had been 400 to 450 s). No bound, tolerance or ratio
  changed. Three means: the hostile-cost tests (about 20 s) skip in a coverage build and are
  asserted without coverage (section 17); the pose sweeps run their vision code one capture at a
  time in a coverage build (section 17); and these always-on cases shrank, their full sizes running
  with `QRVT_LONG_TESTS=1`: `TestGeometryMoustache` 12 of its 40 poses (so at least 11 located),
  `TestGeometryMoustacheWindow` 12 of 24, `TestDetectModuleLimit` 12 of 24 per case,
  `TestGeometryPresetsSmall` 12 of 24 per preset, `TestGeometryPresets4K` 2 of 4 per preset,
  `TestGeometry16x10` 6 of 12, `TestGlareOnFinder` 2 poses (3 before, 6 in the long run) and
  `TestSampleGlareFlagged` 1 of 2. **Gap:** no CI job runs the long tests, so these eight full
  sizes, and the cases PR #49 moved (the located recordings' resources at 4K, the full signing and
  tamper matrices, the second interleave order), are checked only locally (section 17: per pull
  request for the packages it touches, and the full run at each milestone exit). **A nightly
  long-test job is deferred** (designer's ruling, 2026-11-19): the full long run took about 91
  minutes on the 16-thread development machine (`internal/vision` 3,249 s, `internal/fec/ldpc` 3,141
  s, the root package 1,617 s) and is expected to take several hours on a 4-vCPU runner, so it needs
  splitting or long-size trims before it can be a CI job; the decision is due at M8, which builds
  the nightly long-test job as CI plumbing (owner's decision, 2026-11-30, which removed M6, the
  scale work that owned it; the nightly 1 GB loopback is outside version 1). The deferral also
  covered the nightly workflow's "full simulator matrix (M3)" step, then a placeholder: it was
  decided at M8 with the long-test job, not built in M3 (designer's ruling, 2026-11-19). M8's CI
  hygiene removed that placeholder job; the full simulator matrix is an After v1 item (section
  19), and the nightly runs only the long-only security tests of the long run (section 17).
  **Fixed in M4's tooling pull request (reviewer's LOW, 2026-11-19):** three guards had treated any
  non-empty `QRVT_LONG_TESTS` as on (`internal/vision`'s `geomLong`, `internal/fec/ldpc`'s `long`
  and `internal/fec/conv`'s `TestCorrectsThreeErrors`), so `QRVT_LONG_TESTS=0` ran the long sizes in
  those packages; they now read `== "1"` like the others, and `tools/dev`'s `TestLongTestGuards`
  refuses any other reading of the variable in a test file. The designer accepted -31% (2026-11-18),
  with the honesty statistics and the concurrency tests kept in full; the macos-26-intel figure
  above stays a projection until this pull request's CI run measures it. Half, the target, was not
  reached. What remains is mostly the parallel statistics: `TestHonestConfidence` (31 to 40 s within
  the run) and `TestPipelineHonesty` (17 to 22 s), whose CI size the designer kept so that every
  bucket is judged, then `TestPhaseWeights`, `TestGlareUnknown`, `TestPipelineGlare` and
  `TestPipelinePhase`. Filmed with one capture instead of two (an experiment, not committed),
  `TestPipelinePhase`'s tripod yield fell below its floor (0.9566 against 0.964), two
  `TestGlareUnknown` cases failed and one `TestPipelineGlare` case had no cell under its patch, so
  those sizes stay. Under the race detector the package is unchanged (125.7 and 122.6 s pinned).
  Noted, not tuned: in the honesty tests' profile the equaliser's `flagUnknown` (its `binomialTail`)
  takes 12.7% of the CPU.
- **End-to-end transfers were not repeatable before the M3 exit (fixed 2026-11-19).** The
  payload's manifest records each input's modification time, and every end-to-end test built its
  inputs as fresh files (`payloadDir` in the root package, `writeInputs` in `internal/pipeline`),
  so each run encoded different bytes (with compression on, as in the root package's encodes, a
  different stream throughout). Fixed seeds therefore did not fix the transfer: four runs of the
  short `TestRoundTripMatrix` gave clean fractions of 0.888 to 0.904 on one row (reviewer's
  survey). Both helpers now set every input's modification time to a fixed instant (`fixTimes`,
  one per package), and the always-on matrix rows and the x264 row then gave identical captures
  and clean fractions over 5 runs. **Sweep (M4's tooling pull request):** no test builds a
  transfer's inputs another way. Every `Encode`, `pipeline.Encode` and `payload.Pack` of temporary
  files in a test takes them from `payloadDir` or `writeInputs`, except the frame vectors and the
  reference video, which fix their input's time and mode themselves, and `internal/payload`'s own
  tests, which film nothing (their `tree` helper fixes times too). The `internal/cli` tests write
  files directly with `os.WriteFile` (`cli_test.go` line 193, `commands_test.go`), but run every
  command against the fake API, never the real one (the one call of `Root.Encode` passes no
  inputs and must fail), so they encode, film and decode nothing, and nothing needs fixing there.
  One test changes a fixed input afterwards: `TestFileFaults` adds a symbolic link to
  `writeInputs`' folder, which changes the folder's modification time, and encodes it through the
  lossless raw backend, asserting only the skipped-link warning; its bytes vary, its outcome cannot.
  No shared helper was added: the two packages that need one each have `fixTimes`, and sharing it
  would take a non-test package. **Modes, fixed in M4's second pull request:** the helpers fixed
  times, not modes, until then. Their files and folders were created as 0600 and 0750 less the
  process's umask (on Windows the system reports its own modes), and the manifest records the mode,
  so a transfer repeated from run to run on one machine but its bytes could differ between machines
  (the development machine and a CI runner, say), and a filmed outcome near a margin with them.
  Both `fixTimes` now also set every file to 0666 and every folder to 0777 (`TestFixedInputs` in
  each package): chmod sets those exactly on Unix whatever the umask, and they are what Windows
  reports for a file or folder that is not read-only, so every target encodes the same bytes. A
  read-only file (0444) would match everywhere too, but a read-only folder (0555) cannot be emptied
  on Unix, and a decode recreates the folder's mode in the test's output. The frame vectors and the
  reference video (FORMAT.md section 13) fix their input's mode as well as its time, a read-only
  file, which every system reports as 0444; they do not use the helpers, so their golden data is
  unchanged. The tests affected, by the reviewer's survey:
  - **Near a margin, asserting only "decodes", could flip in CI:**
    `TestRoundTripMatrix/iphone-hdr-1080p30-gray4-normal` (always on, below section 11's condition
    2 by design) and `TestRoundTripMatrixX264/budget-android-720p12-bw-normal` (always on). No
    remaining test asserted an exact count on an outcome that depends on the bytes; the
    expected-failure case `TestLockedRateNotEnoughData` was the dangerous kind and was fixed first
    (d62a274); `TestSoftBitsAddUp`'s threshold held with a large margin over 12 runs.
  - **Affected, asserting "decodes" or a matching SHA-256, with margin:** `TestRoundTripMatrix`'s
    other always-on rows and every long row (its "five repeatable sessions" were not repeatable),
    every long row of `TestRoundTripMatrixX264`, `TestStartMidLoop` and `TestSoftBitsAddUp`.
  - **Bytes varied, outcome could not** (a lossless channel, or a comparison within one run): in
    the root package `TestEncodeDecode`, `TestEncodeDefaults`, `TestDryRun`, `TestTypedErrors`,
    `TestSigningEndToEnd` and `TestFilmPrefix`; in `internal/pipeline` `TestFrameLoss`,
    `TestLoopback`, `TestOtherSessionIgnored`, `TestEncodeConfig`, `TestDryRun`, `TestEvents`,
    `TestCancel`, `TestInterleavedSessions` and the hostile tests' signed stream, `TestFileFaults`,
    `TestCompleteSkipsRest`, `TestBackendFaults`, `TestTinyGrid`, `TestHostileDescriptorRecording`,
    `TestEmbeddedInProcess`, `TestDiskSpaceLimit`, `TestReorderBounded`, the resource tests'
    located frames, `FuzzDecode`'s seed and the accumulation tests built on their shared fixture.
  Two earlier observations are reassessed. The x264 shortfall of `budget-android` Gray4 `normal`,
  48 to 54 shards over repeated runs of the same sessions (2026-11-18, then put down to x264's
  frame threading, not established), is likely this cause: the stand-in matrix alone varied from
  run to run, so the sessions never had the same bytes; x264's threading may add to it but is not
  needed to explain the range. The same row's "1 of 5 repeatable sessions" with the stand-in may
  have been affected as a count (a rerun could give 0 or 2 of 5), but not the conclusion that the
  row is infeasible, which rests on the radiometry bench's trace with fixed seeds and no file
  inputs (raw bit error rate about 0.107, set by the blur and the camera pixels per cell).
- **The M3 exit's always-on cost on macos-26-intel (2026-11-19).** PR A of the M3 exit (PR #53)
  added always-on cases of about 2.5 s pinned, accepted by the designer. In its CI run 44581210423,
  attempt 2, the coverage step on macos-26-intel took 10.6 minutes (18:34:31 to 18:45:05):
  `internal/vision` 247.3 s, the root package 94.6 s, `internal/pipeline` 77.5 s, `internal/video`
  196.0 s and `internal/payload` 107.6 s, under the 15 minutes beyond which the designer is told
  before M4 adds tests. Attempt 1 of the same run reached the step's 20-minute limit while in
  `internal/video`, on a slower host: every package, those the pull request did not change
  included, took about 1.8 to 2.2 times as long as in PR #51's run.

  | Package | PR #51 | PR #53, attempt 1 |
  | --- | --- | --- |
  | `internal/payload` | 108 s | 240 s |
  | `internal/fec/conv` | 7.4 s | 13.5 s |
  | `spikes/pattern` | 50.7 s | 92.4 s |
  | `internal/vision` | 264 s | 529 s |
  | root | 131 s | 239 s |
  | `internal/pipeline` | 94 s | 168 s |

  One rerun of the failed job was made, by the designer's ruling. **Done in M4's first pull
  request:** `internal/video` has a coverage step of its own and each step's limit is about twice
  its normal time (section 17, which gives the figures; the job's 70 minutes are below twice its
  normal time and wait for the designer's decision). PR B of the M3 exit adds about 1.4 s pinned
  (4 CPUs, `taskset -c 0-3`, GOMAXPROCS 4): `TestReferenceVideo` 1.2 s, almost all of it the
  embedded engine's probe and decode of the reference video (0.32 and 0.64 s), `TestFrameVectors`
  0.14 s and the descriptor's allocation checks 0.02 s.
- **macos-26-intel's draws vary by more than 2 times (2026-11-20).** The step "Tests with
  coverage, other packages" took 16.7 minutes on macos-26-intel in PR #55's run 44665974408
  (attempt 2) and 7.2 minutes in main's run 44676072194 at fe7731c, the merge of that pull
  request, on the same code; the other five runners took 3.3 to 6.8 minutes in both. Its limit
  rose from 18 to 22 minutes (section 17); a second rise would instead trim or split the step.
- **`scripts/setup.sh` hung on apt (2026-11-19).** On PR #52's CI run 44474815418 the setup step
  stalled in apt on a package mirror until the step's 35-minute limit; one infrastructure rerun was
  allowed by the designer's ruling. In run 44627182924 the same step took 14.8 minutes, 13 of them
  fetching apt's 105 MB at 132 kB/s, one package stalled for 8.7 minutes. **Done in M4's first pull
  request, the tooling one** (section 16): every apt-get, dnf, pacman, brew and winget command runs
  with a limit, 15 minutes and 5 for `apt-get update` (`QRVT_PM_TIMEOUT`), after which it is
  stopped (SIGTERM, then SIGKILL with its children 10 s later) and the script fails, naming the
  command; apt-get gets Acquire timeouts of 30 s and 3 retries, and the archive downloads a stall
  limit and retries. Ctrl-C during such a command stops it too, rather than leaving it running
  detached with dpkg's lock. The run above, at 13 minutes, would still have passed.
  `TestSetupShBounded` and `TestSetupPs1Bounded` check that every such command is bounded; the
  `...Runs`, `...KillsChildless` and `...CleansUp` tests run both scripts' functions (setup.sh's
  under sh, dash and bash, PowerShell where there is one): a command that ignores SIGTERM, with
  or without a child, is killed within the limit and the grace, and nothing is left behind. **Under
  `sudo`** the command runs as root: SIGTERM reaches sudo, which relays it to the command, but
  SIGKILL cannot reach the command, so one that also ignores SIGTERM runs on, and the CI step's own
  limit (35 minutes for the setup scripts, 40 since M4's third pull request) is the backstop.
  **Not exercised:** a real mirror stall, and stopping a command under `sudo`, which the tests
  cannot reach without a password. **Main red at 9e4f53a (2026-11-20), install limit raised in
  M4's third pull request.** Main's push run 44727272641 failed in the setup-scripts job on
  ubuntu-24.04: apt's ffmpeg install reached the 900 s limit on a slow azure mirror that was still
  progressing (the earlier run 44627182924 fetched the same 105 MB at about 130 kB/s, about 13.6
  minutes). `bounded` cannot tell a slow command from a stalled one by time; the Acquire timeouts
  and curl's speed limit catch a true stall. That one job was rerun once, on 2026-11-27, as an
  infrastructure rerun by the designer's ruling: it passed in 1 min 20 s, `ci result` then passed,
  and main has been green at 9e4f53a since. By the designer's ruling (2026-11-20) a package
  install now gets 30 minutes in both scripts (apt-get, dnf, pacman, brew, winget), `apt-get
  update` still 5, the message says "slow or stalled", and the steps that run the scripts allow
  40 minutes (35 had no margin over 5 + 30; the container job's step 25), their jobs 50 and 45
  (`TestSetupLimits`). The setup.sh change was run locally under sh, dash and bash; macOS runs it
  in this pull request's CI run. **Two LOWs of PR #55's review, M4's second pull request.** A failed
  `mktemp` left the marker path empty when `bounded` was called on the left of `||`: fixed,
  `b_mark=$(mktemp -d) || return 1` (`TestSetupShBoundedMktempFails`). **Accepted residual
  (designer's ruling, 2026-11-20):** a Ctrl-C in the millisecond or so between `mktemp` and the
  setting of the INT/TERM trap, while the command and the watchdog are forked, ends the script with
  the default action and leaves the marker folder, the command and the watchdog behind: in a sweep
  of interrupts over `bounded`'s first 8 ms, 19 of 300 timed interrupts left something behind
  (reviewer's figure). The time limit is still enforced: the watchdog survives, stops a command it
  left behind at its limit, and its sleep then ends. **A redesign was tried and withdrawn:** an
  INT-only flag trap before the fork, with the marker named by `mktemp -u` and made by `mkdir -m
  700`, passed 36,000 interrupts under sh, dash and bash 5 on Linux with nothing left behind, but it
  rested on `mktemp -u` making nothing, and BSD and macOS `mktemp -u` create the file and then
  unlink it (Apple shell_cmds and FreeBSD `mktemp.c`), so a Ctrl-C there would leave an empty file;
  and macOS `/bin/sh`, bash 3.2, on whose signal behaviour the design depended in four places, could
  not be tested. It is not to be rebuilt without a test on macOS. **The residual met in CI (PR #59,
  M4's third pull request):** `TestSetupShBoundedCleansUp` met it once on macos-26-intel in the race
  step (run 46056088318): `sh`, bash 3.2 there, died of the interrupt itself before its trap was
  set, so it did not exit with 130 and left its marker folder. By the designer's ruling (option (c))
  the test changed, not setup.sh or `bounded`: it sends each interrupt only once it sees from
  outside that `bounded` is waiting (the command has written its process ID and the watchdog's sleep
  exists, then a 200 ms pause, the trap being set right after the watchdog's fork); a shell that
  exits 130 must pass every cleanup check as before; one that still dies of the interrupt without
  its trap met the residual, which is logged, cleaned up and tried again, at most 3 times per
  interrupt, failing after 3 in a row (the wait would then be wrong); the count of such hits is
  logged for each shell. **Two follow-ups, M4's fourth pull request (test only):** the wait now
  matches the watchdog of the `bounded` under test by its parentage, a `sleep` of the limit whose
  parent, the watchdog's subshell, is a child of the test's shell, so that a sleep of the same limit
  left by an earlier `bounded` cannot satisfy it; and the checks that no watchdog's sleep outlived
  `bounded` poll for up to 5 s instead of looking once after a fixed 300 ms, which was sensitive to
  load on macos-26-intel. Locally (Linux, sh being dash) 60 of 60 runs passed at `-count=20` under
  sh, dash and bash, with no residual hit. **setup.sh on macOS is verified only by CI** (PR #56's
  first run): macOS `mktemp -d` without a template does not use TMPDIR, taking the per-user folder
  of `confstr(_CS_DARWIN_USER_TEMP_DIR)` and reading TMPDIR only if that fails (Apple shell_cmds
  `mktemp.c`), so `TestSetupShBoundedMktempFails`, which failed it through a missing TMPDIR, failed
  on both macOS runners, and `TestSetupShBoundedCleansUp`'s count of markers left behind had passed
  there vacuously since PR #55. The tests now put a wrapper `mktemp` first on PATH that runs the
  real one with a template in the test's folder (and, for the failure, a stub that exits 1),
  `TestSetupShBoundedCleansUp` asserts that the marker is there while the command runs, and
  `TestMktempHonoursTMPDIR` logs, without failing, whether plain `mktemp -d` honours TMPDIR on each
  runner. Its answer is not in CI's log: CI runs `go test` without `-v`, and a passing test's
  `t.Log` output is not printed, so macOS's behaviour stays as read in Apple's source, not observed
  (no `-v` was added to CI for it). This is the second BSD/GNU `mktemp` difference this pull request
  found (the first, `mktemp -u`, above), so a change to the shell scripts gets a macOS CI run before
  it is called done. Checked for other GNU-only reliance in the setup tests: `pkill
  -f`/`-P`/`-KILL`, `ps -eo args` and `ps -eo pid=,ppid=,args=`, `sleep` with whole seconds, `sh
  -n`, `trap`, `kill -0` and `$$` are all POSIX or BSD-compatible.
- **A cache-restore error in the check job on macos-26-intel (2026-11-19).** In each of the
  eight job logs read, the "Vulnerability scan" step logged about 17,000 lines of
  `##[error]/usr/local/bin/gtar: ...: Cannot open: File exists` (for example
  `x/tools@v0.52.0/.../preserve_test.go`) and a warning "Failed to restore", while the job passed.
  The govulncheck action runs its own setup-go, with the Go cache on by default, which restored the
  same cache again over the module cache that the job's setup-go had restored and the steps since
  had filled, whose files are read-only; gtar refused each, and the action went on without the
  cache, which it did not need. Harmless, but it cost a 563 MB download and 15 s of extraction a
  run and buried any real error in the log. **Fixed in M4's tooling pull request:** the action's
  step sets `cache: false`.
- **The isolated race step's peak memory (M4's fourth pull request).** PR #59's second run lost
  its macos-26-intel runner ("The hosted runner lost communication with the server", run
  46074852378, the job log gone) during "Race tests, isolated packages (Unix)", which runs the root
  package, `internal/pipeline` and `internal/video` one after another, each alone. Measured
  locally (linux amd64, 16 threads, 15 GiB, at b55f71d): each package's race test binary built as
  the step builds it (`CGO_ENABLED=1`, `-race`, the release tags) and run alone with
  `-test.timeout=18m -test.count=1`, its peak resident memory as `/usr/bin/time -v` reports it
  (the largest single process) and the sum over its process tree, the engine's worker processes
  included, sampled every 0.2 s:

  | Package | GOMAXPROCS 4, the runner's CPUs: largest process / tree | GOMAXPROCS 16 | Time at 4 |
  | --- | --- | --- | --- |
  | root | 2,178 / 2,497 MiB | 2,181 / 2,508 MiB | 30 s |
  | `internal/pipeline` | 838 / 839 MiB | 1,562 / 1,563 MiB | 58 s |
  | `internal/video` | 3,061 / 3,541 MiB | 5,928 / 6,188 MiB | 299 s |

  The macos-26-intel runner has 4 CPUs and 14 GB of memory (GitHub's table of standard
  GitHub-hosted runners for public repositories,
  https://docs.github.com/en/actions/reference/runners/github-hosted-runners, read 2026-11-27). The
  step's peak is therefore `internal/video`'s, about 3.5 GiB at the runner's CPU count, a quarter of
  its memory: the figures do not call for a change, and the step is unchanged. These are Linux
  figures: macOS's memory accounting was not measured (nor how it counts the race detector's shadow
  memory and the engine's 512 MiB reservations, or what the runner itself holds besides), and the
  runner's 14 GB is GitHub's documented figure, not a measurement.
- **M8's exit (2026-12-11, at c060564, the head of #102).** M8's pull requests are listed in
  section 18.
  1. **The release dry run.** `go run ./tools/dev release-snapshot` at c060564 on Go 1.27.5, with
     the `engine-source-52c58d29` tag present, passed: version `0.0.1-snapshot+c060564` (tag
     discovery fell back to v0.0.0), all five targets, the deb, rpm and apk packages, the SBOMs,
     the checksums, the Homebrew cask and the Scoop and winget manifests, and `check-dist`
     (`checkRelease`) passed. What a snapshot cannot show: the release notes and their footer, the
     written offer (`--snapshot` publishes no release and writes no notes); signing and
     notarisation (`--skip=sign`, and no secrets); the certificate identity; and the tap, bucket
     and winget repositories, which the snapshot writes to dist only and does not push.
  2. **The release candidate, `v1.0.0-rc.1`.** An annotated tag on fb23b0c, main's head after #102,
     pushed on 2026-12-11 on the owner's go-ahead after main's ci on fb23b0c passed. The release
     workflow's run 48700480852 succeeded: verify in 12 min 19 s (check-tag, ci-result,
     check-pins, check-engine-source, the tests with the release tags), goreleaser in 2 min 10 s
     (the tagged commit on main, the signing mode, the tool install, Release, check-dist, attest);
     "Install osslsigncode" was skipped, Windows signing being off. The GitHub release is a
     prerelease, not marked Latest, with 18 assets: 5 archives (linux amd64 and arm64, darwin
     arm64, windows amd64 and arm64 as zip), 6 packages (deb, rpm and apk, each for amd64 and
     arm64), 5 SBOMs, `checksums.txt` and `checksums.txt.sigstore.json` (the keyless cosign
     bundle). Skipped, with no secrets or tokens set: Authenticode and macOS signing and
     notarisation, so the binaries are unsigned; the Homebrew cask, Scoop and winget are not
     published. The release notes, read back from the release, are the written offer paragraph
     ("Source of the embedded ffmpeg (written offer). qrvt embeds ffmpeg n5.1.10 …") with nothing
     before it, since release-please wrote no notes for this tag. The certificate in
     `checksums.txt.sigstore.json` names
     `https://github.com/platten/qrvideotransfer/.github/workflows/release.yml@refs/tags/v1.0.0-rc.1`,
     issued by `sigstore-intermediate` (O=sigstore.dev), SECURITY.md section 8's identity. **The
     download check**, on Linux with the release's own linux/amd64 archive: `sha256sum -c` against
     `checksums.txt` OK; `qrvt version` printed `qrvt 1.0.0-rc.1 (go1.27.5, linux/amd64)`; 200,000
     random bytes encoded (1920 x 1080, 12 fps, four greys, cell 4, 16 frames, 1.4 MiB) and decoded
     from that video with the embedded engine (13 of 16 frames seen, 99.8% clean), the output
     byte-identical to the input (`cmp`).
  3. **CI and nightly times, observed and not re-derived.** The limits were not re-derived or
     changed at M8's exit: there were fewer runs than planned, and the owner's time limit
     (2026-12-11). Observed: two nightlies with the long-security job, 2026-12-09 (16:53 to 18:05
     UTC, 1 h 12 min, success) and 2026-12-10 (18:25 to 19:36 UTC, 1 h 11 min, success); earlier
     nightlies without it, 2026-12-08 1 h 6 min, 2026-12-06 1 h 7 min and 2026-12-05 1 h 6 min;
     2026-12-07's failed after 1 min 43 s ("Nightly red at 71c1a35", under M7). Main's ci runs:
     a4b02af (#99) success; 8369090 (#100) 49 min 13 s; 85083c9 (#101) 47 min 44 s. The nightly's
     cron is 03:23 UTC, but GitHub started it 9 to 15 hours late (12:03, 13:39, 14:34, 16:53 and
     18:25 UTC observed).
  4. **The exit checklist, item by item.**
     - *Upload the hosted bundle:* met (2026-12-10; uploaded and verified, above).
     - *The licence notice texts:* met (shipped in every archive and package, and checked; above).
     - *The offer in the release notes:* met on `v1.0.0-rc.1`, whose notes, read back, are the
       written offer (step 2); a snapshot cannot show it (step 1).
     - *The release certificate's identity:* met on `v1.0.0-rc.1` (step 2); SECURITY.md section 8
       records it as confirmed.
     - *The source bundles behind the offer, kept or regenerable for three years:* waits on the
       owner.
     - *CI and nightly limits from at least 3 runs:* not done. Two nightlies ran with the
       long-security job; the limits are unchanged, by the owner's time limit (step 3).
     - *macOS failures that appear only in CI:* recorded as it stands (above).
  5. **The security statement (designer's ruling).** M7's pass at f59bc12 is the last independent
     security pass. M8's changes after it (the release workflow, `check-engine-source`,
     `fetch-notice`, the `tools/ffmpreg` tooling and the engine swap, the offer and the notices,
     `ignore_tags`, the exit-code and portrait changes, and the Go 1.27.5 bump) had per-pull-request
     independent reviews with mutants, and no separate delta security review, by the owner's
     decision of 2026-12-11. PR 6, the delta security review, is removed; its two questions (A7 and
     N7, above) are After v1 notes. SECURITY.md section 10 and `docs/security/REVIEW.md` say the
     same.
- **The owner's steps before the first release (M8's exit).** None is done by M8; each is the
  owner's.
  1. Turn release-please on (the `RELEASE_PLEASE_ENABLED` variable) and give it the
     `RELEASE_PLEASE_TOKEN` secret, whose tag push starts release.yml (section 17).
  2. Protect the `release` environment: a reviewer's approval before the goreleaser job, the
     signing and publishing secrets as environment secrets, deployments limited to `v*` tags
     (section 17).
  3. A `v*` tag ruleset that lets release-please's token create tags and does not block
     `engine-source-*` tags.
  4. The tap repositories and their tokens, as `.goreleaser.yaml` names them: `platten/homebrew-cask`
     (`HOMEBREW_TAP_TOKEN`), `platten/scoop-bucket` (`SCOOP_BUCKET_TOKEN`) and `platten/winget-pkgs`,
     a fork for pull requests to `microsoft/winget-pkgs` (`WINGET_TOKEN`). A channel whose token is
     absent is not uploaded.
     - *Homebrew (designer's ruling).* The tap is the existing `platten/homebrew-cask` (its casks in
       `Casks`), which users add with `brew tap platten/cask`. `HOMEBREW_TAP_TOKEN` is an environment
       secret on the `release` environment: a fine-grained personal access token for
       `platten/homebrew-cask` only, with Contents read and write. The cask covers macOS (arm64) and
       Linux (amd64 and arm64). The owner decided two questions on 2026-12-11. The quarantine hook
       is on: on macOS the cask removes the quarantine attribute from the installed qrvt binary and
       nothing else, while the macOS builds are not signed or notarised (SECURITY.md section 8;
       `TestGoreleaserCaskQuarantineHook` asks for its removal once notarisation is mandatory). The
       hook is written in Homebrew's postflight step calls, `on_macos do` and
       `run "/usr/bin/xattr"` with literal arguments and `must_succeed: false`, because that stanza
       takes no arbitrary Ruby; its syntax is checked against Homebrew's documentation and
       GoReleaser's own golden test, but the cask has not been installed with brew on a Mac, so
       whether brew accepts and runs the `postflight_steps` step at all (including `must_succeed:`),
       and whether its sandbox lets xattr change the staged binary, is unverified until the owner
       tries the first published cask. If brew does not accept the stanza, `brew install --cask qrvt`
       fails on every platform, Linux included, until the cask is fixed. Release
       candidates are included: with `skip_upload` unchanged, rc tags also update the cask once the
       token is set, so tap users get a release candidate as the current version until v1.0.0
       exists.
  5. The signing secrets, if wanted: `WINDOWS_SIGN_PFX_BASE64` and `WINDOWS_SIGN_PASSWORD` for
     Windows; `MACOS_SIGN_P12`, `MACOS_SIGN_PASSWORD`, `MACOS_NOTARY_ISSUER_ID`,
     `MACOS_NOTARY_KEY_ID` and `MACOS_NOTARY_KEY` for macOS. A channel with none of its secrets is
     skipped and its binaries are unsigned; a channel with only some fails the release.
  6. Confirm the first release's certificate identity against SECURITY.md section 8: done on
     `v1.0.0-rc.1` (above).
  7. Keep, or be able to regenerate with `fetch-sources.sh -b`, each release's source bundle for
     the offer's three years.
  8. Decide the open Dependabot pull requests.

#### After v1

Outside version 1 and not built (owner's decision, 2026-11-30): 1 GB scale work; sliced parallel
encode and decode; resuming with `--state-dir`; `--hdr` output; 10-bit recordings; and decode and
analysis speed work. Cheap wins found in M5 may still land. The items below are kept as notes.

- **Full simulator matrix, nightly (a placeholder job until M8's CI hygiene).** A nightly job
  running a `tools/dev simulator-matrix` task, which does not exist; the nightly carried it as a
  "placeholder (M6)" job that skipped with a notice, removed in M8 with M6 itself (owner's
  decision, 2026-11-30). It would return as a real job together with its task.
- **1 GB loopback with memory assertions, nightly (a placeholder job until M8).** The same, for a
  `tools/dev loopback-1gb` task; 1 GB scale work is outside version 1 (above).
- **Benchmarks with regression alerts, nightly (a placeholder job until M8).** The same, for a
  `tools/dev bench` task with its thresholds.
- **Why macos-26's race step of the other packages varies between 10 and 18 minutes (from M8's
  CI hygiene).** In the six green runs that set its limit (section 17, "Re-derived from the five
  runners") its median was 10.32 minutes and its largest time 17.97. Find
  what makes it vary (which packages grow in the slow runs, and whether the runner, its cache or
  the race detector's cost does it) before its limit is next re-derived; its 24 minutes is a
  recorded exception (section 17).

- **Overconfident soft bits (quality; found in M5, `handheld-g1` and Phone A).** With blur 0.8
  in place of `handheld`'s 1.5, the pipeline's soft bits are overconfident: pooled bucket 1 shows
  0.105 observed against 0.011 stated (1,346 errors in 12,857 bits; buckets 2 and 3 are also
  over). The glare and stripe tests lose their margins: four greys' glare miss rate is
  0.0976 against its bound of 0.050, 0.022 of the cells away from a fringed patch are made
  unknown against 0.008, and at fringe amplitude 24 every codeword decodes with stripe
  cancellation off, so the case no longer tests it. Meanwhile, the real phone's four-grey
  transfers, `normal` and `fast`, decoded with margin (section 11, "Measured on real footage
  (G1)"). These tests stay on `handheld`; M5's stripe pull request added a separate
  `handheld-g1` case of `TestStripeCancellation` at amplitude 32, where it fails with cancellation
  off (M5, "Stripe cancellation and moire detection"). **Localised by M5's
  colour diagnosis** (one pass, four greys, the honesty tests run on `handheld-g1` at CI size and
  the diagnosis's 8-pixel steps; measured at blur 0.8, before colour blur, which leaves four greys
  unchanged):
  - *At true cell positions* the overconfidence is in the partly mixed cells alone, the blends
    of two code frames whose variance `SoftBits` widens (section 10, step 7): pooled bucket 1 is
    0.116 against 0.0108 (10.7 times) there, and 0.0138 against 0.0105 (1.3 times, honest) on
    the cells wholly one frame.
  - *Through the pipeline* both are over: 0.156 against 0.0108 (14.4 times) on partly mixed
    cells and 0.075 against 0.0103 (7.3 times) on clean ones. The geometry stage (detector, mesh,
    sampler) adds the clean cells' share.
  - *On Phone A's simulated calibration* (6.6 camera pixels per cell) cells the phase field
    weighs below 0.99 show 0.296 against 0.0106 (28 times) and those at 0.99 or more 0.0045
    against 0.0068 (honest).
  - *The real phone differs.* Its four greys at 6.8 are overconfident in both kinds of cell:
    bucket 1 shows 0.046 against 0.012 (3.9 times) at weight 0.99 or more and 0.077 against
    0.013 (6.2 times) below, at 12 fps (3.7 and 5.2 times at 30). Its dark level's errors are
    one-sided: 2.8% of black cells read as the next grey, 0.4% of that grey as black.

  The real transfers decode with margin, so this costs margin, not correctness: a quality item
  after version 1, not in M5 and not on version 1's critical path (designer's ruling, M5). If the
  M5-exit run of the three real recordings fails or loses its margin, it returns to the designer.
  M7 checks the security side ("Overconfident soft bits and wrong output").
- **Small grids: the denser anchor lattice (designer's ruling, 2026-11-30).** The real fix for
  the small grids that are never located ("Small grids", under M5): a denser anchor lattice, so
  that they get the eight anchors the confirmation needs. It is a FORMAT change with its own pull
  request, after v1; until then `qrvt encode` refuses grids below 120 x 67 (M5, done).
- **Frame-index inference (section 7, rule 1; the M5 item is closed, designer's ruling,
  2026-12-02).** Measured on the real four-grey `normal` sample (Phone A, sample 1): 7 of the
  1,859 captures applied (0.38%) were located without any header copy read, and only 2 of them
  (0.11%) are cases inference could use, well under the 1% that would have justified it in M5.
  The rule proposed, kept for when it is built: decode only, once the stream descriptor has given
  the display rate; a capture is inferred only from the immediately preceding capture of the same
  recording located with a header read, never from an inferred one (no chaining); it must credit
  exactly one phase (a blend is dropped); the window runs from that capture's frames to the latest
  plus the frames its timestamp gap allows and 2 more, and exactly one frame in it may have that
  phase, or the capture is dropped as today; the carried quad is refitted at the capture's own
  finders and must pass the anchor confirmation. It would change soft bits only, not diagnostics.
  **Not built; not verified on real footage.**
- **Detection time, for the performance pass after the end-to-end path works.** The S2 geometry
  fix widened the header's lens search (up to 25 candidates with k2, against 13) and refits the
  global model as anchors accumulate. On typical captures it is no slower: Detect's median on 12
  handheld poses went from 33-39 to 35-37 ms at 1080p and from 75-78 to 70 ms at 4K (with header
  and mesh, 42-51 to 43-45 and 95-98 to 85 ms). The cost falls on frames whose header reads only
  through a strong lens or never: the cost reference (the real code through a lens at the edge of
  the range, SECURITY.md section 9.1) takes 33 ms at 1080p and 56 ms at 4K, against 18 and 44 for
  the rendered frame, and the 4K gate header 196 ms, 3.5 times the reference against its bound of
  6 (5.3 times against the rendered frame, before the reference was redefined). The hostile noise
  frame's 301 ms is the figure to beat. **Outside version 1** (owner's decision, 2026-11-30); it
  was assigned to M6, the performance and scale work (designer's ruling, 2026-11-19).
- **Round-trip matrix with x264 (M3 part 2).** `TestRoundTripMatrixX264` with `QRVT_LONG_TESTS=1`
  runs the 13 rows that have a recorder bitrate (not `ideal`, whose recorder is lossless) with
  x264 at the preset's bitrate and camera, three sessions each, 855 s on the development machine:
  12 rows decode in 3 of 3 sessions; `budget-android` Gray4 `normal` in none (the entry
  "Infeasible, not a defect", under M5; before the row's removal on 2026-11-18).
  Filming dominates the cost: about 18 to 21 s a session at 4K, 53 s for `harsh` (3 passes,
  4K30), 5 to 11 s at `budget-android`'s 1080p. The short version runs one row, `budget-android`
  Gray2 `normal` with its own 1080p camera, about 8 s pinned to 4 CPUs (designer's ruling on the
  CI budget; `tripod` Gray4 `normal` at the smaller camera, 13 s more, runs in the long version
  with the rest). Also measured, not asserted, and not diagnosed: `iphone-hdr` Gray4 `normal` with
  x264 at the short matrix's camera, 3008 x 1692, falls short by 55 shards, where the stand-in at
  that camera and x264 at the preset's 4K camera both decode. The bitrate there was scaled with
  the pixel count by `channel.Config.Resize`: 74 Mbit/s x (3008 x 1692) / (3840 x 2160), about
  45.4 Mbit/s, the same bits per camera pixel. That camera gives 5.0 camera pixels per cell
  (fill 0.80 x 3008 / 480), below the 6 that section 11 now requires for four greys `normal` under
  the handheld blur: the setting is infeasible by that condition (2026-11-18), and the shortfall
  with x264 is expected. Through the vision pipeline at that camera, 25% of `normal` codewords
  decode per capture, against 100% at the preset's 4K camera. The stand-in still decodes there,
  with two captures per code frame. The CI row, filmed at that camera with the stand-in, is
  asserted below the condition by design and is `TestMatrixFeasible`'s one exemption (section 15).
  **If it ever fails in CI, it is replaced by `iphone-hdr` four greys `robust`, and is not rerun.**
  Also open: no 10-bit x264 recording runs end to end outside the long version (`iphone-hdr` is
  its only 10-bit row, and the engine's 10-bit round trip of a recording,
  `TestEncodeBitrateRoundTrip`, decodes a synthetic clip). **Outside version 1, with `--hdr` and
  10-bit recordings** (owner's decision, 2026-11-30); it was assigned to M6 with `--hdr`
  (designer's ruling, 2026-11-19).
- **The always-on filmed calibration run (M4, performance).** A capture costs about 0.3
  CPU-seconds of vision, so the 34-capture filmed run at 1920 x 1080 took about 2.9 s pinned to 4
  CPUs; by the designer's ruling it is long only (`TestAnalyzeFilmedLong`), and the always-on
  `TestAnalyzeFilmed` films 10 captures at 1280 x 720 with the same assertions. M4's sixth pull
  request adds about 2.9 to 3.1 s of always-on tests pinned to 4 CPUs (`internal/calib` 2.1 to
  2.3 s, the root package 0.8 s), accepted by the designer. Much of it is a fixed charge per
  `Analyze` call, the start of `pipeline.Scan` and of its vision workers, paid by every small test
  recording whatever its captures.
- **Making the calibration video (M4, performance, measured 2026-11-28).** With the embedded
  engine and 16 workers on a 16-thread machine: 848 x 480 (36 s of video, 9 segments, so 9
  workers busy) in 8.7 s; 1920 x 1080 (104 s, 567 MB) in 59 s; 3840 x 2160 (120 s, 1.42 GB) in
  241 s, about 4 minutes, against the about 15 minutes M4's plan expected. `calibrate make`'s
  estimate, `calib.EncodeCost` of 0.073 worker-seconds per million pixels spread over at most one
  worker per segment, is fitted to the 1080p run and gives 272 s for 4K and 7 s for 480p; a
  machine with fewer cores, or the macos-26-intel runner, takes proportionally longer. Pinned to
  4 CPUs with 4 workers (review of M4's sixth pull request) it was within 0.7 to 1.4 times: 16 s
  estimated against 23 s at 848 x 480, 73 s against 64 s at 1280 x 720.
- **`calib.NetBytes` rebuilds a frame mapping on every call (M4, performance, not optimised
  now).** Section 11's net bytes per frame come from `frame.NewMapping`, built afresh each time:
  pinned to 4 CPUs, about 0.52 ms and 0.56 MB for a 320 x 180 grid, 1.4-1.7 ms and 1.7 MB for 480 x
  270, and 7.7-8.7 ms and 6.7 MB for 960 x 540 (2026-11-28). `Best` and `Recommend` call it once
  per candidate, so most of `internal/calib`'s always-on 0.3-0.65 s is these rebuilds; caching
  by grid, mode and inner code would remove them.
- **Stripe cancellation's allocations (performance).** About 200 MiB a 4K capture; recorded with
  the grid stage's memory model in "Performance, noted and not tuned (M3)", under M7. Cutting them
  is outside version 1.
- **4K decode time on real recordings (G1, performance).** Decoding the two real sample transfers
  (one phone, handheld, 4K) took 11 min 22 s (four greys `normal`) and 9 min 42 s (four greys
  `fast`, a 30.0 s recording at 59.96 fps): about 20 times real time. Not tuned in version 1; M8
  states the measured time. The real-device harness's first run (M5's second pull request, under
  M5) took 10 min 41 s and 8 min 3 s, and found the bound: the embedded engine decodes the HEVC
  recording in one worker process at one core, while the vision workers use about one and a half
  of 16 threads, and decode stops reading once it has enough, 0.48 s and 0.02 s before its repair.
  Decoding one recording on several engine instances (the sliced decode, outside version 1) is
  the lever this points to; not measured.
- **Tripod and budget-class measurements (G1).** G1 filmed one phone, handheld only. Section 11's
  tripod table stays simulated, indicative and not measured, and its budget-class row and the rows
  of phones not filmed stay simulated. Measuring them is after v1.
- **A short architecture guide for contributors.** For version 1 this document is the
  architecture document, and the website links to it (designer's ruling, 2026-12-09).
- **Narrow what the probe can reach (designer's ruling Q2, M8).** The question of M7's video
  review fix (under M8's open items, "Narrow what the probe can reach?"): ffprobe opens a decoder
  for every stream, so its stream analysis can still reach any decoder the engine has. The real
  answer stays a minimal engine build (x264, zlib, the H.264 and HEVC decoders and the containers
  only). Two cheaper options are kept for then: probe the video stream alone, or read the
  container's codec from its header before ffprobe runs, refusing any other codec as now. Neither
  is done before v1: no new engine before v1, since `tools/ffmpreg` is frozen and a new engine
  needs a new source bundle, engine-source tag and owner upload, spike S1 re-measured and every
  video test run on it; and no probe change now, since the one run on the owner's real recordings
  is spent, so a probe change could not be re-verified on real footage.
- **Portrait grids: the locator fails on the rendered frame itself; cause not diagnosed
  (designer's ruling Q4, M8).** encode and calibrate make refuse portrait frames until this is
  fixed. Rendered and given to the detector as they are (no filming), these portrait settings,
  each in black and white, four greys and colour unless noted, were not located: 480 x 848 at
  cell 4 (grid 120 x 212); 720 x 1280 at cell 4 (180 x 320); 1080 x 1920 at cells 4 (270 x 480)
  and 8 (135 x 240); 1440 x 2560 at cells 4 (360 x 640; black and white and four greys only), 8
  (180 x 320) and 12 (120 x 213); 2160 x 3840 at cells 4 (540 x 960), 8 (270 x 480), 12 (180 x
  320; black and white and four greys only) and 16 (135 x 240): 31 settings. The two odd cases,
  located in colour only, are 1440 x 2560 at cell 4 and 2160 x 3840 at cell 12. Every landscape
  and square setting is located. No diagnosis was made. The command line refuses portrait frames
  and small grids (`fitCell`), but `qrvt.Encode` and `qrvt.CalibrationVideo` do not, as the root
  API does not refuse small grids either (M5, "The root API does not refuse small grids"): a GUI or
  library caller must keep to landscape and the minimum itself, as their doc comments say.
- **M8 tidy: find which process TestSkipPictures' sampler read under race (from M7's video review
  fix).** Under the race detector the sampler intermittently reported the test process's own peak
  (up to about 3.1 GiB) as a worker's; the workers themselves measure 450 to 462 MiB under race
  (section 19, M7, "TestSkipPictures' worker memory under the race detector"). First establish
  which process the sampler read in a failing run (for example by logging the sampled pid's
  executable and parent beside the figure), then fix the sampler and assert the bound under race
  again.
  Not investigated before v1 (designer's ruling, PR 4): moved here from M8's open items.
- **release-please's job-level write grants (from PR 2c's review, A7; a question, moved here at
  M8's exit).** Are its three job-level write grants unused under its explicit token, so that the
  three `jobPermissionWidenings` entries can go?
- **A test that the job-permissions allow-list has no stale entry (with A7).** Each entry must
  still match a widening in a workflow.
- **ffmpeg's per-file licence notices (review N7; a question, moved here at M8's exit).** Do they
  need more than the shipped LICENSE.md, such as collecting the per-file notices?
- **The setup scripts' Go checksums.** No project tool refreshes them.

## 20. Sources

Checked on 2026-11-13 by research agents; "verified" means seen at the address given.

| Topic | Source | Status |
| --- | --- | --- |
| go-ffmpreg v0.6.22, ffmpeg 5.1, GPL-3.0, x264 included, no x265 | https://codeberg.org/gruf/go-ffmpreg | Verified |
| wazero v1.12.0; compiler on amd64 and arm64 only | https://github.com/tetratelabs/wazero/releases | Verified |
| WebAssembly runtime speeds relative to native | https://00f.net/2026/06/23/webassembly-runtimes-2026/ | Verified through a search summary; one cryptographic workload |
| wasmtime support tiers | https://docs.wasmtime.dev/stability-tiers.html | Verified |
| klauspost/reedsolomon v1.14.2, Leopard GF(2^16) limits | https://pkg.go.dev/github.com/klauspost/reedsolomon | Verified |
| No soft-decision LDPC library in Go | https://github.com/xdsopl/LDPC, https://github.com/nathanhack/ecc | Verified |
| libcimbar design, throughput and lessons | https://github.com/sz3/libcimbar | Verified |
| Rolling shutter with frame mixing (FareQR) | https://hhannuaa.github.io/papers/sec_fareqr_2020.pdf | Verified |
| Pure-Go H.264 stack defects | https://github.com/oops1/go.264 | Verified in the repository |
| gen2brain/h265 v0.2.5 | https://github.com/gen2brain/h265 | Verified; speed not independently measured |
| Eyevinn/hi264 v0.12.2, mp4ff v0.62.1 | https://github.com/Eyevinn/hi264, https://github.com/Eyevinn/mp4ff | Verified |
| Charm v2 libraries | https://pkg.go.dev/charm.land/bubbletea/v2, https://pkg.go.dev/charm.land/fang/v2 | Verified |
| GoReleaser v2.20.2 and its deprecations | https://goreleaser.com/deprecations/ | Verified |
| iPhone 4K60 recording size | https://www.idownloadblog.com/?p=532811 | Third-party report |
| IEEE 802.11n LDPC matrices | IEEE Std 802.11-2020 Annex F; https://github.com/simgunz/802.11n-ldpc | Not opened; the build plan requires two sources that agree |
| Memory-safe language guidance | https://www.nsa.gov/Press-Room/Press-Releases-Statements/Press-Release-View/Article/4223298/ | Verified through secondary coverage |

## Change log

Each change to this document is one file in `docs/changes/DESIGN/`, named `YYYY-MM-DD-<topic>.md`
(the date in UTC); read in name order (by topic within a day), the files are the log, starting with
`2026-11-13-table.md`, the table of the entries up to 2026-11-15. Add an entry with `go run
./tools/dev changelog add DESIGN <topic> "<text>"` and read the log with `go run ./tools/dev
changelog show DESIGN` (DESIGN.md section 17).
