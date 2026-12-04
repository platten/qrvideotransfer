Sections 17 and 19 (M7's third pull request). Section 17's arm64 step: under emulation the hostile
cost-ratio tests of `internal/vision` (every caller of `geomCostRatio`) log their ratio rather than
assert it, which emulation distorts (the former 4K header claim, 2047 x 1012 alternating with
2046 x 1012, read 7.3 to 7.7 under emulation against 4.5 to 5.0 natively in the same three-run
diagnostic); their allocation bounds and refusals stay asserted, and the platforms task's notice
names them. Section 19, M7: `TestDetectHostileGrid4K` also claims 960 x 540, the costliest in the
run of cycled claims (1280 x 720 alternating read highest in the first, uncycled run), each of its
two cases cycling three claims so that the two-layout cache never spares a rebuild, under a median
bound of 8 rather than 6 (SECURITY.md section 9.1). M8's performance item gains two design
questions, neither changed: bounding the anchor search once 8 anchors are located, which would also
change what a partly occluded real capture computes, and the header lens search run twice per
locate. Section 17's documents-only skip: `docs/SECURITY.md` leaves the allow list, because
`internal/vision`'s `TestCostBoundsDocumented` now reads its section 9.1, so a pull request changing
only SECURITY.md runs the full CI matrix.
