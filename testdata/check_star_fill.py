import sys

from fontTools.pens.recordingPen import RecordingPen
from fontTools.ttLib import TTFont


def center_winding(path):
	font = TTFont(path)
	pen = RecordingPen()
	font.getGlyphSet()[font.getGlyphOrder()[1]].draw(pen)
	vertices = []
	for operator, operands in pen.value:
		assert operator in ("moveTo", "lineTo", "closePath"), operator
		if operator != "closePath":
			vertices.append(operands[0])
	assert len(vertices) == 5
	winding = 0
	for start, end in zip(vertices, vertices[1:] + vertices[:1]):
		cross = (end[0] - start[0]) * (500 - start[1]) - (end[1] - start[1]) * (500 - start[0])
		if start[1] <= 500 < end[1] and cross > 0:
			winding += 1
		elif end[1] <= 500 < start[1] and cross < 0:
			winding -= 1
	return winding


# The TrueType nonzero rule fills the center, while CFF1's even-odd rule
# leaves it empty. This fallback is acceptable only with a reported loss.
assert abs(center_winding(sys.argv[1])) == 2
assert center_winding(sys.argv[1]) != 0
assert center_winding(sys.argv[2]) % 2 == 0
