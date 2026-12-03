"""Independent test-only FontTools fixtures and conversion assertions."""

import pathlib
import sys

from fontTools.fontBuilder import FontBuilder
from fontTools.pens.boundsPen import BoundsPen
from fontTools.ttLib import TTCollection, TTFont, newTable
from fontTools.ttLib.tables import otTables
from fontTools.varLib.builder import buildVarRegionList, buildVarData, buildVarStore
from fontTools.varLib.varStore import VarStoreInstancer


def prepare(directory):
	root = pathlib.Path("testdata/source-serif-4")
	static = TTFont(root / "SourceSerif4-Regular.ttf")
	variable = TTFont(root / "SourceSerif4Variable-Roman.ttf")
	collection = TTCollection()
	collection.fonts = [static, variable]
	collection.save(directory / "shared.ttc", shareTables=True)
	collection = TTCollection(directory / "shared.ttc")
	assert collection.fonts[0].reader.tables["hmtx"].offset == collection.fonts[1].reader.tables["hmtx"].offset
	advance, bearing = static["hmtx"].metrics["A"]
	static["hmtx"].metrics["A"] = advance, bearing - 37
	static.save(directory / "origin.ttf")
	del variable["HVAR"]
	variable.save(directory / "no-hvar.ttf")
	builder = FontBuilder(font=variable)
	builder.setupVerticalMetrics({name: (1000, 100) for name in variable.getGlyphOrder()})
	builder.setupVerticalHeader(ascent=900, descent=-100)
	for variations in variable["gvar"].variations.values():
		for variation in variations:
			if variation.axes.get("wght", (0, 0, 0))[1] == 1:
				variation.coordinates[-2] = (0, 30)
				variation.coordinates[-1] = (0, -70)
	variable.save(directory / "vertical.ttf")
	supports = []
	for variations in variable["gvar"].variations.values():
		for variation in variations:
			if variation.axes.get("wght", (0, 0, 0))[1] == 1 and variation.axes not in supports:
				supports.append(variation.axes)
	items = []
	for name in variable.getGlyphOrder():
		row = [0] * len(supports)
		for variation in variable["gvar"].variations[name]:
			if variation.axes in supports:
				row[supports.index(variation.axes)] += 100
		items.append(row)
	regions = buildVarRegionList(supports, [axis.axisTag for axis in variable["fvar"].axes])
	data = buildVarData(list(range(len(supports))), items, optimize=False)
	table = otTables.VVAR()
	table.Version = 0x10000
	table.VarStore = buildVarStore(regions, [data])
	table.AdvHeightMap = table.TsbMap = table.BsbMap = table.VOrgMap = None
	variable["VVAR"] = newTable("VVAR")
	variable["VVAR"].table = table
	variable.save(directory / "vertical-vvar.ttf")


def check_collection(source, target):
	before = TTCollection(source)
	after = TTCollection(target)
	assert len(before.fonts) == len(after.fonts) == 2
	for original, result in zip(before.fonts, after.fonts):
		result.ensureDecompiled()
		assert original.getGlyphOrder() == result.getGlyphOrder()
		assert original["hmtx"].metrics == result["hmtx"].metrics
	assert after.fonts[0].reader.tables["hmtx"].offset == after.fonts[1].reader.tables["hmtx"].offset, "shared hmtx was duplicated"


def vertical_advance(font, glyph_set, name, glyph):
	if "VVAR" not in font:
		return glyph.height
	# Older FontTools glyph readers do not apply VVAR; evaluate its store directly.
	table = font["VVAR"].table
	store = VarStoreInstancer(table.VarStore, font["fvar"].axes, glyph_set.location)
	index = font.getGlyphID(name) if table.AdvHeightMap is None else table.AdvHeightMap.mapping[name]
	return font["vmtx"].metrics[name][0] + store[index]


def vertical_origin(font, glyph_set, name, glyph):
	if "glyf" in font:
		native, _ = glyph._getGlyphAndOffset()
		return getattr(native, "yMax", 0) + glyph.tsb
	origin = font["VORG"][name]
	if "VVAR" in font and font["VVAR"].table.VOrgMap is not None:
		table = font["VVAR"].table
		store = VarStoreInstancer(table.VarStore, font["fvar"].axes, glyph_set.location)
		origin += store[table.VOrgMap.mapping[name]]
	return origin


def check_conversion(source, target):
	before = TTFont(source)
	after = TTFont(target, checkChecksums=2)
	after.ensureDecompiled()
	locations = [{}]
	if "fvar" in before:
		locations += [{"wght": 900, "opsz": 60}, {"wght": 200, "opsz": 8}, {"wght": 650, "opsz": 35}]
	for location in locations:
		originals = before.getGlyphSet(location=location)
		results = after.getGlyphSet(location=location)
		for name in ["A", "V", "f", "i", "space"]:
			original = originals[name]
			result = results[name]
			left = BoundsPen(originals)
			right = BoundsPen(results)
			original.draw(left)
			result.draw(right)
			if left.bounds is None:
				assert right.bounds is None
			else:
				assert max(abs(a - b) for a, b in zip(left.bounds, right.bounds)) < 3, (name, location, left.bounds, right.bounds)
			assert abs(original.width - result.width) < 1, (name, location, original.width, result.width)
			if "vmtx" in before:
				original_height = vertical_advance(before, originals, name, original)
				result_height = vertical_advance(after, results, name, result)
				assert abs(original_height - result_height) < 1, (name, location, original_height, result_height)
				first = vertical_origin(before, originals, name, original)
				second = vertical_origin(after, results, name, result)
				assert abs(first - second) < 1, (name, location, first, second)
	if "gvar" in after:
		assert after["head"].flags & 2


mode = sys.argv[1]
if mode == "prepare":
	prepare(pathlib.Path(sys.argv[2]))
elif mode == "collection":
	check_collection(sys.argv[2], sys.argv[3])
else:
	check_conversion(sys.argv[2], sys.argv[3])
