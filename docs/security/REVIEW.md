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
M1 to M4 are the designer's names for four of the medium findings; the mapping table below gives
each row's original numbers. "CLI PR M1", "CLI PR L1" and
"CLI PR N1" are findings of the CLI fix pull request's own independent review and re-review, named
apart from the review's M1.

The CI and release surface's rows (R6) name their findings by subject: "R6 osslsigncode", "R6
ffmpeg script", "R6 policy" (the workflow-policy checker's gaps), R6 F9 and R6 F10 as the reviewer
numbered them. "CI nightly" and "CI SC2337" were not review findings: they were found while that
surface's fix pull request was open, and are fixed there.

The reviewers' own numbers map to the identifiers used below as follows, so that every finding can
be traced:

| Reviewers' numbers | Recorded as |
| --- | --- |
| R1 F1 | M3 |
| R4 F1, RA F1 (the same defect) | M1 |
| R4 F2, RA F4 (the same defect) | M2 |
| RA F2 | M4 |
| R6 F1 to F6 | R6 policy |
| R6 F7 | R6 osslsigncode |
| R6 F8 | R6 ffmpeg script |
| R6 F9, R6 F10 | their own rows |
| R6 F11 (release-please token), R6 F12 (goreleaser-action hash), R6 F13 (release signer identity), RA's "release.yml runs no tests" | "Deferred to M8" |
| R1 F2, R2 F1, R2 F2, R3 F1 to F3, R4 F3, R5 F1 to F5, RA F3 | their own identifiers |
| R1 S1 to S3, R3 S1, R4's macOS mode-0 case, a temporary folder left behind (R1, unnumbered) | "Suspicions" |
| R5's warning-code nit | DESIGN.md section 19 |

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
| R5 F3 | Medium | CLI and root | root `TestReportInsideOutput`, `TestReportRefusedBeforeDecode`; `internal/cli` `TestReportFlagRules`; `internal/payload` `TestWithinFolder` | `fix: the decode report replaces no decoded or existing file` | The tests pass with their packages; confirmed by the fix PR's independent review (test first; mutants killed) |
| R5 F4 | Medium | CLI and root | root `TestReportReplacesExisting`, `TestReportOverwrite`; `internal/cli` `TestReportFlagRules` | `fix: the decode report replaces no decoded or existing file` | The tests pass with their packages; confirmed by the fix PR's independent review (test first; mutants killed) |
| R5 F1 | Low | CLI and root | `internal/cli` `TestVerifyKeyFileRules`, `TestSignKeyFileRules`, `TestKeyFileLineEndings` | `fix: the CLI applies SECURITY section 6's key-file rule` | The tests pass with their package; confirmed by the fix PR's independent review (test first; mutants killed) |
| R5 F2 | Low | CLI and root | root `TestEngineLimitIsLimitError`; `internal/cli` `TestVideoLimitExitCode`, `TestVideoLimitGuidance` | `fix: an engine limit is a qrvt.LimitError and exits 5` | The tests pass with their packages; confirmed by the fix PR's independent review (test first; mutants killed) |
| R5 F5 | Low | CLI and root | `internal/cli` `TestJSONSpellings` | `fix: every --json spelling pflag reads as true selects JSON errors` | The test passes with its package; confirmed by the fix PR's independent review (test first; mutants killed) |
| CLI PR M1 | Medium | CLI and root | `internal/payload` `TestWithinFolderLinkThenDotDot`; root `TestReportLinkThenDotDot`, `TestReportRelativeParent`, `TestReportBadName`; `internal/cli` `TestReportFlagLinksAndNames` | `fix: resolve the report path as the kernel does, then write to it` | Found by the CLI fix PR's own independent review; the tests pass with their packages; confirmed by the fix PR's independent review (test first; mutants killed) |
| CLI PR L1 | Low | CLI and root | root `TestEngineLimitUnbounded` | `fix: resolve the report path as the kernel does, then write to it` | Found by the CLI fix PR's own independent review; the test passes with its package; confirmed by the fix PR's independent review (test first; mutants killed) |
| CLI PR N1 | Low | CLI and root | root `TestReportMissingFolder`, `TestReportWrittenWhereChecked` | `fix: root refuses a report whose folder does not exist, before decoding` | Found by the CLI fix PR's re-review; the tests pass with their package; confirmed by the fix PR's independent review (test first; mutants killed) |
| R6 osslsigncode | Medium | CI and release | `tools/dev` `TestWorkflowUnpinnedApt`, `TestOsslsigncodeStepVerifiesTheHash` (added after the fix PR's independent review) | `fix(ci): pin osslsigncode and close the workflow policy's gaps` | The tests pass with their package; confirmed by the fix PR's independent review (test first; mutants killed) |
| R6 ffmpeg script | Medium | CI and release | `tools/dev` `TestSecurityFfmpegScript` (renamed in M8; formerly `TestSecurityFfmpegScriptNotClaimed`) | `docs: SECURITY section 8 states the ffmpeg script is not yet in the repository, and the CI controls` | The tests pass with their package; confirmed by the fix PR's independent review (test first; mutants killed) |
| R6 policy | Low | CI and release | `tools/dev` `TestWorkflowPRTargetFlowMapping`, `TestWorkflowPrivilegedTriggers`, `TestWorkflowJobLevelBlanketPermissions`, `TestWorkflowGoInstallContinuation`, `TestWorkflowQuotedUsesKey`, `TestWorkflowActionInputLatest` | `fix(ci): pin osslsigncode and close the workflow policy's gaps` | The tests pass with their package; confirmed by the fix PR's independent review (test first; mutants killed) |
| R6 F9 | Low | CI and release | `tools/dev` `TestWorkflowContainerImagePinned` | `fix(ci): pin osslsigncode and close the workflow policy's gaps` | The tests pass with their package; confirmed by the fix PR's independent review (test first; mutants killed) |
| R6 F10 | Low | CI and release | `tools/dev` `TestFindRefusesUnverifiedPATH`, `TestVerifiedTool` (with the fix), `TestFindChecksTheStamp` (added after the fix PR's independent review) | `fix(tools): use only the pinned tools install-tools verified` | The tests pass with their package; confirmed by the fix PR's independent review (test first; mutants killed) |
| CI nightly | Low | CI and release | `tools/dev` `TestFuzzListingFailureShowsStderr`, `TestCommandFailure` (with the fix) | `fix: report the fuzz-target listing's stderr and exit status` | Found on main's nightly run of 2026-12-07; the tests pass with their package; confirmed by the fix PR's independent review (test first; mutants killed) |
| CI SC2337 | Low | CI and release | `go run ./tools/dev check-workflows` (actionlint with shellcheck 0.12.0); the captured form is kept by review only (DESIGN.md section 19) | `fix(ci): no grep -q on a pipe under pipefail in the setup check (SC2337)` | Found by a shellcheck upgrade on the development machine (2026-12-08); check-workflows passes; confirmed by the fix PR's independent review |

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
bits and the per-frame records together at 256 MiB. A record was counted 96 + 25 C bytes and held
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

**R5 F3 and F4. The decode report could replace a decoded file, or any existing file.** The report
(`--report`, `DecodeOptions.Report`) was written with `os.WriteFile` after extraction, with no check
against the output folder or `--overwrite`: a report path inside `-o` replaced a decoded,
hash-checked file of the same name, against T5 and T8, and an existing file anywhere was replaced
without `--overwrite`. **Fix** (designer's ruling): a report path inside the output folder, an
existing folder, or an existing file without `--overwrite` is refused, by the command line before
the decode (a usage error, exit 2) and by root `Decode` before any work and again when it writes the
report, by an exclusive create or, with `--overwrite`, a rename (`ErrReportPath`). A behaviour change
of the root API, ruled.

**R5 F1. The command line did not apply section 6's key-file rules.** It read at most 4,096 bytes of a
key file, so a larger file was cut, and trimmed all surrounding white space before the strict parser,
so leading spaces, a second line ending and a lone CR were accepted. **Fix:** it reads one byte more
and refuses a larger file, removes exactly one LF or CRLF, and checks the line with payload's parser.

**R5 F2. An engine limit was not a LimitError.** A `video.LimitError` reached the command line
unconverted and exited 1 with no guidance, against `ExitCode`'s promise of 5 for a limit. **Fix:** it
is converted to a `qrvt.LimitError` that wraps it (additive), exit 5, with the limit guidance.

**R5 F5. Some `--json` spellings gave text errors.** A usage error met before `--json=t`, `T`, `TRUE`
or `True` was parsed was printed as text. **Fix:** every value pflag reads as true selects the JSON
error line.

**CLI PR M1. A symbolic link followed by `..` got past the report rule** (found by the CLI fix pull
request's own independent review). With `link -> out/docs/sub`, the report path `link/../filea.bin`
was cleaned as written to a path outside the output folder, but the kernel resolves it to
`out/docs/filea.bin`, and with `--overwrite` the rename replaced the decoded file. **Fix**
(designer's ruling): one helper, `payload.ResolveBeside`, used by the command line's early check and
by root `Decode`'s check and write, resolves the report's folder, the path as written up to its last
separator, with symbolic links followed before any lexical cleaning, makes it absolute, refuses the
resolved file inside the resolved output folder, and the report is created or renamed at that
resolved path, so the path checked is the path written. `..` is not refused: `../reports/run.json`
works as before. A base name of `.` or `..`, or a trailing separator, is refused. Links are resolved
at the time of the check; a link changed between the check and the write, on the user's own machine,
is out of scope.

**CLI PR L1. An unbounded engine limit converted to the smallest value.** `int64(math.Ceil(+Inf))`
gives `math.MinInt64` on amd64, so an engine limit whose value is unbounded was a `LimitError` with
a negative value. **Fix:** the value and the limit are clamped to the int64 range.

**CLI PR N1. Root ignored a report folder that does not exist** (found by the CLI fix pull
request's re-review). Root `Decode`'s check ignored whether the report's folder exists, so it
decoded and the write failed afterwards, and `missing/../r.json` was written as `r.json`, the path
cleaned as written, where opening the path itself fails. **Fix** (designer's ruling): root refuses a
report path whose folder does not exist with `ErrReportPath`, before any decoding, as the command
line does; a small behaviour change of the root API, an early refusal where there was a late write
error.

**R6 osslsigncode. The release job installed its signing tool unpinned.** release.yml installed
osslsigncode, which receives the Authenticode certificate and its password and signs the Windows
binaries, with `apt-get install -y osslsigncode`: whatever version the runner's mirror served that
day, with no version and no checksum. **Fix:** the step downloads Ubuntu 24.04's osslsigncode 2.8-2
package from Launchpad, checks it against its pinned SHA-256 and installs it with `dpkg -i`, which
fetches nothing else; its libraries are on the runner image. The workflow policy refuses an apt
install without an exact version in any workflow. The fix PR's independent review found that
deleting the step's `sha256sum -c` line passed every test; `TestOsslsigncodeStepVerifiesTheHash`
now requires the pin, the check of the downloaded file before `dpkg -i`, no apt, and `shell: bash`
or `set -e`.

**R6 ffmpeg script. SECURITY.md claimed a script the repository does not hold.** Section 8 said the
repository contains the script that rebuilds the embedded ffmpeg from source. It does not, and NOTICE
defers it. **Fix:** section 8 says the script is not yet in the repository and is a release
prerequisite: no `v*` tag is made before it exists. Writing the script is deferred to M8 (below).

**R6 policy. The workflow-policy checker had gaps.** Nothing in the reviewed workflows was exposed,
but the checker missed: `pull_request_target` written as a flow mapping; the triggers that run with
the repository's secrets on an event any user or a fork's run can cause (`workflow_run`,
`issue_comment` and the like); job-level `read-all` and `write-all`; a `go install`, `go run` or
`go get` at an inexact version split by a `\` continuation or a folded `run: >-`; a quoted `uses` key;
and goreleaser-action with `version: latest`, a range or no version. **Fix:** the checker refuses
each of these; it refuses `workflow_run`, `issue_comment`, `issues`, `discussion`,
`discussion_comment`, `fork` and `watch` outright. No existing workflow used any of them. It remains
a line-based check, not a YAML parser (SECURITY.md section 8).

**R6 F9. Job containers and service images were not checked for a digest.** A `container:` or a
`services:` image is pulled like a `docker://` step, which was checked, but these were not, so a tag
that moves passed. **Fix:** each must end in `@sha256:` and a 64-digit digest; an expression fails.

**R6 F10. The pinned tools were found on PATH by their version output.** `tools/dev`'s `find`
accepted any executable on PATH whose version output named the pinned version, so a binary never
downloaded or hashed ran as golangci-lint, GoReleaser, syft, actionlint, go-licenses or govulncheck.
**Fix** (designer's ruling on the tool folder): `install-tools` records beside each tool it installs
the pin and the installed binary's SHA-256 (`<tool>.qrvt-pin`), and `find` uses only that copy in
GOBIN, hashed at each use; PATH is not searched. Every machine runs `install-tools` once after this
change. Anyone who can write GOBIN can forge the stamp: this keeps a stray binary on PATH out, not
an attacker out of GOBIN. The fix PR's independent review found that `find` could stop calling the
check with every test passing; `TestFindChecksTheStamp` now has `find` refuse a GOBIN copy with no
stamp, a wrong SHA-256 or a rewritten binary, and accept a correctly stamped one.

**CI nightly. A failed fuzz-target listing gave no cause.** Main's nightly run of 2026-12-07 failed in
its long fuzz job with only "dev: listing fuzz targets: exit status 1", at a commit that had passed
the night before; `tools/dev` discarded the listing command's error output. **Fix:** the fuzz and
fuzz-corpus tasks report the listing's exit status and the last 4 KiB of its error output, control
characters shown as `?`. The 2026-12-07 cause remains unknown (DESIGN.md section 19).

**CI SC2337. A grep -q read a pipe under pipefail.** shellcheck 0.12.0 reported SC2337 twice in
ci.yml's setup-scripts version check (line 279), where `ffmpeg ... | grep -q` and
`wasmtime --version | grep -q` ran under bash's pipefail: grep can exit at its first match and the
writer's SIGPIPE fail the step. **Fix:** each output is captured into a variable and read with
`<<<`, with the same pass and fail conditions. Pinning shellcheck is an M8 question (DESIGN.md
section 19).

## Deferred to M8 (the release surface)

| Item | Reason |
| --- | --- |
| The script that rebuilds the embedded ffmpeg from source | SECURITY.md section 8 said the repository contains it, and it does not yet; section 8 now says so (R6 ffmpeg script). It is a release prerequisite: no `v*` tag is pushed before it exists. M8 wrote it (`tools/ffmpreg`, with every input pinned, all but the base image's digest filled on 2026-12-09, and `TestCandidateEngine` to compare its module with the embedded one); it has not yet run. Its independent review (one High: opus's `autogen.sh` downloads a DNN model; two Mediums: the bundle carried `.git` folders, and re-checking an existing entry trusted its `.git`) is answered in the same PR: the model is pinned and put in place, git inputs travel as plain archives pinned by their tar stream and re-checked without git, the bundle is reproducible and carries its pins, and the Lows and nits are fixed with tests (`tools/dev` `TestFfmpregSourcesPinned`, `TestFfmpregBuildScriptsNoNetworkTools`, `TestFetchSourcesBundle`, `TestFetchSourcesTarHash`, `TestCheckSourceBundle` (since removed, below), `TestFfmpregBuildShRefusals`, `TestFfmpregRunNetworkNone`, `TestWorkflowJobPermissionsWiden`, `TestFfmpregRedirectsHTTPSOnly`, `TestFetchCaps`; `internal/video` `TestInterfaceDiff`, `TestListDiffAllowed`, `TestCandidateVersion`). The prerequisite was then: no `v*` tag is made before the script has run, its module has been compared, and the source bundle a release carries corresponds exactly to the module it embeds. **Now (M8's engine swap, 2026-12-10):** a written offer of the source, in NOTICE and the release notes, replaces the per-release bundle (owner's answer, 2026-12-09; `check-dist` requires it, `TestRepositoryOffer`, `TestReleaseOfferGuard`, `TestCheckReleaseNotes`); the base image's digest is pinned; the script has run, two clean builds gave the same module, `TestCandidateEngine` passed against it, and it is the embedded module (`EngineSHA256` `52c58d29…`, `TestEngineModuleHash`, `TestEngineVersionPinned`). The prerequisite is now: no `v*` tag is made before the script has run, its module has been compared, and the written offer in NOTICE and the release notes covers the module the release embeds; the first two are met. Two named prerequisites followed (the engine-swap review and the owner's answer of 2026-12-10): no `v*` tag is made before every archive and package carries the licence notice texts NOTICE promises (BSD, MIT, Zlib and the rest), checked by a test; and no `v*` tag is made before the `engine-source-52c58d29` release holds the bundle with the SHA-256 recorded in `tools/dev` (`check-engine-source`, in the verify job) (`TestCheckEngineSource`, `TestEngineSourceTagFollowsEngine`, `TestEngineSourceInputsUnchanged`, `TestReleaseVerifiesEngineSource`, `TestReleaseTriggerSkipsEngineSource`). **Both are now met.** For the notices (M8's licence-notices pull request, with the wasi-sdk-33 runtime's notices from the commits its `wasi-sdk-33` tag pins, `TestCheckNoticeURL`, `TestEngineNameSection`), Met: every archive and Linux package carries the licence notice texts; `check-dist` requires them in every archive, `TestGoreleaserShipsEngineNotices` checks the packages' configuration and the release-snapshot run builds them, and `TestEngineNotices` pins each file. For the bundle, Met on 2026-12-10: the `engine-source-52c58d29` release holds the bundle (292,001,416 bytes), and the digest GitHub shows for it is the SHA-256 recorded in `tools/dev` |
| release-please falls back to `github.token` | A release-workflow change, made with the rest of the release surface in M8. **Done in M8** (release PR 2b, designer's option (a) after review): the fallback is removed and no secret added; the token is exactly `RELEASE_PLEASE_TOKEN`, and release-please's first step fails when it is not set. The tag push is the one path to a release: the tag release-please pushes with that token starts release.yml, which runs on nothing else. A reusable-workflow call from release-please was tried first and removed, since with the token's tag push it ran every release twice (the PR's independent review, I1; the designer's reversal). release.yml checks out the tag by its full ref and checks the tag's commit against main; release-please tags without a component prefix. The `RELEASE_PLEASE_ENABLED` gate, the `release` environment's protection and the tag ruleset stay the owner's. Tests: `tools/dev` `TestReleasePleaseToken`, `TestReleasePleaseRequiresToken`, `TestReleaseOnePath`, `TestReleaseTriggers`, `TestReleasePleaseTagFormat`, `TestReleaseChecksOutTheTag` |
| The goreleaser action's binary is not checked against a hash | A release-workflow change, made with the rest of the release surface in M8. **Done in M8** (release PR 2b): release.yml drops goreleaser-action and cosign-installer, installs GoReleaser, syft and cosign with `install-tools -only goreleaser,syft,cosign`, and runs GoReleaser through `go run ./tools/dev release`, which uses only the stamped copies. cosign 3.1.4 is pinned in `tools/dev`, its five checksums filled on 2026-12-09 from a fetch that matched cosign's published `cosign_checksums.txt`; nothing installs or releases under a `TO-BE-PINNED` placeholder. Tests: `tools/dev` `TestReleaseInstallsPinnedTools`, `TestCosignPinned`, `TestToolPinsComplete` (skipped while a placeholder remains), `TestInstallRefusesPlaceholder`, `TestInstallRaw`, `TestReleaseTaskChecksTheStamp`, `TestReleaseTaskUsesFind` |
| SECURITY.md does not name the identity that signs releases | Stated when the release signing is set up in M8, so that it names the real identity. **Done in M8** (release PR 2b): SECURITY.md section 8 names the keyless cosign identity, release.yml at the pushed `v<version>` tag (expected until the first release's certificate confirms it), with the `cosign verify-blob` and `gh attestation verify` commands; the Apple and Authenticode identities are to be named by the owner, and those binaries are unsigned until their certificates exist. Test: `tools/dev` `TestSecurityNamesReleaseSigner` |
| `release.yml` runs no tests | A release-workflow change, made with the rest of the release surface in M8. **Done in M8** (release PR 2b): a `verify` job, which the publishing job needs, with read-only permissions and no secret, refuses a tag that is not `v<major>.<minor>.<patch>` (`check-tag`), requires the tag's commit's latest GitHub Actions `ci result` check run to have concluded `success` and nothing else (`ci-result`), refuses while a pin is `TO-BE-PINNED` (`check-pins`) and runs the tests with the release tags; `check-dist` checks the real dist after GoReleaser. Tests: `tools/dev` `TestReleaseVerifyJob`, `TestCheckTag`, `TestCIResultParse`, `TestCIResultSuccessOnly`, `TestCIResultWait`, `TestCIResultMessages`, `TestCIResultURL`, `TestCheckPins`, `TestCheckDistTask` |

## Suspicions

Each is assessed in its surface's fix pull request and recorded there.

| Suspicion | Status |
| --- | --- |
| Two probes per recording | Assessed in the video fix PR; documented, not changed (designer's ruling). The decode's scan and the recording's decoder each probe the file, so its probes can hold a worker for up to 120 s and read up to twice the probe's read bound; SECURITY.md section 5's Probe row says so, and a cache of the first probe is on M8's performance list (DESIGN.md section 19) |
| The guest reopens its input without limit | Fixed in the video fix PR: `fix(video): an engine instance may open its input at most 16 times`. Each open of the read-only input view took a new host file descriptor; `video.MaxInputOpens` now allows 16 opens per engine instance, beyond which the open is refused as a missing file, and a view without its counter refuses every open (`internal/video` `TestInputOpens`; SECURITY.md section 5, "Input opens per instance") |
| No codec whitelist | Fixed in the video fix PR: `fix(video): only H.264 and HEVC recordings are read`, `fix(video): the probe checks the picture size before the codec`, `fix(video): a refused codec is an UnsupportedCodecError naming it`. Every ffmpeg job that decodes a recording passes `-codec_whitelist h264,hevc`, and the probe refuses a video stream in any other codec before decoding starts with `video.UnsupportedCodecError`, which names the codec (sanitised) and is `video.ErrUnsupported`. Tests: `internal/video` `TestCodecWhitelist`, `TestCodecWhitelistAudio`, `TestUnsupportedCodecError`; `internal/pipeline` `TestUnsupportedCodec`. ffprobe cannot be given the whitelist, since it would refuse AAC audio, so the probe's stream analysis can still reach the engine's other decoders, within the probe's time, its read cap and the WebAssembly sandbox; narrowing that is a question for M8. Review follow-ups: (LOW 1) `test: the engine refuses a decoder outside the codec whitelist` adds `TestCodecWhitelistEnforced`, which bypasses the probe's check with a forged probe and shows the engine refuses the decoder ("Codec (mpeg4) not on whitelist 'h264,hevc'"), and that 2 frames decode without the whitelist; (LOW 2) `docs: the codec whitelist names decoders, so a native ffmpeg needs the built-in ones`: a native ffmpeg (`--ffmpeg system`) without the built-in `h264` or `hevc` decoder cannot read those recordings and fails with that error, exit 1; SECURITY.md T1 and the `--ffmpeg` help say so, and whitelisting native decoder names and a guidance message for that failure are questions for M8. The CLI's exit status and guidance for `UnsupportedCodecError` come with the CLI fix PR. Done there: `fix: a recording refused for its codec is a refusal, exit 5` (the root's additive `UnsupportedCodecError` wrapping the engine's, exit 5, guidance naming the codec; root `TestUnsupportedCodecConverted`, `internal/cli` `TestUnsupportedCodecRefused`) |
| `calibrate read`'s cost of LDPC decoding per capture is not stated | Assessed in the pipeline fix PR; confirmed and stated (`docs: SECURITY for the pipeline review fixes and calibrate read's LDPC cost`). It decodes each frame with all three inner codes once two captures have passed without it, so a capture can bring 4 x (C1 + C2 + C3) attempts: 6,884 for the 3840 x 2160 plan and 17,364 for the 8016 x 2592 plan, about 9 to 10 s, and at most about 22,000 for any segment under condition 4's 3 million bits (SECURITY.md section 9.5) |
| A temporary folder left behind (R1) | Assessed in the video fix PR: not a defect. A run that reaches its deadline removes its folders; the folder R1 saw came from a larger run that was killed, whose cleanups never ran |
| macOS: a dir entry of mode 0 and a file beneath its other spelling | Assessed in the payload fix PR, by reading the code; not run on macOS. With the dir entry `a` (mode 0) and the file `A/x`, `A/x` sorts first, `a` is then found existing and is not created, so its mode is never set and nothing fails. With the dir entry `A` (mode 0) and the file `a/x`, on a case-insensitive file system the last phase sets `A` to mode 0 and then opens `a`, the same folder, for the file beneath it: that fails with a permission error after every file is placed, and is not rolled back. The decode reports failure with the files in place. M2's fix refuses both manifests before anything is written |

## Outcome

No finding is of high severity. All ten medium findings are closed, each confirmed by its fix pull
request's independent review; every low finding is fixed or listed above; the release items are
deferred to M8. M7's exit run was made on main at a5dcf31 (DESIGN.md section 19).

## After M7: no delta security review

M7's pass at f59bc12 is the last independent security pass. M8's changes after it (the release
workflow, `check-engine-source`, `fetch-notice`, the `tools/ffmpreg` tooling and the engine swap,
the source offer and the licence notices, `ignore_tags`, the exit-code and portrait changes, and
the Go 1.27.5 bump) had per-pull-request independent reviews with mutants, and no separate delta
security review, by the owner's decision of 2026-12-11 (SECURITY.md section 10, item 6; DESIGN.md
section 19, "M8's exit"). The review planned as M8's PR 6 was removed; its two open questions are
After v1 notes in DESIGN.md section 19.
