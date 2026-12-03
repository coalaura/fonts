"""Independent, test-only geometry, winding and advance checks using FontTools."""
import json
import math
import sys
from fontTools.ttLib import TTFont
from fontTools.pens.areaPen import AreaPen
from fontTools.pens.boundsPen import BoundsPen

class ContourAreas(AreaPen):
	def __init__(self, glyphs):
		super().__init__(glyphs)
		self.contours = []
		self.previous = 0

	def _closePath(self):
		super()._closePath()
		self.contours.append(self.value - self.previous)
		self.previous = self.value

source = TTFont(sys.argv[1])
target = TTFont(sys.argv[2])
expectations = json.load(open("testdata/expectations.json"))["expected"][sys.argv[3]]
tolerance = float(sys.argv[4])
opposite = ("glyf" in source) != ("glyf" in target)
if "CFF " in source or source["post"].formatType != 3:
	assert source.getGlyphOrder() == target.getGlyphOrder(), "glyph names changed"
for instance in expectations["outlines"]:
	source_set = source.getGlyphSet(location=instance["axes"])
	target_set = target.getGlyphSet(location=instance["axes"])
	for record in instance["glyphs"].values():
		glyph_id = record["gid"]
		original = source_set[source.getGlyphOrder()[glyph_id]]
		converted = target_set[target.getGlyphOrder()[glyph_id]]
		bounds = BoundsPen(target_set)
		converted.draw(bounds)
		assert all(abs(actual - expected) <= tolerance for actual, expected in zip(bounds.bounds, record["bbox"])), (glyph_id, instance["axes"], bounds.bounds, record["bbox"])
		assert abs(converted.width - record["advance"]) < 0.001, (glyph_id, instance["axes"], converted.width, record["advance"])
		before = ContourAreas(source_set)
		after = ContourAreas(target_set)
		original.draw(before)
		converted.draw(after)
		assert len(before.contours) == len(after.contours), (glyph_id, "contour count")
		for old, new in zip(before.contours, after.contours):
			assert (old * new < 0) == opposite, (glyph_id, instance["axes"], old, new)

if "SourceSerif4Variable-Roman.otf" in sys.argv[3] and "glyf" in target:
	glyphs = target.getGlyphSet(location={"wght": 900, "opsz": 60})
	assert glyphs[target.getBestCmap()[ord("A")]].width == 624

# FreeType and other readers may derive advances from phantom points even when
# HVAR is present. Independently check those deltas by removing only HVAR.
if "gvar" in target and "HVAR" in target:
	del target["HVAR"]
	for instance in expectations["outlines"]:
		glyph_set = target.getGlyphSet(location=instance["axes"])
		for record in instance["glyphs"].values():
			glyph = glyph_set[target.getGlyphOrder()[record["gid"]]]
			pen = BoundsPen(glyph_set)
			glyph.draw(pen)
			# FontTools rounds phantom-derived advances to integer font units.
			assert glyph.width == math.floor(record["advance"] + 0.5), ("phantom advance", record["gid"], instance["axes"], glyph.width, record["advance"])
