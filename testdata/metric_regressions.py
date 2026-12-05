import ctypes as ct
import ctypes.util
import itertools
import json
import os
import subprocess
import sys

from fontTools.pens.recordingPen import RecordingPen
from fontTools.pens.ttGlyphPen import TTGlyphPen
from fontTools.ttLib import TTFont, newTable
from fontTools.ttLib.tables import otTables
from fontTools.ttLib.tables._g_l_y_f import Glyph, GlyphComponent
from fontTools.ttLib.tables.TupleVariation import TupleVariation
from fontTools.varLib.builder import buildVarRegionList, buildVarData, buildVarStore, buildDeltaSetIndexMap

from placement_regressions import Face, builder, polygon


def metric_table(tag, supports, rows, mapping):
	table = newTable(tag)
	table.table = getattr(otTables, tag)()
	table.table.Version = 0x10000
	regions = buildVarRegionList([{"wght": support} for support in supports], ["wght"])
	table.table.VarStore = buildVarStore(regions, [buildVarData(list(range(len(supports))), rows)])
	if tag == "HVAR":
		table.table.AdvWidthMap = buildDeltaSetIndexMap(mapping)
		table.table.LsbMap = table.table.RsbMap = None
	else:
		table.table.AdvHeightMap = buildDeltaSetIndexMap(mapping)
		table.table.TsbMap = table.table.BsbMap = table.table.VOrgMap = None
	return table


def prepare(directory):
	prepare_four_axis(directory)
	glyphs = {".notdef": polygon([]), "component": polygon([(50, 0), (450, 0), (450, 300), (50, 300)])}
	for name, child, flags in (("parent", "component", 0x200), ("nested", "parent", 0x200), ("unflagged", "component", 0)):
		glyph = Glyph()
		glyph.numberOfContours = -1
		component = GlyphComponent()
		component.glyphName = child
		component.x = component.y = 0
		component.flags = flags
		glyph.components = [component]
		glyphs[name] = glyph
	for tag in ("HVAR", "VVAR"):
		for mode in ("conflict", "matching", "equivalent"):
			font = builder(glyphs)
			font.setupHorizontalMetrics({name: (600, 0 if name == ".notdef" else 50) for name in glyphs})
			font.setupVerticalMetrics({name: (1000, 800 if name == ".notdef" else 500) for name in glyphs})
			font.setupVerticalHeader(ascent=800, descent=-200)
			font.setupFvar([("wght", 400, 400, 900, "Weight")], [])
			font.setupGvar({})
			# The equivalent parent uses a tent plus a delayed ramp instead of
			# the component's single ramp. Coefficient/map identity cannot prove this.
			rows = [[0, 0, 0], [100, 0, 0], [50, 0, 0], [0, 50, 100]]
			parent = {"conflict": 2, "matching": 1, "equivalent": 3}[mode]
			font.font[tag] = metric_table(tag, [(0, 1, 1), (0, 0.5, 1), (0.5, 1, 1)], rows, [0, 1, parent, parent, 2])
			font.font["head"].flags |= 2
			font.save(os.path.join(directory, f"{tag.lower()}-{mode}.ttf"))

	pen = TTGlyphPen(None)
	for left, top in ((50, 300), (250, 100)):
		pen.moveTo((left, 0))
		pen.lineTo((left + 100, 0))
		pen.lineTo((left + 100, top))
		pen.lineTo((left, top))
		pen.closePath()
	tops = pen.glyph()
	for mode in ("top-switch", "top-between-peaks", "top-bearing-dip"):
		glyphs = {".notdef": polygon([]), "tops": tops}
		font = builder(glyphs)
		font.setupHorizontalMetrics({".notdef": (600, 0), "tops": (600, 50)})
		font.setupVerticalMetrics({".notdef": (1000, 800), "tops": (1000, 500)})
		font.setupVerticalHeader(ascent=800, descent=-200)
		font.setupFvar([("wght", 400, 400, 900, "Weight")], [])
		if mode == "top-switch":
			supports = [(0, 0.5, 1), (0.5, 1, 1)]
			changes = [(0, 200), (-200, 200)]
		elif mode == "top-between-peaks":
			# Both support peaks agree with the bearing, but the upper edge
			# dips to 200 between them while the native origin stays at 800.
			supports = [(0.25, 0.75, 1), (0.75, 1, 1)]
			changes = [(-200, 200), (-200, 200)]
		else:
			supports = [(0, 0.5, 1)]
			changes = [(-100, 0)]
		variations = []
		for support, (first, second) in zip(supports, changes):
			deltas = [(0, 0)] * 2 + [(0, first)] * 2 + [(0, 0)] * 2 + [(0, second)] * 2 + [(0, 0)] * 4
			variations.append(TupleVariation({"wght": support}, deltas))
		font.setupGvar({"tops": variations})
		rows = [[0] * len(supports)]
		if mode == "top-bearing-dip":
			rows.append([100])
		vvar = metric_table("VVAR", supports, rows, [0, 0])
		vvar.table.TsbMap = buildDeltaSetIndexMap([0, 1 if mode == "top-bearing-dip" else 0])
		vvar.table.VOrgMap = buildDeltaSetIndexMap([0, 0])
		font.font["VVAR"] = vvar
		font.font["head"].flags |= 2
		font.save(os.path.join(directory, f"{mode}.ttf"))


def prepare_four_axis(directory):
	axes = [("wght", 400, 400, 900, "Weight"), ("wdth", 100, 100, 200, "Width"), ("opsz", 12, 12, 72, "Optical Size"), ("GRAD", 0, 0, 100, "Grade")]
	for mode in ("top-four-axis", "top-budget"):
		pen = TTGlyphPen(None)
		for left, top in ((50, 500), (250, 100)):
			pen.moveTo((left, 0))
			pen.lineTo((left + 100, 0))
			pen.lineTo((left + 100, top))
			pen.lineTo((left, top))
			pen.closePath()
		font = builder({".notdef": polygon([]), "tops": pen.glyph()})
		font.setupHorizontalMetrics({".notdef": (600, 0), "tops": (600, 50)})
		font.setupVerticalMetrics({".notdef": (1000, 800), "tops": (1000, 300)})
		font.setupVerticalHeader(ascent=800, descent=-200)
		font.setupFvar(axes, [])
		supports = []
		variations = []
		changes = [((0, 1, 1), 10)]
		if mode == "top-budget":
			# These functions cancel exactly, but their independent upper bounds
			# exceed the fixed top. The fallback grid exceeds the verification budget.
			changes = [((0, 1, 1), 500), ((0, 0.5, 1), -250), ((0.5, 1, 1), -500)]
		for tag, *_ in axes:
			for support, delta in changes:
				supports.append({tag: support})
				variations.append(TupleVariation({tag: support}, [(0, 0)] * 6 + [(0, delta)] * 2 + [(0, 0)] * 4))
		font.setupGvar({"tops": variations})
		vvar = metric_table("VVAR", [(0, 1, 1)], [[0]], [0, 0])
		regions = buildVarRegionList(supports, [axis[0] for axis in axes])
		vvar.table.VarStore = buildVarStore(regions, [buildVarData(list(range(len(supports))), [[0] * len(supports)])])
		vvar.table.TsbMap = buildDeltaSetIndexMap([0, 0])
		vvar.table.VOrgMap = buildDeltaSetIndexMap([0, 0])
		font.font["VVAR"] = vvar
		font.font["head"].flags |= 2
		font.save(os.path.join(directory, f"{mode}.ttf"))


def contours(font, location):
	pen = RecordingPen()
	font.getGlyphSet(location=location)["tops"].draw(pen)
	result = []
	points = []
	for operation, operands in pen.value:
		assert operation in ("moveTo", "lineTo", "closePath"), operation
		if operation == "closePath":
			result.append(tuple(sorted(points)))
			points = []
		else:
			points.extend(operands)
	assert len(result) == 2 and not points
	return tuple(sorted(result))


def check(source, target, mode):
	harfbuzz = os.environ.get("HB_SHAPE", "hb-shape")
	version = subprocess.check_output([harfbuzz, "--version"], text=True).splitlines()[0].split()[-1]
	harfbuzz_version = tuple(int(part) for part in version.split("."))
	print("HarfBuzz", version, flush=True)
	freetype = ct.CDLL(ctypes.util.find_library("freetype"))
	freetype.FT_Init_FreeType.argtypes = [ct.POINTER(ct.c_void_p)]
	freetype.FT_New_Face.argtypes = [ct.c_void_p, ct.c_char_p, ct.c_long, ct.POINTER(ct.POINTER(Face))]
	freetype.FT_Load_Glyph.argtypes = [ct.POINTER(Face), ct.c_uint, ct.c_int32]
	freetype.FT_Set_Char_Size.argtypes = [ct.POINTER(Face), ct.c_long, ct.c_long, ct.c_uint, ct.c_uint]
	freetype.FT_Set_Var_Design_Coordinates.argtypes = [ct.POINTER(Face), ct.c_uint, ct.POINTER(ct.c_long)]
	freetype.FT_Done_Face.argtypes = [ct.POINTER(Face)]
	freetype.FT_Done_FreeType.argtypes = [ct.c_void_p]
	freetype.FT_Library_Version.argtypes = [ct.c_void_p, ct.POINTER(ct.c_int), ct.POINTER(ct.c_int), ct.POINTER(ct.c_int)]
	library = ct.c_void_p()
	assert freetype.FT_Init_FreeType(ct.byref(library)) == 0
	major, minor, patch = ct.c_int(), ct.c_int(), ct.c_int()
	freetype.FT_Library_Version(library, ct.byref(major), ct.byref(minor), ct.byref(patch))
	freetype_version = (major.value, minor.value, patch.value)
	print("FreeType", ".".join(str(part) for part in freetype_version), flush=True)
	faces = []
	fonts = [TTFont(source), TTFont(target)]
	top = mode.startswith("top-")
	vertical = top or mode.startswith("vvar-")
	conflict = mode.endswith("conflict")
	four_axis = mode in ("top-four-axis", "top-budget")
	try:
		for path in (source, target):
			face = ct.POINTER(Face)()
			assert freetype.FT_New_Face(library, os.fsencode(path), 0, ct.byref(face)) == 0
			assert freetype.FT_Set_Char_Size(face, 0, 100 * 64, 72, 72) == 0
			faces.append(face)
		weights = (400, 525, 650, 775, 900) if top else (400, 500, 600, 650, 700, 800, 900)
		locations = [{"wght": weight} for weight in weights]
		if four_axis:
			locations = [dict(zip(("wght", "wdth", "opsz", "GRAD"), values)) for values in itertools.product((400, 900), (100, 200), (12, 72), (0, 100))]
			locations.append({"wght": 650, "wdth": 150, "opsz": 42, "GRAD": 50})
		for location in locations:
			weight = location["wght"]
			scalar = (weight - 400) / 500
			if top:
				designs = [contours(font, location) for font in fonts]
				assert designs[0] == designs[1], (weight, designs)
				if mode == "top-switch":
					expected = (300 if weight <= 650 else 300 - 200 * (weight - 650) / 250, 100 + 200 * (weight - 400) / 250 if weight <= 650 else 300)
					assert tuple(max(point[1] for point in contour) for contour in designs[0]) == expected
				elif four_axis:
					rise = 10 * (scalar + (location["wdth"] - 100) / 100 + (location["opsz"] - 12) / 60 + location["GRAD"] / 100) if mode == "top-four-axis" else 0
					assert tuple(max(point[1] for point in contour) for contour in designs[0]) == (500, 100 + rise)
				elif mode == "top-bearing-dip":
					assert max(point[1] for contour in designs[0] for point in contour) == 300 - 100 * (1 - abs(2 * scalar - 1))
			for index, (path, face) in enumerate(zip((source, target), faces)):
				coordinates = (ct.c_long * len(location))(*(int(value * 65536) for value in location.values()))
				assert freetype.FT_Set_Var_Design_Coordinates(face, len(location), coordinates) == 0
				for glyph in ((1,) if top else (1, 2, 3, 4)):
					assert freetype.FT_Load_Glyph(face, glyph, 2 | 8 | (16 if vertical else 0)) == 0
					slot = face.contents.glyph.contents
					advance = (slot.advance.y if vertical else slot.advance.x) / 64
					base = 100 if vertical else 60
					delta = 0 if top else 10
					if not top and (glyph == 4 or (index == 1 and conflict and glyph in (2, 3))):
						delta = 5
					assert abs(advance - (base + delta * scalar)) <= 1 / 64, (mode, weight, glyph, path, advance)
					if top:
						height = max(point[1] for contour in designs[index] for point in contour) / 10
						# CFF2 activates the explicit TSB map; the negative control
						# therefore loses 10 px of bearing at the interior crossing.
						bearing = (30 if four_axis else 50) if index == 1 else 80 - height
						bearings = [bearing]
						# FreeType 2.13.3 and 2.15.0 ignore the CFF2 TSB delta here.
						# A newer reader may apply it and match the encoded bearing.
						if mode == "top-bearing-dip" and index == 1 and freetype_version > (2, 15, 0):
							bearings.append(80 - height)
						assert any(abs(slot.metrics[6] / 64 - expected) <= 1 / 64 for expected in bearings), (mode, location, path, slot.metrics[6] / 64, bearings)
						print(mode, location, os.path.basename(path), "FreeType vertBearingY px", slot.metrics[6] / 64, flush=True)
						outline = slot.outline
						actual = sorted((outline.points[point].x / 64, outline.points[point].y / 64) for point in range(outline.points_count))
						expected = sorted((point[0] / 10, point[1] / 10) for contour in designs[index] for point in contour)
						assert len(actual) == len(expected)
						assert all(abs(first - second) <= 1 / 64 for before, after in zip(actual, expected) for first, second in zip(before, after)), (mode, weight, path, actual, expected)
					print(mode, weight, glyph, os.path.basename(path), "FreeType advance px", advance, flush=True)
				# HarfBuzz's OT metrics use the parent map even for TrueType. Check
				# both fonts against that independent metric contract, not FreeType's.
				text = "A" if top else "ABCD"
				variations = ",".join(f"{tag}={value}" for tag, value in location.items())
				shaped = json.loads(subprocess.check_output([harfbuzz, path, text, "--font-funcs=ot", f"--direction={'ttb' if vertical else 'ltr'}", "--font-size=1000", f"--variations={variations}", "--output-format=json"]))
				assert len(shaped) == len(text)
				for glyph, position in enumerate(shaped, 1):
					delta = 0 if top else 50 if glyph == 4 or (conflict and glyph in (2, 3)) else 100
					expected = (1000 if vertical else 600) + delta * scalar
					assert abs(position["ay" if vertical else "ax"] - (-expected if vertical else expected)) <= 1
					if vertical:
						origin = 800
						# Before 11.3.0, HarfBuzz derives the TrueType origin from
						# the varied upper edge plus the mapped TSB. Newer releases
						# use the native top phantom; CFF2 uses VORG in both versions.
						if top and mode != "top-bearing-dip" and index == 0 and harfbuzz_version < (11, 3, 0):
							origin = max(point[1] for contour in designs[index] for point in contour) + fonts[index]["vmtx"]["tops"][1]
						assert position["dy"] == -origin, (mode, weight, path, position, origin)
	finally:
		for font in fonts:
			font.close()
		for face in faces:
			freetype.FT_Done_Face(face)
		freetype.FT_Done_FreeType(library)


if __name__ == "__main__":
	if sys.argv[1] == "prepare":
		prepare(sys.argv[2])
	else:
		check(sys.argv[2], sys.argv[3], sys.argv[1])
