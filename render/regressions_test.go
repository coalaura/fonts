package render

import (
	"bytes"
	"encoding/binary"
	"image"
	"math"
	"testing"

	"github.com/coalaura/fonts"
	"golang.org/x/image/math/fixed"
)

type metricVariation struct {
	tag   fonts.Tag
	delta int16
}

func TestTrueTypeHorizontalOrigin(t *testing.T) {
	source := loadFixture(t, "SourceSerif4-Regular.ttf")

	characters, err := source.CharacterMap()
	if err != nil {
		t.Fatal(err)
	}

	glyph, err := source.TrueTypeGlyph(characters['H'])
	if err != nil || glyph.Bounds.XMin != 44 {
		t.Fatalf("reviewed H fixture: %v, %v", glyph, err)
	}

	metrics, err := source.Metrics(false)
	if err != nil {
		t.Fatal(err)
	}

	metrics[characters['H']].Bearing = 244

	err = source.SetMetrics(false, metrics)
	if err != nil {
		t.Fatal(err)
	}

	face := newFace(t, source, Options{PixelsPerEm: 100})

	rectangle, mask, advance := glyphMask(t, face, fixed.Point26_6{}, 'H')
	if rectangle.Min.X != 24 || !hasInk(mask) {
		t.Fatalf("H must begin at pixel 24: %v", rectangle)
	}

	leftInk := false

	for row := range mask.Rect.Dy() {
		leftInk = leftInk || mask.AlphaAt(0, row).A != 0
	}

	if !leftInk {
		t.Fatal("H has no ink at pixel 24")
	}

	assertOriginBounds(t, face, 24.4, advance)
	assertAdvance(t, face, 'H', fixed.Int26_6(math.Round(78.8*64)))
}

func TestVariableHorizontalOrigin(t *testing.T) {
	source := originFixture(t)
	setRenderTable(t, source, "fvar", renderFvar())

	// Four contour points move +20; left/right phantoms move +50/+80.
	// xMin=44, lsb=244: instance origin is 44-244+50=-150.
	gvar := make([]byte, 26)
	binary.BigEndian.PutUint32(gvar, 0x10000)
	binary.BigEndian.PutUint16(gvar[4:], 1)
	binary.BigEndian.PutUint32(gvar[8:], 26)
	binary.BigEndian.PutUint16(gvar[12:], 2)
	binary.BigEndian.PutUint32(gvar[16:], 26)
	binary.BigEndian.PutUint16(gvar[24:], 10)
	gvar = append(gvar, 0, 1, 0, 10, 0, 10, 0x80, 0, 0x40, 0)
	gvar = append(gvar, 7, 20, 20, 20, 20, 50, 80, 0, 0, 0x87)

	setRenderTable(t, source, "gvar", gvar)

	face := newFace(t, source, Options{PixelsPerEm: 100, Coordinates: map[fonts.Tag]float64{"wght": 1}})
	assertOriginBounds(t, face, 21.4, fixed.I(63))

	rectangle, _, _ := glyphMask(t, face, fixed.Point26_6{}, 'H')
	if rectangle.Min.X != 21 {
		t.Fatalf("gvar origin: %v", rectangle)
	}

	// HVAR supplies authoritative advance and left-bearing deltas.
	store := renderVariationStore([]int16{90, 30})

	hvar := make([]byte, 20)
	binary.BigEndian.PutUint32(hvar, 0x10000)
	binary.BigEndian.PutUint32(hvar[4:], 30)
	binary.BigEndian.PutUint32(hvar[8:], 20)
	binary.BigEndian.PutUint32(hvar[12:], 25)
	hvar = append(hvar, 0, 0, 0, 1, 0, 0, 0, 0, 1, 1)
	hvar = append(hvar, store...)

	setRenderTable(t, source, "HVAR", hvar)

	face = newFace(t, source, Options{PixelsPerEm: 100, Coordinates: map[fonts.Tag]float64{"wght": 1}})
	assertOriginBounds(t, face, 27.4, fixed.I(69))

	rectangle, _, _ = glyphMask(t, face, fixed.Point26_6{}, 'H')
	if rectangle.Min.X != 27 {
		t.Fatalf("HVAR origin: %v", rectangle)
	}
}

func TestOutlineFillRules(t *testing.T) {
	outline := fonts.Outline{Segments: []fonts.Segment{
		{Op: fonts.MoveTo, Points: [3]fonts.Vector{{X: 500, Y: 900}}},
		{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: 735, Y: 176}}},
		{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: 120, Y: 624}}},
		{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: 880, Y: 624}}},
		{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: 265, Y: 176}}},
		{Op: fonts.ClosePath},
	}}

	spec := fonts.FontSpec{
		Flavor:     fonts.TrueType,
		UnitsPerEm: 1000,
		Family:     "Star",
		Style:      "Regular",
		Glyphs:     []fonts.Outline{{}, outline},
		Advances:   []uint16{1000, 1000},
		Characters: map[rune]uint16{'H': 1},
	}

	truetype, _, err := fonts.Create(spec)
	if err != nil {
		t.Fatal(err)
	}

	cff, _, err := truetype.Convert(fonts.CFF, fonts.ConvertOptions{})
	if err != nil {
		t.Fatal(err)
	}

	setRenderTable(t, cff, "CFF ", starCFF(1))

	cff2 := cff.Clone()
	cff2.DeleteTable("CFF ")

	setRenderTable(t, cff2, "CFF2", starCFF(2))

	formats := map[string]*fonts.Font{"TrueType": truetype, "CFF1": cff, "CFF2": cff2}

	for name, source := range formats {
		t.Run(name, func(t *testing.T) {
			decoded, err := source.Outline(1, nil)
			if err != nil || len(decoded.Segments) != len(outline.Segments) {
				t.Fatalf("star changed: %v, %v", decoded, err)
			}

			for index, segment := range decoded.Segments {
				if segment != outline.Segments[index] {
					t.Fatalf("star segment %d changed: %v", index, segment)
				}
			}

			face := newFace(t, source, Options{PixelsPerEm: 100})
			rectangle, mask, _ := glyphMask(t, face, fixed.P(0, 100), 'H')

			center := mask.AlphaAt(50-rectangle.Min.X, 50-rectangle.Min.Y).A
			want := uint8(255)

			if name == "CFF1" {
				want = 0
			}

			if center != want {
				t.Fatalf("center alpha = %d, want %d", center, want)
			}

			antialiased := false

			for _, alpha := range mask.Pix {
				antialiased = antialiased || alpha > 0 && alpha < 255
			}

			if !antialiased {
				t.Fatal("edges are not antialiased")
			}

			dot := fixed.Point26_6{X: 16, Y: fixed.I(100) + 32}

			shiftedRect, shifted, _ := glyphMask(t, face, dot, 'H')
			centerX, centerY := inkCenter(rectangle, mask)
			shiftedX, shiftedY := inkCenter(shiftedRect, shifted)

			if bytes.Equal(mask.Pix, shifted.Pix) || math.Abs(shiftedX-centerX-0.25) > 0.06 || math.Abs(shiftedY-centerY-0.5) > 0.06 {
				t.Fatalf("fractional placement: (%g, %g)", shiftedX-centerX, shiftedY-centerY)
			}
		})
	}
}

func TestTypographicLineMetrics(t *testing.T) {
	source := originFixture(t)

	header, _ := source.Table("hhea")
	binary.BigEndian.PutUint16(header[4:], 900)
	binary.BigEndian.PutUint16(header[6:], 65536-300)
	binary.BigEndian.PutUint16(header[8:], 100)

	setRenderTable(t, source, "hhea", header)

	os2, _ := source.Table("OS/2")
	binary.BigEndian.PutUint16(os2[62:], 0x80)
	binary.BigEndian.PutUint16(os2[68:], 700)
	binary.BigEndian.PutUint16(os2[70:], 65536-200)
	binary.BigEndian.PutUint16(os2[72:], 50)

	setRenderTable(t, source, "OS/2", os2)

	metrics := newFace(t, source, Options{PixelsPerEm: 100}).Metrics()
	if metrics.Height != fixed.I(95) || metrics.Ascent != fixed.I(70) || metrics.Descent != fixed.I(20) {
		t.Fatalf("typographic metrics: %+v", metrics)
	}

	binary.BigEndian.PutUint16(os2[62:], 0)
	setRenderTable(t, source, "OS/2", os2)

	metrics = newFace(t, source, Options{PixelsPerEm: 100}).Metrics()
	if metrics.Height != fixed.I(130) || metrics.Ascent != fixed.I(90) || metrics.Descent != fixed.I(30) {
		t.Fatalf("hhea fallback: %+v", metrics)
	}
}

func TestInstanceLineMetrics(t *testing.T) {
	source := originFixture(t)
	setRenderTable(t, source, "fvar", renderFvar())

	os2, _ := source.Table("OS/2")
	binary.BigEndian.PutUint16(os2[62:], 0x80)

	setRenderTable(t, source, "OS/2", os2)

	base := newFace(t, source, Options{PixelsPerEm: 100}).Metrics()

	variations := []metricVariation{
		{tag: "hasc", delta: 20},
		{tag: "hdsc", delta: -10},
		{tag: "hlgp", delta: 30},
		{tag: "xhgt", delta: 40},
		{tag: "cpht", delta: 50},
		{tag: "hcrs", delta: 60},
		{tag: "hcrn", delta: 70},
	}

	mvar := make([]byte, 12, 12+len(variations)*8)
	binary.BigEndian.PutUint32(mvar, 0x10000)
	binary.BigEndian.PutUint16(mvar[6:], 8)
	binary.BigEndian.PutUint16(mvar[8:], uint16(len(variations)))
	binary.BigEndian.PutUint16(mvar[10:], uint16(12+len(variations)*8))

	deltas := make([]int16, 0, len(variations))

	for index, variation := range variations {
		mvar = append(mvar, variation.tag...)
		mvar = binary.BigEndian.AppendUint16(mvar, 0)
		mvar = binary.BigEndian.AppendUint16(mvar, uint16(index))

		deltas = append(deltas, variation.delta)
	}

	mvar = append(mvar, renderVariationStore(deltas)...)

	setRenderTable(t, source, "MVAR", mvar)

	metrics := newFace(t, source, Options{PixelsPerEm: 100, Coordinates: map[fonts.Tag]float64{"wght": 1}}).Metrics()

	want := base
	want.Ascent += fixed.I(2)
	want.Descent += fixed.I(1)
	want.Height += fixed.I(6)
	want.XHeight += fixed.I(4)
	want.CapHeight += fixed.I(5)
	want.CaretSlope = want.CaretSlope.Add(image.Pt(70, 60))

	if metrics != want {
		t.Fatalf("MVAR metrics: %+v, want %+v", metrics, want)
	}
}

func TestSourceSerifOpticalHeight(t *testing.T) {
	names := []string{"SourceSerif4Variable-Roman.ttf", "SourceSerif4Variable-Roman.otf"}
	heights := map[float64]float64{8: 50.8, 60: 45.2}

	for _, name := range names {
		source := loadFixture(t, name)

		for opticalSize, expected := range heights {
			face := newFace(t, source, Options{PixelsPerEm: 100, Coordinates: map[fonts.Tag]float64{"opsz": opticalSize}})

			actual := float64(face.Metrics().XHeight) / 64
			if math.Abs(actual-expected) > 1.0/64 {
				t.Errorf("%s opsz=%g: x-height %g, want %g", name, opticalSize, actual, expected)
			}
		}
	}
}

func TestPrepareWithoutDecodingOutlines(t *testing.T) {
	source := originFixture(t)

	cff2, _, err := source.Convert(fonts.CFF, fonts.ConvertOptions{})
	if err != nil {
		t.Fatal(err)
	}

	cff2.DeleteTable("CFF ")

	data := starCFF(2)
	data[22] = 0 // An invalid charstring operator, with valid indexes and hmtx.

	setRenderTable(t, cff2, "CFF2", data)
	setRenderTable(t, cff2, "fvar", renderFvar())
	setRenderTable(t, source, "fvar", renderFvar())
	setRenderTable(t, source, "glyf", []byte{0})

	formats := map[string]*fonts.Font{"TrueType": source, "CFF2": cff2}

	for name, source := range formats {
		t.Run(name, func(t *testing.T) {
			face := newFace(t, source, Options{PixelsPerEm: 100, Coordinates: map[fonts.Tag]float64{"wght": 1}})

			advance, ok := face.GlyphAdvance('H')
			if !ok || advance != fixed.I(60) {
				t.Fatalf("advance=%v ok=%v", advance, ok)
			}

			allocations := testing.AllocsPerRun(100, func() {
				face.GlyphAdvance('H')
			})

			if allocations != 0 {
				t.Fatalf("GlyphAdvance allocated %g times", allocations)
			}

			_, _, ok = face.GlyphBounds('H')
			if ok {
				t.Fatal("malformed outline accepted")
			}
		})
	}
}

func originFixture(t *testing.T) *fonts.Font {
	t.Helper()

	outline := fonts.Outline{Segments: []fonts.Segment{
		{Op: fonts.MoveTo, Points: [3]fonts.Vector{{X: 44, Y: 0}}},
		{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: 44, Y: 700}}},
		{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: 544, Y: 700}}},
		{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: 544, Y: 0}}},
		{Op: fonts.ClosePath},
	}}

	spec := fonts.FontSpec{
		Flavor:     fonts.TrueType,
		UnitsPerEm: 1000,
		Family:     "Origin",
		Style:      "Regular",
		Glyphs:     []fonts.Outline{{}, outline},
		Advances:   []uint16{600, 600},
		Characters: map[rune]uint16{'H': 1},
	}

	source, _, err := fonts.Create(spec)
	if err != nil {
		t.Fatal(err)
	}

	err = source.SetMetrics(false, []fonts.Metric{{Advance: 600}, {Advance: 600, Bearing: 244}})
	if err != nil {
		t.Fatal(err)
	}

	return source
}

func assertOriginBounds(t *testing.T, face *Face, minimum float64, advance fixed.Int26_6) {
	t.Helper()

	bounds, actualAdvance, ok := face.GlyphBounds('H')
	if !ok || bounds.Min.X != fixed.Int26_6(math.Floor(minimum*64)) || actualAdvance != advance {
		t.Fatalf("bounds=%v advance=%v ok=%v; want min=%g advance=%v", bounds, actualAdvance, ok, minimum, advance)
	}

	assertAdvance(t, face, 'H', advance)
}

func setRenderTable(t *testing.T, source *fonts.Font, tag fonts.Tag, data []byte) {
	t.Helper()

	err := source.SetTable(tag, data)
	if err != nil {
		t.Fatal(err)
	}
}

func renderFvar() []byte {
	data := make([]byte, 36)
	binary.BigEndian.PutUint32(data, 0x10000)
	binary.BigEndian.PutUint16(data[4:], 16)
	binary.BigEndian.PutUint16(data[6:], 2)
	binary.BigEndian.PutUint16(data[8:], 1)
	binary.BigEndian.PutUint16(data[10:], 20)
	binary.BigEndian.PutUint16(data[14:], 8)
	copy(data[16:], "wght")
	binary.BigEndian.PutUint32(data[28:], 0x10000)
	binary.BigEndian.PutUint16(data[34:], 256)

	return data
}

func renderVariationStore(deltas []int16) []byte {
	// One region, one axis, and one item per delta; peak at normalized +1.
	data := []byte{0, 1, 0, 0, 0, 12, 0, 1, 0, 0, 0, 22, 0, 1, 0, 1, 0, 0, 0x40, 0, 0x40, 0}
	data = binary.BigEndian.AppendUint16(data, uint16(len(deltas)))
	data = append(data, 0, 1, 0, 1, 0, 0)

	for _, delta := range deltas {
		data = binary.BigEndian.AppendUint16(data, uint16(delta))
	}

	return data
}

func starCFF(version int) []byte {
	program := []byte{}
	points := [][2]int16{{500, 900}, {235, -724}, {-615, 448}, {760, 0}, {-615, -448}}

	for index, point := range points {
		program = append(program, 28)
		program = binary.BigEndian.AppendUint16(program, uint16(point[0]))
		program = append(program, 28)
		program = binary.BigEndian.AppendUint16(program, uint16(point[1]))
		operator := byte(5)

		if index == 0 {
			operator = 21
		}

		program = append(program, operator)
	}

	if version == 1 {
		// Name, Top DICT, empty String and Global Subr INDEXes; CharStrings at 21.
		data := []byte{1, 0, 4, 1, 0, 1, 1, 1, 2, 'S', 0, 1, 1, 1, 3, 160, 17, 0, 0, 0, 0}
		data = append(data, 0, 2, 1, 1, 2, byte(len(program)+3), 14)
		data = append(data, program...)

		return append(data, 14)
	}

	// Top DICT: CharStrings at 14 and FDArray after the CharStrings INDEX.
	data := []byte{2, 0, 5, 0, 5, 153, 17, byte(14 + 8 + len(program) + 139), 12, 36, 0, 0, 0, 0}
	data = append(data, 0, 0, 0, 2, 1, 1, 1, byte(len(program)+1))
	data = append(data, program...)
	data = append(data, 0, 0, 0, 1, 1, 1, 1)

	return data
}
