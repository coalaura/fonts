"""Independent checks of the tables affected by the editing regression."""

import sys

from fontTools.ttLib import TTFont

font = TTFont(sys.argv[1], checkChecksums=2)
font.ensureDecompiled()
os2 = font["OS/2"]
assert os2.usWeightClass == 750 and os2.usWidthClass == 3
assert os2.fsSelection & 0x61 == 0x21
assert font["head"].macStyle & 3 == 3
assert font["name"].getDebugName(16) == "Edited Family"
assert font["name"].getDebugName(17) == "Bold Italic"
assert font["post"].italicAngle < 0 and font["hhea"].caretSlopeRun > 0
assert any(table.format == 4 for table in font["cmap"].tables)
assert any(table.format == 12 for table in font["cmap"].tables)
assert font.getBestCmap()[0x1F600] == font.getGlyphOrder()[1]
assert os2.usFirstCharIndex == 32 and os2.usLastCharIndex == 0xFFFF
before = os2.ulUnicodeRange1, os2.ulUnicodeRange2, os2.ulUnicodeRange3, os2.ulUnicodeRange4
os2.recalcUnicodeRanges(font)
assert before == (os2.ulUnicodeRange1, os2.ulUnicodeRange2, os2.ulUnicodeRange3, os2.ulUnicodeRange4)
before = os2.ulCodePageRange1, os2.ulCodePageRange2
os2.recalcCodePageRanges(font)
assert before == (os2.ulCodePageRange1, os2.ulCodePageRange2)
header = font["hhea"]
assert (header.advanceWidthMax, header.minLeftSideBearing, header.minRightSideBearing, header.xMaxExtent) == (600, -30, 230, 370)
header.recalc(font)
assert (header.advanceWidthMax, header.minLeftSideBearing, header.minRightSideBearing, header.xMaxExtent) == (600, -30, 230, 370)
