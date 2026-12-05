Section 19 (M7's fourth pull request): the two cancellability gaps found after `TestConcatCancel`'s
CI failure are settled. Gap (a) is closed: `loadEngine` compiles outside the engines' lock, and a
caller whose context ends stops waiting at once (under 1 ms, asserted within 1 s). Gap (b) is
stated, not fixed: an in-process instance cannot be stopped while it reserves its 512 MiB and sets
up its module, measured at 3.68 s worst under load on 2 CPUs (705 ms unloaded), against about 1 s
for a worker decode; the conditions are recorded. Returning early instead was rejected. Alongside,
a caller whose context had already ended no longer starts an instance or a worker.
`TestConcatCancel` keeps its 15 s, now derived as about three times the 3.7 s reservation tail plus
a 0.9 s exit. Section 19 also records main red at deda2be (CI run 47416046956): a module download
failed on the windows-11-arm lint step, which passed on the same code in #81's own run; not rerun,
by ruling. Corrected on review: the 3.7 s is the worst of `TestMeasureCancelBeforeFrames`' own
measurement, and against the 5 to 6 s inferred on the Intel macOS runner (no longer a target) the
15 s is about 2.2 times; the already-cancelled count is one sample (14 to 26 of 50 seen); gap (a)
notes that no shutdown is tied to a compilation; and the main-red record gives the run's final
outcome: only that job failed. SECURITY section 9.5 now says memory pressure could exceed the 15 s.
Section 19 also records `TestSkipPictures` failing once under emulated linux/arm64 in this pull
request's `platforms -full`, not reproduced, cause unknown; its follow-up goes to a later M7 PR.
