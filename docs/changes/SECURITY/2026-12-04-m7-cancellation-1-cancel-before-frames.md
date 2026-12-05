Sections 5 and 9.5 (M7's fourth pull request): a stated limit on cancellation before the first
frame. A decode in a worker process returns within about 1 s of its cancellation (about 10 ms
unloaded, 967 ms worst under load on 2 CPUs). An instance in qrvt's own process cancelled while it
reserves its 512 MiB and sets up its module returns when they finish (about 0.7 s unloaded, 3.68 s
worst under load on 2 CPUs), a phase `EngineLoadLimit` bounds and a recording cannot lengthen,
since no guest code runs and no input is read in it. The figures are measurements with their
conditions (development machine, 4 or 2 CPUs pinned, race detector on, background allocation), not
bounds. A caller waiting for the engine's first compilation now returns at once when cancelled, and
a caller already cancelled starts no instance or worker. No limit's value changes.
