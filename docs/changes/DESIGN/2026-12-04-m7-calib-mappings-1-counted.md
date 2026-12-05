Sections 13 and 19 (M7's fifth pull request; designer's ruling, proposal A). Calibrate read's frame
mappings now count in its soft-bit cap as built, 4 bytes per bit position and 8 KiB each, never
subtracted; the cap stays 256 MiB and nothing is refused. The figure "about 81 MiB for the largest
plan a header can recover to (7680 x 4320)" was not the largest: the tables are at most 106.0 MiB,
at 8016 x 2592, and 105.6 MiB within the 8K capture limit, at 6768 x 3072 (81 MiB at 7680 x 4320,
69 MiB at 4K, 29 MiB at 1080p). The grid-cell limit of M7's third pull request does not bind here,
because condition 4 caps a segment first. Section 13 states what a frame decoded early reports;
section 19's M7 item is marked done, with its tests, and records the caveat, accepted without a
warning: under a cap below the mappings, frames decoded as they arrive can understate decoded
counts on noisy captures, which no real plan reaches. It also states why a hostile recording
cannot hold more than 12 open frames: a capture yields at most 4 frames, Scan applies captures in
order with consecutive indices, and a frame is decoded once its last capture is two behind.
