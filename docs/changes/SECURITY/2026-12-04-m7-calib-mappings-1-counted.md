Sections 5 and 9.5 (M7's fifth pull request). Calibrate read's frame mappings count in its
256 MB soft-bit cap as built, 4 bytes per bit position and 8 KiB each, never released before the
end; nothing is refused. The soft-bit store row of section 5 says so. Section 9.5's calibrate read
text corrects the mappings' figure from about 81 MiB (7680 x 4320) to the measured worst, 106.0
MiB at 8016 x 2592 and 105.6 MiB within the 8K capture limit at 6768 x 3072 (81 MiB at 7680 x
4320, 69 MiB at 4K, 29 MiB at 1080p), at most half the cap as counted, and states that the
grid-cell limit does not bind there, because condition 4 caps a segment first.
