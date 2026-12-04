package render

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/draw"
	"math"
	"os"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/woff"
	"github.com/coalaura/fonts/woff2"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

type encodingCase struct {
	name   string
	encode func(*fonts.Font) ([]byte, error)
}

func TestPlacement(t *testing.T) {
	source := loadFixture(t, "SourceSerif4-Regular.ttf")
	face := newFace(t, source, Options{PixelsPerEm: 100})
	baseline := fixed.P(10, 80)

	rectangle, mask, advance := glyphMask(t, face, baseline, 'H')
	if rectangle != image.Rect(14, 13, 85, 80) {
		t.Fatalf("H at baseline: got %v, want (14,13)-(85,80)", rectangle)
	}

	if advance != fixed.Int26_6(math.Round(78.8*64)) || !hasInk(mask) {
		t.Fatalf("H advance %v or empty mask", advance)
	}

	descender, _, _ := glyphMask(t, face, baseline, 'g')
	if descender.Min.Y >= 80 || descender.Max.Y <= 80 {
		t.Fatalf("g must cross baseline: %v", descender)
	}

	italic := newFace(t, loadFixture(t, "SourceSerif4-BoldIt.ttf"), Options{PixelsPerEm: 100})

	negative, negativeMask, _ := glyphMask(t, italic, baseline, 'j')
	if negative.Min.X >= 10 || !hasInk(negativeMask) {
		t.Fatalf("j lost its negative bearing: %v", negative)
	}

	canvas := image.NewRGBA(image.Rect(0, 0, 120, 110))

	drawer := font.Drawer{
		Dst:  canvas,
		Src:  image.Black,
		Face: face,
		Dot:  baseline,
	}

	drawer.DrawString("H")

	expected := image.NewRGBA(canvas.Bounds())
	draw.DrawMask(expected, rectangle, image.Black, image.Point{}, mask, image.Point{}, draw.Over)

	if !bytes.Equal(canvas.Pix, expected.Pix) || drawer.Dot.X != baseline.X+advance {
		t.Fatal("Drawer placement or advance differs from Glyph")
	}
}

func TestFractionalPosition(t *testing.T) {
	face := newFace(t, loadFixture(t, "SourceSerif4-Regular.ttf"), Options{PixelsPerEm: 100})
	base := fixed.P(10, 80)
	rectangle, mask, _ := glyphMask(t, face, base, 'o')
	fractional := fixed.Point26_6{X: base.X + 16, Y: base.Y + 32}

	shiftedRect, shiftedMask, _ := glyphMask(t, face, fractional, 'o')
	if bytes.Equal(mask.Pix, shiftedMask.Pix) {
		t.Fatal("fractional positioning did not change coverage")
	}

	centerX, centerY := inkCenter(rectangle, mask)
	shiftedX, shiftedY := inkCenter(shiftedRect, shiftedMask)

	if math.Abs(shiftedX-centerX-0.25) > 0.06 || math.Abs(shiftedY-centerY-0.5) > 0.06 {
		t.Fatalf("fractional shift: got (%g, %g), want (0.25, 0.5)", shiftedX-centerX, shiftedY-centerY)
	}

	translations := []image.Point{image.Pt(-100, -200), image.Pt(10000000, 10000000)}

	for _, translation := range translations {
		dot := fixed.Point26_6{X: fractional.X + fixed.I(translation.X), Y: fractional.Y + fixed.I(translation.Y)}

		translatedRect, translatedMask, _ := glyphMask(t, face, dot, 'o')
		if translatedRect != shiftedRect.Add(translation) || !bytes.Equal(translatedMask.Pix, shiftedMask.Pix) {
			t.Fatalf("integer translation %v changed fractional coverage", translation)
		}
	}
}

func TestContourHole(t *testing.T) {
	names := []string{"SourceSerif4-Regular.ttf", "SourceSerif4-Regular.otf", "SourceSerif4Variable-Roman.otf"}

	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			face := newFace(t, loadFixture(t, name), Options{PixelsPerEm: 100})

			_, mask, _ := glyphMask(t, face, fixed.P(0, 80), 'o')
			middle := mask.Rect.Dy() / 2

			if mask.AlphaAt(mask.Rect.Dx()/2, middle).A != 0 {
				t.Fatal("o's hole is filled")
			}

			var (
				runs   int
				inside bool
			)

			for column := range mask.Rect.Dx() {
				ink := mask.AlphaAt(column, middle).A != 0
				if ink && !inside {
					runs++
				}

				inside = ink
			}

			if runs != 2 {
				t.Fatalf("o's middle row has %d strokes, want 2", runs)
			}

			antialiased := false

			for _, alpha := range mask.Pix {
				if alpha > 0 && alpha < 255 {
					antialiased = true

					break
				}
			}

			if !antialiased {
				t.Fatal("mask has no antialiased edge pixels")
			}

			glyphMask(t, face, fixed.P(0, 80), 'H')

			_, again, _ := glyphMask(t, face, fixed.P(0, 80), 'o')
			if !bytes.Equal(mask.Pix, again.Pix) {
				t.Fatal("reused mask retained previous glyph pixels")
			}
		})
	}
}

func TestMetricsWhitespaceAndMissing(t *testing.T) {
	source := loadFixture(t, "SourceSerif4-Regular.ttf")
	face := newFace(t, source, Options{PixelsPerEm: 100})

	advance, ok := face.GlyphAdvance('H')
	if !ok || advance != fixed.Int26_6(math.Round(78.8*64)) {
		t.Fatalf("H advance: %v, %v", advance, ok)
	}

	bounds, boundsAdvance, ok := face.GlyphBounds('H')
	wantBounds := fixed.Rectangle26_6{
		Min: fixed.Point26_6{X: 281, Y: -4288},
		Max: fixed.Point26_6{X: 4762, Y: 0},
	}

	if !ok || bounds != wantBounds || boundsAdvance != advance {
		t.Fatalf("H bounds: %v, %v, %v", bounds, boundsAdvance, ok)
	}

	if face.mask.Pix != nil || face.rasterizer.Size() != (image.Point{}) {
		t.Fatal("metric queries allocated rasterization storage")
	}

	header, _ := source.Table("hhea")
	metrics := face.Metrics()
	wantAscent := fixed.Int26_6(math.Round(float64(int16(binary.BigEndian.Uint16(header[4:]))) * 6.4))
	wantDescent := fixed.Int26_6(math.Round(-float64(int16(binary.BigEndian.Uint16(header[6:]))) * 6.4))
	heightUnits := int(int16(binary.BigEndian.Uint16(header[4:]))) - int(int16(binary.BigEndian.Uint16(header[6:]))) + int(int16(binary.BigEndian.Uint16(header[8:])))

	wantHeight := fixed.Int26_6(math.Round(float64(heightUnits) * 6.4))
	if metrics.Ascent != wantAscent || metrics.Descent != wantDescent || metrics.Height != wantHeight {
		t.Fatalf("line metrics: %+v", metrics)
	}

	if face.Kern('A', 'V') != 0 {
		t.Fatal("Kern must return zero")
	}

	spaceAdvance, ok := face.GlyphAdvance(' ')
	if !ok || spaceAdvance <= 0 {
		t.Fatalf("space advance: %v, %v", spaceAdvance, ok)
	}

	spaceBounds, boundsAdvance, ok := face.GlyphBounds(' ')
	if !ok || spaceBounds != (fixed.Rectangle26_6{}) || boundsAdvance != spaceAdvance {
		t.Fatalf("space bounds: %v, %v, %v", spaceBounds, boundsAdvance, ok)
	}

	rectangle, mask, _, glyphAdvance, ok := face.Glyph(fixed.P(10, 80), ' ')
	if !ok || !rectangle.Empty() || mask == nil || !mask.Bounds().Empty() || glyphAdvance != spaceAdvance {
		t.Fatal("space must return an empty mask and its advance")
	}

	_, ok = face.GlyphAdvance('\U0010ffff')
	if ok {
		t.Fatal("missing rune has an advance")
	}

	_, _, ok = face.GlyphBounds('\U0010ffff')
	if ok {
		t.Fatal("missing rune has bounds")
	}

	_, _, _, _, ok = face.Glyph(fixed.Point26_6{}, '\U0010ffff')
	if ok {
		t.Fatal("missing rune has a mask")
	}
}

func TestContainers(t *testing.T) {
	names := []string{"SourceSerif4-Regular.ttf", "SourceSerif4-Regular.otf", "SourceSerif4Variable-Roman.ttf", "SourceSerif4Variable-Roman.otf"}

	encodings := []encodingCase{
		{name: "woff", encode: woff.Encode},
		{name: "woff2", encode: woff2.Encode},
	}

	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			source := loadFixture(t, name)
			options := Options{PixelsPerEm: 37.5}

			if source.IsVariable() {
				options.Coordinates = map[fonts.Tag]float64{"wght": 650}
			}

			original := newFace(t, source, options)

			for _, encoding := range encodings {
				t.Run(encoding.name, func(t *testing.T) {
					data, err := encoding.encode(source)
					if err != nil {
						t.Fatal(err)
					}

					decoded, err := fonts.Decode(data)
					if err != nil {
						t.Fatal(err)
					}

					compareFaces(t, original, newFace(t, decoded, options))
				})
			}

			t.Run("woff2 fixture", func(t *testing.T) {
				compressed := loadFixture(t, name+".woff2")
				compareFaces(t, original, newFace(t, compressed, options))
			})
		})
	}
}

func TestVariableWeights(t *testing.T) {
	names := []string{"SourceSerif4Variable-Roman.ttf", "SourceSerif4Variable-Roman.otf"}

	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			source := loadFixture(t, name)

			characters, err := source.CharacterMap()
			if err != nil {
				t.Fatal(err)
			}

			coordinates := map[fonts.Tag]float64{"wght": 200}
			light := newFace(t, source, Options{PixelsPerEm: 64, Coordinates: coordinates})
			lightRect, lightMask, _ := glyphMask(t, light, fixed.P(0, 60), 'H')

			lightMetrics, err := source.MetricsAt(false, coordinates)
			if err != nil {
				t.Fatal(err)
			}

			coordinates["wght"] = 900
			heavy := newFace(t, source, Options{PixelsPerEm: 64, Coordinates: coordinates})

			heavyRect, heavyMask, _ := glyphMask(t, heavy, fixed.P(0, 60), 'H')
			if lightRect == heavyRect && bytes.Equal(lightMask.Pix, heavyMask.Pix) {
				t.Fatal("two weights produced the same mask")
			}

			heavyMetrics, err := source.MetricsAt(false, coordinates)
			if err != nil {
				t.Fatal(err)
			}

			for _, character := range "Ho j\u00e9" {
				glyph := characters[character]
				scale := 64 * 64 / float64(source.UnitsPerEm())

				wantLight := fixed.Int26_6(math.Round(float64(lightMetrics[glyph].Advance) * scale))
				wantHeavy := fixed.Int26_6(math.Round(float64(heavyMetrics[glyph].Advance) * scale))

				assertAdvance(t, light, character, wantLight)
				assertAdvance(t, heavy, character, wantHeavy)
			}

			againRect, againMask, _ := glyphMask(t, light, fixed.P(0, 60), 'H')
			if lightRect != againRect || !bytes.Equal(lightMask.Pix, againMask.Pix) {
				t.Fatal("mutating the caller's coordinates changed the face")
			}

			defaultFace := newFace(t, source, Options{PixelsPerEm: 64})
			explicitDefault := newFace(t, source, Options{PixelsPerEm: 64, Coordinates: map[fonts.Tag]float64{"wght": 400, "opsz": 20}})
			compareFaces(t, defaultFace, explicitDefault)
		})
	}
}

func TestInvalidOptionsAndMaskLimits(t *testing.T) {
	source := loadFixture(t, "SourceSerif4-Regular.ttf")
	sizes := []float64{0, -1, math.NaN(), math.Inf(1), math.Inf(-1), math.MaxFloat64}

	for _, size := range sizes {
		_, err := NewFace(source, Options{PixelsPerEm: size})
		if err == nil {
			t.Fatalf("accepted size %g", size)
		}
	}

	_, err := NewFace(nil, Options{PixelsPerEm: 12})
	if err == nil {
		t.Fatal("accepted nil source")
	}

	variable := loadFixture(t, "SourceSerif4Variable-Roman.ttf")

	_, err = NewFace(variable, Options{PixelsPerEm: 12, Coordinates: map[fonts.Tag]float64{"wght": math.NaN()}})
	if err == nil {
		t.Fatal("accepted non-finite coordinate")
	}

	largeSizes := []float64{7000, 13000}

	for _, size := range largeSizes {
		face := newFace(t, source, Options{PixelsPerEm: size})

		_, _, ok := face.GlyphBounds('H')
		if !ok {
			t.Fatalf("bounds at size %g should not require a mask", size)
		}

		_, _, _, _, ok = face.Glyph(fixed.Point26_6{}, 'H')
		if ok || face.mask.Pix != nil || face.rasterizer.Size() != (image.Point{}) {
			t.Fatalf("size %g bypassed the mask allocation guard", size)
		}
	}
}

func loadFixture(t *testing.T, name string) *fonts.Font {
	t.Helper()

	data, err := os.ReadFile("../testdata/source-serif-4/" + name)
	if err != nil {
		t.Fatal(err)
	}

	source, err := fonts.Decode(data)
	if err != nil {
		t.Fatal(err)
	}

	return source
}

func newFace(t *testing.T, source *fonts.Font, options Options) *Face {
	t.Helper()

	face, err := NewFace(source, options)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		err := face.Close()
		if err != nil {
			t.Error(err)
		}
	})

	return face
}

func glyphMask(t *testing.T, face *Face, dot fixed.Point26_6, character rune) (image.Rectangle, *image.Alpha, fixed.Int26_6) {
	t.Helper()

	rectangle, mask, maskPoint, advance, ok := face.Glyph(dot, character)
	if !ok {
		t.Fatalf("no glyph for %q", character)
	}

	alpha, ok := mask.(*image.Alpha)
	if !ok || maskPoint != (image.Point{}) || alpha.Bounds().Size() != rectangle.Size() {
		t.Fatalf("invalid alpha mask for %q", character)
	}

	copyMask := image.NewAlpha(alpha.Bounds())
	copy(copyMask.Pix, alpha.Pix)

	return rectangle, copyMask, advance
}

func hasInk(mask *image.Alpha) bool {
	for _, alpha := range mask.Pix {
		if alpha != 0 {
			return true
		}
	}

	return false
}

func inkCenter(rectangle image.Rectangle, mask *image.Alpha) (float64, float64) {
	var (
		mass    float64
		centerX float64
		centerY float64
	)

	for row := range mask.Rect.Dy() {
		for column := range mask.Rect.Dx() {
			alpha := float64(mask.AlphaAt(column, row).A)
			mass += alpha

			centerX += float64(rectangle.Min.X+column) * alpha
			centerY += float64(rectangle.Min.Y+row) * alpha
		}
	}

	return centerX / mass, centerY / mass
}

func compareFaces(t *testing.T, original, decoded *Face) {
	t.Helper()

	if original.Metrics() != decoded.Metrics() {
		t.Fatal("container changed line metrics")
	}

	for _, character := range "Ho gj\u00e9" {
		dot := fixed.Point26_6{X: 17, Y: 2000}

		rectangle, mask, advance := glyphMask(t, original, dot, character)
		otherRect, otherMask, otherAdvance := glyphMask(t, decoded, dot, character)

		if rectangle != otherRect || advance != otherAdvance || !bytes.Equal(mask.Pix, otherMask.Pix) {
			t.Fatalf("container changed rendering of %q", character)
		}

		bounds, _, ok := original.GlyphBounds(character)
		otherBounds, _, otherOK := decoded.GlyphBounds(character)

		if !ok || !otherOK || bounds != otherBounds {
			t.Fatalf("container changed bounds of %q", character)
		}
	}
}

func assertAdvance(t *testing.T, face *Face, character rune, expected fixed.Int26_6) {
	t.Helper()

	advance, ok := face.GlyphAdvance(character)
	if !ok || advance != expected {
		t.Fatalf("%q advance: got %v, want MetricsAt advance %v", character, advance, expected)
	}

	_, boundsAdvance, ok := face.GlyphBounds(character)
	if !ok || boundsAdvance != expected {
		t.Fatalf("%q bounds advance: got %v, want %v", character, boundsAdvance, expected)
	}

	_, _, glyphAdvance := glyphMask(t, face, fixed.Point26_6{}, character)
	if glyphAdvance != expected {
		t.Fatalf("%q mask advance: got %v, want %v", character, glyphAdvance, expected)
	}
}
