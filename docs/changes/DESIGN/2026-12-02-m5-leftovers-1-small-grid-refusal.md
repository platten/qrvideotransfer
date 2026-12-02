Sections 13 and 19 (M5, "Small grids"): qrvt encode refuses a grid below 120 x 67 cells, the
smallest the vision tests locate (120 x 67, 1080p at 16-pixel cells, added to TestDetectSmallGrids:
8 anchors, located), as a usage error naming a smaller --cell or the smallest --resolution that
works. Tested on both sides (120 x 67 accepted; 119 x 67 and 120 x 66 refused). calibrate make's
120 x 90 minimum is unchanged; the root API does not refuse small grids (a candidate for M8 or
after v1). No FORMAT change.
