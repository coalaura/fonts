package render

import (
	"encoding/binary"
	"image"
	"testing"

	"github.com/coalaura/fonts"
	fontdata "github.com/coalaura/fonts/internal/font"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

func TestCompositeVariableMetrics(t *testing.T) {
	source := originFixture(t)

	base, err := source.TrueTypeGlyph(1)
	if err != nil {
		t.Fatal(err)
	}

	component := fonts.Component{GlyphID: 1, Flags: 0x202, Transform: [4]int16{16384, 0, 0, 16384}}
	flagged := &fonts.TrueTypeGlyph{Bounds: base.Bounds, Components: []fonts.Component{component}}
	component.Flags = 2
	control := &fonts.TrueTypeGlyph{Bounds: base.Bounds, Components: []fonts.Component{component}}
	component.Flags = 0x202
	component.GlyphID = 3

	last := component
	last.GlyphID = 2

	nested := &fonts.TrueTypeGlyph{Bounds: base.Bounds, Components: []fonts.Component{component, last}}
	glyphs := []*fonts.TrueTypeGlyph{{}, base, flagged, control, nested}

	glyf := make([]byte, 0, 256)
	loca := make([]byte, 0, 24)

	for _, glyph := range glyphs {
		loca = binary.BigEndian.AppendUint32(loca, uint32(len(glyf)))

		encoded, encodeErr := fontdata.EncodeGlyph(glyph)
		if encodeErr != nil {
			t.Fatal(encodeErr)
		}

		glyf = append(glyf, encoded...)
	}

	loca = binary.BigEndian.AppendUint32(loca, uint32(len(glyf)))

	head, _ := source.Table("head")
	binary.BigEndian.PutUint16(head[50:], 1)

	maxp, _ := source.Table("maxp")
	binary.BigEndian.PutUint16(maxp[4:], 5)

	setRenderTable(t, source, "head", head)
	setRenderTable(t, source, "maxp", maxp)
	setRenderTable(t, source, "loca", loca)
	setRenderTable(t, source, "glyf", glyf)

	err = source.SetMetrics(false, []fonts.Metric{{Advance: 600}, {Advance: 600}, {Advance: 500}, {Advance: 600}, {Advance: 400}})
	if err != nil {
		t.Fatal(err)
	}

	err = source.SetCharacterMap(map[rune]uint16{'A': 1, 'B': 2, 'C': 3, 'D': 4})
	if err != nil {
		t.Fatal(err)
	}

	fvar := renderFvar()
	binary.BigEndian.PutUint32(fvar[20:], 100<<16)
	binary.BigEndian.PutUint32(fvar[24:], 400<<16)
	binary.BigEndian.PutUint32(fvar[28:], 900<<16)

	setRenderTable(t, source, "fvar", fvar)

	gvar := make([]byte, 44)
	binary.BigEndian.PutUint32(gvar, 0x10000)
	binary.BigEndian.PutUint16(gvar[4:], 1)
	binary.BigEndian.PutUint32(gvar[8:], 44)
	binary.BigEndian.PutUint16(gvar[12:], 5)
	binary.BigEndian.PutUint16(gvar[14:], 1)
	binary.BigEndian.PutUint32(gvar[16:], 44)

	for index := 2; index <= 5; index++ {
		binary.BigEndian.PutUint32(gvar[20+index*4:], 18)
	}

	// Only the base's right phantom (point 5) moves, by 200 design units.
	gvar = append(gvar, 0, 1, 0, 10, 0, 7, 0xa0, 0, 0x40, 0, 1, 0, 5, 0x40, 0, 200, 0x80, 0)

	setRenderTable(t, source, "gvar", gvar)

	defaults := []map[fonts.Tag]float64{nil, {"wght": 400}}

	for _, coordinates := range defaults {
		defaultFace := newFace(t, source, Options{PixelsPerEm: 100, Coordinates: coordinates})

		for character := 'A'; character <= 'D'; character++ {
			assertDrawAdvance(t, defaultFace, character, 60)
		}
	}

	face := newFace(t, source, Options{PixelsPerEm: 100, Coordinates: map[fonts.Tag]float64{"wght": 900}})
	wants := map[rune]int{'A': 80, 'B': 80, 'C': 60, 'D': 80}

	for character, want := range wants {
		assertDrawAdvance(t, face, character, want)
	}

	hvar := make([]byte, 20)
	binary.BigEndian.PutUint32(hvar, 0x10000)
	binary.BigEndian.PutUint32(hvar[4:], 25)
	binary.BigEndian.PutUint32(hvar[8:], 20)
	hvar = append(hvar, 0, 0, 0, 1, 0)
	hvar = append(hvar, renderVariationStore([]int16{90})...)

	setRenderTable(t, source, "HVAR", hvar)

	face = newFace(t, source, Options{PixelsPerEm: 100, Coordinates: map[fonts.Tag]float64{"wght": 900}})

	hvarWants := map[rune]int{'A': 69, 'B': 59, 'C': 69, 'D': 49}

	for character, want := range hvarWants {
		assertDrawAdvance(t, face, character, want)
	}
}

func TestCFFThinHorizontalStroke(t *testing.T) {
	spec := fonts.FontSpec{
		Flavor:     fonts.CFF,
		UnitsPerEm: 1000,
		Family:     "Thin stroke",
		Style:      "Regular",
		Glyphs: []fonts.Outline{{}, {Segments: []fonts.Segment{
			{Op: fonts.MoveTo, Points: [3]fonts.Vector{{X: 0, Y: 0}}},
			{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: 500, Y: 0}}},
			{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: 500, Y: 1}}},
			{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: 0, Y: 1}}},
			{Op: fonts.ClosePath},
		}}},
		Advances:   []uint16{600, 600},
		Characters: map[rune]uint16{'H': 1},
	}

	source, _, err := fonts.Create(spec)
	if err != nil {
		t.Fatal(err)
	}

	face := newFace(t, source, Options{PixelsPerEm: 32})

	for fraction := 3; fraction < 64; fraction++ {
		dot := fixed.Point26_6{Y: fixed.I(10) + fixed.Int26_6(fraction)}
		_, mask, _ := glyphMask(t, face, dot, 'H')

		alpha := mask.AlphaAt(8, 0).A
		if alpha < 7 || alpha > 9 {
			t.Fatalf("baseline fraction %d: alpha %d, want ~8", fraction, alpha)
		}
	}
}

func assertDrawAdvance(t *testing.T, face *Face, character rune, pixels int) {
	t.Helper()

	assertAdvance(t, face, character, fixed.I(pixels))

	drawer := font.Drawer{Dst: image.NewRGBA(image.Rect(0, 0, 200, 200)), Src: image.Black, Face: face, Dot: fixed.P(7, 100)}
	drawer.DrawString(string(character))

	if drawer.Dot.X != fixed.I(7+pixels) {
		t.Fatalf("%c pen: %v, want %d", character, drawer.Dot.X, 7+pixels)
	}
}
