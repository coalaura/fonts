import sys

from fontTools.pens.boundsPen import BoundsPen
from fontTools.ttLib import TTFont


source = TTFont(sys.argv[1])
output = TTFont(sys.argv[2])
assert "CFF2" in output and "fvar" in output
top = output["CFF2"].cff.topDictIndex[0]
offsets = top.CharStrings.charStringsIndex.offsets
assert max(end - start for start, end in zip(offsets, offsets[1:])) <= 65535
subroutines = output["CFF2"].cff.GlobalSubrs
if len(subroutines):
	assert max(end - start for start, end in zip(subroutines.offsets, subroutines.offsets[1:])) <= 65535
data = output.reader["CFF2"]
store_offset = top.rawDict["VarStore"]
declared_length = int.from_bytes(data[store_offset:store_offset + 2], "big")
assert declared_length == len(data) - store_offset - 2
assert declared_length <= 65535
assert source.getGlyphOrder() == output.getGlyphOrder()
locations = [{}]
locations.append({axis.axisTag: axis.minValue for axis in source["fvar"].axes})
locations.append({axis.axisTag: axis.maxValue for axis in source["fvar"].axes})
for axis in source["fvar"].axes:
	locations.extend([{axis.axisTag: axis.minValue}, {axis.axisTag: axis.maxValue}])
for location in locations:
	originals = source.getGlyphSet(location=location)
	converted = output.getGlyphSet(location=location)
	names = source.getGlyphOrder()
	if location:
		names = names[::max(1, len(names) // 20)]
	for name in names:
		original_pen = BoundsPen(originals)
		converted_pen = BoundsPen(converted)
		originals[name].draw(original_pen)
		converted[name].draw(converted_pen)
		assert (original_pen.bounds is None) == (converted_pen.bounds is None), (name, location)
		if original_pen.bounds is not None:
			assert max(abs(before - after) for before, after in zip(original_pen.bounds, converted_pen.bounds)) < 0.001, (name, location, original_pen.bounds, converted_pen.bounds)
		assert abs(originals[name].width - converted[name].width) < 0.001, (name, location)
