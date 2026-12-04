Section 19, M7 (M7's third pull request): the 1.5-pixel gate bypass is recorded, found by the
second pull request and checked test first in the third: `captureWorker.see` built a capture's
geometry from the first header copy's grid, not the grid `Detect` confirmed. Its measured effect
(0.31 to 0.50 s and 51 to 75 MiB a capture at 848 x 480, against 0.21 s for the plain capture;
the real code lost) and the fix (`FinderDetector.Grid`, the capture keyed on the first header of
the confirmed grid), with its tests. Headers that agree on the grid but differ in another field
are unchanged. A 270 x 480 portrait code is not located even unforged; noted, not examined.
