# qrvt security

This document states what qrvt defends against, how, how that is tested, and how the final security
review before release is run. The design is in [DESIGN.md](DESIGN.md) and the wire format in
[FORMAT.md](FORMAT.md).

## 1. Position

qrvt reads video files and turns what it finds in them into files on disk. **Everything that comes out
of a video is hostile until proven otherwise.** That covers the recording file itself, the header and
descriptor read from its frames, the recovered stream, the archive inside it, and every file name.

Two guarantees are the goal:

1. A crafted video or recording cannot make `qrvt decode` crash the machine, run code, exhaust memory or
   disk, hang, or write outside the chosen output folder. For video decoding this guarantee rests on the
   sandbox (T1): the WebAssembly sandbox confines the decoder, and each decoding engine instance runs in
   a worker process that qrvt's watchdog kills, so a hang or memory blow-up stops at that process. The
   parent's kill is the control: while a guest spins, the worker's own timers cannot be trusted
   (close-on-cancel is off there, and a spinning guest blocks Go's stop-the-world garbage collection),
   so the worker's exit when its pipe closes is best effort. It does not hold when the user leaves the sandbox with `--ffmpeg system` or the
   HEVC fast-path flag `--unsandboxed-hevc`; those are for recordings the user made themselves.
2. When the receiver names the senders they trust, a transfer that was not produced by one of them, or
   that was altered, is rejected before any of its content is decrypted or unpacked.

## 2. What is in scope

| In scope | Out of scope, by decision |
| --- | --- |
| Hostile recordings and videos given to `decode`, `inspect` and `calibrate read` | Marking decoded files with quarantine or Mark-of-the-Web flags |
| Hostile content reached through a genuine recording of a hostile screen | Scanning decoded files for malware |
| Forged or altered transfers | Hiding that a transfer is taking place |
| Confidentiality of the payload from someone else filming the screen, when a passphrase is used | Protecting a machine whose user account is already compromised |
| The integrity of released binaries | macOS Intel (darwin/amd64): not supported, so no binary is built, released or tested for it (DESIGN.md section 17) |

qrvt never opens, interprets or runs the files it decodes. Whether a decoded file is itself dangerous to
open is for the receiver and their operating system to judge.

## 3. Trust boundaries

```
recording file --> [ ffmpeg in WebAssembly sandbox ] --> raw frames
raw frames     --> [ vision, header, descriptor ]    --> soft bits, parameters
soft bits      --> [ LDPC, Reed-Solomon ]            --> stream
stream         --> [ hash, signature ]               --> body          <- authenticity is decided here
body           --> [ age, decompressor ]             --> archive
archive        --> [ manifest check, unpack ]        --> files in a staging folder --> output folder
```

Each arrow carries attacker-controlled data. Each box must hold when its input is arbitrary.

Only with the HEVC fast-path flag `--unsandboxed-hevc` (DESIGN.md section 12): the sandboxed engine copies an
HEVC stream out of its container and the pure-Go `gen2brain/h265`, outside the sandbox, turns it into
raw frames.

## 4. Threats and defences

| # | Threat | Defence |
| --- | --- | --- |
| T1 | A malformed container or bitstream exploits the video decoder | **The default path is fully sandboxed:** ffmpeg runs inside the wazero WebAssembly sandbox and parses every container and every bitstream, H.264 and HEVC alike. A decoding instance sees a read-only view of the single input file only (an `fs.FS` wrapper mounted with `FSConfig.WithFSMount`, which also counts reads for the watchdog; its files implement neither `io.Writer` nor `io.WriterAt`, so a guest write cannot reach the host file); no network; a memory ceiling; a watchdog (section 5) that cancels an instance making no progress for 30 s, each decoding and probing instance running in its own worker process (DESIGN.md section 12), which the watchdog and cancellation kill: the parent's kill is the control. The worker's runtime has close-on-cancel off, so while a guest spins it never returns to Go, and the worker's own timers and goroutines cannot be trusted (a spinning guest also blocks Go's stop-the-world garbage collection in that process); its exit when qrvt's end of its pipe closes is best effort, and fails once its guest has reserved its 512 MiB and spins (the garbage collection the reservation starts stops the goroutine that watches the pipe; docs/spikes/S1.md section 14.4). If qrvt dies, the worker is still killed on Linux, by its parent-death signal (SIGKILL), and on Windows, by its kill-on-close Job Object. On macOS there is neither, so an orphaned worker whose guest spins can survive qrvt until it is killed by other means. The worker receives its job over a pipe and validates it, refusing a job of another protocol version (qrvt then runs the job in process, below), and qrvt bounds every reply before allocating and sanitises it before printing, cut on a character boundary. Until the worker reports the engine loaded and the instance's memory reserved, `EngineLoadLimit` (section 5) bounds it instead of the watchdog. **Encoding and joining runs (`Concat`) do not run in a worker and have no forced stop:** they run in qrvt's own process with close-on-cancel off, so neither the watchdog nor cancellation can interrupt their guest. That is acceptable because their input is qrvt's own frames and runs, not a file from outside. Cancelling them works by closing their input (`context.AfterFunc`), so they stop at their next read, within a frame; the caller then gets the cancellation, not the error the engine reports for its closed input. While their guest computes it does not return to Go, so it delays qrvt's own stop-the-world garbage collection (a 4K frame takes up to about 0.5 s); a guest that spun would stall the GC, and with it the whole qrvt process, the watchdog included. That matters to a host that encodes and decodes in one process: the decoding workers' watchdog runs in that process. When no worker can be started, the instance runs in qrvt's process with `WithCloseOnContextDone(true)`, so that cancellation interrupts running Wasm, at most GOMAXPROCS - 1 at once; and a limit on decoded pixels per input byte (section 5), enforced in the worker as a bound on its output as well as in qrvt. A worker is the same binary with the same privileges as qrvt: it bounds hangs and memory, it is not an operating-system sandbox; the WebAssembly sandbox confines the decoder. Its only output is raw frames on a pipe, which are length-checked; cancelling a decode closes that pipe, so an instance blocked writing a frame stops too. Every job that reads a recording passes `-protocol_whitelist file,pipe` and a `-format_whitelist` naming only the demuxers of the containers qrvt reads (MP4 and MOV, Matroska and WebM, MPEG-TS, H.264 and HEVC elementary streams), so ffmpeg refuses any other format, an HLS playlist among them, whatever the file's extension, and every decoding job a `-codec_whitelist h264,hevc`, so it opens no other decoder; a recording whose video stream the probe reports in any other codec is refused from the probe, before decoding starts, with a `video.UnsupportedCodecError` naming the codec, which is `video.ErrUnsupported` (M7, review suspicion R1 S3, `TestCodecWhitelist`, `TestUnsupportedCodecError`; the engine's own refusal, with the probe's check bypassed by a forged probe, `TestCodecWhitelistEnforced`; before, the engine's other decoders were reachable from inside an allowed container). The root API returns that refusal as an `UnsupportedCodecError` naming the codec, which wraps the engine's error, and the command line refuses it as input it does not read, exit 5, with guidance that names the codec found, says qrvt reads H.264 and HEVC recordings only and says to change the camera's recording format (designer's ruling (b); `TestUnsupportedCodecConverted`, `TestUnsupportedCodecRefused`). The probe itself is not given the codec whitelist: ffprobe opens a decoder for every stream, audio included, and exits when one is refused, so every recording with AAC audio would fail (`TestCodecWhitelistAudio`). **What remains:** the probe's stream analysis can still reach other decoders: it can run any decoder the engine has on a file's streams, video and audio, before the probe's codec check refuses the file. Those decoders run within the probe's existing bounds only: its running time (`EngineProbeTime`), its read cap (`MaxProbeReads`) and the stall watchdog (section 5), inside the WebAssembly sandbox, in a worker process unless none can be started. The codec whitelist does not narrow what the probe reaches; whether to narrow it is an open question for M8 (DESIGN.md section 19). A native ffmpeg is given the same options. `-codec_whitelist` matches decoder names, not codecs: a native ffmpeg (`--ffmpeg system` or a path) that lacks ffmpeg's built-in `h264` or `hevc` decoder, such as a build that decodes H.264 only through an external library, cannot read those recordings. The probe succeeds (it has no whitelist), and the decoding job then fails: ffmpeg logs "Codec (...) not on whitelist 'h264,hevc'" and exits, and qrvt reports `video: the video engine failed: ffmpeg exit status N:` followed by the end of ffmpeg's log, which normally holds that line, with exit status 1 and no guidance (the embedded engine's wording is asserted by `TestCodecWhitelistEnforced`; a native ffmpeg's wording and log were not tested). A clear guidance message for that failure, and whether to allow the native decoder names, are questions for M8 (DESIGN.md section 19). A probe is bounded in reads and in time (section 5). The instance that copies an HEVC stream out of its container for the fast path sees the same read-only view of the input and one temporary directory, writable, nothing else; its output is a file in that directory, whose size is bounded (section 5, `video.FastPathCopySize`). A user leaves the sandbox in exactly two ways, both opt-in and both for recordings the user made themselves: `--ffmpeg system` (below) and the HEVC fast-path flag `--unsandboxed-hevc`, which decodes HEVC in the qrvt process with gen2brain/h265 v0.2.5 (created August 2026, no independent security review); the flag does not ship until that decoder can be built without its hand-written assembly, and until then the fast path is compiled only into builds with the `unsandboxedhevc` tag (other builds refuse the option). The fast path's memory is not bounded against a crafted stream (known weakness A, below) |
| T2 | A lying header or descriptor drives huge allocations or loops | Every field is used only after its CRC passes and its value is checked against section 5. A capture's geometry (its layout, mapping and mesh) is built only from the grid the detector confirmed: the grid of the header copies through which the anchors were located and the finders agreed, past the 1.5-pixel gate. Another header copy on the same capture, a false CRC pass or a forged copy, may name another grid; the capture is keyed on the first header of the confirmed grid, and no geometry is built for any other (M7; before, a forged first copy chose the grid, DESIGN.md section 19). Every header read of the confirmed grid must name the same transfer (session, modulation, inner code and frame count), or the capture is not located and is counted in the diagnostics (`ShortError.Disagreed`), so a single forged or falsely CRC-passing copy cannot make a decode lock onto another transfer (M7). A recording with a forged copy in every frame still fails to decode: a denial of service by whoever made the recording, never wrong output. A header claiming more grid cells than any encode writes is refused before any layout is built (section 5, "Grid cells"). Parameters derived from the stream length are recomputed and must match (FORMAT.md section 10). A decode locks onto the first valid session; frames from any other session are counted and ignored. A crafted recording can make a decode end in exit 5 (an agreed unsupported version, or an agreed grid over the grid-cell limit, DESIGN.md section 13) instead of exit 3 (not enough data); that carries no more than the refusal itself: nothing is written and nothing more is parsed |
| T3 | Soft-bit or shard floods exhaust memory or disk | The soft-bit store is capped and evicts. The shard store is a file whose size is fixed by the validated descriptor, and free disk space is checked before it is created |
| T4 | A decompression bomb | Decompression is streaming and stops at the archive length declared in the stream header. That length must not exceed `--max-size` or the free space on disk: the free space of the output folder (of its nearest existing parent while it does not exist) less 1 GiB, checked from the stream header before the passphrase is asked or anything is created (section 5, "Archive length"; M7) |
| T5 | An archive writes outside the output folder or replaces something it should not | The whole manifest is validated against the path rules (FORMAT.md section 12) before any file is written. Only regular files and directories are accepted. Files are written through a directory-rooted handle (`os.Root`) into a new staging folder inside the output folder, their hashes are checked, and only then are they moved into place. Existing files are not overwritten without `--overwrite`. Permission bits are limited to the low nine. Each file is placed with a hard link, which fails if anything has appeared at its path since the check, and a failed placement undoes everything placed so far. On file systems without hard links (FAT, exFAT, some network shares) qrvt instead checks that the path is free and then renames the file into it: something created at that path by another program in the moment between the check and the rename is replaced. It falls back only when the link fails because hard links are not supported (EPERM, EOPNOTSUPP or ENOTSUP on Linux and macOS; ERROR_INVALID_FUNCTION or ERROR_NOT_SUPPORTED on Windows); any other link error stops the extraction and undoes it. With `--overwrite`, a file is replaced only if it is a regular file and not another name for a file the same transfer has just written. The decode report (`--report`, `DecodeOptions.Report`) may not be inside the output folder, as written or through a symbolic link, nor an existing folder, nor an existing file without `--overwrite`: checked before the decode and again when it is written, by an exclusive create or, with `--overwrite`, a rename of a new file over the old, so it can replace neither a decoded file nor an existing one (M7; before, it was written over whatever was there after extraction; review 5, F3 and F4). The report's folder, the path as written up to its last separator, is resolved with symbolic links followed before any lexical cleaning, as the kernel resolves it (`link/..` is the parent of the link's target), compared with the output folder resolved the same way, and the report is created or renamed at that resolved path, so the path checked is the path written (`payload.ResolveBeside`, one helper for the command line's check and the root's check and write; the review of the CLI fix pull request, M1: before, `link/../name` was cleaned as written, and with `--overwrite` a link into the output folder let the rename replace a decoded file). `..` is not refused: `--report ../reports/run.json` works. A base name of `.` or `..`, or a path ending in a separator, is refused, and so is a path whose folder does not exist, before any decoding (the re-review's N1: before, root `Decode` wrote `missing/../r.json` as `r.json`). **Not covered:** links and `..` are resolved at the time of each check; a link changed between the check and the write, on the user's own machine, is out of scope |
| T6 | File names inject terminal escape sequences | Every string that originates in the input is stripped of control characters before it is printed, in the dashboard, plain and JSON renderers alike |
| T7 | A forged or altered transfer | An optional Ed25519 signature over the stream's header and body, checked before decryption and unpacking (section 6) |
| T8 | Corruption passes as success | The stream's SHA-256 is checked before anything else is done with it, and each file's SHA-256 is checked before it leaves staging. The outcome is correct files or an error, never quietly wrong files. Overconfident soft bits included (M7, `internal/pipeline` `TestOverconfidentSoftBits`, every soft bit at full confidence): a forged codeword that satisfies every parity check is refused by its CRC-32C, and one that also passes its CRC, with a wrong shard, by the stream hash, nothing written |
| T9 | A tampered release or dependency | Section 8 |
| T10 | A passphrase or private key leaks through the command line | Passphrases are read from a prompt or a file, never from an argument. Private key files are created with owner-only permissions, and `qrvt` warns when it reads one that is more widely readable |

### What a native ffmpeg changes

`--ffmpeg system` runs an external ffmpeg with no sandbox, so T1 is then defended only by that ffmpeg's
own robustness. The help text and user guide say so, and recommend it only for recordings the user made
themselves.

### What the HEVC fast path changes

The HEVC fast-path flag `--unsandboxed-hevc` is in the same trust class as `--ffmpeg system`. The help text,
the user guide and DESIGN.md section 13 say three things: it is for recordings the user made themselves,
it runs outside the sandbox, and its memory is not bounded against a crafted stream. The protections of
DESIGN.md section 12 (built without its hand-written assembly; exactly `Threads(1)`; 4:2:0 at 8 or 10 bits; at most 7680 x 4320; a buffer of at
most 6 pictures; a recover boundary per slice; fallback to the engine on error) reduce the risk. They do
not establish a bound. The copy instance's temporary directory may hold at most twice the input's size
plus 64 MiB (`video.FastPathCopySize`), checked once a second; beyond that the copy is cancelled and the
decode stops with an error naming the limit. The flag does not ship until the decoder can be built without
its hand-written assembly (DESIGN.md section 12).

**Known weakness A.** `gen2brain/h265` never checks a slice's reference picture set against the buffer
size its sequence parameter set declares (`sps_max_dec_pic_buffering_minus1`). For every reference the
set names that the buffer lacks, `generateUnavailable` (`hevc/dpb.go`) allocates a full-size grey
picture: up to 16 + 16 short-term and 32 long-term, about 6.5 GB at 7680 x 4320 or 1.6 GB at
3840 x 2160 (10 bits). A crafted stream can therefore exhaust memory on the fast path. For version 1
there is no patch, no vendored copy and no slice-header parser to prevent it; the fast path must never
be mistaken for safe.

## 5. Limits

Fixed by the format: grid at most 2,047 cells each way; at most 4,194,300 frames; at most 32,768 data and
32,768 parity shards per block.

Implementation defaults, each a named constant with a test that exceeds it:

| Limit | Default |
| --- | --- |
| Unpacked size (`--max-size`) | 16 GiB. No ratio limit is applied, because a legitimate sparse file compresses by more than any sensible ratio |
| Stream length | Free disk space less 1 GiB, and at most 64 GiB. The shard store checks the descriptor's stream length itself (`fec.Plan.StreamLen`, M7, review 3): before, it checked only the blocks and the data shards per block the length implies, which let a stream up to blocks x shard size bytes over 64 GiB through (2 MiB over with 192-byte shards; `TestStoreSizeStreamOverLimit`). No encode writes a stream over 64 GiB |
| Archive length (`payload.ReserveBytes`) | `--max-size`, and the free space of the output folder, or of its nearest existing parent while it does not exist, less 1 GiB (T4). Checked from the stream header after the `--max-size` check, before the passphrase is asked and before anything is created; beyond it the decode stops with the `LimitError` "free disk space", exit 5, whose guidance names the space needed and the space available. The length counts in full: the runs of zeros of a sparse file, which extraction leaves as holes, and the files `--overwrite` replaces, whose space is freed only once the transfer is in place, are not deducted; the check is up front, never while writing (designer's ruling, M7). Before M7 only the temporary folder's free space was checked, so a stream of a few kilobytes could write up to `--max-size` into the output folder (`TestArchiveBeyondFreeSpace`, `TestArchiveVersusOutputFreeSpace`, `TestOutputSpaceRule`) |
| Manifest (`--max-entries`) | 100,000 entries (`DefaultMaxEntries`) and 6,710,886 bytes (`DefaultMaxManifestBytes`, 64 MiB / 10). `--max-entries N` raises the entry limit to N and the size limit to N x 64 MiB / 1,000,000 bytes; the ceiling is the format limit, 1,000,000 entries and 64 MiB. The size limit usually binds before the entry limit: a manifest entry takes about 150 bytes plus its path, so about 40,000 typical entries fit at the defaults (the widest manifest measured at them, empty files with names of one to four characters, held 43,026). |
| Path depth | 64 components, a path rule of FORMAT.md section 12: a decoder refuses the whole transfer, an encoder refuses to encode and names every such path. Two reasons. On macOS, and partly on Windows, the time spent on each path component grows with the depth of the folder (the measurements under "Extraction work"), so a deep manifest within the size limits could keep extraction busy for hours. And a tree far deeper than operating-system shells handle is a nuisance payload in itself |
| scrypt work factor accepted (`ScryptWorkFactor`) | 18, which is 256 MiB of scrypt memory, and the factor the encoder writes. A higher factor in a received stream is refused before scrypt runs |
| zstd window accepted (`MaxZstdWindow`) | 8 MiB, the window the encoder uses; a frame asking for more, including a single-segment frame with a larger content size, is refused before its buffers are allocated |
| xz dictionary accepted (`XZDictCap`) | 8 MiB, the dictionary the encoder uses; a block asking for more is refused. qrvt parses the xz container itself (stream header, block headers, LZMA2 chunk headers, block padding and check, index, footer); the library's LZMA2 decoder sees only one block's chunks, one at a time, and is created with the dictionary of our own parse of the block header. The library never parses an xz block header, because its xz reader treats its dictionary setting as a minimum. Each chunk must be consumed exactly, so a chunk cannot hide bytes that another parser would read as a header. A body holds exactly one block (FORMAT.md section 12), so there is one LZMA2 decoder and one dictionary per body; a second block header is refused before anything is allocated for it. The library allocates for each properties change and state reset (literal tables of up to 24 KiB) and for each uncompressed chunk it reads (a 32 KiB copy buffer), so within the block: only the first chunk resets the dictionary; only the first LZMA chunk sets properties; a state reset comes only directly after uncompressed data and at most once per 32 KiB of it; consecutive uncompressed chunks are handed over together, up to 64 KiB; and a new run of uncompressed chunks starts at most once per 32 KiB of uncompressed data before it. **Live memory** while decoding: one dictionary (at most 8 MiB), one chunk (at most 64 KiB), one set of LZMA tables (at most 24 KiB) and fixed buffers. **Total allocation** for one body follows from these rules: the dictionary once; copy buffers and literal tables of at most about 3 bytes per byte of uncompressed-chunk data, plus 32 KiB; one chunk buffer per chunk, no larger than the chunk; and the library's fixed cost per LZMA chunk, which no rule limits, measured at about 200 bytes, or 20 bytes per input byte for chunks of 10 bytes, the smallest that hold data (`TestXZManyLZMAChunks`). Measured in the tests: under 1 MiB for a body refused before its block's data; the dictionary plus under 1 MiB for the review streams, refused at their second block, state reset or uncompressed run whatever their length (20,000 and 100,000 blocks; 1,000 and 200,000 state resets; 50,000 alternating runs; before these rules they allocated up to 785 GB, 2,960 MiB and 1,584 MiB); 12 MiB, 8 MiB of it the dictionary, for 500,000 consecutive one-byte uncompressed chunks (2 MB) in 36 ms. The fuzz target checks every input it tries against one dictionary plus 2 MiB plus 64 bytes per input byte |
| Extraction work | Bounded by the manifest limits and the 64-component path rule. **The folders created are at most the manifest's dir entries** (M7): every folder that holds an entry must be a dir entry with exactly the same bytes (FORMAT.md section 12), and extraction creates each folder under its bytes. Before M7 the rule compared paths after case folding, so a dir entry `A` admitted a file `a/x` and extraction created a folder `a` that no entry names (`SS` and `ß/x` on every platform); the folders then grew as files times depth. The worst case at the default limits, the chain below with each file's path spelling the chain in its own mix of cases, made extraction create 1,197,643 folders, 4,678 MiB of folder blocks on ext4, for 23,836 entries, in 2 min 18 s (`TestFoldersWorstCaseLong`, long, one run on the development machine before the fix); since the fix it is refused before anything is written, in under a second, with no folder created. The calls extraction makes to the operating system, and the path components in them, are linear in the number of folders and in files times depth; a test counts them, at depths within the rule and, below the path rules, at depth 1000. Folders are created and checked through their parent folder's handle; each file's path is resolved a few times. **Worst case at the default limits** (100,000 entries, 6,710,886 bytes; what a decode accepts without `--max-entries`). The manifest that maximises files times depth is a chain of 63 one-letter folders holding 23,773 empty files of 64 components, filling the default size limit; the entry limit does not bind. One extraction of it into a new folder, a single run on each CI runner (`BenchmarkExtractWorstCase`, nightly workflow run 43593004706, manual job `extraction-worst-case`; since M8 that job is a workflow of its own, `extraction-worst-case.yml`, started by hand only, with the same matrix and step); these are single measurements on shared runners, not bounds: ubuntu-24.04 2.5 s; ubuntu-24.04-arm 3.6 s; windows-2025 137 s; windows-11-arm 101 s; macos-26 35 s; macos-26-intel 88 s. The widest manifest at the defaults (43,026 empty files of one component) took 2.0 s, 2.5 s, 48 s, 45 s, 23 s and 65 s. **Worst case at the format limits**, which apply only with `--max-entries 1000000`: the same shape holds 237,274 empty files of 64 components and fills 64 MiB. Two single runs on each runner (runs 43519264222 and 43593004706), which show the variation between runs, up to a factor of 2.5 on ubuntu-24.04 and 1.2 on windows-2025: ubuntu-24.04 65 s and 26 s; ubuntu-24.04-arm 38 s and 37 s; windows-2025 1,179 s and 1,437 s; windows-11-arm 946 s and 998 s; macos-26 382 s and 353 s; macos-26-intel 600 s and 555 s. The widest manifest at the format limits (427,750 empty files of one component) took 46 and 22 s, 28 and 27 s, 384 and 478 s, 427 and 434 s, 403 and 337 s, and 548 and 621 s. On the slowest runner measured, windows-2025, a crafted transfer kept extraction busy for 137 s in its run at the defaults, and for 1,179 s and 1,437 s in its two runs with `--max-entries 1000000`. No memory figure is claimed for extraction beyond what section 9.5's resource test asserts. **Why the depth rule** (measured beyond what a decoder now accepts): 50 files beneath a chain of folders, extracted and then extracted again over itself, at depths 500 and 2000, took ubuntu-24.04 0.21 s and 1.3 s; ubuntu-24.04-arm 0.25 s and 1.3 s; windows-2025 7.4 s and 72 s; windows-11-arm 5.6 s and 67 s; macos-26 3.9 s and 78 s; macos-26-intel 4.7 s and 122 s. On Linux the time grows about linearly with depth; on Windows and macOS it grows 10 to 26 times for 4 times the depth, because resolving each component costs more in a deeper folder, so a deep manifest within the size limits could have kept extraction busy for hours. Progress is reported in every phase: entries checked, file bytes written, entries placed, folders finished. The operation can be cancelled while it checks the output folder, writes file data and places files: a cancelled extraction removes the staging folder and reverses everything it has placed. The last phase, which sets the modes and times of the folders it created after every file is in place, costs one change per folder and is not cancelled; a cancellation during it is ignored and the extraction succeeds |
| Soft-bit store | 256 MiB (`pipeline.MaxSoftBytes`), the summed soft bits and the per-frame records together (M3); beyond it the least confident soft bits go first, then the records of the frames seen least recently. The order is kept in two heaps updated as soft bits are added (PR B of M3 part 2): a capture at the full cap costs a few heap operations, 0.2 ms, where a rescan of everything held cost 489 ms (`TestEvictionLoopCost`, long run: 6,101 frames fill the cap, and 200 more captures at it stay within the test's time and heap thresholds; `TestEvictionWorkBounded` and `TestEvictionCycle` always). **A frame record is counted at a bound of the heap it holds** (M7, review 3): the record, its codewords' slice headers and done flags, each allocation rounded up to the Go allocator's size class, with Go's 8-byte malloc header for the slice headers, which hold pointers, when they are over 512 bytes, its map entry, and its entries in the two eviction heaps and the list of frames waiting for an attempt: 264 bytes at C = 2, where a record holds about 200, 944 at C = 29 (about 880 held) and 2,064 at C = 64 (about 1,990); across C = 2 to 2,048 a record holds 0.76 to 0.999 times its count (`TestRecordHeapCounted`, to be re-checked when the Go toolchain changes). Before, it was counted 96 + 25 C bytes, 146 at C = 2, and a store of records alone, which a hostile recording of many frames whose descriptor never decodes fills, held 1.37 times what it counted. **A codeword's soft bits are counted at their allocation's size class** (M7): one slice of its sent bits, which the Go allocator rounds up, 1,542 to 1,792 bytes with `normal` and 1,892 to 2,048 with inner code 1; before, the sent bits alone were counted, and a store of frames holding soft bits held 1.157 times what it counted, 0.998 times since (`TestSoftHeapCounted`). Noisy ordinary decodes may evict slightly earlier. **The store counts against the process's memory** (section 9.5), not against the vision workers' 640 MiB model below: a full store adds up to 256 MiB to the heap beside the grid stage (M7). **`calibrate read`** holds its summed soft bits within the same 256 MiB, its frame mappings counted in it as built, 4 bytes per bit position and 8 KiB each, never released before the end: at most 106.0 MiB of tables, for the plan of 8016 x 2592, 106.6 MiB as counted, at most half the cap; over the cap the frame seen longest ago is decoded first, which no real plan reaches; nothing is refused (M7, section 9.5) |
| LDPC iterations per codeword | 25 |
| Sessions tracked per decode | 1 |
| Vision workers per decode | As many as fit half of 640 MiB at about 6 x width x height bytes and 4 MiB each (the code's estimate: two captures of 16-bit planes; the memory model counts three, as measured at 8K, where the reader holds a worker's capture and its two spares, section 9.5; the code is unchanged) for the recording's probed capture size (6 at 3840 x 2160, 1 at 7680 x 4320), never more than the count asked for (by default the CPU count; an explicit count above the CPUs is honoured up to this limit), never fewer than one; a count asked for above it is reduced with the `WorkersReduced` warning (M3 part 2). Before, the CPU count: a 4K noise recording grew the heap by 836 MiB at 16 CPUs, about 50 MiB a worker. **What a worker keeps between captures** (M7, review 2) is not in that estimate, nor in the grid stage's gate: the geometries (layout and bit mapping) of the last two grids it located, and its detector's layouts of the last two grids it confirmed. For two grids at the grid-cell limit that is 79.6 MiB a worker, measured in modulations 3 and 4 (65.3 MiB in modulation 2, 50.9 MiB in 1), stated as at most 96 MiB (`TestWorkerGeometryCache`); a recording whose captures alternate between two such grids fills it in every worker. An ordinary decode, of one grid, keeps one geometry and one layout, about half that at the limit and a quarter of that at the 4K preset's grid. Counting the two-grid figure in the estimate would cut an ordinary 4K decode from 6 workers to 2, so it is stated here and counted in section 9.5's process figure instead, beyond the 640 MiB: about 480 MiB for the 6 workers of a 4K decode (6 x 79.6 MiB; at most 576 MiB as stated). It grows with the grids the capture admits (the 1.5-pixel gate), not only with the workers: at 1920 x 1080 grids up to 1,280 x 720 pass the gate, about 35 MiB a worker by the same measure, so about 560 MiB at 16 CPUs (arithmetic, not measured as a whole decode). **The budget assumes the engine decodes in its worker processes**, whose 512 MiB of linear memory is outside qrvt's heap. **The in-process engine** (M7): when a decode's engine job runs in qrvt's own process instead, each instance's 512 MiB reservation is in the Go heap. That happens for decoding only, and is never user-selectable: when the host program did not call `EngineWorker` (library embedders and test binaries), when `os.Executable` fails, or when a worker fails to start or dies before it is ready (section 9.3). The probe's instance and the decoding instance can then be live together: measured up to 1,541 MiB at once (1,027 to 1,541 MiB, median 1,054 MiB, two to three reservations), beside the decode's own memory and not counted in its budget or in section 9.5's figure |
| Grid cells (`pipeline.MaxDecodeGridCells`, `vision.MaxGridCells`) | 2,073,600 grid cells, GridX x GridY: the grid of the largest frame an encode can write, the video frame cap (7,680 x 4,320, either orientation) at the smallest cell of 4 pixels, 1,920 x 1,080; derived from the frame-cap constants, and a test fails if the encoder's cap and the constant drift apart. It is not a format limit (FORMAT.md allows up to 2,047 x 2,047): it refuses only what no encode writes. **Checked from the header alone**, before any layout or mesh is built for the grid: a quad whose header claims more is not confirmed, and the capture is refused as a refused header is, counted and never located or locked onto. When a decode, an inspect or a calibrate read ends short with those refusals agreed (at least 3 captures, half of those whose finders were found, headers naming at least two frame indices, no header read; the rule of an unsupported version), it ends in a `LimitError` "grid cells" naming the cells claimed and the limit, exit 5; the guidance says the recording is damaged or hostile and that no flag raises the limit. A recording that shows an ordinary transfer and some refused captures decodes as before. **Margins:** the `--resolution` presets at every cell and the calibration video at 1080p and 4K are at least 4 times inside it (4.0 times for the 4K preset at 4-pixel cells; section 11's 1440p row 9 times); the display-bitrate ceiling of condition 4 (DESIGN.md section 11), 1.39 times; the calibration video of a 6,400 x 3,600 monitor, 1.44 times; the encoder's own largest grid, exactly at it. **What it buys** (measured, M7's second pull request; 4 CPUs): the worst vision cost of an admitted capture falls from 25.9 s (2,047 x 1,393) to 13.6 s (the encoder's largest grid, at 4K), and the worst heap growth of six such captures from 1,976 MiB to 1,381 MiB. Without it, the 1.5-pixel gate alone admits far more at 4K: a 2,047 x 1,439 grid was located there (26.7 s a capture), and by code reading about 2,047 x 1,542 may be admitted; the limit now refuses every one of them. Encoder-maximum grids rendered natively at 6,400 x 3,600 and 7,680 x 4,320 were not located. Implemented: `vision.MaxGridCells` (checked in the detector's confirmation, before `layoutFor`), `pipeline.MaxDecodeGridCells` |
| Grid stage per decode | The rest of the 640 MiB, at least half: sampling, the tile equaliser with stripe cancellation and the soft bits of a capture are admitted by a gate at 600 bytes a data cell and 16 MiB (DESIGN.md section 19). The model was measured on the encoder's output in modulations 1 to 3, whose peak live memory is about equal at 4K and of which modulation 3 allocates most; modulation 4, Gray8, is not produced by the encoder and is unmeasured. The gate weighs each capture by its own grid, so fewer run at once as the grid grows and a grid change cannot raise it; a capture whose stage alone exceeds the budget takes all of it and runs alone. At 3840 x 2160 the 4K preset's grid runs one at a time. The grids a stage can hold are bounded by the grid-cell limit (row above). **What the process may reach** is section 9.5's stated limit, about 2.1 GiB of heap with a full store (measured with one grid, the vision workers' caches added by arithmetic); nothing is refused for memory (M7) |
| Engine progress (`EngineStallTimeout`) | 30 s. An engine instance (decoding, probing, or copying a stream for the HEVC fast path) that makes no progress for 30 s is cancelled, and the decode stops with an error naming the limit. Progress is a complete output frame with its timestamp when decoding (a frame trickled a byte at a time is not progress), input read through the counting `fs.FS` view when probing, and growth of the output file when copying. Encoding and `Concat` are not covered: they run in qrvt's own process with close-on-cancel off and have no forced stop (T1). Time an instance spends waiting on qrvt (a full output pipe, an empty input pipe, a turn to run, the module's first compilation) is not a stall, except while qrvt is itself waiting on that instance for a frame's timestamp, a wait that also ends after 30 s. Ticks once a second, so a stall is cancelled 30-31 s after the last progress. **How fast the instance then stops, as measured** (not a bound): on the default path the watchdog stops a worker by killing its process, and the measured stop after cancellation was at most 0.46 s on the macos-26-intel runner (PR #20's measurements). On the fallback path (an instance in qrvt's own process, with close-on-cancel) the watchdog cancelled on time in every measured run, but on an oversubscribed 4-vCPU runner (macos-26-intel, run 43664922106) one instance returned 8.4 s after its cancellation, almost all of it before the guest reached its next check; the cause is not established, and no stop time after cancellation is claimed for that path. A time-bound error says how long its instance took to stop, in parts for the fallback path. A decoding or probing instance runs in a worker process, which the watchdog kills. The stall clock starts when the instance's 512 MiB of linear memory has been reserved, on both paths: the worker's start, its loading and compiling of the engine and the reservation are not counted (`EngineLoadLimit`, below, bounds that phase), nor, in qrvt's own process, the reservation after the instance's turn. Reserving the memory happens before any guest code runs, so no recording can slow it, but under memory pressure it can take as long as the limit: on macos-26-intel two reservations in the test process took 30 s and both instances were stopped as stalls (CI run 43693218308; reproduced locally with parallel reservations under a memory limit, and gone with the reservation counted as loading). A worker reports its reservation in a progress message sent by the goroutine that made it, before any guest code runs: a periodic report cannot be relied on, because once an unguarded guest spins, a garbage collection the 512 MiB reservation started stops every other goroutine of the worker (T1; CI run 43704037510, `TestWorkerReservedSpin`). That time is the worker's word, so qrvt never takes it as later than the message's arrival. In qrvt's own process (encoding, `Concat`, and the fallback when no worker can be started) at most GOMAXPROCS - 1 instances run at once (`video.EngineInstances()`, at least one). The cap was first justified by saying that compiled Wasm cannot be preempted; that is not so with `WithCloseOnContextDone(true)`, under which every loop back-edge of the compiled code returns to Go for its check, where the scheduler can preempt it. Without the cap the watchdog still stops every instance, but uncapped, stops were up to 8 times late on a CI runner: on macos-26-intel, GOMAXPROCS + 1 spinning instances took 16.8 s against a 2 s limit, while with the cap they stayed within its bound (on a 16-thread development machine GOMAXPROCS + 2 uncapped instances were stopped on time). The cap therefore stays as a real defence (`TestWatchdogUnderLoad` asserts, in the capped case, that each instance is cancelled at most 5 s after its memory reservation plus the limit, with or without the race detector, and that every one stops; it logs the time from each turn to its reservation and how long each took to return after its cancellation, and logs the uncapped case. The time from the turn to the reservation is bounded separately by `video.EngineLoadLimit` (10 minutes): `TestReservationLoadLimit` asserts that an instance still reserving when the limit runs out is cancelled with that limit's error and its slot is released. A hostile file cannot stretch that phase, because no guest code runs and no input is read before the reservation. The test counted from the turn until main's push run at df8e9b5 (CI run 44400775718) failed it on macos-26-intel at 6.0 s against 5 s, where the reservation is inferred to have taken 5 to 6 s; DESIGN.md section 19). Waiting for a turn has no limit but the command's context, so a caller that keeps that many decoders open without reading them waits for ever (`TestHoldAndWait`); on that in-process path qrvt's own decoding workers never hold more decoders open than the cap without reading them (DESIGN.md section 8). Worker processes are capped as well, at `video.WorkerProcesses()` (the CPU count, reduced to fit memory, DESIGN.md section 8), and a job waiting for a turn is not stalled; under that cap the same hazard holds. PR #15 said "worker processes are not capped"; that is withdrawn, since uncapped workers can oversubscribe the CPUs. It was prompted by a probe of a small clip that exceeded the then 15 s `EngineProbeTime` on the 4-vCPU macos-26-intel runner (CI run 43629256993); the cause is believed to be CPU starvation, not shown. The cap limits starvation from qrvt's own workers only, and a capped run still recorded a 13 s probe, so the probe bound was raised to 60 s (Probe row below). The margin: with close-on-cancel on, the engine decodes 4K HEVC at about 0.28 frames per second (about 3.6 s per frame, spike S1 section 10), so 30 s is about 8 times a 4K frame and, at four times the pixels, about 2 times an 8K frame; without close-on-cancel (about 0.3 s per 4K frame) it would be about 100 times. The worker processes of PR #15 run the engine in a child process with close-on-cancel off, removing it from the default path. This bounds stalls only, not total decode time; `MaxDecodedPixelsPerInputByte` bounds the work a file can demand. Every frame is progress, however small, so a file of many tiny frames never stalls; since M7 each frame counts a fixed 16,384 besides its pixels against that limit (its row below), which bounds such a file by its size. Implemented: `video.EngineStallTimeout` |
| Engine load (`EngineLoadLimit`) | 10 minutes for an instance's load phase: from starting a worker process, or from an in-process instance's turn, until its 512 MiB of linear memory has been reserved. That phase is not a stall: a first compilation of the engine on a slow machine can take longer than 30 s (it did on the macos-26-intel runner under the race detector, with several compiling at once), starting a process on a loaded runner took over a second (windows-2025), and reserving the memory under memory pressure took 30 s (macos-26-intel, CI run 43693218308). A worker that has not reported the reservation by then is killed, an in-process instance is cancelled, and the job stops with an error naming the limit. The worker's ready message and the reservation both come before any guest code runs, so a recording cannot withhold them. Compiling in qrvt's own process (encoding, `Concat`, the fallback) is not a stall either and has no limit but the command's context; since M7 a caller whose context ends stops waiting for it at once, and the compilation runs on, outside the engines' lock, for the next caller (`TestLoadEngineCancel`: under 1 ms, asserted within 1 s). **Cancellation before the first frame** (M7; measured, not a bound, by `TestMeasureCancelBeforeFrames` on the development machine: "under load" is 4 or 2 CPUs pinned, the race detector on and four goroutines allocating 64 MiB buffers alongside, 30 cancellations per path; "unloaded" is 4 CPUs pinned without the race detector, 15 per path). A decode in a worker process returns within about 1 s of its cancellation, which kills the worker: about 10 ms unloaded, 774 ms worst on 4 CPUs and 967 ms on 2 under that load. An instance in qrvt's own process (the fallback, encoding, `Concat`) cancelled while it reserves its 512 MiB and sets up its module returns only when they finish: about 0.7 s worst unloaded, 1.28 s worst on 4 CPUs and 3.68 s on 2 under that load; formally that phase is bounded by this limit. No guest code runs and no input is read in that window, so a recording cannot lengthen it. Cancelled after it, an instance returned within 0.9 s (737 ms and 871 ms worst under that load). A caller whose context has already ended starts no instance and no worker (`TestExecCancelledStartsNoInstance`, `TestWorkerCancelledStartsNoProcess`). An instance whose module declared no memory would never reserve any and would be bounded by this limit instead of the watchdog; the engine always declares one. Tests: `TestWorkerLoadLimit` (limit shortened to 2 s, a worker that never sends the ready message), `TestWorkerReservationLoadLimit` and `TestReservationLoadLimit` (a worker that is ready but never reports its reservation, an in-process reservation delayed past the shortened limit: each stopped by this limit, not as a stall), `TestWorkerReservationNotStall` and `TestReservationNotStall` (a reservation slower than the stall limit is not a stall, and the stall is counted from it), `TestWorkerFutureReservation` (a worker claiming a reservation a day ahead is still stopped as a stall on time). Implemented: `video.EngineLoadLimit` |
| Probe (`EngineProbeTime`, `MaxProbeReads`) | 60 s of running time, not counting time waiting for a turn or for the engine to load, and at most 4 times the file's size plus 16 MiB read through the counting view, both checked once a second; beyond either the probe is cancelled with an error naming the limit. **What the time bound is.** The primary controls on a hostile probe are the format whitelist (T1), which refuses at once the 110-byte HLS playlist that held ffprobe for more than 8 minutes, the read bound, and the 30 s stall watchdog; the time bound is a backstop behind them. **How it is sized.** Probes take 0.05-0.3 s unloaded: measured on the development machine, five runs each, the largest committed test clip and two 4K phone recordings (712 MB and 1.05 GB) took a median of 0.27-0.29 s through a worker (most of it the worker's start) and 0.01-0.05 s in process with close-on-cancel; earlier, the test clips, the four S1 pattern files and the six S2 recordings (up to 2.6 GB; MP4, MOV, Matroska and MPEG-TS) took at most 1.2 s and read at most 1.07 times the file's size. Under load it is different: one capped CI run on macos-26-intel recorded a probe of 13 s of running time under the full test load (run 43633299696), and before the cap a probe exceeded the then 15 s (run 43629256993). Running time is counted in whole watchdog ticks of 1 s in which the instance is not waiting at the tick: it can over-count by at most one tick, when the instance stops waiting during a tick, and otherwise only under-counts, so at least 12 of those 13 seconds really elapsed. The cause is believed to be CPU starvation on a 4-vCPU runner; the worker cap (DESIGN.md section 8) limits starvation from qrvt's own workers only, and the 13 s run had it. So the bound is about four times the worst seen. **What it costs.** A hostile file that stays inside the read bound and keeps reading can hold one worker for up to 60 s a probe. A recording is probed twice, once when the decode scans it and again when its decoder starts, so its probes can hold a worker for up to 120 s in all, and read up to twice the read bound (M7, review suspicion R1 S1; a cache of the first probe is on M8's performance list, DESIGN.md section 19). A native ffmpeg's reads are not counted; its probe has the time bound only. Builds with the race detector use the same bound: their tests used four times the old 15 s, which is 60 s. Implemented: `video.EngineProbeTime`, `video.MaxProbeReads` |
| Input opens per instance (`MaxInputOpens`) | 16. Each time an engine instance opens its input through the read-only view, the view opens a new host file descriptor; beyond 16 opens in one instance the view refuses the open as a missing file, so the job fails as for an unreadable input. By code reading ffmpeg opens its input once per job, and the containers qrvt reads reference no other file (MP4 data references are off by default); every probe and decode in `internal/video`'s tests runs within the bound, so no recording is expected to reach it. It bounds the descriptors a guest could hold in a worker or, on the in-process fallback, in qrvt's own process (M7, review suspicion R1 S2). Closing a file does not give an open back. Implemented: `video.MaxInputOpens`; `TestInputOpens` |
| Decoded pixels per input byte (`MaxDecodedPixelsPerInputByte`) | 10,000. Checked first from the probe (frame count x frame size against the file size), so a hostile file is refused before decoding starts, and enforced again while decoding (pixels decoded so far against the file size), in case the probe was lied to. Exceeding it stops the decode with an error naming the limit. Measured in spike S1: 27.5 (1080p30 H.264 clip at 18 Mbit/s), 75.4 and 75.5 (4K60 HEVC clips at 53 Mbit/s), and 16.6-20.6 for the four S2 pattern files; a real 4K60 HEVC recording at 53 Mbit/s is about 75 and 1080p30 at 8 Mbit/s about 60, so the limit leaves more than 100 times headroom; the six S2 phone recordings measure 12-41 (S1 section 12). That headroom applies to recordings that mostly show the code: a recording that is mostly something else (a long static scene, the phone lying face down) compresses far better and can exceed the limit; the error gives the measured ratio and the limit and says that trimming the recording to the part that shows the code fixes a legitimate file. No flag raises it. The frame count comes from the container's frame count, else from its duration times the frame rate; a file that states neither is checked only while decoding. A stated value too large to use counts as the most work it can state, not as a value left unstated (M7, review finding R1 F2; before, each skipped the check from the probe): a frame count of 2^40 or more, or, with no usable count, a duration over 10^9 s, promises unbounded work and is refused from the probe ("exceeded: unbounded"); a frame rate over 1,000 a second, with no usable count or rate, counts the duration at 1,000 frames a second. A file that states usable values is checked as before. The bound is proportional to file size: at the limit one megabyte may demand 10^10 decoded pixels, about 1,200 4K frames, or about 5 instance-minutes at the engine's 4K HEVC speed. **Each frame counts its pixels plus 16,384 (`video.FrameWorkPixels`; M7, review finding M3)**, in all four checks: from the probe, while decoding (engine and HEVC fast path) and in the worker's own output bound. A frame's cost does not shrink with the frame: measured on the development machine, H.264 through the embedded engine in a worker, best of three, a frame costs about 57 µs whatever its size (57 µs at 2 x 2, 74 µs at 16 x 16) plus 44 to 47 ns a pixel (96 ms at 1920 x 1080), so a fixed part of about 1,250 pixels; 16,384 is about 13 times that, as margin for HEVC (not measured), other containers and slower machines. Before, a 101,690-byte MP4 whose sample table repeated one chunk of 1,000 frames of 2 x 2 10,000 times passed both checks at 393 pixels a byte and decoded at about 56 µs a frame, about 9 minutes, 18 times the figure above; it now counts 1.6 million a byte and is refused from the probe (`TestTinyFrameWork`). The term adds at most 4.1% to a frame of any `--resolution` preset (848 x 480 and above) and 7.1% at 640 x 360, so the recordings measured stay over 100 times inside the limit (`TestPresetFrameWork`, `TestFrameWorkOrdinary`; `TestFrameWork` and, with the fast-path tag, `TestFastPathFrameWork` check the four places). Packets that cost work but yield no frame are not counted; sample-table aliasing exists only in MP4 and MOV, whose stated sample count the probe checks, and the other containers need bytes for each packet. Decoding passes `-fps_mode passthrough`, so ffmpeg never duplicates frames to fill gaps in a file's timestamps. Implemented: `video.MaxDecodedPixelsPerInputByte`; the skip-picture file of section 9.5 measures 139,000 |
| Engine memory per instance | 512 MiB of linear memory, decoding and encoding, reserved up front (the reservation is the ceiling). Spike S1 measured at most 252 MB in use; process memory reached 920 MB per instance when the whole reservation became resident, and a 1 GiB reservation raised that to 1,434 MB. Beside it, a decoder reads frames straight into the caller's planes through a 256 KiB buffer; at the capture limit (7,680 x 4,320, 4:2:0, 16-bit samples for 8 and 10 bits alike) the caller's frame is 99.5 MB, so a decoder at that limit holds about 640 MB with the reservation, and about 1,020 MB with the worst-case 920 MB above, which fits the worker process's own bound of section 9.5, 1 GiB (1,074 MB), with about 54 MB to spare; qrvt's own process is another matter (section 9.5). Until the review of PR #9 the capture limit was 8,192 x 8,192 and the decoder also kept a frame-sized pipe buffer: 402 MB in 10 bits, about 1.3 GB in the worst case |
| Capture size accepted from the engine or the HEVC decoder | 8K UHD in either orientation: the longer side at most 7,680 and the shorter side at most 4,320 pixels (`video.MaxCaptureLongSide`, `video.MaxCaptureShortSide`; some cameras code portrait recordings as 4,320 x 7,680 instead of tagging a rotation). It matches the fast path's limit and is above the largest phone recording. Checked from the probe before anything is allocated, and by the fast path's parameter-set check; every decoded frame must then have the probed size, and a change of size mid-stream stops the decode (ffmpeg would otherwise scale it silently, hiding the decoding work). The decode sizes its vision workers and grid stage from a probe of its own, and the decoder then opens the recording again and probes it anew: since M7 (review A) a decoder that describes the recording otherwise than that first probe (size or bit depth), and any capture not of the first probe's size, is refused (`video.ErrInvalidVideo`, "the recording changed between its probe and its decoding", exit 1), so a recording that changes between the two opens, a file on a share the attacker serves or one still being written, is never decoded with the budget of a smaller one (`TestRecordingChangedAfterProbe`); an ordinary recording reads the same at both; an odd width or height is refused from the probe (`video.ErrUnsupported`), since the 4:2:0 chroma planes of such a picture would be mis-framed |
| HEVC fast path (opt-in only) | Exactly `Threads(1)`. Before decoding, every sequence parameter set is checked, and the slice goes to the engine unless it is 4:2:0 at 8 or 10 bits, at most 7680 x 4320 luma samples (also set as `FrameSizeLimit`), with `sps_max_dec_pic_buffering_minus1[i] + 1 <= 6` for every sub-layer i, and every one declares the probed bit depth. That check holds a declared size to these limits only; it does not compare it with the probed size. The probed size, chroma format and bit depth are enforced on each picture the decoder returns: at the first picture that differs, the rest of the slice goes to the engine. These reduce risk; they do not bound memory (known weakness A). No byte bound is claimed |
| HEVC fast path (opt-in only): copy size | Twice the input file's size plus 64 MiB for the copy instance's temporary directory (`video.FastPathCopySize`), checked once a second; beyond it the copy is cancelled and the decode stops with an error naming the limit. A legitimate copy is smaller than the input, plus about 70 bytes of timestamps per picture |
| HEVC fast path (opt-in only): decode time | 10 s per picture, counted from its first slice (`video.FastPathPictureTime`). The decoder cannot be cancelled, so at the first picture that exceeds the limit the whole decode stops with an error naming the limit; no abandoned decoder is left running while work continues. Does not apply to the default path |

The table's figures are read back from this section and compared with the code, so that neither can
change without the other: the exported limits by the root package's `TestLimitsDocumented`, and, in
their own packages, the path depth (`TestPathDepthDocumented`), the vision workers' and the grid
stage's memory model (`TestMemoryModelDocumented`), the vision workers' cache and what is derived from
it here and in section 9.5 (`TestWorkerCacheDocumented`), and the HEVC fast path's limits
(`TestFastPathLimitsDocumented`, under the `unsandboxedhevc` tag) (M8).

A decode that reaches a limit stops with an error that names the limit and, where one exists, the flag
that raises it. Two limits have a flag in version 1: the unpacked size (`--max-size`) and the manifest
(`--max-entries`, up to 1,000,000 entries and 64 MiB). Every limit is a `LimitError` of the root
package and exits 5, the video engine's included (M7; before, an engine limit reached the command
line as the engine's own error and exited 1 with no guidance; review 5, F2): the engine's error is
wrapped, its message and advice kept, and the guidance says that no flag raises it and the input is
unusual, damaged or hostile, adding for the limits on time (`EngineStallTimeout`, `EngineProbeTime`,
`EngineLoadLimit`) "or the computer was too busy to run the video engine". An error from a limit on time
(`EngineStallTimeout`, `EngineProbeTime`, `EngineLoadLimit`) also says where the instance's time
went: wall time, start to ready, in a worker ready to memory reserved and ready to input opened,
ready to first read, the input's reads and bytes, time since the last progress, after the watchdog's
cancellation how long the instance took to stop (for an in-process instance in three parts: until
the guest reached a check, the module's close, and the return from the run call), and the worker
processes and in-process instances running. It is sanitised like other engine text. On the normal
path it costs, per instance, one memory-allocator wrapper and one close notifier (three small
allocations, 112 bytes, about 40 ns to set up) and seven timestamps (the run's start, readiness, the
memory reserved, the input opened, the module beginning to close, its memory freed and the run
call's return; each a `time.Now`, 0.6-1.3 µs for all seven under load, S1 section 14.2); per read of
the input, two atomic additions (about 8 ns, a timestamp and a compare-and-swap added on the first);
and, from each worker, a progress message (48-byte payload) every 200 ms while its counts change,
about 0.4 µs for the worker to build and send, so at most about 2.5 µs a second (the parent's
handling was not timed separately); before, only probes sent progress messages. Measured on the S1
development machine (spike S1 section 14.2); decoding `hevc8.mp4` in process took a median 579 ms
with the allocator wrapper and close notifier and 605 ms without them, 15 runs each, within
run-to-run noise. A worker's figures in it are the worker's word (its progress message), clamped by
the parent.

## 6. Sender authenticity

- `qrvt keygen -o name` writes an Ed25519 key pair: `name.key` (owner-readable only) and `name.pub`.
  Keys are one line of text: `qrvt-private-key-v1:<base64 of the 32-byte seed>` and
  `qrvt-public-key-v1:<base64 of the 32-byte key>`. A key's fingerprint is the first 16 hexadecimal
  digits of its public key's SHA-256. The base64 is standard, padded and canonical; one trailing line
  ending (LF or CRLF) is accepted and nothing else; a key file over 4 KiB is refused. The command line
  applies the same rule, with the same parser, to `--sign-key` and to a `--verify-key` file: other white
  space, a lone CR or a second line ending is a usage error (M7; before, it read only the first 4 KiB
  and trimmed all surrounding white space; review 5, F1). A key line given as the `--verify-key` value
  itself, not a file, may have white space around it on the command line, which is removed. `keygen`
  never replaces an existing file. Reading a private key file whose permissions give any access to group or
  others (any of the bits 0o077) produces a warning; on Windows, where access is governed by ACLs, no
  check is made.
- `encode --sign-key name.key` appends the public key and a signature to the stream (FORMAT.md section 12).
- `decode` behaves as follows:

| Transfer | `--verify-key` | Result |
| --- | --- | --- |
| Unsigned | not given | Proceeds; the summary says "unsigned" |
| Signed, signature valid | not given | Proceeds; the summary shows the fingerprint and says it was not checked against a trusted key |
| Signed, signature invalid | given or not | Fails before decryption and unpacking |
| Signed, signature valid, by one of the keys given | given | Proceeds; the summary says "verified" |
| Unsigned, or signed by any other key | given | Fails before decryption and unpacking |

Giving `--verify-key` is what turns enforcement on. There is deliberately no mode that checks a signature
when one is present but accepts its absence: an attacker would simply leave the signature out.

What a verified signature proves: the holder of that private key produced exactly this stream. What it
does not prove: that the video is recent. A recording of an old signed video verifies again.

The signature is over ciphertext when the transfer is encrypted, so it can be checked without the
passphrase. The signer's public key is visible to anyone who films the screen.

## 7. Confidentiality

With `--encrypt`, the body is encrypted in the age format under a key derived from the passphrase with
scrypt. Someone else filming the screen obtains only ciphertext, and its secrecy is as strong as the
passphrase. age authenticates its ciphertext, so tampering is also detected at decryption. Without
`--encrypt`, anyone who films the screen can decode the files.

## 8. Supply chain

- Dependencies are pinned in `go.mod` with checksums in `go.sum`; the embedded ffmpeg module is pinned
  by version and its WebAssembly binary by SHA-256, checked in a test.
- Every pull request runs `govulncheck` (the pinned version, from `tools/dev`), CodeQL and a
  licence-compatibility check.
- CI actions are pinned by commit hash, and job container and service images by sha256 digest.
  No workflow installs a tool at @latest, by a run line or by an action known to do so
  (goreleaser-action only with an exact `version`, though no workflow uses it since M8); no run
  line uses `go install`, `go run` or `go get` at anything other than an exact vX.Y.Z or a
  pseudo-version, nor installs a package by apt without an exact version, also when a line
  continuation or a folded scalar splits the command. Workflows declare the least token
  permissions they need, with no blanket `read-all` or `write-all` at the top or in a job; never
  run on `pull_request_target`; and never expose secrets to pull requests from forks: no workflow
  runs on `workflow_run`, `issue_comment`, `issues`, `discussion`, `discussion_comment`, `fork` or
  `watch`, which run with the repository's secrets on an event any user, or a fork's pull request
  run, can cause. No step's `if` reads an env variable that only the step's own env defines,
  which it would always see empty (M8: release.yml's osslsigncode step read one, and would, as
  far as GitHub documents the evaluation order, have seen it empty; not observed). No run script
  holds a `${{ }}` expression, which GitHub writes into the script's text before the shell reads
  it, a comment line included; values such as a tag name reach scripts through `env` (M8; no
  workflow held one when the rule was added). A job's permissions may narrow the workflow's
  top-level ones but grant no scope beyond them unless the policy's list names that workflow,
  job and scope with a reason (M8; the ten grants the release, Pages and CodeQL jobs need are
  listed). All of this is checked by the workflow policy
  (`go run ./tools/dev check-workflows`, and in every `go test ./...`). It is a line-based check
  of workflows written by hand in this repository's style, not a YAML parser.
- The release job installs osslsigncode, which signs with the Authenticode certificate, from a
  pinned Ubuntu package downloaded and checked against its SHA-256, not from the runner's apt,
  and only when Windows signing is on; the install step itself receives no secret.
- The developer tools pinned in `tools/dev` (golangci-lint, GoReleaser, syft, cosign, actionlint,
  shellcheck, go-licenses, govulncheck) are used only as installed by `install-tools`: a release
  archive or binary checked against its pinned SHA-256, or a `go install` at the pinned version,
  with the installed binary's SHA-256 recorded beside it and checked at each use. A binary on
  PATH that merely reports the pinned version is not used. cosign is a release tool, installed
  only when `-only` names it; its 3.1.4 pins match cosign's published `cosign_checksums.txt`,
  fetched and compared on 2026-12-09, and windows/arm64 uses the amd64 `.exe` (whether a
  windows-arm64 binary exists was not checked). A checksum not yet recorded is the placeholder
  `TO-BE-PINNED`: `install-tools` will not download under it, and the release refuses to run
  while one remains.
- The release workflow installs GoReleaser, syft and cosign that way (M8, R6 F12): no action
  downloads them (it used goreleaser-action and cosign-installer, whose downloads nothing in the
  workflow checked), and `go run ./tools/dev release` runs GoReleaser only from the stamped copy,
  with the stamped syft and cosign first on PATH.
- release-please's token is exactly `${{ secrets.RELEASE_PLEASE_TOKEN }}` (M8, R6 F11); it no
  longer falls back to the workflow's default token, whose tag would start no workflow, and its
  job's first step fails with an `::error::` when the token is not set. One path starts a
  release: a pushed `v*` tag, whether release-please pushed it with that token or someone pushed
  it by hand. release.yml runs on that push and on nothing else; each job checks out the tag by its
  full `refs/tags/` ref, and the check that the tag is on main reads the tag's commit.
  release-please tags `v<version>` with no component prefix (`include-component-in-tag: false`).
  Whether release-please runs at all is still the owner's `RELEASE_PLEASE_ENABLED` variable; the
  `release` environment's protection and the `v*` tag ruleset are the owner's too, and this
  change makes neither.
- Nothing is released until the tag's commit has passed CI (M8, RA): release.yml's `verify` job,
  which the publishing job needs, has read-only permissions and no secret. It refuses a tag that
  is not `v<major>.<minor>.<patch>` with an optional pre-release suffix (`go run ./tools/dev
  check-tag`); requires the latest attempt of the commit's `ci result` check run, as made by
  GitHub Actions (app `github-actions`), to have concluded `success`, and nothing else, neither
  `neutral` nor `skipped` (`ci-result`, waiting while CI on the same push is still running);
  refuses while any pin is still `TO-BE-PINNED` (`check-pins`, over the tool checksums and the
  embedded ffmpeg's source pins once they exist); and runs the tests with the release build's
  tags. After GoReleaser, `go run ./tools/dev check-dist dist` checks the release's own files as
  the snapshot's are, and that the release notes' footer carries the written offer of the
  engine's source; it runs after publication, so a failure fails the release workflow but does
  not withdraw the release. GoReleaser appends that footer to release-please's notes, so after a re-run,
  remove the repeated offer paragraph from the release notes by hand.
- Releases carry checksums, a keyless cosign signature, an SBOM and build provenance; macOS binaries are
  notarised and Windows binaries signed when the certificates are configured. Each channel's
  secrets are all or none (M8): the release workflow's first signing step, `go run ./tools/dev
  signing-mode`, turns Windows signing on only with both of its secrets and macOS signing only
  with all five of its, and fails the release on a partial set, naming the missing secrets and
  never a value; later steps and GoReleaser (`SIGN_WINDOWS`, `SIGN_MACOS`) read its outputs.
- **The Homebrew cask's quarantine hook** (the owner's decision of 2026-12-11). The cask that
  GoReleaser writes to the owner's tap, `platten/homebrew-cask`, has a post-install step that, on
  macOS only, runs `/usr/bin/xattr -dr com.apple.quarantine` on the installed qrvt binary and on
  nothing else. The step uses Homebrew's own postflight step calls, `on_macos` and `run` with
  literal arguments and `must_succeed: false` (xattr exits non-zero when the attribute is absent,
  which must not abort the install), not arbitrary Ruby, which that stanza does not take. The macOS
  builds are not yet signed or notarised, so Gatekeeper would otherwise block the binary. Removing
  the attribute skips Gatekeeper's assessment of qrvt, so on macOS the binary's integrity then
  rests on the cask's sha256, the release checksums and the cosign signature. Once the
  macOS builds are signed and notarised, the hook is removed: `TestGoreleaserCaskQuarantineHook` in
  `tools/dev` checks the hook's exact form while macOS signing can be off, and fails, asking for the
  hook's removal, once notarisation is mandatory. The hook's syntax is checked against Homebrew's
  documentation and GoReleaser's own golden test, but the cask has not been installed with brew on
  a Mac: whether brew accepts and runs the `postflight_steps` step at all (including
  `must_succeed:`), and whether its sandbox lets xattr change the staged binary, is unverified until
  the owner tries the first published cask. If brew does not accept the stanza,
  `brew install --cask qrvt` fails on every platform, Linux included, until the cask is fixed.
- **Who signs a release** (M8, R6 F13). The cosign signature is keyless: its certificate names
  the workflow that signed and the ref it ran from, issued to GitHub Actions' OIDC identity. Only
  release.yml signs, and only for a pushed tag, so the identity has one form, release.yml at that
  tag: `https://github.com/platten/qrvideotransfer/.github/workflows/release.yml@refs/tags/v1.2.3`
  for `v1.2.3`. Until v1.0.0-rc.1 this identity was marked expected; to be confirmed against the
  certificate of the first release or dry run. It is now confirmed on v1.0.0-rc.1 (2026-12-11):
  the certificate in its `checksums.txt.sigstore.json` names
  `https://github.com/platten/qrvideotransfer/.github/workflows/release.yml@refs/tags/v1.0.0-rc.1`,
  issued by `sigstore-intermediate` (O=sigstore.dev).

  Check the checksum file's signature, then the files against the checksum file:

  ```
  cosign verify-blob --bundle checksums.txt.sigstore.json --certificate-identity-regexp '^https://github\.com/platten/qrvideotransfer/\.github/workflows/release\.yml@refs/tags/v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]*[0-9A-Za-z])?$' --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt
  sha256sum --ignore-missing -c checksums.txt
  ```

  The build provenance of any file listed in the checksum file is checked with
  `gh attestation verify <file> --repo platten/qrvideotransfer`.

  The Apple Developer ID that signs and notarises the macOS binaries, and the Authenticode
  certificate that signs the Windows binaries, are to be named by the owner. Until their
  certificates are configured, those binaries are unsigned, and only the cosign signature and
  the provenance above cover them.
  <!-- OWNER: name the Apple Developer ID Application identity (team name and team ID) here. -->
  <!-- OWNER: name the Authenticode certificate's subject and issuer here. -->
  <!-- OWNER: name the release environment's protection and the v* tag ruleset here once set. -->
- The script that rebuilds the embedded ffmpeg from source is `tools/ffmpreg/build.sh` (milestone
  M8). It builds go-ffmpreg v0.6.22's library set with its vendored build scripts and unchanged
  `ffmpeg.patch`, changed only where a pin replaces an unpinned input: `tools/ffmpreg/pins` names
  the `wasi-sdk-33` base image by digest, the binaryen, LAME and opus-model downloads by SHA-256,
  and ffmpeg n5.1.10, x264 (upstream clones master unpinned; the pin is the head of its stable
  branch, since the x264 revision of go-ffmpreg's own module could not be determined), zlib, libpng,
  libwebp, opus, libvpx and aom by commit. opus's `autogen.sh` downloads a DNN model, so the model
  is pinned at the SHA-256 opus names (it matched on its first fetch) and put in place before
  `autogen.sh` runs; `build_opus.sh` enables none of DRED, deep PLC or OSCE, so it is probably not
  linked. No script in the build container calls wget, curl or git, and every step after the
  package install has no network; the build tools the container installs by apt are not pinned.
  `ffmpeg.patch` is applied with `patch`; the build fails unless it applies completely, and the
  first builds (2026-12-10) applied it. Every input is pinned. The base image is pinned by the digest of
  its linux/amd64 manifest, resolved on 2026-12-10 from the multi-platform index, so `build.sh`
  builds with `--platform linux/amd64` and an arm64 host builds under emulation. The git inputs are pinned by
  commit as read from the upstream repositories on 2026-12-09, and the x264 pin is its stable
  branch's head on that day.

  `fetch-sources.sh` fetches every source, checks it and builds nothing. A git input is fetched
  into a temporary clone, its commit checked (a tag must still name it), and written as a plain
  archive (`git archive` of the commit, no `.git`), with the project's own version file added
  from the pinned version (opus's `package_version`, ffmpeg's `VERSION`); its pin is the SHA-256
  of the uncompressed tar stream, beside the git version that recorded it. The trust order: a
  fresh fetch is anchored on the commit id, which git verifies; the tar hash lets an existing
  archive or bundle be re-checked without running git, which is never run in it; a different
  git that writes a different tar fails closed, naming both versions, and the pins are then
  re-derived with `-r` after confirming the commit. Releases carry no source bundle; it is hosted
  once per engine version (below, "The hosted bundle"). Besides it,
  NOTICE, which is in every archive and package, and each release's notes carry a written offer of
  the module's complete corresponding source for at least three years from the release, requested
  through the repository's issue tracker. `check-dist` runs after GoReleaser has published, so it
  cannot refuse a release: it fails the release workflow when an archive's NOTICE, or the
  configured release-notes footer, lacks the offer. The gate before publication is
  `TestRepositoryOffer` and `TestReleaseOfferGuard`, which run in the tag commit's CI, which the
  verify job's `ci-result` requires. The owner fulfils a request with
  `fetch-sources.sh -b`, whose bundle holds the archives, the downloads and `tools/ffmpreg` with
  its pins, with fixed times, owners and order; anyone can make the same bundle, or rebuild the
  module, from the tag. The version
  strings are a known, intended difference from upstream's module; a rebuilt module's `-version`
  must name the pinned ffmpeg version.

  `go run ./tools/dev ffmpreg-pins` records the download pins outside the repository, over https
  only (redirects included); it fetches the `.sha256` file binaryen's release publishes and
  compares the SHA-256 it lists for the archive's name with the download (a mismatch fails it):
  binaryen's pin matched on 2026-12-09, a consistency check from the same release rather than an
  independent one. `build.sh` writes to `dist/ffmpreg` by default and refuses, before creating
  anything, an output under `internal/video` or one that is a symbolic link. The reproducible
  identity of a build is the SHA-256 of the decompressed module (`video.EngineSHA256`): the
  vendored `build_ffmpeg.sh` compresses with `gzip -9` without `-n`, so `build.sh` recompresses
  its output with `gzip -9n` (no name, time 0), and the `.gz` is byte-identical only when made
  with the same gzip implementation and version. A rebuilt module is
  compared with the embedded one by `TestCandidateEngine` (`QRVT_ENGINE_CANDIDATE`, run by the
  hand-started `ffmpreg-rebuild.yml` workflow, which only uploads an artifact): the same imports,
  exports and memories (compared as lists) and `-buildconf`; no codec or format list difference
  that an allow-list does not name with a reason; the behaviour and sandbox tests passing on it;
  and the same frames at the same timestamps for the committed test videos (the first 48 frames
  of each by default; every frame of every clip but `skip.mkv`, the hostile case, with
  `QRVT_ENGINE_CANDIDATE_ALL_FRAMES=1`, a local switch the workflow does not set), with sizes and
  x264 output reported. **The embedded module is now this script's build** (M8's engine swap):
  `internal/video/ffmpreg.wasm.gz` is the rebuild of the pins, recompressed with GNU gzip 1.12
  `-9n` (7,767,237 bytes, SHA-256 `1beece82…30512`), and `EngineSHA256` is the decompressed
  module's SHA-256, `52c58d29…359aa`, the reproducible identity; `TestEngineModuleHash` pins both
  hashes, and `TestEngineVersionPinned` ties the module's `-version` to the pinned ffmpeg version
  and its x264 SEI to NOTICE's "core 165". Two clean Docker builds on the development machine, on
  2026-12-10, gave the same decompressed module. It is a release prerequisite: no `v*` tag is made
  before the script has run, its module has been compared, and the written offer in NOTICE and
  the release notes covers the module the release embeds. The first two are met: the script ran
  and `TestCandidateEngine` passed against its module on 2026-12-10, and the module was swapped in
  the same day after the whole `internal/video` package and its long tests passed on it. For the
  offer, the gate before publication is `TestRepositoryOffer` and `TestReleaseOfferGuard`, which
  run in the tag commit's CI, which the verify job's `ci-result` requires; `check-dist`, after
  publication, fails the release workflow if a release lacks it. **The licence notice texts (a
  named prerequisite, from the engine-swap review):** no `v*` tag is made before every archive and
  package carries the licence notice texts NOTICE promises (BSD, MIT, Zlib and the rest), checked
  by a test. Met: every archive and Linux package carries the licence notice texts; `check-dist`
  requires them in every archive, `TestGoreleaserShipsEngineNotices` checks the packages'
  configuration and the release-snapshot run builds them, and `TestEngineNotices` pins each file
  (M8's licence-notices pull request; `check-dist` opens the archives only). They are in
  `third_party/engine-notices`, unchanged from their sources and each pinned by its SHA-256 in
  `tools/dev`: those of the codec libraries from the
  sources in `tools/ffmpreg/pins`, and those of the wasi-sdk-33 runtime (wasi-libc with musl and
  cloudlibc, compiler-rt, libc++ and libc++abi) from the commits wasi-sdk's `wasi-sdk-33` tag pins
  as its submodules, fetched once with `fetch-notice`. **The hosted bundle (a named
  prerequisite, the owner's answer of 2026-12-10):** no `v*` tag is made before the
  `engine-source-52c58d29` release holds the bundle with the SHA-256 recorded in `tools/dev`
  (`check-engine-source`, in the verify job). The bundle of the module's sources is published once
  for each engine version, as the one asset of the release `engine-source-<the first 8 hex digits
  of EngineSHA256>`, which NOTICE and the offer link; `tools/dev` records its SHA-256
  (`4bc82643…c78b4`, 292,001,416 bytes, made by `fetch-sources.sh -b` with GNU tar 1.35 and gzip
  1.12) and a digest of the `tools/ffmpreg` files it holds, a tripwire
  (`TestEngineSourceInputsUnchanged`), outside `tools/ffmpreg`, since recording it there would
  change the bundle; `TestEngineSourceTagFollowsEngine` ties the tag to `EngineSHA256`. Met on
  2026-12-10: the `engine-source-52c58d29` release holds the bundle (292,001,416 bytes), and the
  digest GitHub shows for it is the SHA-256 recorded in `tools/dev`. The `v*` tag ruleset must not
  block `engine-source-*` tags, and release.yml's `v*` trigger does not fire on them
  (`TestReleaseTriggerSkipsEngineSource`); a `v*` tag still fails at verify if the asset is ever
  missing or changed. CI on pull requests and main does not call the
  check.

## 9. Security test plan

**Where the tests run.** The always-on tests of this section run on every pull request in CI's
`check` job, on all five runners (Linux, macOS and Windows; DESIGN.md section 17). The long-only security tests, whose
bounds need `QRVT_LONG_TESTS=1` (`TestInspectNoiseResources`, `TestEvictionLoopCost`,
`TestHostileRecordingResources`, `TestLocatedRecordingResources`, `TestTamperedStreamEndToEnd`
and `TestInterleavedSessions` in `internal/pipeline`, `TestAnalyzeNoiseResources` in
`internal/calib`, `TestFoldersWorstCaseLong` in `internal/payload`), run nightly on Linux only
(ubuntu-24.04, the nightly workflow's long-only security job, since M8), and at each milestone
exit in the combined long run; macOS and Windows run the always-on set, at the smaller sizes,
and not the long sizes.

### 9.1 Fuzz targets

Each runs briefly on every pull request and for longer nightly, with its corpus committed. Every
target has a committed corpus (M7) under its package's `testdata/fuzz/<Target>/`, run as seeds by
every `go test` and by the fuzz runs. The budget: at most 64 KiB per target and 1 MiB in all,
counted in bytes of file content; `tools/dev`'s `TestFuzzCorpusBudget` fails a target without a
corpus and either limit exceeded. At M7 the 13 corpora held 37,004 bytes, the largest 9,441
(`FuzzFastPathNAL`); M8 added `FuzzViterbi`'s, so 14 corpora hold 37,300 bytes. The corpora are rebuilt with `go run ./tools/dev fuzz-corpus`: for each target
one fuzzing run from its seeds and committed corpus, with the fuzzer's cache in a fresh temporary
folder, so that it holds only the inputs that run kept for new coverage, minimised by the fuzzer;
the smallest are added, ties by name, while the target stays within `-budget` (32 KiB by default,
counting what the folder already holds; empty it first to rebuild rather than extend).
M7's runs: `-time 60s` for every target but the full-pipeline `FuzzDecode`, `-time 5m` for it
(`-run 'pipeline/FuzzDecode$'`), 4 workers. The choice is deterministic given a run's inputs; the
run itself is not, since the fuzzer's mutations are random, so a rebuild gives a comparable corpus,
not the same one. A failing input is written to the corpus folder by `go test` and fails the task:
it is a finding, reported and ruled before anything changes, not committed as a corpus entry.

| Target | Must hold |
| --- | --- |
| Header decoding from arbitrary soft bits | No panic; a result only with a valid CRC |
| Descriptor parsing and plan derivation | No panic; no allocation before validation. Asserted in bytes allocated (`TestDescriptorNoAllocBeforeValidation`, and in `FuzzParseDescriptor` for every input), on the hostile descriptors and on descriptors claiming each field's largest value: refusing allocates at most 1 KiB (the error), accepting nothing, and an accepted descriptor's plan at most its shard order, 4 (K + M) bytes, plus 16 KiB |
| Viterbi and LDPC decoding from arbitrary soft bits (Viterbi: `FuzzViterbi` in `internal/fec/conv`, M8; before, only through the header's target) | No panic; terminates within the iteration cap. Viterbi has no iterations, one trellis step per two soft bits; `FuzzViterbi` also requires half as many output bits as soft bits, the last 6 zero, and the decoded message's own code to decode back to it |
| Calibration plan recovery from arbitrary frame headers (`FuzzRecoverPlan` in `internal/calib`, DESIGN.md section 13) | No panic; a header is accepted only as a frame of the plan returned: the plan `NewPlan` gives for grid x cell, which shows that segment, whose header for that frame index is the header given; every refusal wraps `ErrNotCalibration`. The work is bounded by the plan's 36 slots, whatever the header claims, and nothing is allocated per pixel |
| Stream header, manifest and key-file parsing | No panic; rejects everything FORMAT.md forbids |
| Unpacking arbitrary archive bytes into a temporary root | No file created outside the root; no panic |
| Finder detection and mesh fitting on arbitrary images | No panic; time bounded by image size. As measured (M2 Geometry, one core, quiet machine): the worst case found is random noise with three finder patterns and no code, which searches for a fourth finder and then rescans at full resolution. Per frame (fastest of five runs, historical M2 figures measured before the S2 geometry fix; the same frame measured 375 ms at 1080p in the comparison below) it took 146 ms at 960 x 540, 315 ms at 1920 x 1080 and 271 ms at 3840 x 2160, against about 27 ms (1080p) and 55 ms (4K) to locate the rendered real code that was then the cost reference. Its memory, as allocated per Detect: a detector's first call allocates its buffers, 24.2 MB at 1080p and 27.1 MB at 4K; once they exist, a call allocates 1.7 MB and 1.2 MB. `TestDetectThreeHostile` bounds the mean of a fresh detector's first two calls at 1080p, which it logs as 13.0 MB. Time is a fixed part plus a part linear in the pixels: at most three three-finder candidates, each searching up to 121 header positions, and the scans and refinement, whose work and buffers grow with the image (the scan runs at most 1920 pixels wide). Memory grows with the image: a detector's first Detect, which allocates its buffers, stays under 48 MB at 4K, and every later Detect under 32 MB. Every vision worker's detector is fresh, so each worker's first capture is a first Detect; measured alone at 4K with four header copies claiming 2047 x 1012 and 1920 x 1080, it allocated 41.8 and 42.3 MB, of which the detector keeps 27.0 MB, its buffers and the layout it caches (`TestFirstDetectAlloc4K`, M7; the earlier "under 32 MB" for every Detect held only as the cost tests' mean over several Detects of one detector). A header claiming a grid the 1.5-pixel gate admits at 4K costs, as measured at 2047 x 1393 before M7, about 200 ms and 19 MB per frame: one layout of that grid per capture at most twice, and the anchor search gives up after 64 tries while fewer than 8 anchors are located. The gate alone admitted more at 4K (2047 x 1439 was located, and by code reading about 2047 x 1542 may be admitted); since M7 the grid-cell limit (section 5) refuses any grid over 2,073,600 cells before its layout is built, so the largest admitted claim at the widest grid is 2047 x 1012, which the 4K header test keeps among its claims (the three-finder and mirrored tests claimed it too until M7's sixth pull request). `TestDetectThreeHostile`, `TestDetectThreeHostile4K`, `TestDetectHostileGrid` and `TestDetectHostileGrid4K` assert these as ratios to the cost reference's Detect in the same process (16, 6, 2 and 10 times) and as allocation bounds, and log each hostile frame's milliseconds; `TestDetectMirroredHostile4K` asserts a bound of 8. `TestDetectHostileGrid` has two cases at 848 x 480: a 2047 x 2047 claim, refused by the grid-cell limit, and since M7's sixth pull request 1000 x 565, within the limit and refused by the 1.5-pixel gate alone (0.33 times). **The 4K header bound (M7's third pull request).** Cost follows a claim's implied pitch against the real cells, not its cell count: the anchor search gives up after 64 tries only while fewer than 8 anchors are located, and against the real 8-pixel cells some claimed pitches find 8 or more false saddles early, after which every anchor is tried. `TestDetectHostileGrid4K` therefore had two cases then, each cycling three claims so that the detector's two-layout cache never spares a layout's rebuild: 960 x 540, 959 x 540 and 958 x 540, the costliest in the run of cycled claims (1280 x 720 alternating with 1279 x 720 read highest, 5.45, in the first, uncycled run), and 2047 x 1012, 2046 x 1012 and 2045 x 1012, which allocate the most (19.7 MB, against the bound of 32 MB). It is not a proven maximum. Medians measured on the development machine, 15 pairs each, a real 480 x 270 code at 8 pixels per cell at 4K: a first run, 1280 x 720 alternating with 1279 x 720 5.45 (pairs 4.08 to 6.35, 12.0 MB), 960 x 540 4.96 (10.7 MB), 2047 x 1012 cycled over three claims 4.83 (19.7 MB), 2047 x 1012 alternating with 2046 x 1012 4.24 (16.2 MB), 1920 x 1080 4.10, and 1440 x 1440, 1536 x 1350 and 640 x 360 about 3.4; a second run, each cycled over three claims, 960 x 540 5.09 (pairs 4.64 to 5.93, 10.0 MB), 1280 x 720 4.91, 1120 x 630 4.91, 2047 x 1012 4.89 (pairs 3.11 to 7.19, 19.7 MB), 1600 x 900 4.37 and 800 x 450 4.29. 1080 x 1920 and 1012 x 2047 fail the 1.5-pixel gate and 2047 x 1393 the grid-cell limit; 479 x 270 is located, so it is not hostile. The CI runners read the former claim at medians of 3.24 to 3.47, about 1.05 times the development machine's 3.0 to 3.3, so about 5.7 is expected there at the costliest. The bound was 8 for both cases, against 6 before (M7's third pull request). This is not a cost M7 introduced: the costlier claims were always admitted by the gate, and the former test, at 2047 x 1393 and then 2047 x 1012 alternating with 2046 x 1012, did not measure them. Under emulation (`QRVT_EMULATED=1`, the platforms task's linux/arm64 run), where the two runs of a pair slow unevenly (the former 4K header claim, 2047 x 1012 alternating with 2046 x 1012, read 7.3 to 7.7 under emulation against 4.5 to 5.0 natively in the same three-run diagnostic), every cost ratio is logged rather than asserted; the allocation bounds and the refusal stay asserted. With claims cycled over three, the three-finder case measured 3.2 to 3.6 and the mirrored case 4.3 to 4.8 across the same claims (their own claim 3.4 and 4.6), the figures of M7's third pull request. **M7's sweep of 4K claims (sixth pull request)**, on the development machine pinned to 4 CPUs, a real 480 x 270 code at 8 pixels per cell, each claim cycled over three neighbours and timed against the cost reference: on the clockwise path the costliest was 1600 x 720 at 6.55 (pairs 6.00 to 6.83), then 1280 x 540 5.41, 1280 x 720 5.14, 960 x 900 5.09, 960 x 720 4.95, 2047 x 1012 4.86 and 960 x 540 4.71, every other claim of the sweep 3.3 to 4.4; on the three-finder path the costliest was 1600 x 900 at 4.01, on the mirrored path 1600 x 720 at 5.20. These are the costliest of the claims measured, not a proven maximum. Each 4K test now cycles its own path's costliest claim: `TestDetectHostileGrid4K` 1600 x 720 under a bound of 10 (2047 x 1012 cycled stays as its second case, the one that allocates the most), `TestDetectMirroredHostile4K` 1600 x 720 under 8, `TestDetectThreeHostile4K` 1600 x 900 under 6; every claim passes the 1.5-pixel gate (`TestHostileClaimsAtTheGate`). **The cost reference** (changed by the S2 geometry fix, 2026-11-17) is the real code filmed by the ideal camera through a lens at the edge of the supported range (k1 = k2 = +0.1, the code filling 70% of the width), so that the header's lens search runs to its later stages and the anchors are refitted. It is the slowest clockwise, four-finder legitimate frame measured: the slowest of the range's corners that is located, within noise of the slowest located lens (the corners with both terms at -0.1 fold the image and are outside the supported range), and that is the cheapest kind of legitimate frame. M7's sixth pull request measured slower legitimate frames the detector locates: mirrored captures, which the detector tries last, up to 6.1 times the reference at 4K (a handheld pose) and 6.8 times at 1080p (a budget-android pose), and 4.3 times at 848 x 480 (the reference mirrored); captures with one finder covered, located through three finders, 2 to 4 times. The reference with a finder covered is not located at any size. The costliest hostile claim measured, 6.55 times the reference, so costs about as much as a legitimate mirrored 4K capture, which the detector must accept anyway (the 1600 x 720 claim against a mirrored handheld 4K capture read 1.06 to 1.07 times in three runs; not a CI test, since it took 17 s). What the measurements show: the costliest hostile header claim measured costs about as much as the slowest legitimate frame measured (6.55 against 6.1 to 6.8 times the reference). The costliest hostile input measured overall is the noise case, three finders and no code, at 8.4 to 8.5 times the reference, about 1.25 times the slowest legitimate frame measured. These are measurements, not a proven maximum; the ratio bounds exist to catch regressions. It was the rendered frame itself; the fix made that frame's Detect faster (its header now reads through the first lens tried) while making no hostile frame slower, and the ratio against it rose above its bound. Quiet machine, fastest runs, before (M2 at de1d1c4) and after: noise with three finders 375 and 301 ms, against the old reference's 27 and 18 ms and the new reference's 33 ms (1080p); the 4K gate header 184 and 196 ms, against 52 and 44 ms (old) and 56 ms (new). Medians of the ratios after: 9-10, 3.5, 0.37 and 3.0-3.3 times against the bounds then of 16, 6, 2 and 6. The noise case's 301 ms is the figure to beat. M7's sixth pull request re-examined the reference and the bounds (above); the noise case read 8.4 to 8.5 times in its measurement, against its bound of 16 |
| HEVC fast path only (`FuzzFastPathNAL` in `internal/video`, built with the `unsandboxedhevc` tag): HEVC decoding (`gen2brain/h265`, pure Go, `Threads(1)`) of arbitrary NAL units, seeded with the test clips and the HEVC conformance streams | No panic escapes the recover boundary; the parameter-set check of section 5 accepts the input or refuses it as refused, with no other error; every decoder call returns within a deadline of 1 minute; and no picture the decoder returns is larger than 7680 x 4320 luma samples. The target decodes every input, whatever the check says, and measures no allocation; that a refused stream is handed to the engine is tested by `TestFastPathRefusal`, not by the fuzz target. The fuzz task (`tools/dev fuzz`) adds the tag, so the CI and nightly runs fuzz it |
| Whole decode from arbitrary raw frames, seeded with valid and near-valid frames | No panic; reports success only when the recovered stream matches the descriptor's hash; writes nothing outside the root. Checked on the input's whole folder tree, every entry of any type (M7): a decode that succeeds leaves exactly the transfer's files and folders, and one that fails leaves no output folder at all; in both cases the temporary folder is left empty and nothing else is written |
| Whole decode from arbitrary soft bits (`FuzzDecodeSoft` in `internal/pipeline`, M7): the vision chain replaced, everything after it run as `Decode` runs it (the accumulators, the inner and outer codes, the descriptor, the shard store, the repair, the stream hash and the unpacking), on up to 64 captures of a four-frame transfer, each true, confidently wrong, arbitrary, patched, weak, of another transfer or showing no code | The whole-decode row's must-holds |

### 9.2 Hostile corpus

Fixtures under `testdata/hostile/`, each with the exact error it must produce, run on Linux, macOS and
Windows (M3: `paths.json`, `manifests.json`, `archives.json` and `stream-headers.json` run by
`internal/payload`'s `TestHostile*`, with the exact `UnsafeArchiveError` reason or named error;
`descriptors.json` and `frame-headers.json` by `internal/frame`'s, with `ErrDescriptor`'s and
`Validate`'s reasons; a frame header, encoded with its CRC recomputed, is refused by `DecodeHeader`,
and by `DecodeHeaderReason` with that reason (`HeaderError`'s text is `Validate`'s); video files
by `internal/video`'s `TestHostileFiles`; two sessions interleaved frame by frame by
`internal/pipeline`'s `TestInterleavedSessions`; a stream beyond free disk space by
`TestDiskSpaceLimit`):

- **Paths**: absolute; `..`; backslashes; drive letters and colons; NUL and control characters; ANSI
  escape sequences; trailing dot or space; every Windows device name with and without an extension;
  over-long components and paths; two names differing only in case or normalisation; a file under a file;
  an entry whose folder is a dir entry only after case folding (M7).
- **Archive entries**: symbolic links, hard links, devices, FIFOs; entries not in the manifest; entries
  out of order; sizes or hashes that disagree with the manifest.
- **Sizes**: an archive length far beyond `--max-size`; a body that decompresses past its declared
  length; a manifest at and beyond its limits; a stream length beyond free disk space; an archive
  length beyond the output folder's free space (M7).
- **Format**: every reserved field non-zero; unknown versions and ids; a descriptor that disagrees with
  the header or with the values derived from its own stream length; frames from two sessions interleaved.
- **Video files**: truncated, zero-length, wrong container, and structurally corrupt files, and a live
  HLS playlist named `.mp4`. Each must end in a clear error within a time bound; the playlist must be
  refused by the format whitelist as soon as ffprobe opens it.

### 9.3 Sandbox tests

- The embedded engine, asked to read a path outside its view, fails.
- The embedded engine, asked to write during a decode, fails.
- An engine instance that exceeds its memory ceiling is stopped and reported, and the process survives.
- Cancelling the command stops every engine instance promptly.
- A Wasm instance that spins without producing output is stopped by the watchdog of section 5 within
  30 s plus a margin of 5 s; the process survives and reports the limit by name. Written in M1
  stream D, with the watchdog.
- A crafted HEVC stream whose slice lists 64 missing references, decoded by the sandboxed engine (the
  default path), stays within the engine's 512 MiB ceiling and fails cleanly. Written in M1 stream D.
- With the HEVC fast-path flag: the pure-Go decoder and the engine give identical frames on the
  test clips; the wrapper accepts exactly `Threads(1)` and refuses every other value, including 0
  (which the library takes as GOMAXPROCS) and 2; a panic raised inside the decoder's call path (from
  within `DecodeNAL`, through a test decoder, not only in the caller's own code) is recovered and the
  slice is decoded by the engine; a decode that exceeds the time limit stops the whole decode with an
  error naming the limit.

Worker processes (`worker_test.go`, written with them): a Wasm module that loops forever without
calling the host, in a worker, is killed by the parent within `EngineStallTimeout` plus 5 s with the
typed error and no process left; this kill is the control, because while a guest spins the worker's
own timers cannot be trusted (close-on-cancel is off in the worker, and a spinning guest blocks Go's
stop-the-world garbage collection there). A worker whose parent is killed mid-job exits by itself
within 5 s in the test, where the guest is the same spinning module; that exit, on its pipe closing,
is best effort and is not relied on. The test runs twice: with the worker in its Job Object (on
Linux, with its parent-death signal) and without. The run without tests the pipe exit alone on every
platform; the run with cannot tell which of the two ended the worker. On macOS there is neither, so
both runs test the pipe exit. On Linux the worker gets SIGKILL as its parent-death signal, from a
thread held until the worker has been waited for (`TestStartProcJob` checks that the signal is set
with the job flag and not without); `TestWorkerParentKilledReserved` (Linux) kills a fake parent as
soon as its worker, run with GOMAXPROCS 2, has reported reserving 512 MiB, and the worker is gone
within 5 s, where without the signal it survived 8 runs in 8 (its guest's spin blocks the pipe
exit, docs/spikes/S1.md section 14.4). The Job Object is tested on its own (`TestWorkerJobObject`, Windows): the worker is created
suspended, assigned to its kill-on-close job and only then resumed; it then runs (it answers),
`IsProcessInJob` finds it in that job, and closing the job's handle kills it while its pipe from the
parent is still open. That the operating system closes the handle when qrvt crashes is Windows'
documented behaviour, not tested beyond the fake parent being killed. A worker that never reports
the engine loaded is killed at `EngineLoadLimit` (shortened in the test) with the limit named and no
process left (`TestWorkerLoadLimit`). On Unix a worker closes a descriptor it inherited without
close-on-exec (fd 9 in the test) as it starts, and still serves its job (`TestWorkerClosesInherited`).
A worker refuses a job of another protocol version, and the parent then runs the job in process and
reports why. More generally, whatever ends a worker before its ready message (an exit, a failure,
garbage, an early output message) is a failure to start: nothing the worker sent is passed on and the
job runs in process (`TestWorkerStartFailures`). After the ready message, the same refusal is an
ordinary failure (`TestWorkerVersion`,
`TestWorkerHostile`). Forged replies (a
message claiming 4 GiB, garbage, an unknown type, a malformed progress or exit message, an early exit,
a lying read count and escape sequences, error texts whose cut to their bound falls inside a
character, a partial frame) each end the job with an error, allocate under 64 MiB and print only
valid UTF-8 without control characters; a forged probe result (2e9 x 2e9 pixels) and a forged frame
size (65535 x 65535) are refused under the same allocation bound (`TestWorkerForgedResults`);
cancelling a decode and an encode is prompt and leaves no process and no file; cancelling a `Concat`
whose input stalls stops it (`TestConcatCancel`, Unix, with a FIFO); with no worker startable the
decode succeeds in process and `WorkerStatus` reports it. Workers write their coverage to the test's
coverage directory, so they count towards the 95% gate.

Implemented in `internal/video` (`sandbox_test.go`; the fast-path tests in `fastpath_test.go` need the
`unsandboxedhevc` tag). The read test asks for absolute, relative, `..` and `file:` paths outside the
view; the write test runs through the counting `fs.FS` view itself, including an attempt to overwrite
the input, and checks that the input is unchanged and nothing appears beside it. The memory test asks
for a 968 MB picture, which the engine reports as "Out of memory". The cancel test cancels a spinning
instance, a decoder and an encoder at once; all stopped within 3 s on the development machine (a measurement on one machine, not a bound). The missing-references test crafts a
3840 x 2160 10-bit stream (a buffer of 16 pictures): with 16 + 16 short-term and 32 long-term
references the engine refuses the slices ("Too many refs in a short term RPS"); with 15 + 15 + 2 it
allocates missing pictures until its linear memory reaches 508 MiB, then reports "DPB full" and
finishes; the process survives both. It takes 15-20 s, because close-on-cancel makes the engine's
picture-filling loops slow (DESIGN.md section 12).

The decoder's own stalls are tested with a fake engine (`decoder_test.go`): frames that arrive without a
timestamp line, and a frame trickled a byte every 500 ms, are each stopped at a shortened stall limit with
an error naming it; cancelling stops, within 2 s, a decoder waiting for a timestamp and an instance
blocked writing a frame nobody reads; more timestamp lines than frames is refused, at the end of the file
and at the end of a slice. Anchoring the showinfo match at the start of a line keeps out container
metadata, which ffmpeg prints indented, but not all text from the file: some is logged from the start of
a line, such as an unknown Matroska CodecID, which may hold a newline. Frame lines must therefore also
count 0, 1, 2 ... after the configuration line, frame lines before it are refused, and a second
configuration line is refused too (ffmpeg configures the filter once for a recording: it reconfigures
only when the frames change size, format or aspect ratio, and a size change stops the decode anyway).
Any of these fails the decode at its next frame.
`TestMetadataInjection` gives a clip container metadata shaped like a showinfo line and requires
unchanged timestamps; `TestCodecIDInjection` (the reviewer's case) gives a Matroska file's second track
a CodecID holding a newline and a showinfo line, and requires that no frame comes back mis-timed (the
decode fails); a second case (review round 3 of PR #9) puts a forged configuration line before the
forged frame, which before the second-configuration rule let a whole decode return its first frame at
the forged time and a slice end silently empty, and requires that the first frame, of a whole decode
and of a slice, already fails. `TestCaptureLimits` has the engine write a portrait-coded 4,320 x 7,680 uncompressed clip, which
passes the size check and is then refused for its codec (`TestLargestCaptureDecodes` decodes an
H.264 frame at that size), and clips one even step over on the longer and the shorter side, refused from the probe (the probe's
unit test and the fast path's parameter-set test cover one sample over), and a stream whose picture
size changes, which stops when it does. With the fast-path tag (a CI step runs these
tests on all five runners): the copy instance is stopped at its size bound, the engine's takeover abandons
the old decoder without flushing it, and two 0.6 s slices of one picture exceed a 1 s picture limit
together.

### 9.4 Authenticity tests

For signed transfers: flipping any single bit of the stream header, body, public key or signature is
rejected; nothing is written to the output folder; with `--verify-key`, unsigned transfers and transfers
signed by any other key are rejected; verification happens before the passphrase is requested.

### 9.5 Resource tests

**The decode's resource limits, as stated since M7.** They replace the earlier claim of one fixed
time and memory bound for every hostile input, which an ordinary recording that falls short already
broke (below). Nothing is refused for time or memory; the grid-cell limit (section 5) bounds what a
single capture can demand. The figures are from M7's second pull request on the development machine
(16 CPUs, 15.4 GiB, Linux under WSL2): per-capture times pinned to 4 CPUs, the warm median of 5
runs; whole decodes at GOMAXPROCS 16, the median of 3, as the growth of the Go heap in use
(`HeapInuse`, which includes the garbage collector's headroom).

- **Time, per capture and linear in captures.** A capture's vision chain runs on one goroutine:
  about 8 µs a data cell in modulation 1 and 19 µs in modulation 3. Per capture: 0.16 s at the
  480p preset's grid, 0.35 s at 720p, 0.95 s at 1080p, 1.81 s at 1440p, 4.06 s at the 4K preset in
  modulation 1 and 9.05 s in modulation 3. The worst capture the grid-cell limit admits, the
  encoder's largest grid (1,920 x 1,080) at 4K, takes about 14 s in modulation 1 (13.6 s measured),
  about 3.4 times an ordinary 4K-preset capture, and about 36 s in modulation 3. Beside it the LDPC
  decoder runs serially on the decode's own goroutine: a codeword that fails costs 0.5 to 0.6 ms
  (0.5 to 0.56 ms measured), and a capture can bring 4 x (C - 1) attempts, C codewords a frame: 0.72
  s at C = 304, about 2.2 s for the 4K preset in modulation 3, `robust` (C = 928), and about 9 s at
  most (C at most 3,709). One capture a decode brings more (M7, review 3): before the descriptor
  decodes nothing is attempted, and the capture whose codeword 0 completes it attempts every
  codeword the soft-bit store then holds, at most the store's 256 MiB over a codeword's soft bits
  as counted, their allocation's size class: about 150,000 attempts, 75 to 90 s, with `normal`'s
  1,542 sent bits in 1,792 bytes (`TestDescriptorBurst`: 3,780 attempts in 1.9 s at C = 29). That burst is stated, not bounded: it comes once a decode, the store's cap
  bounds it, and spreading it over later captures would change when an ordinary decode completes.
  A cancellation ends it between frames. **`calibrate read`** decodes each code frame with all
  three inner codes once two captures have passed without it, so a capture can bring 4 x (C1 + C2
  + C3) attempts, Ck the codewords a frame of the capture's segment holds under inner code k: 6,884
  for the 3840 x 2160 plan and 17,364 for the 8016 x 2592 plan, the largest of section 13's plans,
  about 3.4 to 4.1 s and 8.7 to 10.4 s at the decode's 0.5 to 0.6 ms an attempt (the three codes'
  costs not measured apart); a segment's frame holds under 3 million bits by condition 4 (DESIGN.md
  section 11), so at most about 22,000 attempts, about 13 s. Its frames still open at the end, at most 12, are decoded together.
  A recording costs these per-capture figures times its captures, spread
  over the vision workers; no total is bounded. An ordinary 4K-preset recording that falls short
  took 112 s for its captures.
- **Memory: qrvt's process may reach about 2.1 GiB of heap with a full store.** Measured: 1.3 GiB (1,294 MiB) for an
  ordinary 4K-preset recording that falls short, its soft-bit store nearly empty; 1.8 GiB (1,806
  MiB) with the store full; 1.1 to 1.4 GiB for 8K captures of the 4K grid (1,110 MiB, and 1,436
  MiB with a full store); 1.4 to 1.9 GiB for 4K captures at the grid-cell limit (1,381 MiB, and
  1,917 MiB with a full store). Noise and transfers that complete early stay under 1 GiB (360 MiB
  for 4K noise; 870 MiB for the 4K preset's transfer, which completes at its third capture). Those
  decodes showed one grid each. A recording whose captures alternate between two grids at the
  grid-cell limit fills each vision worker's caches (section 5, "Vision workers per decode"): a
  second geometry and layout, about 40 MiB a worker, about 240 MiB for 4K's 6 workers, so about
  2.1 GiB with a full store (arithmetic, not measured as a whole decode; M7, review 2). The
  soft-bit store, up to 256 MiB, counts in this figure, not in the 640 MiB that bounds the vision
  workers and the grid stage (section 5). The figure is for the engine in its worker processes;
  with the in-process engine each instance's 512 MiB reservation is in the heap besides, and two or
  three can be live at once (section 5, "Vision workers per decode"). No refusal and no runtime
  memory limit (`debug.SetMemoryLimit`) is applied.
- **The worker process.** Its memory is bounded by construction (its 512 MiB linear-memory
  reservation, about 920 MB of process memory per instance at worst in spike S1), and is also
  measured, by sampling each worker while it runs, and asserted under 1 GiB in ordinary builds
  (`TestSkipPictures`); under the race detector the test logs that figure, with the test process's
  own peak beside it, instead of asserting it (M7, designer's ruling; DESIGN.md section 19). In some
  race runs, intermittently, the sampler reported the test process's own peak (up to about 3.1 GiB)
  as a worker's; the workers themselves measure 450 to 462 MiB under race and 223 to 227 MiB
  natively. The mechanism is not known; by reading the code a sample before the child's exec is
  unlikely, because the sampler receives a worker's pid only after the exec has succeeded.
  Measured: on Linux its peak
  resident memory since exec (`VmHWM`), on macOS its current resident size from `ps` (the largest
  sample approximates the peak); on Windows it is not measured. A worker's rusage cannot be used: on
  Linux it carries the parent's high-water mark, because Go starts children sharing the parent's
  address space until exec (every worker read the test process's 1777 MiB in a full package run).

The tests below assert thresholds of their own for the inputs they decode. Among them: a small file of
many skip pictures (a few kilobytes declaring hours of 4K video) is refused from the probe by
`MaxDecodedPixelsPerInputByte`, and the same file with a lying container is stopped while decoding.
Written in M1 stream D: `testdata/video/skip.mkv` holds 600 flat 3840 x 2160 pictures (20 s) in 36 KB
and is refused from the probe at about 139,000 pixels per byte. For the decode-time check its
Matroska duration is rewritten to 0.1 s, so the probe promises 3 frames, and decoding stops after
43 frames. Tests built with the race detector run the decode-time check on a smaller clip of the same
kind, `testdata/video/skip1080.mkv` (100 flat 1920 x 1080 pictures in 9 KB), at a quarter of the
frame size: the work before the stop is the limit times the file size, and the 4K clip took 111 s
under the race detector on macos-26-intel. It also stops after 43 frames. Race builds allow five
times the test's non-race time threshold; the non-race step on every runner decodes the 4K clip
within it.
Measured (linux amd64, PR #24): the 4K clip, non-race, 2.4 s with the process's Go heap 16 MiB above
where it started; `skip1080.mkv` under the race detector, 10 s and 5 MiB. Since PR #15 the engine
decodes in a worker process, so the engine's linear memory is not in the test process's heap; the
test's in-process sample of linear memory, which then read 0, is replaced by the worker's peak
resident memory: 224 MiB for the 4K clip and 449 MiB for `skip1080.mkv` under the race detector
(linux amd64, development machine, `VmHWM`). Before the worker processes the 4K check measured 76 MiB of linear memory and 245 MiB
of Go heap. The video-file cases of section 9.2 are tested there too (`TestHostileFiles`):
empty, truncated, text and PNG content, an MP4 without its track or without its codec configuration,
random NAL units and a live HLS playlist named `.mp4` each end in `video.ErrInvalidVideo`; the test
requires the playlist's error to come from the format whitelist ("Format not on whitelist"), and
`TestProbeBound` shows that without the whitelist the probe's time bound stops it. The test asserts the
whitelist refusal rather than a wall time, which includes waiting for a slot behind the parallel tests
(11 s once under the race detector on a 4-core CI runner). For a file at the capture limit the
worker's bound holds by construction, not by test: a decoder holds about 640 MB, and about 1,020 MB
with the whole reservation resident, about 54 MB under the worker's bound (section 5).

As built: `TestHostileRecordingResources` (`internal/pipeline`, M3) decodes noise recordings, 16
frames at 848 x 480 always (0.3 s, 126 MiB of heap growth) and 32 at 3840 x 2160 with GOMAXPROCS
16 and 32 in the long run (1.7 s, 360 MiB each, with the vision workers capped by memory,
section 5), within its time and heap thresholds (`hostileTime`, `hostileHeap`). A recording that
shows a code holds far more: the grid stage grows with the grid, not the capture (section 5, "Grid
stage per decode"). `TestLocatedRecordingResources` (M3; reworked in M7) asserts, in each case, the
captures the decode applied, so that no case passes by completing early: always, one pass of the
transfer's captures at 848 x 480, decoded, within `hostileHeap`; in the long run at 3840 x 2160 with
the 4K preset's grid in modulation 1, at GOMAXPROCS 16 and 32, the transfer decoded once through
(it completes early; one 4K frame holds it, so any of its frames completes it) within
`hostileHeap`, and the first two frames of a 300,000-byte transfer, whose data fills several 4K
frames, repeated to 24 captures, every one applied, ending short within the test's 2 GiB
(`shortfallHeap`, under the stated figure of about 2.1 GiB with a full store), one
capture at a time in the grid stage; it logs 8 captures at 7680 x 4320 of the 4K grid; and 6
captures at 4K of a 2047 x 1393 grid end in the grid-cell refusal agreed, never staged, at most 2
s a capture. Measured (M7's third pull request, development machine, GOMAXPROCS 16 and 32): the
early completion, at its third capture, 648 and 672 MiB; the shortfall, 24 captures in 88.3 and
91.2 s (3.7 and 3.8 s each), 975 and 998 MiB; 8K, 1,100 MiB, that transfer also completing at the
third of its 8 captures; the refused grid, 0.03 s a capture, 311 MiB, nothing staged. **Correction
(M7):** M3 recorded "24 captures in 12.3 s and 12.6 s, 834 and 883 MiB" for the 4K case as both
bounds holding. That transfer completed at its third capture: the 24 were handed in, not applied,
and the figures are those of an early completion. An ordinary 4K-preset recording that falls short
takes 112 s and 1,294 MiB (above), which is why the bounds are now stated per capture and as a
process figure.
`TestInspectNoiseResources` (`internal/pipeline`, M4's fourth pull request) does the same for
`inspect`, in the long run only: noise ends within the same thresholds with nothing
known, 16 frames at 848 x 480 (0.2 s, 126 MiB) and 32 at 3840 x 2160 with GOMAXPROCS 16 and 32 (1.2
s and 363 and 365 MiB, as decode's 1.2 s and 360 MiB; linux amd64, development machine). Inspect
reads as decode does, through the same loop, vision workers and grid-stage gate, which the
always-on decode case bounds; it holds the soft bits of codeword 0 only, stops once the descriptor
decodes, makes no shard store and checks no disk space; like decode, with the embedded engine it
may fill the engine's compiled-module cache in the user cache folder. The 4K bound is long only
for the always-on budget, a noise capture costing 0.1 to 0.3 s of detection; always, as
inspect is an entry point for hostile input, the root package's `TestInspectNoise` inspects 3
noise captures at 480 x 480 and asserts the typed not-enough-data error, a nil `StreamInfo`, nothing written in the
temporary folder or beside the recording, and at most 128 MiB allocated (14.4 MiB measured).
`TestAnalyzeNoiseResources` (`internal/calib`, M4's sixth pull request) does the same for
`calibrate read`, in the long run only: noise ends within the same thresholds with the
typed error and no recommendation, 16 frames at 848 x 480 (0.3 s, 125 MiB) and 32 at 3840 x 2160
with GOMAXPROCS 16 and 32 (1.2 s and 362 MiB both; linux amd64, development machine). It reads
through `pipeline.Scan`, the same loop, vision workers and grid-stage gate, holds summed soft bits
within the decode's 256 MiB cap and writes nothing. Its frame mappings count in that cap (M7's
fifth pull request), 4 bytes per bit position and 8 KiB each, as built and to the end: their
tables are at most 106.0 MiB, for the plan of 8016 x 2592 (105.6 MiB within the 8K capture limit,
at 6768 x 3072; 81 MiB at 7680 x 4320, 69 MiB at 4K, 29 MiB at 1080p), at most half the cap as
counted. The grid-cell limit (section 5) does not bind here: condition 4 caps a segment first. So
its total memory is the cap and the vision workers' budget, both counted in the process figure
above (DESIGN.md section 13); no real plan's open frames fill the rest, and nothing is refused;
always, the root package's `TestAnalyzeCalibrationNoise` reads 3 noise captures at 480 x 480 and
asserts the typed `CalibrationError`, nothing written in the temporary folder or beside the
recording, and at most 128 MiB allocated (14.6 MiB measured).
Further, `TestEvictionLoopCost` holds a decode at its
256 MiB cap for 200 captures within its time and heap thresholds. Section 9.4's bit flips are asserted for every bit
of a signed and encrypted stream, with the named error, no passphrase asked for and nothing
written (`internal/payload` `TestEveryBitFlipRefused`), and one bit of each field through the
whole decode (`internal/pipeline` `TestTamperedStreamEndToEnd`). `FuzzDecode` (`internal/pipeline`)
is section 9.1's whole decode from raw frames.

**Cancellation before the first frame (M7).** A cancelled decode returns within about 1 s when its
engine runs in a worker process, which is killed (967 ms worst measured under load on 2 CPUs). An
engine instance in qrvt's own process cannot be stopped while it reserves its 512 MiB and sets up
its module, before any guest code runs: a cancellation then takes effect when they finish, 3.68 s
worst measured under load on 2 CPUs, and that phase is bounded by `EngineLoadLimit` (section 5,
"Engine load", with the conditions of the measurement). No input is read in that window, so a
recording cannot lengthen it, but memory pressure can: section 5 records a reservation of 30 s
(CI run 43693218308), and under such pressure `TestConcatCancel`'s 15 s allowance could be
exceeded, which the test would then report as a failure rather than hide.
`TestMeasureCancelBeforeFrames` measures it on request
(`QRVT_CANCEL_MEASURE=1`) and runs in no CI job.

**Exception: extracting a legal manifest.** Extraction of a manifest that is within the limits is
bounded by the manifest limits (section 5, "Manifest", "Path depth" and "Extraction work"), not by
a time threshold. In single runs on windows-2025, the slowest CI runner (section 5, "Extraction
work", with run numbers): 137 s at the default limits, and 1,179 s and 1,437 s in two runs with
`--max-entries 1000000`, the format limits. These are measurements, not bounds. During it,
progress is reported in every phase and the extraction can be cancelled. Before extraction, the
manifest within the format limits that maximises files times depth is validated and checked
against the output folder within its test's heap threshold, and on Linux within its time threshold
(`internal/payload` `TestDeepManifestResources`, written in M1 stream A).

### 9.6 Static checks

The race detector on every pull request, CodeQL, `gosec` rules through the linter, and a test over the
root package, `cmd/` and `internal/` that fails if any package other than `internal/video` imports
`os/exec`, or if any package imports `unsafe`. Developer tooling under `tools/` and throwaway code under
`spikes/` are outside that rule, since they must launch other programs.

One reviewed exception: Windows system calls that take a struct's address (the Job Object's limits,
`IsProcessInJob`'s result in a test) get it from `reflect.Value.Pointer`, without importing `unsafe`.
That hand-off is one helper, `addr`, defined in `internal/video/worker_windows.go`. Being part of
package `video` on Windows, it may be called from any Windows file of `internal/video`, tests
included (`worker_windows_test.go` calls it for `IsProcessInJob`); no other package can call it. The
pointer is heap-allocated (passing it to reflect makes it escape), so it does not move, and each
caller keeps it alive across the call with `runtime.KeepAlive`. The same test fails if any other file
outside `tools/` and `spikes/`, whatever it imports, holds a selector named `Pointer`, `UnsafeAddr` or
`UnsafePointer`, or `InterfaceData` (whose second word is a data pointer), called or not: a method call, a method value (`f := v.Pointer`), a method expression
(`reflect.Value.Pointer(v)`), or a call on a `reflect.Value` made in another package. Only
package-qualified names, such as the type `atomic.Pointer`, are allowed, and the test decides that by
type-checking each package (`go/types`): the left side must resolve to an imported package, so a
local variable or parameter named `reflect` or `atomic` does not pass. The fixtures include each of
these cases. The check is a guard against mistakes, not a proof: it matches names, so it does not
catch reflection by name (`MethodByName`) or an address formatted as text (`%p`) and parsed back.
Those are left to review. Scanned code may not import anything under `spikes/` or `tools/`, which
the rule does not scan, so a helper there cannot carry an address past it.

## 10. Final security pass (milestone M7)

The pass happens when the tool is feature-complete and before the first release candidate is tagged.

1. **Fresh reviewers.** Each reviewer is an agent that has not seen the implementation history. It is
   given this document, FORMAT.md and the code, and one attack surface:
   - recording file to raw frames (engine wrapper and sandbox configuration);
   - raw frames to soft bits (vision, header, descriptor);
   - soft bits to stream (LDPC, Reed-Solomon, stores);
   - stream to files (hash, signature, age, decompression, manifest, unpacking);
   - command line, key and passphrase handling, output sanitising;
   - CI and release workflows, dependency pinning, the embedded binary's provenance.
2. **Automated review** of the complete diff against the empty repository.
3. **Each reviewer attempts to break guarantees 1 and 2** in section 1 for its surface and writes a
   failing test for anything it finds.
4. **Findings** are recorded in `docs/security/REVIEW.md` with severity, the failing test, the fix, and
   the reviewer's confirmation that the fix holds.
5. **Exit.** No open finding of high or medium severity; every section 9 test passes on all three
   systems; the limits table matches the constants in the code.
6. **Delta review before the release candidate (M8).** Code and workflows change after the pass. Before
   the release candidate is prepared, an independent reviewer examines everything merged since the pass
   ended (release workflows, packaging configuration, signing steps, and any code touched), with the
   same exit: no open finding of high or medium severity. **Not done: removed by the owner's
   decision of 2026-12-11 (M8's exit, DESIGN.md section 19).** M7's pass at f59bc12 is the last
   independent security pass. M8's changes after it (the release workflow, `check-engine-source`,
   `fetch-notice`, the `tools/ffmpreg` tooling and the engine swap, the source offer and the
   licence notices, `ignore_tags`, the exit-code and portrait changes, and the Go 1.27.5 bump) had
   per-pull-request independent reviews with mutants, and no separate delta security review.

Severity: *high* breaks a guarantee in section 1; *medium* weakens a defence in section 4 without yet
breaking a guarantee, or is a denial of service that stays within the limits; *low* is everything else.

## 11. Reporting a vulnerability

Report privately through the repository's "Report a vulnerability" page (GitHub private vulnerability
reporting), not in a public issue. The root `SECURITY.md` created in milestone M8 repeats this
instruction and states which versions receive fixes.

## Change log

Each change to this document is one file in `docs/changes/SECURITY/`, named `YYYY-MM-DD-<topic>.md`
(the date in UTC); read in name order (by topic within a day), the files are the log, starting with
`2026-11-13-table.md`, the table of the entries up to 2026-11-15. Add an entry with `go run
./tools/dev changelog add SECURITY <topic> "<text>"` and read the log with `go run ./tools/dev
changelog show SECURITY` (DESIGN.md section 17).
