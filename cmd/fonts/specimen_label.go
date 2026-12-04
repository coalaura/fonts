package main

import (
	"image"

	"github.com/coalaura/fonts/render"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
)

// Both measuring and drawing select the same face for each label character.
// The specimen styles own and close the underlying faces.
type specimenLabelFace struct {
	primary  *render.Face
	fallback *render.Face
}

func (face specimenLabelFace) Close() error {
	return nil
}

func (face specimenLabelFace) Glyph(dot fixed.Point26_6, character rune) (image.Rectangle, image.Image, image.Point, fixed.Int26_6, bool) {
	return face.selectFace(character).Glyph(dot, character)
}

func (face specimenLabelFace) GlyphBounds(character rune) (fixed.Rectangle26_6, fixed.Int26_6, bool) {
	return face.selectFace(character).GlyphBounds(character)
}

func (face specimenLabelFace) GlyphAdvance(character rune) (fixed.Int26_6, bool) {
	return face.selectFace(character).GlyphAdvance(character)
}

func (face specimenLabelFace) Kern(first, second rune) fixed.Int26_6 {
	selected := face.selectFace(first)
	if selected != face.selectFace(second) {
		return 0
	}

	return selected.Kern(first, second)
}

func (face specimenLabelFace) Metrics() font.Metrics {
	return face.primary.Metrics()
}

func (face specimenLabelFace) selectFace(character rune) *render.Face {
	_, ok := face.primary.GlyphAdvance(character)
	if !ok {
		_, available := face.fallback.GlyphAdvance(character)
		if available {
			return face.fallback
		}
	}

	return face.primary
}
