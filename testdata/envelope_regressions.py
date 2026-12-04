"""Generated envelopes checked through FreeType and HarfBuzz, independently of Go."""

import ctypes as ct
import ctypes.util
import os
import sys

from placement_regressions import Face, Variation, builder, polygon, prepare_crossing
from fontTools.pens.ttGlyphPen import TTGlyphPen
from fontTools.pens.recordingPen import RecordingPen
from fontTools.ttLib import TTFont, newTable
from fontTools.ttLib.tables import otTables
from fontTools.ttLib.tables.TupleVariation import TupleVariation
from fontTools.varLib.builder import buildVarRegionList, buildVarData, buildVarStore, buildDeltaSetIndexMap


def prepare(directory):
	prepare_crossing(directory)
	for mode in ("advance", "origin", "bearing", "duplicate", "consistent-origin", "consistent-bearing"):
		font = TTFont(os.path.join(directory, "crossing-vertical.ttf"))
		vvar = newTable("VVAR")
		vvar.table = otTables.VVAR()
		vvar.table.Version = 0x10000
		supports = [{"wght": (0, 0.5, 1)}]
		items = [[300], [60], [40], [0]]
		if mode.startswith("consistent-"):
			items[1:3] = [[100], [100]]
		if mode == "duplicate":
			supports *= 2
			items = [[150, 150], [30, 30], [20, 20], [0, 0]]
		regions = buildVarRegionList(supports, ["wght"])
		vvar.table.VarStore = buildVarStore(regions, [buildVarData(list(range(len(supports))), items)])
		vvar.table.AdvHeightMap = buildDeltaSetIndexMap([0, 0])
		vvar.table.VOrgMap = buildDeltaSetIndexMap([3, 1]) if mode in ("origin", "consistent-origin") else None
		vvar.table.TsbMap = buildDeltaSetIndexMap([3, 2]) if mode in ("bearing", "consistent-bearing") else None
		vvar.table.BsbMap = None
		font["VVAR"] = vvar
		font.save(os.path.join(directory, f"crossing-{mode}.ttf"))
	for mode in ("start-peak", "peak-end", "two-axis", "stable-overlap", "overlap", "overlap-override", "isolated", "fractional-break"):
		pen = TTGlyphPen(None)
		for left, bottom in ((50, 0), (100 if mode in ("two-axis", "stable-overlap") else 250, 400)):
			pen.moveTo((left, bottom))
			pen.lineTo((left + 100, bottom))
			pen.lineTo((left + 100, bottom + 200))
			pen.lineTo((left, bottom + 200))
			pen.closePath()
		font = builder({".notdef": polygon([]), "envelope": pen.glyph()})
		font.setupHorizontalMetrics({".notdef": (700, 0), "envelope": (700, 50)})
		if mode == "two-axis":
			axes = [("wght", 100, 400, 900, "Weight"), ("wdth", 50, 100, 200, "Width")]
			supports = [{"wght": (-1, -1, 0)}, {"wght": (0, 1, 1)}, {"wdth": (0, 1, 1)}]
			deltas = [[(0, 0)] * 4 + [(-40, 0)] * 4, [(0, 0)] * 4 + [(-40, 0)] * 4, [(0, 0), (80, 0), (80, 0), (0, 0)] * 2]
			bearings = [0, 0, 0]
		elif mode == "stable-overlap":
			axes = [("wght", 400, 400, 900, "Weight")]
			supports = [{"wght": (0, 0.5, 1)}, {"wght": (0, 1, 1)}]
			deltas = [[(0, 0)] * 4 + [(-120, 0)] * 4, [(0, 0)] * 4 + [(240, 0)] * 4]
			bearings = [0, 0]
		else:
			axes = [("wght", 400, 400, 900, "Weight")]
			supports = [{"wght": (0, 1, 1)}, {"wght": (0.5, 0.5, 1)}]
			if mode in ("overlap", "overlap-override", "fractional-break"):
				supports[1] = {"wght": (0, 0.5, 1)}
			elif mode == "isolated":
				supports[1] = {"wght": (0.5, 0.5, 0.5)}
			if mode == "peak-end":
				axes = [("wght", 400, 900, 900, "Weight")]
				supports = [{"wght": (-1, -1, 0)}, {"wght": (-1, -0.5, -0.5)}]
			deltas = [[(200, 0)] * 4 + [(0, 0)] * 4, [(0, 0)] * 4 + [(-300, 0)] * 4]
			if mode == "fractional-break":
				deltas[1] = [(0, 0)] * 4 + [(-200, 0)] * 4
			bearings = [200, -200]
		font.setupFvar(axes, [])
		font.setupGvar({"envelope": [TupleVariation(support, delta + [(0, 0)] * 4) for support, delta in zip(supports, deltas)]})
		if mode == "overlap":
			# The minimum changes contour at 0.25, before either region's peak.
			supports = [{"wght": (0, 0.25, 0.5)}, {"wght": (0.25, 0.5, 1)}, {"wght": (0.5, 1, 1)}]
			bearings = [50, -100, 200]
		hvar = newTable("HVAR")
		hvar.table = otTables.HVAR()
		hvar.table.Version = 0x10000
		regions = buildVarRegionList(supports, [axis[0] for axis in axes])
		hvar.table.VarStore = buildVarStore(regions, [buildVarData(list(range(len(supports))), [[0] * len(supports), [0] * len(supports), bearings])])
		hvar.table.AdvWidthMap = buildDeltaSetIndexMap([0, 0])
		hvar.table.LsbMap = buildDeltaSetIndexMap([0, 2])
		hvar.table.RsbMap = None
		font.font["HVAR"] = hvar
		font.font["head"].flags |= 2
		font.save(os.path.join(directory, f"{mode}.ttf"))


def origin(path, weight):
	harfbuzz = ct.CDLL(ctypes.util.find_library("harfbuzz"))
	harfbuzz.hb_blob_create_from_file_or_fail.argtypes = [ct.c_char_p]
	harfbuzz.hb_blob_create_from_file_or_fail.restype = ct.c_void_p
	harfbuzz.hb_face_create.argtypes = [ct.c_void_p, ct.c_uint]
	harfbuzz.hb_face_create.restype = ct.c_void_p
	harfbuzz.hb_font_create.argtypes = [ct.c_void_p]
	harfbuzz.hb_font_create.restype = ct.c_void_p
	harfbuzz.hb_ot_font_set_funcs.argtypes = [ct.c_void_p]
	harfbuzz.hb_font_set_scale.argtypes = [ct.c_void_p, ct.c_int, ct.c_int]
	harfbuzz.hb_font_set_variations.argtypes = [ct.c_void_p, ct.POINTER(Variation), ct.c_uint]
	harfbuzz.hb_font_get_glyph_v_origin.argtypes = [ct.c_void_p, ct.c_uint, ct.POINTER(ct.c_int), ct.POINTER(ct.c_int)]
	harfbuzz.hb_font_destroy.argtypes = [ct.c_void_p]
	harfbuzz.hb_face_destroy.argtypes = [ct.c_void_p]
	harfbuzz.hb_blob_destroy.argtypes = [ct.c_void_p]
	blob = harfbuzz.hb_blob_create_from_file_or_fail(os.fsencode(path))
	assert blob
	face = harfbuzz.hb_face_create(blob, 0)
	font = harfbuzz.hb_font_create(face)
	try:
		harfbuzz.hb_ot_font_set_funcs(font)
		harfbuzz.hb_font_set_scale(font, 1000, 1000)
		variation = Variation(int.from_bytes(b"wght", "big"), weight)
		harfbuzz.hb_font_set_variations(font, ct.byref(variation), 1)
		x, y = ct.c_int(), ct.c_int()
		assert harfbuzz.hb_font_get_glyph_v_origin(font, 1, ct.byref(x), ct.byref(y))
		return y.value / 10
	finally:
		harfbuzz.hb_font_destroy(font)
		harfbuzz.hb_face_destroy(face)
		harfbuzz.hb_blob_destroy(blob)


def design_contours(font, location):
	coordinates = dict(zip((axis.axisTag for axis in font["fvar"].axes), location))
	glyphs = font.getGlyphSet(location=coordinates)
	pen = RecordingPen()
	glyphs[font.getGlyphOrder()[1]].draw(pen)
	contours = []
	points = []
	for operation, operands in pen.value:
		assert operation in ("moveTo", "lineTo", "closePath"), operation
		if operation == "closePath":
			contours.append(tuple(sorted(set(points))))
			points = []
		else:
			points.extend(operands)
	assert not points and len(contours) == 2
	assert all(len(contour) == 4 for contour in contours)
	return tuple(sorted(contours))


def check(source, target, mode):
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
	failures = []
	try:
		for path in (source, target):
			face = ct.POINTER(Face)()
			assert freetype.FT_New_Face(library, os.fsencode(path), 0, ct.byref(face)) == 0
			assert freetype.FT_Set_Char_Size(face, 0, 100 * 64, 72, 72) == 0
			faces.append(face)
		if mode == "two-axis":
			locations = [(weight, width) for weight in (100, 250, 400, 650, 900) for width in (50, 100, 150, 200)]
		elif mode.startswith("crossing-"):
			locations = [(weight,) for weight in (650, 400, 525, 775, 900)]
		elif mode in ("overlap", "overlap-override", "stable-overlap"):
			locations = [(weight,) for weight in (400, 462.5, 525, 587.5, 650, 775, 900)]
		else:
			# One F2DOT14 step on either side of the discontinuity.
			locations = [(weight,) for weight in (400, 525, 640, 650 - 500 / 16384, 650, 650 + 500 / 16384, 660, 775, 900)]
		for location in locations:
			designs = [design_contours(font, location) for font in fonts]
			for original, converted in zip(designs[0], designs[1]):
				for before, after in zip(original, converted):
					assert all(abs(first - second) <= 1 / 65536 for first, second in zip(before, after)), (mode, location, before, after)
			aligned = all(abs(value / 10 - round(value / 10)) < 1e-8 for contour in designs[0] for point in contour for value in point)
			print(location, "FontTools left units", *(min(point[0] for contour in design for point in contour) for design in designs), "exact bitmap control", aligned, flush=True)
			measurements = []
			for path, face in zip((source, target), faces):
				coordinates = (ct.c_long * len(location))(*(round(value * 65536) for value in location))
				assert freetype.FT_Set_Var_Design_Coordinates(face, len(location), coordinates) == 0
				assert freetype.FT_Load_Glyph(face, 1, 2 | 4 | 8) == 0
				slot = face.contents.glyph.contents
				bitmap = slot.bitmap
				mask = ct.string_at(bitmap.buffer, abs(bitmap.pitch) * bitmap.rows)
				measurement = (slot.left, slot.top, bitmap.width, bitmap.rows, mask, slot.advance.x / 64)
				if mode.startswith("crossing-"):
					assert freetype.FT_Load_Glyph(face, 1, 2 | 8 | 16) == 0
					measurement += (face.contents.glyph.contents.advance.y / 64, origin(path, location[0]))
				measurements.append(measurement)
				print(os.path.basename(path), location, "ink-left/advance", measurement[0], measurement[5:], flush=True)
			if measurements[0][5:] != measurements[1][5:] or ((aligned or mode == "two-axis") and measurements[0] != measurements[1]):
				failures.append((location, [(item[0:4], item[5:]) for item in measurements]))
			if mode in ("two-axis", "stable-overlap"):
				assert measurements[0][0] == measurements[1][0] == 5
			elif mode == "crossing-vertical" and location == (650,):
				assert (measurements[0][0], *measurements[0][6:]) == (15, 120, 90)
			elif mode in ("start-peak", "peak-end"):
				weight = location[0] if mode == "start-peak" else 1300 - location[0]
				expected = {640: 14, 650: -5, 775: 10}.get(weight)
				if expected is not None:
					assert measurements[0][0] == measurements[1][0] == expected, (location, [item[0] for item in measurements], expected)
		assert not failures, failures
	finally:
		for font in fonts:
			font.close()
		for face in faces:
			freetype.FT_Done_Face(face)
		freetype.FT_Done_FreeType(library)


if sys.argv[1] == "prepare":
	prepare(sys.argv[2])
else:
	check(sys.argv[2], sys.argv[3], sys.argv[1])
