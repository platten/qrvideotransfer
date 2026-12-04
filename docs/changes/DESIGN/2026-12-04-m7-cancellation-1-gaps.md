Section 19 (M7's fourth pull request): the two cancellability gaps found after `TestConcatCancel`'s
CI failure are settled. Gap (a) is closed: `loadEngine` compiles outside the engines' lock, and a
caller whose context ends stops waiting at once (under 1 ms, asserted within 1 s). Gap (b) is
stated, not fixed: an in-process instance cannot be stopped while it reserves its 512 MiB and sets
up its module, measured at 3.68 s worst under load on 2 CPUs (705 ms unloaded), against about 1 s
for a worker decode; the conditions are recorded. Returning early instead was rejected. Alongside,
a caller whose context had already ended no longer starts an instance or a worker. `TestConcatCancel`
keeps its 15 s, now derived as about three times the 3.7 s reservation tail plus a 0.9 s exit.
Section 19 also records main red at deda2be (CI run 47416046956): a module download failed on the
windows-11-arm lint step, which passed on the same code in #81's own run; not rerun, by ruling.
