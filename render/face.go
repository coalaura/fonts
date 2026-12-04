// Package render draws unhinted horizontal font outlines in pure Go.
// Faces work with golang.org/x/image/font.Drawer and any draw.Image.
// Kerning, ligatures, and complex-script shaping are separate work: Kern
// returns zero, and runes are mapped directly through the font's character map.
package render

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	"math"

	"github.com/coalaura/fonts"
	fontdata "github.com/coalaura/fonts/internal/font"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

const (
	maxMaskDimension = 8192
	maxMaskPixels    = 16 << 20
)

// Options selects the size and variable-font instance of a face.
type Options struct {
	// PixelsPerEm must be finite and positive.
	PixelsPerEm float64
	// Coordinates contains design-space axis values. Nil selects the default
	// instance. NewFace snapshots these values.
	Coordinates map[fonts.Tag]float64
}

// Face implements font.Face for static and variable TrueType, CFF, and CFF2
// outlines, independently of the source font's container format.
// Keep the source font read-only for the lifetime of the face.
// A Face is not safe for concurrent use. Glyph reuses its mask storage;
// copy a returned mask before calling Glyph again if it must be retained.
type Face struct {
	instance   *fontdata.RenderInstance
	characters map[rune]uint16
	advances   []fixed.Int26_6
	scale      float64
	metrics    font.Metrics
	rasterizer vector.Rasterizer
	evenOdd    parityRasterizer
	mask       image.Alpha
}

var _ font.Face = (*Face)(nil)

// Close releases reusable rasterization buffers. No external resources are held.
func (face *Face) Close() error {
	face.rasterizer = vector.Rasterizer{}
	face.evenOdd = parityRasterizer{}
	face.mask = image.Alpha{}

	return nil
}

// Glyph returns an antialiased mask positioned relative to dot's baseline.
// Missing glyphs, invalid outlines, and masks exceeding 8192 pixels on either
// axis or 16,777,216 pixels in area return ok == false.
func (face *Face) Glyph(dot fixed.Point26_6, character rune) (image.Rectangle, image.Image, image.Point, fixed.Int26_6, bool) {
	outline, advance, ok := face.outline(character)
	if !ok {
		return image.Rectangle{}, nil, image.Point{}, advance, false
	}

	bounds, ok := face.bounds(outline)
	if !ok {
		return image.Rectangle{}, nil, image.Point{}, advance, false
	}

	if len(outline.Segments) == 0 || bounds.MinX == bounds.MaxX || bounds.MinY == bounds.MaxY {
		face.mask.Rect = image.Rectangle{}
		face.mask.Stride = 0
		face.mask.Pix = face.mask.Pix[:0]

		return image.Rectangle{}, &face.mask, image.Point{}, advance, true
	}

	originX := float64(dot.X) / 64
	originY := float64(dot.Y) / 64

	rectangle := image.Rect(int(math.Floor(originX+bounds.MinX)), int(math.Floor(originY+bounds.MinY)), int(math.Ceil(originX+bounds.MaxX)), int(math.Ceil(originY+bounds.MaxY)))
	width := rectangle.Dx()

	height := rectangle.Dy()
	if width <= 0 || height <= 0 || width > maxMaskDimension || height > maxMaskDimension || width > maxMaskPixels/height {
		return image.Rectangle{}, nil, image.Point{}, advance, false
	}

	// Translate in float64 before narrowing so a large integer destination
	// does not erase the fractional origin used by the local rasterizer.
	offsetX := originX - float64(rectangle.Min.X)
	offsetY := originY - float64(rectangle.Min.Y)

	if face.instance.EvenOdd {
		face.evenOdd.reset()
	} else {
		face.rasterizer.Reset(width, height)
	}

	for _, segment := range outline.Segments {
		switch segment.Op {
		case fonts.MoveTo:
			pointX, pointY := face.rasterPoint(segment.Points[0], offsetX, offsetY)

			if face.instance.EvenOdd {
				face.evenOdd.moveTo(float64(pointX), float64(pointY))
			} else {
				face.rasterizer.MoveTo(pointX, pointY)
			}
		case fonts.LineTo:
			pointX, pointY := face.rasterPoint(segment.Points[0], offsetX, offsetY)

			if face.instance.EvenOdd {
				face.evenOdd.lineTo(float64(pointX), float64(pointY))
			} else {
				face.rasterizer.LineTo(pointX, pointY)
			}
		case fonts.CurveTo:
			firstX, firstY := face.rasterPoint(segment.Points[0], offsetX, offsetY)
			secondX, secondY := face.rasterPoint(segment.Points[1], offsetX, offsetY)
			endX, endY := face.rasterPoint(segment.Points[2], offsetX, offsetY)

			if face.instance.EvenOdd {
				face.evenOdd.cubeTo(float64(firstX), float64(firstY), float64(secondX), float64(secondY), float64(endX), float64(endY), 0)
			} else {
				face.rasterizer.CubeTo(firstX, firstY, secondX, secondY, endX, endY)
			}
		case fonts.ClosePath:
			if face.instance.EvenOdd {
				face.evenOdd.closePath()
			} else {
				face.rasterizer.ClosePath()
			}
		}
	}

	pixels := width * height
	if cap(face.mask.Pix) < pixels {
		face.mask.Pix = make([]byte, pixels)
	} else {
		face.mask.Pix = face.mask.Pix[:pixels]
	}

	face.mask.Stride = width
	face.mask.Rect = image.Rect(0, 0, width, height)

	// Both rasterizers overwrite reused pixels, including transparent holes.
	if face.instance.EvenOdd {
		face.evenOdd.draw(&face.mask)
	} else {
		face.rasterizer.DrawOp = draw.Src
		face.rasterizer.Draw(&face.mask, face.mask.Rect, image.Opaque, image.Point{})
	}

	return rectangle, &face.mask, image.Point{}, advance, true
}

// GlyphBounds returns outward-rounded unhinted bounds without rasterizing.
func (face *Face) GlyphBounds(character rune) (fixed.Rectangle26_6, fixed.Int26_6, bool) {
	outline, advance, ok := face.outline(character)
	if !ok {
		return fixed.Rectangle26_6{}, advance, false
	}

	bounds, ok := face.bounds(outline)
	if !ok {
		return fixed.Rectangle26_6{}, advance, false
	}

	result := fixed.Rectangle26_6{
		Min: fixed.Point26_6{X: fixed.Int26_6(math.Floor(bounds.MinX * 64)), Y: fixed.Int26_6(math.Floor(bounds.MinY * 64))},
		Max: fixed.Point26_6{X: fixed.Int26_6(math.Ceil(bounds.MaxX * 64)), Y: fixed.Int26_6(math.Ceil(bounds.MaxY * 64))},
	}

	return result, advance, true
}

// GlyphAdvance returns a prepared horizontal advance without loading an outline
// or rasterizing a mask. Fractional design units are retained until rounding to
// 26.6 pixels, unlike fonts.Font.MetricsAt, which returns whole font units.
// Use this advance for both drawing and measurement.
func (face *Face) GlyphAdvance(character rune) (fixed.Int26_6, bool) {
	glyph, ok := face.characters[character]
	if !ok || glyph == 0 {
		return 0, false
	}

	return face.advances[glyph], true
}

// Kern returns zero. Kerning and shaping are not performed by this package.
func (face *Face) Kern(_, _ rune) fixed.Int26_6 {
	return 0
}

// Metrics returns the selected instance's line metrics, heights, and caret slope.
// OS/2 typographic line metrics are used when USE_TYPO_METRICS is set;
// otherwise hhea supplies line spacing.
func (face *Face) Metrics() font.Metrics {
	return face.metrics
}

func (face *Face) outline(character rune) (*fonts.Outline, fixed.Int26_6, bool) {
	advance, ok := face.GlyphAdvance(character)
	if !ok {
		return nil, 0, false
	}

	outline, err := face.instance.Outline(face.characters[character])
	if err != nil {
		return nil, advance, false
	}

	return outline, advance, true
}

func (face *Face) bounds(outline *fonts.Outline) (fonts.OutlineBounds, bool) {
	// Validate control points too: tight bounds alone can hide a non-finite
	// control point, and vector's float32 rasterizer requires finite inputs.
	for _, segment := range outline.Segments {
		count := 1

		switch segment.Op {
		case fonts.CurveTo:
			count = 3
		case fonts.ClosePath:
			continue
		case fonts.MoveTo, fonts.LineTo:
		default:
			return fonts.OutlineBounds{}, false
		}

		for _, point := range segment.Points[:count] {
			if !fitsFixed(point.X*face.scale) || !fitsFixed(-point.Y*face.scale) {
				return fonts.OutlineBounds{}, false
			}
		}
	}

	bounds := outline.Bounds()

	result := fonts.OutlineBounds{
		MinX: bounds.MinX * face.scale,
		MinY: -bounds.MaxY * face.scale,
		MaxX: bounds.MaxX * face.scale,
		MaxY: -bounds.MinY * face.scale,
	}

	ok := fitsFixed(result.MinX) && fitsFixed(result.MinY) && fitsFixed(result.MaxX) && fitsFixed(result.MaxY)

	return result, ok
}

func (face *Face) rasterPoint(point fonts.Vector, offsetX, offsetY float64) (float32, float32) {
	return float32(point.X*face.scale + offsetX), float32(-point.Y*face.scale + offsetY)
}

// NewFace prepares a horizontal face. The caller must keep src read-only while
// the face is in use. Coordinates are copied and nil selects the default instance.
// Sizes whose scaled metrics cannot fit in 26.6 fixed point are rejected.
func NewFace(src *fonts.Font, opts Options) (*Face, error) {
	if src == nil || opts.PixelsPerEm <= 0 || math.IsNaN(opts.PixelsPerEm) || math.IsInf(opts.PixelsPerEm, 0) {
		return nil, fmt.Errorf("%w: render requires a font and a finite positive PixelsPerEm", fonts.ErrInvalid)
	}

	units := src.UnitsPerEm()
	if units == 0 {
		return nil, fmt.Errorf("%w: zero units per em", fonts.ErrInvalid)
	}

	if !src.HasTable("glyf") && !src.HasTable("CFF ") && !src.HasTable("CFF2") {
		return nil, fmt.Errorf("%w: render requires outlines", fonts.ErrUnsupported)
	}

	characters, err := src.CharacterMap()
	if err != nil {
		return nil, err
	}

	instance, err := fontdata.NewRenderInstance(src, opts.Coordinates)
	if err != nil {
		return nil, err
	}

	face := &Face{
		instance:   instance,
		characters: characters,
		advances:   make([]fixed.Int26_6, len(instance.Advances)),
		scale:      opts.PixelsPerEm / float64(units),
	}

	for index, metric := range instance.Advances {
		advance := metric * face.scale
		if !fitsFixed(advance) {
			return nil, fmt.Errorf("%w: render advance exceeds fixed-point range", fonts.ErrLimit)
		}

		face.advances[index] = fixed.Int26_6(math.Round(advance * 64))
	}

	face.metrics, err = lineMetrics(src, face.scale, instance.MetricDeltas)
	if err != nil {
		return nil, err
	}

	return face, nil
}

func lineMetrics(source *fonts.Font, scale float64, deltas map[fonts.Tag]float64) (font.Metrics, error) {
	header, _ := source.Table("hhea")
	if len(header) < 36 {
		return font.Metrics{}, fmt.Errorf("%w: horizontal line metrics", fonts.ErrInvalid)
	}

	ascent := float64(int16(binary.BigEndian.Uint16(header[4:])))
	descent := -float64(int16(binary.BigEndian.Uint16(header[6:])))
	gap := float64(int16(binary.BigEndian.Uint16(header[8:])))

	os2, _ := source.Table("OS/2")
	if len(os2) >= 74 && binary.BigEndian.Uint16(os2[62:])&0x80 != 0 {
		ascent = float64(int16(binary.BigEndian.Uint16(os2[68:]))) + deltas["hasc"]
		descent = -float64(int16(binary.BigEndian.Uint16(os2[70:]))) - deltas["hdsc"]
		gap = float64(int16(binary.BigEndian.Uint16(os2[72:]))) + deltas["hlgp"]
	}

	values := [5]float64{ascent + descent + gap, ascent, descent}

	if len(os2) >= 90 && binary.BigEndian.Uint16(os2) >= 2 {
		values[3] = float64(int16(binary.BigEndian.Uint16(os2[86:]))) + deltas["xhgt"]
		values[4] = float64(int16(binary.BigEndian.Uint16(os2[88:]))) + deltas["cpht"]
	}

	var scaled [5]fixed.Int26_6

	for index, value := range values {
		pixels := value * scale
		if !fitsFixed(pixels) {
			return font.Metrics{}, fmt.Errorf("%w: render line metrics exceed fixed-point range", fonts.ErrLimit)
		}

		scaled[index] = fixed.Int26_6(math.Round(pixels * 64))
	}

	result := font.Metrics{
		Height:     scaled[0],
		Ascent:     scaled[1],
		Descent:    scaled[2],
		XHeight:    scaled[3],
		CapHeight:  scaled[4],
		CaretSlope: image.Pt(int(math.Round(float64(int16(binary.BigEndian.Uint16(header[20:])))+deltas["hcrn"])), int(math.Round(float64(int16(binary.BigEndian.Uint16(header[18:])))+deltas["hcrs"]))),
	}

	return result, nil
}

func fitsFixed(pixels float64) bool {
	return pixels >= float64(math.MinInt32)/64 && pixels <= float64(math.MaxInt32)/64
}
