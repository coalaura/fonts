import ctypes as ct
import ctypes.util
import sys


class Bitmap(ct.Structure):
	_fields_ = [
		("rows", ct.c_uint),
		("width", ct.c_uint),
		("pitch", ct.c_int),
		("buffer", ct.POINTER(ct.c_ubyte)),
		("num_grays", ct.c_ushort),
		("pixel_mode", ct.c_ubyte),
		("palette_mode", ct.c_ubyte),
		("palette", ct.c_void_p),
	]


class GlyphSlot(ct.Structure):
	_fields_ = [
		("library", ct.c_void_p),
		("face", ct.c_void_p),
		("next", ct.c_void_p),
		("glyph_index", ct.c_uint),
		("generic", ct.c_void_p * 2),
		("metrics", ct.c_long * 8),
		("linear_advances", ct.c_long * 2),
		("advance", ct.c_long * 2),
		("format", ct.c_uint),
		("bitmap", Bitmap),
		("bitmap_left", ct.c_int),
		("bitmap_top", ct.c_int),
	]


class Face(ct.Structure):
	_fields_ = [
		("counts_flags", ct.c_long * 5),
		("family_name", ct.c_char_p),
		("style_name", ct.c_char_p),
		("num_fixed_sizes", ct.c_int),
		("available_sizes", ct.c_void_p),
		("num_charmaps", ct.c_int),
		("charmaps", ct.c_void_p),
		("generic", ct.c_void_p * 2),
		("bbox", ct.c_long * 4),
		("units_per_em", ct.c_ushort),
		("dimensions", ct.c_short * 7),
		("glyph", ct.POINTER(GlyphSlot)),
	]


library = ct.CDLL(ctypes.util.find_library("freetype"))
library.FT_Init_FreeType.argtypes = [ct.POINTER(ct.c_void_p)]
library.FT_New_Face.argtypes = [ct.c_void_p, ct.c_char_p, ct.c_long, ct.POINTER(ct.POINTER(Face))]
library.FT_Set_Pixel_Sizes.argtypes = [ct.POINTER(Face), ct.c_uint, ct.c_uint]
library.FT_Load_Glyph.argtypes = [ct.POINTER(Face), ct.c_uint, ct.c_int32]
library.FT_Done_Face.argtypes = [ct.POINTER(Face)]
library.FT_Done_FreeType.argtypes = [ct.c_void_p]
handle = ct.c_void_p()
assert library.FT_Init_FreeType(ct.byref(handle)) == 0


def sample(path):
	face = ct.POINTER(Face)()
	assert library.FT_New_Face(handle, path.encode(), 0, ct.byref(face)) == 0
	try:
		assert library.FT_Set_Pixel_Sizes(face, 0, 1000) == 0
		# FT_LOAD_RENDER | FT_LOAD_NO_HINTING: compare actual filled interiors.
		assert library.FT_Load_Glyph(face, 1, 6) == 0
		slot = face.contents.glyph.contents
		bitmap = slot.bitmap
		assert bitmap.pixel_mode == 2 and bitmap.pitch > 0
		values = []
		for horizontal in (200, 400, 600):
			column = horizontal - slot.bitmap_left
			row = slot.bitmap_top - 300
			assert 0 <= column < bitmap.width and 0 <= row < bitmap.rows
			values.append(bitmap.buffer[row * bitmap.pitch + column])
		return values
	finally:
		library.FT_Done_Face(face)


try:
	source = sample(sys.argv[1])
	converted = sample(sys.argv[2])
	assert source == [255, 255, 255], source
	assert converted == [255, 255, 255], converted
	# Also evaluate CFF1's portable even-odd fill directly. Some FreeType
	# builds tolerate nonzero-winding overlap, so raster equality alone would
	# not catch a converter that merely copies the overlapping contours.
	from fontTools.ttLib import TTFont
	from fontTools.pens.recordingPen import RecordingPen
	font = TTFont(sys.argv[2])
	pen = RecordingPen()
	font.getGlyphSet()[font.getGlyphOrder()[1]].draw(pen)
	contours = []
	for operator, points in pen.value:
		if operator == "moveTo":
			contours.append([points[0]])
		elif operator == "lineTo":
			contours[-1].append(points[0])
		else:
			assert operator == "closePath", operator
	for horizontal in (200, 400, 600):
		crossings = 0
		for contour in contours:
			for start, end in zip(contour, contour[1:] + contour[:1]):
				if (start[1] > 300) != (end[1] > 300):
					intersection = start[0] + (300 - start[1]) * (end[0] - start[0]) / (end[1] - start[1])
					crossings += intersection > horizontal
		assert crossings % 2 == 1, (horizontal, crossings)
finally:
	library.FT_Done_FreeType(handle)
