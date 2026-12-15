# Test pictures

`leipzig.*` are one real photo, made smaller: "IL 62 POI Leipzig.jpg" by
Nipheon, from Wikimedia Commons
(https://commons.wikimedia.org/wiki/File:IL_62_POI_Leipzig.jpg; SHA-1 of
the original 68113f47e89f4205577eef499eba6d7e5396e4a0), released under
CC0 1.0 (https://creativecommons.org/publicdomain/zero/1.0/). A Google
Pixel 6 photo of a public place, taken 2026-10-31 10:45:15 +01:00.

The original was resized to 160 pixels wide with ImageMagick 7.1.2-36
(`magick IL_62_POI_Leipzig.jpg -resize 160x -quality 70 leipzig.jpg`),
then the same tool wrote the HEIC, AVIF (through libheif), WebP and PNG,
each keeping the EXIF block as it was. The values the tests expect are
the ones Wikimedia Commons' own metadata reader gives for the original,
and ImageMagick reads the same from all five files.
