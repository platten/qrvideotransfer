Sections 7 (rule 7), 10, 15, 17, 18 and 19: merging several recordings is accepted on the
simulator only and not verified on real footage (G1 filmed no stopped and restarted pair; cutting
a real recording into two files was ruled out). Filmed tests pin what section 10 claims, with no
change to the decoder: a stopped and restarted pair, the second started mid-loop after a gap, and
three recordings, each short alone (and each pair of the three), decode together in either order;
a recording of another transfer passed between them is ignored and leaves the ShortError and its
blocks unchanged (TestMergeStopRestart: always on, handheld-g1 at 1020 x 1020, each alone and the
pair in one order, 2.8 s at 4 CPUs; long only, the other order, the other transfer, TestMergeThree
and the handheld, tripod and handheld-g1 cases at 1600 x 900). No defect was found.
Section 15's "Two partial recordings" row gains the figures, section 17 the long tests, section
18's M5 row marks merging done (simulated only; no figure or exit criterion changed), and section
19 a done item with the limits as built: the decode keeps to its first located transfer across
recordings, and reading stops once every block can be rebuilt.
