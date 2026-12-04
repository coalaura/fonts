import ctypes as ct
import ctypes.util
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
	for mode in ("top-switch", "top-between-peaks"):
		glyphs = {".notdef": polygon([]), "tops": tops}
		font = builder(glyphs)
		font.setupHorizontalMetrics({".notdef": (600, 0), "tops": (600, 50)})
		font.setupVerticalMetrics({".notdef": (1000, 800), "tops": (1000, 500)})
		font.setupVerticalHeader(ascent=800, descent=-200)
		font.setupFvar([("wght", 400, 400, 900, "Weight")], [])
		if mode == "top-switch":
			supports = [(0, 0.5, 1), (0.5, 1, 1)]
			changes = [(0, 200), (-200, 200)]
		else:
			# Both support peaks agree with the bearing, but the upper edge
			# dips to 200 between them while the native origin stays at 800.
			supports = [(0.25, 0.75, 1), (0.75, 1, 1)]
			changes = [(-200, 200), (-200, 200)]
		variations = []
		for support, (first, second) in zip(supports, changes):
			deltas = [(0, 0)] * 2 + [(0, first)] * 2 + [(0, 0)] * 2 + [(0, second)] * 2 + [(0, 0)] * 4
			variations.append(TupleVariation({"wght": support}, deltas))
		font.setupGvar({"tops": variations})
		vvar = metric_table("VVAR", supports, [[0, 0]], [0, 0])
		vvar.table.TsbMap = buildDeltaSetIndexMap([0, 0])
		vvar.table.VOrgMap = buildDeltaSetIndexMap([0, 0])
		font.font["VVAR"] = vvar
		font.font["head"].flags |= 2
		font.save(os.path.join(directory, f"{mode}.ttf"))


def contours(font, weight):
	pen = RecordingPen()
	font.getGlyphSet(location={"wght": weight})["tops"].draw(pen)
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
	library = ct.c_void_p()
	assert freetype.FT_Init_FreeType(ct.byref(library)) == 0
	faces = []
	fonts = [TTFont(source), TTFont(target)]
	top = mode.startswith("top-")
	vertical = top or mode.startswith("vvar-")
	conflict = mode.endswith("conflict")
	try:
		for path in (source, target):
			face = ct.POINTER(Face)()
			assert freetype.FT_New_Face(library, os.fsencode(path), 0, ct.byref(face)) == 0
			assert freetype.FT_Set_Char_Size(face, 0, 100 * 64, 72, 72) == 0
			faces.append(face)
		weights = (400, 525, 650, 775, 900) if top else (400, 500, 600, 650, 700, 800, 900)
		for weight in weights:
			scalar = (weight - 400) / 500
			if top:
				designs = [contours(font, weight) for font in fonts]
				assert designs[0] == designs[1], (weight, designs)
				if mode == "top-switch":
					expected = (300 if weight <= 650 else 300 - 200 * (weight - 650) / 250, 100 + 200 * (weight - 400) / 250 if weight <= 650 else 300)
					assert tuple(max(point[1] for point in contour) for contour in designs[0]) == expected
			for index, (path, face) in enumerate(zip((source, target), faces)):
				coordinate = ct.c_long(weight * 65536)
				assert freetype.FT_Set_Var_Design_Coordinates(face, 1, ct.byref(coordinate)) == 0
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
						bearing = 50 if index == 1 else 80 - height
						assert abs(slot.metrics[6] / 64 - bearing) <= 1 / 64, (mode, weight, path, slot.metrics[6] / 64, bearing)
						outline = slot.outline
						actual = sorted((outline.points[point].x / 64, outline.points[point].y / 64) for point in range(outline.points_count))
						expected = sorted((point[0] / 10, point[1] / 10) for contour in designs[index] for point in contour)
						assert len(actual) == len(expected)
						assert all(abs(first - second) <= 1 / 64 for before, after in zip(actual, expected) for first, second in zip(before, after)), (mode, weight, path, actual, expected)
					print(mode, weight, glyph, os.path.basename(path), "FreeType advance px", advance, flush=True)
				# HarfBuzz's OT metrics use the parent map even for TrueType. Check
				# both fonts against that independent metric contract, not FreeType's.
				text = "A" if top else "ABCD"
				shaped = json.loads(subprocess.check_output([harfbuzz, path, text, "--font-funcs=ot", f"--direction={'ttb' if vertical else 'ltr'}", "--font-size=1000", f"--variations=wght={weight}", "--output-format=json"]))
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
						if top and index == 0 and harfbuzz_version < (11, 3, 0):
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
