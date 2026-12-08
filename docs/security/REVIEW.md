# Independent security review (M7)

This records the independent security pass of milestone M7 (SECURITY.md section 10), run on the
tree at commit 44f0120. Six reviewers each took one surface of qrvt, and one more reviewed the whole
tree. Each was given only [SECURITY.md](../SECURITY.md), [FORMAT.md](../FORMAT.md) and the code: not
the design notes, the history or the earlier reviews. Each finding came with a test that fails on
the reviewed tree. A finding is fixed in its surface's own pull request, test first; the fix column
names the fixing commit, and the confirmation column says whether the test passes on the fixed tree
with its whole package and whether the reviewer has confirmed the fix.

Severities are the designer's (SECURITY.md section 10). Reviewer identifiers: R1 to R6 for the six
surfaces in the order of section 10's list (R4 is stream to files), RA for the whole-tree review;
M1 and M2 are the designer's names for the two medium findings.

## Findings

| ID | Severity | Surface | Test | Fix | Confirmation |
| --- | --- | --- | --- | --- | --- |
| M1 | Medium | Payload | `internal/payload` `TestArchiveBeyondFreeSpace` (Linux), `TestOutputSpaceRule`; `internal/pipeline` `TestArchiveVersusOutputFreeSpace`; `internal/cli` `TestFreeSpaceGuidance` | `fix: refuse an archive beyond the output folder's free space` | The tests pass with their packages; confirmed by the fix PR's independent review (test first; mutants killed) |
| M2 | Medium | Payload | `internal/payload` `TestFoldersNamedByManifest`, `TestFoldersBoundedByEntries`, `TestFoldedParentCreatesNoFolder` (Linux), `TestFoldersWorstCaseLong` (Linux, long), `TestEncodeShapesPassParentRule`, `TestHostileManifests` (three new manifests) | `fix: a folder that holds an entry must be a dir entry with the same bytes` | The tests pass with their package; confirmed by the fix PR's independent review (test first; mutants killed) |
| R4 F3 | Low | Payload | `internal/payload` `TestMTimeOutsideUnixNano` | `fix: set a modification time outside int64 nanoseconds as the nearest one that can be set` | The test passes with its package; confirmed by the fix PR's independent review (test first; mutants killed) |
| RA F3 | Low | Payload | `internal/payload` `TestFailedExtractionLeavesNoOutputFolder` | `fix: a failed extraction removes the output folders it created` | The test passes with its package; confirmed by the fix PR's independent review (test first; mutants killed) |
| M3 | Medium | Video | `internal/video` `TestTinyFrameWork`, `TestFrameWork`, `TestFrameWorkOrdinary`, `TestFastPathFrameWork` (tag `unsandboxedhevc`); `internal/cli` `TestPresetFrameWork` | `fix(video): each decoded frame counts FrameWorkPixels besides its pixels` | The tests pass with their packages, the tagged one in its tagged run; confirmed by the fix PR's independent review (test first; mutants killed) |
| R1 F2 | Low | Video | `internal/video` `TestProbeWorkPromise`, `TestPromisedFrames` | `fix(video): a stated value too large to use counts as the most work in the probe's check` | The tests pass with their package; confirmed by the fix PR's independent review (test first; mutants killed) |
| M4 | Medium | Pipeline | `internal/pipeline` `TestRecordingChangedAfterProbe`, `TestRecordingChangedNoFrames` | `fix: refuse a recording that changed between its probe and its decoding (M4)` | The tests pass with their package; confirmed by the fix PR's independent review (test first; mutants killed) |
| R3 F2 | Medium | Pipeline | `internal/pipeline` `TestRecordHeapCounted` (C from 2 to 2,048), `TestSoftHeapCounted` | `fix: count a frame record's heap with a size-class bound (R3 F2)`, `fix: count each codeword's soft bits at their allocation's size class`, `fix: count Go's malloc header for a frame record's slice headers (LOW 1)` | The tests pass with their package; confirmed by the fix PR's independent review (test first; mutants killed) |
| R3 F1 | Low | Pipeline | `internal/fec/rs` `TestStoreSizeStreamOverLimit` | `fix: hold the shard store to the plan's stream length (R3 F1)` | The test passes with its package; confirmed by the fix PR's independent review (test first; mutants killed) |
| R3 F3 | Low | Pipeline | `internal/pipeline` `TestDescriptorBurst`, `TestFlushCancelled` | `fix: honour a cancellation inside the descriptor's attempt burst (R3 F3)`; stated in `docs: SECURITY for the pipeline review fixes and calibrate read's LDPC cost` | The tests pass with their package; confirmed by the fix PR's independent review (test first; mutants killed) |
| R2 F2 | Low | Vision | `internal/pipeline` `TestWorkerGeometryCache`, `TestWorkerCacheDocumented` | `docs: state what a vision worker keeps between captures (R2 F2)`, `test: pin the vision workers' stated cache figure to SECURITY section 5 (R2 F2)` | The tests pass with their package; confirmed by the fix PR's independent review (test first; mutants killed) |
| R2 F1 | Low | Vision | `internal/vision` `TestFirstDetectAlloc4K`, `TestCostBoundsDocumented` | `docs: state a fresh detector's first Detect apart from the 32 MB (R2 F1)` | The tests pass with their package; confirmed by the fix PR's independent review (test first; mutants killed) |

**M1. The archive length was not checked against the output folder's free space.** SECURITY.md
T4 says the archive length declared in the stream header must not exceed `--max-size` or the free
space on disk. Only `--max-size` was checked; the decode's free-space check covered the temporary
folder, where the shard store and the stream are kept, and not the output folder. A stream of a few
kilobytes could therefore write up to `--max-size` into the output folder. **Fix** (designer's
ruling): the archive length must fit the free space of the output folder, or of its nearest existing
parent, less 1 GiB; it is checked from the stream header after `--max-size`, before the passphrase is
asked or anything is created, and a transfer beyond it stops with the `LimitError` "free disk space",
exit 5, whose guidance names the space needed and the space available. Accepted as visible changes:
the refusal comes up front, where the archive was written before or failed with the disk full; a
sparse file counts at its full length; the space of files `--overwrite` replaces is not counted.

**M2. Folders were checked after case folding but created by their bytes.** FORMAT.md section 12
requires every folder that contains an entry to be an entry of type dir, compared after case folding.
Extraction created each folder under the bytes of the path that contains it. A dir entry `A` admitted
a file `a/x`, and extraction made a folder `a` that no entry names; `SS` and `ß` do the same on every
platform. The folders created could then grow as files times depth instead of with the entries,
against FORMAT.md section 12's bound and SECURITY.md section 5's "Extraction work" worst case: at
the default limits a manifest of 23,836 entries made extraction create 1,197,643 folders, 4,678 MiB
of folder blocks on ext4, in 2 min 18 s (`TestFoldersWorstCaseLong`, one run before the fix); after
the fix the same manifest is refused in under a second, with no folder created.
**Fix** (designer's ruling): every folder that holds an entry must be a dir entry with exactly the
same bytes; one that matches only after case folding is refused before anything is written, with
the reason `its folder is the entry "A" only after case folding`. The check that no two entries are
equal after case folding stays. This tightens what the decoder accepts and changes no bits and no
version; an encoder's manifest always meets it, and every shape of encode input still round-trips.

**R4 F3. Modification times outside about the years 1678 to 2262 were set wrong.** The extractor set
times with `Chtimes`, which passes nanoseconds since 1970 in 64 bits and leaves Go's zero time (year
1) unset. A manifest may hold any time in the years 0000 to 9999, the encoder's own clamp value
9999-12-31T23:59:59Z among them, which was set as a time in 1901 on ext4. Such a time is now set as
the nearest second within that range, which the file system may clamp further; nothing is refused.

**RA F3. A failed extraction left an empty output folder.** SECURITY.md section 9.1's whole-decode row
says a decode that fails leaves no output folder at all. The extractor created the output folder
before it checked or wrote anything, and removed only its staging folder on failure. It now removes
the output folder, and any folders above it that it created, when extraction fails before the files
are placed; a folder that existed before is left.

**M3. The work limit counted pixels, but a frame's cost does not shrink with the frame.**
SECURITY.md section 5 bounds the decoding work a file can demand by `MaxDecodedPixelsPerInputByte`,
counted in decoded pixels. A frame costs a fixed part whatever its size: measured through the engine
in a worker, about 57 µs a frame plus 44 to 47 ns a pixel, a fixed part of about 1,250 pixels. A
101,690-byte MP4 whose sample table repeats one chunk of 1,000 frames of 2 x 2 10,000 times passed
both checks at 393 pixels a byte and decoded at about 56 µs a frame, about 9 minutes, 18 times the
5 instance-minutes a megabyte that section 5 states; every frame is progress, so the stall watchdog
never fired. **Fix** (designer's ruling): each frame counts its pixels plus `video.FrameWorkPixels`,
16,384, about 13 times the measured fixed part, in all four checks: from the probe, while decoding on
the engine and on the HEVC fast path, and in the worker's own output bound. The file is now refused
from the probe. The term adds at most 4.1% to a frame of any `--resolution` preset and 7.1% at
640 x 360, so ordinary recordings stay far inside the limit.

**R1 F2. A stated value too large to use skipped the work check from the probe.** The probe
dropped a frame count of 2^40 or more, a duration over 10^9 s and a frame rate over 1,000 as if they
were unstated, so the files that promise the most work were checked only while decoding, where
section 5 says a hostile file is refused from the probe. **Fix:** such a value counts as the most
work it can state: a count of 2^40 or more, or, with no usable count, a duration over 10^9 s, is
refused from the probe as unbounded work; a rate over 1,000, with no usable count or rate, counts the
duration at 1,000 frames a second. A file that states usable values is checked as before.

**M4. The decode's memory budget came from one probe, its frames from a second open.** The decode
sized its vision workers and grid stage from its own probe of a recording, and its decoder then
opened the recording again and checked frames against that second probe only. A recording that read
as 64 x 64 at the first open and as 3840 x 2160 at the second (a file on a share the attacker serves,
or one still being written) reached 16 workers budgeted for 64 x 64. **Fix** (designer's ruling): a
decoder whose description differs from the budgeted probe in size or bit depth, and any capture not
of the probed size, is refused as `video.ErrInvalidVideo` ("the recording changed between its probe
and its decoding"), exit 1. An ordinary recording reads the same at both opens.

**R3 F2. The soft-bit store undercounted what it held.** SECURITY.md section 5 caps the summed soft
bits and the per-frame records together at 256 MB. A record was counted 96 + 25 C bytes and held
more: at C = 2 about 200 bytes against 146, so a store of records alone, which a hostile recording of
many frames whose descriptor never decodes fills, held 1.37 times its count. **Fix** (designer's
ruling, option (a)): a record is counted at a bound of its heap, each allocation at the Go allocator's
size class, with its map entry and its entries in the eviction heaps and the pending list. By the
designer's ruling on the same defect, a codeword's soft bits are counted at their allocation's size
class too (1,542 sent bits take 1,792 bytes with `normal`; a store of soft bits held 1.157 times its
count, 0.998 since). The fix PR's independent review then found Go's 8-byte malloc header uncounted
(LOW 1): a record's slice headers hold pointers, so over 512 bytes they take one size class more where
24 C bytes is exactly a class (1,792 bytes at C = 64, counted 1,536), and over 32,760 bytes they are a
large object of whole pages. They are now counted so; across C = 2 to 2,048 a record holds 0.76 to
0.999 times its count, the test to be re-checked when the Go toolchain changes. Noisy ordinary
decodes may evict slightly earlier.

**R3 F1. A stream up to about 2 MiB over 64 GiB got a shard store.** The store checked only the
blocks and data shards per block a stream length implies, so a stream up to blocks x shard size bytes
over 64 GiB had the same shape as one within it. **Fix:** `fec.Plan.StreamLen`, set by
`fec.NewPlan`, from which the store's plan comes, is held to 64 GiB; a plan literal that does not
state it keeps the shape check. No encode writes a stream over 64 GiB.

**R3 F3. One capture could bring far more LDPC attempts than SECURITY.md section 9.5 stated.** Before
the descriptor decodes nothing is attempted, and the capture that completes it attempts every
codeword the store holds: at the full store about 150,000 attempts, 75 to 90 s, against the
4 x (C - 1) of any other capture. **Fix:** stated in section 9.5 rather than bounded, since it comes
once a decode, the store's cap bounds it, and spreading it would change when an ordinary decode
completes; the decode's cancellation is now checked between frames in that burst and at a
recording's end.

**R2 F2. The vision workers' memory model left out what a worker keeps between captures.** A worker
caches the geometries of its last two grids and its detector two layouts: 79.6 MiB at the grid-cell
limit, outside the worker estimate and the grid stage's gate. **Fix** (designer's ruling): stated in
SECURITY.md sections 5 and 9.5, at most 96 MiB a worker, not counted in the estimate, since counting
it would cut an ordinary 4K decode from 6 workers to 2; the process figure is about 2.1 GiB of heap
with a full store. A test reads the stated figure back from section 5.

**R2 F1. A fresh detector's first Detect allocated over the 32 MB stated.** SECURITY.md section 9.1
said a Detect stays under 32 MB, which the cost tests checked only as a mean over several Detects of
one detector. The first Detect of a fresh detector, every vision worker's first capture, allocated
about 42 MB at 4K. **Fix:** section 9.1 states it apart, under 48 MB at 4K, and every later Detect
under 32 MB; a test reads both back.

**The fix PR's independent review (pipeline and vision).** Besides LOW 1 (under R3 F2), three checks
survived their mutants and now have killing tests: the decode's cancellation in `flush`
(`TestFlushCancelled` fails with it removed) and the comparison of the decoder's description with the
budgeted probe (`TestRecordingChangedNoFrames`, a recording replaced by a file of no frames of
another size, ends short with it removed); and the whole-page branch for slice headers over 32,760
bytes (`TestRecordHeapCounted` at C = 2048 fails with it removed).

## Deferred to M8 (the release surface)

| Item | Reason |
| --- | --- |
| The script that rebuilds the embedded ffmpeg from source | SECURITY.md section 8 says the repository contains it, and it does not yet. It is a release prerequisite: no `v*` tag is pushed before it exists |
| release-please falls back to `github.token` | A release-workflow change, made with the rest of the release surface in M8 |
| The goreleaser action's binary is not checked against a hash | A release-workflow change, made with the rest of the release surface in M8 |
| SECURITY.md does not name the identity that signs releases | Stated when the release signing is set up in M8, so that it names the real identity |
| `release.yml` runs no tests | A release-workflow change, made with the rest of the release surface in M8 |

## Suspicions

Each is assessed in its surface's fix pull request and recorded there.

| Suspicion | Status |
| --- | --- |
| Two probes per recording | Assessed in the video fix PR; documented, not changed (designer's ruling). The decode's scan and the recording's decoder each probe the file, so its probes can hold a worker for up to 120 s and read up to twice the probe's read bound; SECURITY.md section 5's Probe row says so, and a cache of the first probe is on M8's performance list (DESIGN.md section 19) |
| The guest reopens its input without limit | Fixed in the video fix PR: `fix(video): an engine instance may open its input at most 16 times`. Each open of the read-only input view took a new host file descriptor; `video.MaxInputOpens` now allows 16 opens per engine instance, beyond which the open is refused as a missing file, and a view without its counter refuses every open (`internal/video` `TestInputOpens`; SECURITY.md section 5, "Input opens per instance") |
| No codec whitelist | Fixed in the video fix PR: `fix(video): only H.264 and HEVC recordings are read`, `fix(video): the probe checks the picture size before the codec`, `fix(video): a refused codec is an UnsupportedCodecError naming it`. Every ffmpeg job that decodes a recording passes `-codec_whitelist h264,hevc`, and the probe refuses a video stream in any other codec before decoding starts with `video.UnsupportedCodecError`, which names the codec (sanitised) and is `video.ErrUnsupported`. Tests: `internal/video` `TestCodecWhitelist`, `TestCodecWhitelistAudio`, `TestUnsupportedCodecError`; `internal/pipeline` `TestUnsupportedCodec`. ffprobe cannot be given the whitelist, since it would refuse AAC audio, so the probe's stream analysis can still reach the engine's other decoders, within the probe's time, its read cap and the WebAssembly sandbox; narrowing that is a question for M8. Review follow-ups: (LOW 1) `test: the engine refuses a decoder outside the codec whitelist` adds `TestCodecWhitelistEnforced`, which bypasses the probe's check with a forged probe and shows the engine refuses the decoder ("Codec (mpeg4) not on whitelist 'h264,hevc'"), and that 2 frames decode without the whitelist; (LOW 2) `docs: the codec whitelist names decoders, so a native ffmpeg needs the built-in ones`: a native ffmpeg (`--ffmpeg system`) without the built-in `h264` or `hevc` decoder cannot read those recordings and fails with that error, exit 1; SECURITY.md T1 and the `--ffmpeg` help say so, and whitelisting native decoder names and a guidance message for that failure are questions for M8. The CLI's exit status and guidance for `UnsupportedCodecError` come with the CLI fix PR |
| `calibrate read`'s cost of LDPC decoding per capture is not stated | Assessed in the pipeline fix PR; confirmed and stated (`docs: SECURITY for the pipeline review fixes and calibrate read's LDPC cost`). It decodes each frame with all three inner codes once two captures have passed without it, so a capture can bring 4 x (C1 + C2 + C3) attempts: 6,884 for the 3840 x 2160 plan and 17,364 for the 8016 x 2592 plan, about 9 to 10 s, and at most about 22,000 for any segment under condition 4's 3 million bits (SECURITY.md section 9.5) |
| A temporary folder left behind (R1) | Assessed in the video fix PR: not a defect. A run that reaches its deadline removes its folders; the folder R1 saw came from a larger run that was killed, whose cleanups never ran |
| macOS: a dir entry of mode 0 and a file beneath its other spelling | Assessed in the payload fix PR, by reading the code; not run on macOS. With the dir entry `a` (mode 0) and the file `A/x`, `A/x` sorts first, `a` is then found existing and is not created, so its mode is never set and nothing fails. With the dir entry `A` (mode 0) and the file `a/x`, on a case-insensitive file system the last phase sets `A` to mode 0 and then opens `a`, the same folder, for the file beneath it: that fails with a permission error after every file is placed, and is not rolled back. The decode reports failure with the files in place. M2's fix refuses both manifests before anything is written |
