import itertools
import json
import subprocess
import sys

from fontTools.pens.boundsPen import BoundsPen
from fontTools.ttLib import TTFont


source = TTFont(sys.argv[1])
target = TTFont(sys.argv[2])
budget = float(sys.argv[3])
harfbuzz = sys.argv[4]
source_order = source.getGlyphOrder()
target_order = target.getGlyphOrder()
assert len(source_order) == len(target_order), "glyph count changed"
assert source["head"].unitsPerEm == target["head"].unitsPerEm, "units per em changed"

def cmap_ids(font):
	return {codepoint: font.getGlyphID(name) for codepoint, name in font.getBestCmap().items()}

assert cmap_ids(source) == cmap_ids(target), "character-to-glyph IDs changed"

for tag in ("GSUB", "GPOS", "GDEF", "BASE", "JSTF", "kern", "fvar", "avar", "STAT", "HVAR", "VVAR", "MVAR"):
	assert (tag in source) == (tag in target), (tag, "presence changed")
	if tag in source:
		assert source.getTableData(tag) == target.getTableData(tag), (tag, "data changed")

locations = [{}]
if "fvar" in source:
	for axis in source["fvar"].axes:
		for normalized in (-1, -0.75, -0.5, -0.25, 0.25, 0.5, 0.75, 1):
			extent = axis.maxValue - axis.defaultValue if normalized > 0 else axis.defaultValue - axis.minValue
			locations.append({axis.axisTag: axis.defaultValue + normalized * extent})

for location in locations:
	originals = source.getGlyphSet(location=location)
	converted = target.getGlyphSet(location=location)
	for glyph_id, (source_name, target_name) in enumerate(zip(source_order, target_order)):
		original = originals[source_name]
		result = converted[target_name]
		assert abs(original.width - result.width) <= 0.501, (glyph_id, location, "advance changed")
		before = BoundsPen(originals)
		after = BoundsPen(converted)
		original.draw(before)
		result.draw(after)
		assert (before.bounds is None) == (after.bounds is None), (glyph_id, location, "empty outline changed")
		if before.bounds is not None:
			assert all(abs(first - second) <= budget for first, second in zip(before.bounds, after.bounds)), (glyph_id, location, before.bounds, after.bounds, budget)

	for ligatures, direction in itertools.product((0, 1), ("ltr", "ttb")):
		arguments = ["office ffi fi fl -> => == != <= >= === !== := ++ -- /* */ www 0123456789", "--output-format=json", "--no-glyph-names", "--utf8-clusters", "--direction=" + direction, "--features=" + ",".join(f"{tag}={ligatures}" for tag in ("liga", "clig", "calt", "dlig")), "--variations=" + ",".join(f"{tag}={value}" for tag, value in location.items())]
		before = json.loads(subprocess.check_output([harfbuzz, sys.argv[1], *arguments]))
		after = json.loads(subprocess.check_output([harfbuzz, sys.argv[2], *arguments]))
		assert len(before) == len(after), (location, ligatures, direction, "shaped glyph count changed")
		for first, second in zip(before, after):
			for field in first:
				# Without vmtx, HarfBuzz synthesizes origins from flavor-dependent glyph extents.
				if direction == "ttb" and "vmtx" not in source and field == "dy":
					continue
				assert first[field] == second[field], (location, ligatures, direction, field, first, second)
