import ctypes as ct
import ctypes.util
import json
import os
import struct
import subprocess
import sys

from fontTools.fontBuilder import FontBuilder
from fontTools.pens.ttGlyphPen import TTGlyphPen
from fontTools.ttLib import TTFont, newTable
from fontTools.ttLib.tables._g_l_y_f import Glyph, GlyphComponent
from fontTools.ttLib.tables.TupleVariation import TupleVariation
from fontTools.ttLib.tables import otTables
from fontTools.varLib.builder import buildVarRegionList, buildVarData, buildVarStore, buildDeltaSetIndexMap


class Variation(ct.Structure):
	_fields_ = [("tag", ct.c_uint32), ("value", ct.c_float)]


def check_vertical_harfbuzz(path, mode):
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
		for weight in (400, 650, 900):
			variation = Variation(int.from_bytes(b"wght", "big"), weight)
			harfbuzz.hb_font_set_variations(font, ct.byref(variation), 1)
			shaped = json.loads(subprocess.check_output([os.environ.get("HB_SHAPE", "hb-shape"), path, "ABCDEF", "--direction=ttb", "--font-size=1000", f"--variations=wght={weight}", "--output-format=json"]))
			assert len(shaped) == 6
			pen = 0
			expected_pen = 0
			for glyph, position in enumerate(shaped, 1):
				scalar = (weight - 400) / 500
				inherited = glyph in (1, 2, 4, 5)
				advance = 1000 + 200 * scalar if inherited else 1000
				origin = 900 + 100 * scalar if inherited else 900
				x_origin = 300 + 100 * scalar if inherited else 300
				if mode.startswith("metrics-vvar"):
					advance = 1000 + 300 * scalar
				if mode in ("metrics-vvar-origin", "metrics-vvar-bearing"):
					origin = 900 + 60 * scalar
				x, y = ct.c_int(), ct.c_int()
				assert harfbuzz.hb_font_get_glyph_v_origin(font, glyph, ct.byref(x), ct.byref(y))
				assert (x.value, y.value) == (x_origin, origin), (path, weight, glyph, x.value, y.value, origin)
				assert (position["dx"], position["dy"], position["ax"], position["ay"]) == (-x_origin, -origin, 0, -advance), (path, weight, glyph, position)
				assert pen + position["dy"] == expected_pen - origin
				pen += position["ay"]
				expected_pen -= advance
				assert pen == expected_pen
				print(os.path.basename(path), weight, glyph, "HB origin/pen px", y.value / 10, pen / 10, flush=True)
	finally:
		harfbuzz.hb_font_destroy(font)
		harfbuzz.hb_face_destroy(face)
		harfbuzz.hb_blob_destroy(blob)


def polygon(points):
	pen = TTGlyphPen(None)
	if points:
		pen.moveTo(points[0])
		for point in points[1:]:
			pen.lineTo(point)
		pen.closePath()
	return pen.glyph()


def builder(glyphs):
	font = FontBuilder(1000, isTTF=True)
	font.setupGlyphOrder(list(glyphs))
	font.setupCharacterMap({65 + index: name for index, name in enumerate(list(glyphs)[1:])})
	font.setupGlyf(glyphs)
	font.setupHorizontalMetrics({name: (700, 0) for name in glyphs})
	font.setupHorizontalHeader(ascent=900, descent=-100)
	font.setupNameTable({"familyName": "Placement Regression", "styleName": "Regular", "psName": "PlacementRegression"})
	font.setupOS2(sTypoAscender=900, sTypoDescender=-100, usWinAscent=900, usWinDescent=100)
	font.setupPost()
	return font


def prepare(directory):
	prepare_metrics(directory)
	prepare_crossing(directory)
	base = polygon([(0, 0), (200, 0), (200, 200), (0, 200)])
	scaled = Glyph()
	scaled.numberOfContours = -1
	component = GlyphComponent()
	component.glyphName = "base"
	component.x = 0
	component.y = 0
	component.transform = [[0.5, 0], [0, 0.5]]
	component.flags = 0x800
	scaled.components = [component]
	attached = Glyph()
	attached.numberOfContours = -1
	anchor = GlyphComponent()
	anchor.glyphName = "base"
	anchor.x = 0
	anchor.y = 0
	anchor.transform = [[0.5, 0], [0, 0.5]]
	anchor.flags = 0x1000
	follower = GlyphComponent()
	follower.glyphName = "base"
	follower.firstPt = 1
	follower.secondPt = 0
	follower.transform = [[0.5, 0], [0, 0.5]]
	follower.flags = 0
	attached.components = [anchor, follower]
	font = builder({".notdef": polygon([]), "base": base, "scaled": scaled, "attached": attached})
	font.setupFvar([("wght", 400, 400, 900, "Weight")], [])
	font.setupGvar({
		"scaled": [TupleVariation({"wght": (0, 1, 1)}, [(200, 0)] + [(0, 0)] * 4)],
		"attached": [TupleVariation({"wght": (0, 1, 1)}, [(0, 0), (100, 0)] + [(0, 0)] * 4)],
	})
	font.font["head"].flags |= 2
	font.save(os.path.join(directory, "composites.ttf"))
	for curved in (False, True):
		pen = TTGlyphPen(None)
		pen.moveTo((0, 0))
		for point in [(50, 0), (50, 50), (0, 50)]:
			pen.lineTo(point)
		pen.closePath()
		pen.moveTo((0, 100))
		if curved:
			pen.qCurveTo((350, 100), (350, 600))
		else:
			pen.lineTo((350, 100))
			pen.lineTo((350, 600))
		pen.lineTo((0, 600))
		pen.closePath()
		font = builder({".notdef": polygon([]), "caret": pen.glyph()})
		font.setupVerticalMetrics({".notdef": (1000, 800), "caret": (1000, 200)})
		font.setupVerticalHeader(ascent=800, descent=-200)
		gdef = newTable("GDEF")
		# Header, LigCaretList, coverage, LigGlyph, point-based CaretValue.
		gdef.decompile(struct.pack(">I16H", 0x10000, 0, 0, 12, 0, 6, 1, 12, 1, 1, 1, 1, 4, 2, 5, 0, 0), font.font)
		font.font["GDEF"] = gdef
		font.save(os.path.join(directory, "caret-curve.ttf" if curved else "caret.ttf"))
	for explicit in (False, True):
		font = builder({".notdef": polygon([]), "position": polygon([(50, 100), (350, 100), (350, 600), (50, 600)])})
		if explicit:
			font.setupVerticalMetrics({".notdef": (1000, 800), "position": (1000, 200)})
			font.setupVerticalHeader(ascent=800, descent=-200)
		font.save(os.path.join(directory, "vertical-explicit.ttf" if explicit else "vertical-synthesized.ttf"))


def prepare_crossing(directory):
	pen = TTGlyphPen(None)
	for left, bottom in ((50, 0), (250, 400)):
		pen.moveTo((left, bottom))
		pen.lineTo((left + 100, bottom))
		pen.lineTo((left + 100, bottom + 200))
		pen.lineTo((left, bottom + 200))
		pen.closePath()
	font = builder({".notdef": polygon([]), "crossing": pen.glyph()})
	font.setupHorizontalMetrics({".notdef": (700, 0), "crossing": (700, 50)})
	font.setupFvar([("wght", 400, 400, 900, "Weight")], [])
	font.setupGvar({"crossing": [TupleVariation({"wght": (0, 1, 1)}, [(200, 0)] * 4 + [(-200, 0)] * 4 + [(0, 0)] * 4)]})
	hvar = newTable("HVAR")
	hvar.table = otTables.HVAR()
	hvar.table.Version = 0x10000
	regions = buildVarRegionList([{"wght": (0, 0.5, 1)}], ["wght"])
	hvar.table.VarStore = buildVarStore(regions, [buildVarData([0], [[0], [0], [100]])])
	hvar.table.AdvWidthMap = buildDeltaSetIndexMap([0, 0])
	hvar.table.LsbMap = buildDeltaSetIndexMap([0, 2])
	hvar.table.RsbMap = None
	font.font["HVAR"] = hvar
	font.font["head"].flags |= 2
	font.save(os.path.join(directory, "crossing.ttf"))
	font.setupVerticalMetrics({".notdef": (1000, 800), "crossing": (1000, 200)})
	font.setupVerticalHeader(ascent=800, descent=-200)
	font.font["gvar"].variations["crossing"].append(TupleVariation({"wght": (0, 0.5, 1)}, [(0, 0)] * 10 + [(0, 100), (0, -100)]))
	font.save(os.path.join(directory, "crossing-vertical.ttf"))


def prepare_metrics(directory):
	base = polygon([(50, 0), (450, 0), (450, 700), (50, 700)])
	glyphs = {".notdef": polygon([]), "base": base}
	for name, children in [("flagged", [("base", 0x200)]), ("control", [("base", 0)]), ("nested", [("flagged", 0x200)]), ("last", [("control", 0x200), ("nested", 0x200)]), ("reverse", [("nested", 0x200), ("control", 0x200)])]:
		glyph = Glyph()
		glyph.numberOfContours = -1
		glyph.components = []
		for child, flags in children:
			component = GlyphComponent()
			component.glyphName = child
			component.x = component.y = 0
			component.flags = flags
			glyph.components.append(component)
		glyphs[name] = glyph
	font = builder(glyphs)
	font.setupHorizontalMetrics({name: (600, 0 if name == ".notdef" else 50) for name in glyphs})
	font.setupVerticalMetrics({name: (1000, 200) for name in glyphs})
	font.setupVerticalHeader(ascent=900, descent=-100)
	font.setupFvar([("wght", 400, 400, 900, "Weight")], [])
	font.setupGvar({"base": [TupleVariation({"wght": (0, 1, 1)}, [(0, 0)] * 4 + [(100, 0), (300, 0), (0, 100), (0, -100)])]})
	font.font["head"].flags |= 2
	font.save(os.path.join(directory, "metrics.ttf"))
	for name in ("flagged", "nested", "last"):
		font.font["vmtx"].metrics[name] = (800, 100)
	font.save(os.path.join(directory, "metrics-default.ttf"))
	for name in ("flagged", "nested", "last"):
		font.font["vmtx"].metrics[name] = (1000, 200)
	hvar = newTable("HVAR")
	hvar.table = otTables.HVAR()
	hvar.table.Version = 0x10000
	regions = buildVarRegionList([{"wght": (0, 1, 1)}], ["wght"])
	hvar.table.VarStore = buildVarStore(regions, [buildVarData([0], [[90], [40]])])
	hvar.table.AdvWidthMap = buildDeltaSetIndexMap([0] * len(glyphs))
	hvar.table.LsbMap = None
	hvar.table.RsbMap = None
	font.font["HVAR"] = hvar
	font.save(os.path.join(directory, "metrics-hvar.ttf"))
	hvar.table.LsbMap = buildDeltaSetIndexMap([1] * len(glyphs))
	font.save(os.path.join(directory, "metrics-hvar-lsb.ttf"))
	del font.font["HVAR"]
	vvar = newTable("VVAR")
	vvar.table = otTables.VVAR()
	vvar.table.Version = 0x10000
	vvar.table.VarStore = buildVarStore(regions, [buildVarData([0], [[300], [60], [40]])])
	vvar.table.AdvHeightMap = buildDeltaSetIndexMap([0] * len(glyphs))
	vvar.table.TsbMap = None
	vvar.table.BsbMap = None
	vvar.table.VOrgMap = None
	font.font["VVAR"] = vvar
	font.save(os.path.join(directory, "metrics-vvar.ttf"))
	vvar.table.VOrgMap = buildDeltaSetIndexMap([1] * len(glyphs))
	font.save(os.path.join(directory, "metrics-vvar-origin.ttf"))
	vvar.table.TsbMap = buildDeltaSetIndexMap([2] * len(glyphs))
	font.save(os.path.join(directory, "metrics-vvar-bearing.ttf"))


class Vector(ct.Structure):
	_fields_ = [("x", ct.c_long), ("y", ct.c_long)]


class Bitmap(ct.Structure):
	_fields_ = [("rows", ct.c_uint), ("width", ct.c_uint), ("pitch", ct.c_int), ("buffer", ct.c_void_p), ("grays", ct.c_ushort), ("mode", ct.c_ubyte), ("palette_mode", ct.c_ubyte), ("palette", ct.c_void_p)]


class Outline(ct.Structure):
	_fields_ = [("contours_count", ct.c_short), ("points_count", ct.c_short), ("points", ct.POINTER(Vector)), ("tags", ct.c_void_p), ("contours", ct.POINTER(ct.c_short)), ("flags", ct.c_int)]


class Slot(ct.Structure):
	_fields_ = [("library", ct.c_void_p), ("face", ct.c_void_p), ("next", ct.c_void_p), ("glyph_index", ct.c_uint), ("generic", ct.c_void_p * 2), ("metrics", ct.c_long * 8), ("linear", ct.c_long * 2), ("advance", Vector), ("format", ct.c_uint), ("bitmap", Bitmap), ("left", ct.c_int), ("top", ct.c_int), ("outline", Outline)]


class Face(ct.Structure):
	_fields_ = [("flags", ct.c_long * 5), ("family", ct.c_void_p), ("style", ct.c_void_p), ("sizes_count", ct.c_int), ("sizes", ct.c_void_p), ("charmaps_count", ct.c_int), ("charmaps", ct.c_void_p), ("generic", ct.c_void_p * 2), ("bbox", ct.c_long * 4), ("upem", ct.c_ushort), ("dimensions", ct.c_short * 7), ("glyph", ct.POINTER(Slot))]


def readers(source, converted, mode):
	freetype = ct.CDLL(ctypes.util.find_library("freetype"))
	freetype.FT_Init_FreeType.argtypes = [ct.POINTER(ct.c_void_p)]
	freetype.FT_New_Face.argtypes = [ct.c_void_p, ct.c_char_p, ct.c_long, ct.POINTER(ct.POINTER(Face))]
	freetype.FT_Load_Glyph.argtypes = [ct.POINTER(Face), ct.c_uint, ct.c_int32]
	freetype.FT_Set_Char_Size.argtypes = [ct.POINTER(Face), ct.c_long, ct.c_long, ct.c_uint, ct.c_uint]
	freetype.FT_Set_Var_Design_Coordinates.argtypes = [ct.POINTER(Face), ct.c_uint, ct.POINTER(ct.c_long)]
	freetype.FT_Done_Face.argtypes = [ct.POINTER(Face)]
	freetype.FT_Done_FreeType.argtypes = [ct.c_void_p]
	handle = ct.c_void_p()
	assert freetype.FT_Init_FreeType(ct.byref(handle)) == 0
	faces = []
	try:
		for path in (source, converted):
			face = ct.POINTER(Face)()
			assert freetype.FT_New_Face(handle, path.encode(), 0, ct.byref(face)) == 0
			faces.append(face)
			# FreeType 2.13's CFF loader scales vertical bearings even with NO_SCALE.
			# Set an identity 26.6 scale so all returned values stay in design units.
			assert freetype.FT_Set_Char_Size(face, 0, face.contents.upem, 72, 72) == 0
		if mode == "crossing":
			for path, face in zip((source, converted), faces):
				assert freetype.FT_Set_Char_Size(face, 0, 100 * 64, 72, 72) == 0
				for weight, expected in zip((400, 525, 650, 775, 900), (5, 10, 15, 10, 5)):
					coordinates = (ct.c_long * 1)(weight * 65536)
					assert freetype.FT_Set_Var_Design_Coordinates(face, 1, coordinates) == 0
					assert freetype.FT_Load_Glyph(face, 1, 2 | 8) == 0
					slot = face.contents.glyph.contents
					left = min(slot.outline.points[index].x for index in range(slot.outline.points_count)) / 64
					assert left == expected, (path, weight, left, expected)
					# FT_LOAD_RENDER checks the actual bitmap origin independently.
					assert freetype.FT_Load_Glyph(face, 1, 2 | 4 | 8) == 0
					slot = face.contents.glyph.contents
					assert slot.bitmap.width > 0 and slot.left == expected, (path, weight, slot.left)
					print(os.path.basename(path), weight, "outline/ink left", left, slot.left, flush=True)
		elif mode.startswith("metrics"):
			for path, face in zip((source, converted), faces):
				assert freetype.FT_Set_Char_Size(face, 0, 100 * 64, 72, 72) == 0
				for weight in (400, 650, 900):
					coordinates = (ct.c_long * 1)(weight * 65536)
					assert freetype.FT_Set_Var_Design_Coordinates(face, 1, coordinates) == 0
					for glyph in range(1, 7):
						assert freetype.FT_Load_Glyph(face, glyph, 2 | 8) == 0
						slot = face.contents.glyph.contents
						left = min(slot.outline.points[index].x for index in range(slot.outline.points_count)) / 64
						advance = slot.advance.x / 64
						scalar = (weight - 400) / 500
						inherited = glyph in (1, 2, 4, 5)
						expected = (5 - 10 * scalar, 60 + 20 * scalar) if inherited else (5, 60)
						print(os.path.basename(path), weight, glyph, "left/advance", left, advance, flush=True)
						assert (left, advance) == expected, (path, weight, glyph, left, advance, expected)
						assert freetype.FT_Load_Glyph(face, glyph, 2 | 8 | 16) == 0
						vertical_advance = face.contents.glyph.contents.advance.y / 64
						expected_vertical = 100 + 20 * scalar if inherited else 100
						if mode.startswith("metrics-vvar"):
							expected_vertical = 100 + 30 * scalar
						assert vertical_advance == expected_vertical, (path, weight, glyph, vertical_advance, expected_vertical)
						print(os.path.basename(path), weight, glyph, "vertical advance", vertical_advance, flush=True)
			check_vertical_harfbuzz(converted, mode)
		elif mode.startswith("vertical-"):
			metrics = []
			for face in faces:
				assert freetype.FT_Load_Glyph(face, 1, 3) == 0
				metrics.append(tuple(face.contents.glyph.contents.metrics))
			# Vertical placement depends on the difference between horizontal and
			# vertical bearings; unhinted outlines and horizontal metrics still agree.
			assert metrics[0][:5] == metrics[1][:5], metrics
			origins = [(metric[2] - metric[5], metric[3] + metric[6]) for metric in metrics]
			if mode == "vertical-explicit":
				assert origins[0] == origins[1] and metrics[0][7] == metrics[1][7], metrics
			else:
				assert origins[0] != origins[1], metrics
		elif mode == "composites":
			for weight in (400, 650, 900):
				coordinates = (ct.c_long * 1)(weight * 65536)
				for face in faces:
					assert freetype.FT_Set_Var_Design_Coordinates(face, 1, coordinates) == 0
				for glyph in (2, 3):
					outlines = []
					for face in faces:
						assert freetype.FT_Load_Glyph(face, glyph, 3) == 0
						outline = face.contents.glyph.contents.outline
						edges = []
						start = 0
						for contour in range(outline.contours_count):
							end = outline.contours[contour] + 1
							points = [(outline.points[index].x, outline.points[index].y) for index in range(start, end)]
							edges.extend(tuple(sorted((first, second))) for first, second in zip(points, points[1:] + points[:1]))
							start = end
						outlines.append(sorted(edges))
					assert outlines[0] == outlines[1], (weight, glyph, outlines)
					expected = 100 + (weight - 400) / 5 if glyph == 2 else 200
					assert max(point[0] for edge in outlines[0] for point in edge) == expected, (weight, glyph, outlines)
		else:
			harfbuzz = ct.CDLL(ctypes.util.find_library("harfbuzz"))
			harfbuzz.hb_ft_font_create_referenced.argtypes = [ct.POINTER(Face)]
			harfbuzz.hb_ft_font_create_referenced.restype = ct.c_void_p
			harfbuzz.hb_ft_font_set_load_flags.argtypes = [ct.c_void_p, ct.c_int]
			harfbuzz.hb_font_set_scale.argtypes = [ct.c_void_p, ct.c_int, ct.c_int]
			harfbuzz.hb_ot_layout_get_ligature_carets.argtypes = [ct.c_void_p, ct.c_int, ct.c_uint, ct.c_uint, ct.POINTER(ct.c_uint), ct.POINTER(ct.c_int)]
			harfbuzz.hb_font_destroy.argtypes = [ct.c_void_p]
			for face_index, face in enumerate(faces):
				font = harfbuzz.hb_ft_font_create_referenced(face)
				try:
					harfbuzz.hb_ft_font_set_load_flags(font, 3)
					harfbuzz.hb_font_set_scale(font, 1000, 1000)
					for direction, expected in ((4, 350), (6, -700)):
						if mode == "caret-fallback" and face_index == 1:
							expected = 350
						count = ct.c_uint(1)
						value = ct.c_int()
						harfbuzz.hb_ot_layout_get_ligature_carets(font, direction, 1, 0, ct.byref(count), ct.byref(value))
						assert count.value == 1 and value.value == expected, (face_index, direction, expected, count.value, value.value)
				finally:
					harfbuzz.hb_font_destroy(font)
	finally:
		for face in faces:
			freetype.FT_Done_Face(face)
		freetype.FT_Done_FreeType(handle)


if __name__ == "__main__":
	if sys.argv[1] == "prepare":
		prepare(sys.argv[2])
	elif sys.argv[1] == "extract":
		font = TTFont(sys.argv[2], fontNumber=0)
		assert font["maxp"].numGlyphs == 65535
		assert font["name"].getDebugName(6) == "NotoSansCJKjp-Regular"
		font.save(sys.argv[3])
	else:
		readers(sys.argv[2], sys.argv[3], sys.argv[1])
