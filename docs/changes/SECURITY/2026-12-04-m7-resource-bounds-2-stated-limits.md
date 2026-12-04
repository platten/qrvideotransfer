Sections 5 and 9.5 (M7's third pull request). Section 5 gains the grid-cell row
(`pipeline.MaxDecodeGridCells`, `vision.MaxGridCells`, 2,073,600 cells: the video frame cap at
4-pixel cells), checked from the header before any layout is built, refused like a refused
header and reported, when agreed, as a `LimitError` "grid cells" (exit 5); its margins, what it
buys, and the format maximum stated correctly (2047 x 1439 located at 4K, about 2047 x 1542
possibly admitted by the gate alone). The grid stage row's bound and the soft-bit store row now
point to section 9.5, and the store counts in the process figure, not the 640 MiB model. The
vision workers row states the in-process engine: when the fallback happens and its measured
1,027 to 1,541 MiB of reservations. Section 9.5 replaces the single time and memory bound with
stated limits: time per capture and linear in captures (about 14 s at the grid-cell limit in
modulation 1, about 3.4 times an ordinary 4K-preset capture; about 36 s in modulation 3; plus
serial LDPC), and about 2 GiB of heap, with the breakdown, measured on the development machine
(16 CPUs, 4 pinned for per-capture times). It corrects M3's record of the 4K case ("24 captures in
12.3 s, 834 MiB"), which completed at its third capture. Section 9.1's largest admitted grid now
follows the limit (2047 x 1012 in the 4K cost tests).
