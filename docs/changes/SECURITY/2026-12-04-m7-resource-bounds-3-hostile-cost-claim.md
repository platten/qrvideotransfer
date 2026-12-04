Section 9.1 (M7's third pull request): the 4K header bound. Cost follows a hostile claim's implied
pitch against the real cells, not its cell count, because the anchor search gives up after 64 tries
only while fewer than 8 anchors are located. `TestDetectHostileGrid4K` now cycles three claims of
960 x 540, the costliest in the run of cycled claims (1280 x 720 alternating read highest, 5.45, in
the first, uncycled run), and three of 2047 x 1012, which allocate the most, with the measured
medians (4.9 to 5.5 for the costliest claims on the development machine, about 1.05 times that on
the CI runners); its bound is 8 rather than 6, allocation still 32 MB. It is not a cost M7
introduced: the costlier claims were always admitted and the former test did not measure them.
Under emulation every cost ratio is logged rather than asserted (the former claim read 7.3 to 7.7
under emulation against 4.5 to 5.0 natively in the same three-run diagnostic). The three-finder and
mirrored 4K tests keep their claim and their bound of 6, with their figures stated. The S2 history's
bounds are marked as the bounds then.
