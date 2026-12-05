package main

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"slices"
	"strings"
	"unicode"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/render"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/math/fixed"
)

const (
	specimenWidth  = 1600
	specimenMargin = 88
	specimenRight  = specimenWidth - specimenMargin
	specimenCopy   = "A page begins with a little space. Letters gather into words, and words give an idea room to grow. Read slowly: the quiet details of a curve, a counter, or a pause can change the rhythm of the whole."
)

type specimenText struct {
	face  font.Face
	text  string
	dot   fixed.Point26_6
	ink   image.Rectangle
	color color.RGBA
}

type specimenLayout struct {
	text  []specimenText
	rules []int
	err   error
}

var (
	specimenPaper  = color.RGBA{R: 248, G: 244, B: 234, A: 255}
	specimenInk    = color.RGBA{R: 38, G: 34, B: 30, A: 255}
	specimenMuted  = color.RGBA{R: 116, G: 103, B: 91, A: 255}
	specimenAccent = color.RGBA{R: 174, G: 75, B: 40, A: 255}
	specimenRule   = color.RGBA{R: 213, G: 203, B: 187, A: 255}
)

// Text is positioned by its ink bounds, including negative bearings. Advance
// width also participates in fitting so layout and the drawing pen agree.
func (layout *specimenLayout) line(style *specimenStyle, text string, size, left, top, width int, ink color.RGBA) int {
	return layout.label(style, nil, text, size, left, top, width, ink)
}

func (layout *specimenLayout) label(style, fallback *specimenStyle, text string, size, left, top, width int, ink color.RGBA) int {
	if layout.err != nil || text == "" {
		return top
	}

	for size > 0 {
		primary, err := style.face(size)
		if err != nil {
			layout.err = err

			return top
		}

		var face font.Face = primary

		if fallback != nil {
			secondary, fallbackErr := fallback.face(size)
			if fallbackErr != nil {
				layout.err = fallbackErr

				return top
			}

			face = specimenLabelFace{primary: primary, fallback: secondary}
		}

		bounds, advance := font.BoundString(face, text)

		minX := min(bounds.Min.X, 0)
		maxX := max(bounds.Max.X, advance)

		if (maxX - minX).Ceil() > width {
			// Jump close to the fitting size, then check the rounded face bounds.
			size = min(size-1, size*width/(maxX-minX).Ceil())

			continue
		}

		dot := fixed.Point26_6{X: fixed.I(left) - minX, Y: fixed.I(top) - bounds.Min.Y}
		bounds = bounds.Add(dot)
		rectangle := image.Rect(bounds.Min.X.Floor(), bounds.Min.Y.Floor(), bounds.Max.X.Ceil(), bounds.Max.Y.Ceil())
		layout.text = append(layout.text, specimenText{face: face, text: text, dot: dot, ink: rectangle, color: ink})

		return max(top+size, rectangle.Max.Y)
	}

	layout.err = fmt.Errorf("text cannot fit specimen: %q", text)

	return top
}

func (layout *specimenLayout) paragraph(style *specimenStyle, text string, top int) int {
	face, err := style.face(29)
	if err != nil {
		layout.err = err

		return top
	}

	line := ""

	for word := range strings.FieldsSeq(text) {
		candidate := word

		if line != "" {
			candidate = line + " " + word
		}

		bounds, advance := font.BoundString(face, candidate)

		width := max(bounds.Max.X, advance) - min(bounds.Min.X, 0)
		if line != "" && width.Ceil() > specimenRight-specimenMargin {
			top = layout.line(style, line, 29, specimenMargin, top, specimenRight-specimenMargin, specimenInk) + 16
			line = word
		} else {
			line = candidate
		}
	}

	return layout.line(style, line, 29, specimenMargin, top, specimenRight-specimenMargin, specimenInk)
}

func makeSpecimen(styles []specimenStyle, family, designer, producer, metadata string, monospace bool) (*image.RGBA, error) {
	neutral, err := fonts.Decode(goregular.TTF)
	if err != nil {
		return nil, err
	}

	labels := specimenStyle{source: neutral}
	defer labels.close()

	defer func() {
		for index := range styles {
			styles[index].close()
		}
	}()

	primary := &styles[0]

	face, err := primary.face(40)
	if err != nil {
		return nil, err
	}

	repertoire, err := specimenRepertoire(primary.source, face)
	if err != nil {
		return nil, err
	}

	layout := specimenLayout{text: make([]specimenText, 0, 32+len(styles)*2)}
	top := layout.line(&labels, metadata, 17, specimenMargin, 68, 1424, specimenAccent) + 36
	top = layout.label(primary, &labels, family, 112, specimenMargin, top, 1424, specimenInk) + 24

	credits := ""

	if designer != "" {
		credits = "Designed by " + designer
	}

	if producer != "" {
		if credits != "" {
			credits += "  /  "
		}

		credits += "Produced by " + producer
	}

	if credits != "" {
		top = layout.label(&labels, primary, credits, 20, specimenMargin, top, 1424, specimenMuted) + 14
	}

	top += 30
	layout.rules = append(layout.rules, top)
	top += 44
	top = layout.line(&labels, "01  /  CHARACTER", 15, specimenMargin, top, 1424, specimenAccent) + 28

	hero := "Aa"
	if !specimenSupports(face, hero) {
		hero = string(repertoire[:min(2, len(repertoire))])
	}

	heroBottom := layout.line(primary, hero, 250, specimenMargin, top, 410, specimenInk)
	samples := []string{"ABCDEFGHIJKLMNOPQRSTUVWXYZ", "abcdefghijklmnopqrstuvwxyz", "0123456789", "& @ ! ? ( ) [ ] { } / + - ="}

	for index := range samples {
		if !specimenSupports(face, samples[index]) {
			start := index * len(repertoire) / len(samples)
			end := (index + 1) * len(repertoire) / len(samples)
			samples[index] = string(repertoire[start:end])
		}
	}

	for _, sample := range samples {
		top = layout.line(primary, sample, 46, 550, top, specimenRight-550, specimenInk) + 21
	}

	top = max(top, heroBottom) + 48
	layout.rules = append(layout.rules, top)
	top += 42
	top = layout.line(&labels, "02  /  STYLE STUDY", 15, specimenMargin, top, 1424, specimenAccent) + 32
	comparison := "Small details. A different rhythm."

	for index := range styles {
		styleFace, faceErr := styles[index].face(40)
		if faceErr != nil {
			return nil, faceErr
		}

		if !specimenSupports(styleFace, comparison) {
			comparison = ""

			break
		}
	}

	if comparison == "" {
		comparison, err = specimenComparison(styles)
		if err != nil {
			return nil, err
		}
	}

	for index := range styles {
		top = layout.label(&labels, &styles[index], styles[index].name, 18, specimenMargin, top, 1424, specimenMuted) + 16
		top = layout.line(&styles[index], comparison, 52, specimenMargin, top, 1424, specimenInk) + 34
	}

	top += 12
	layout.rules = append(layout.rules, top)
	top += 42
	reading := specimenCopy
	section := "03  /  IN CONTEXT"

	if !specimenSupports(face, reading) {
		section = "03  /  GLYPH REPERTOIRE"

		var sample strings.Builder

		sample.Grow(len(repertoire) * 5)

		for index, character := range repertoire {
			if index > 0 {
				sample.WriteByte(' ')
			}

			sample.WriteRune(character)
		}

		reading = sample.String()
	}

	top = layout.line(&labels, section, 15, specimenMargin, top, 1424, specimenAccent) + 28
	top = layout.paragraph(primary, reading, top)

	code := []string{"// Distinguish 0/O and 1/l/I", "const glyphs = [\"0O\", \"1lI\"];", "for (let index = 0; index < 10; index++) {", "    print(glyphs[index % 2]);", "}"}
	if monospace && specimenSupports(face, strings.Join(code, "")) {
		top += 36

		for _, line := range code {
			top = layout.line(primary, line, 26, specimenMargin, top, 1424, specimenInk) + 10
		}
	}

	top += 45
	layout.rules = append(layout.rules, top)
	top = layout.line(&labels, "TYPE / FORM / RHYTHM", 14, specimenMargin, top+24, 1424, specimenMuted)

	if layout.err != nil {
		return nil, layout.err
	}

	height := top + 72
	if height > 32768 {
		return nil, fmt.Errorf("specimen exceeds maximum height")
	}

	sheet := image.NewRGBA(image.Rect(0, 0, specimenWidth, height))
	draw.Draw(sheet, sheet.Bounds(), image.NewUniform(specimenPaper), image.Point{}, draw.Src)

	for _, position := range layout.rules {
		draw.Draw(sheet, image.Rect(specimenMargin, position, specimenRight, position+1), image.NewUniform(specimenRule), image.Point{}, draw.Src)
	}

	safe := image.Rect(specimenMargin, 32, specimenRight, height-32)

	for _, text := range layout.text {
		if !text.ink.Empty() && !text.ink.In(safe) {
			return nil, fmt.Errorf("specimen ink exceeds safe bounds: %q", text.text)
		}

		drawer := font.Drawer{Dst: sheet, Src: image.NewUniform(text.color), Face: text.face, Dot: text.dot}
		drawer.DrawString(text.text)
	}

	return sheet, nil
}

func specimenSupports(face *render.Face, text string) bool {
	for _, character := range text {
		bounds, _, ok := face.GlyphBounds(character)
		if !ok || !unicode.IsSpace(character) && bounds.Empty() {
			return false
		}
	}

	return true
}

func specimenRepertoire(source *fonts.Font, face *render.Face) ([]rune, error) {
	characters, err := source.CharacterMap()
	if err != nil {
		return nil, err
	}

	runes := make([]rune, 0, len(characters))

	for character, glyph := range characters {
		if glyph != 0 && !unicode.IsControl(character) && !unicode.IsSpace(character) {
			runes = append(runes, character)
		}
	}

	slices.Sort(runes)

	visible := runes[:0]

	for _, character := range runes {
		bounds, _, ok := face.GlyphBounds(character)
		if ok && !bounds.Empty() {
			visible = append(visible, character)
		}

		if len(visible) == 96 {
			break
		}
	}

	if len(visible) == 0 {
		return nil, fmt.Errorf("font has no visible mapped characters")
	}

	return visible, nil
}

func specimenComparison(styles []specimenStyle) (string, error) {
	common, err := styles[0].source.CharacterMap()
	if err != nil {
		return "", err
	}

	faces := make([]*render.Face, len(styles))

	for index := range styles {
		characters, mapErr := styles[index].source.CharacterMap()
		if mapErr != nil {
			return "", mapErr
		}

		for character := range common {
			if characters[character] == 0 || unicode.IsControl(character) || unicode.IsSpace(character) {
				delete(common, character)
			}
		}

		faces[index], err = styles[index].face(40)
		if err != nil {
			return "", err
		}
	}

	runes := make([]rune, 0, len(common))

	for character := range common {
		runes = append(runes, character)
	}

	slices.Sort(runes)

	visible := runes[:0]

	for _, character := range runes {
		supported := true

		for _, face := range faces {
			bounds, _, ok := face.GlyphBounds(character)
			if !ok || bounds.Empty() {
				supported = false

				break
			}
		}

		if supported {
			visible = append(visible, character)
		}

		if len(visible) == 24 {
			break
		}
	}

	if len(visible) == 0 {
		return "", fmt.Errorf("selected styles have no common visible characters")
	}

	return string(visible), nil
}
