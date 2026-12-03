package font

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"slices"
)

func (font *Font) hasNativeHints() (bool, error) {
	tags := []Tag{"fpgm", "prep", "cvt ", "cvar"}
	if slices.ContainsFunc(tags, font.HasTable) {
		return true, nil
	}

	if font.HasTable("glyf") {
		for glyphID := range font.GlyphCount() {
			glyph, err := font.TrueTypeGlyph(uint16(glyphID))
			if err != nil {
				return false, err
			}

			if len(glyph.Instructions) != 0 {
				return true, nil
			}
		}
	}

	if !font.HasTable("CFF ") && !font.HasTable("CFF2") {
		return false, nil
	}

	cff, err := font.cff()
	if err != nil {
		return false, err
	}

	var weights []float64

	if cff.store != nil {
		weights = make([]float64, len(cff.store.regions))
	}

	for glyphID, program := range cff.charstrings {
		private := &cff.private[cff.selection[glyphID]]

		state := charstringState{
			font:           cff,
			private:        private,
			weights:        weights,
			stack:          make([]float64, 0, 48),
			variationIndex: private.variationIndex,
			widthSeen:      cff.version == 2,
		}

		err = state.run(program, 0)
		if err != nil {
			return false, err
		}

		if state.stems != 0 {
			return true, nil
		}
	}

	return false, nil
}

func (font *Font) recordLosses(result *Font, report *ConversionReport) {
	if font.HasTable("CFF ") || font.HasTable("CFF2") {
		cff, err := font.cff()
		if err == nil && cff.metadata {
			report.Losses = append(report.Losses, "CFF dictionary-specific metadata is not retained when rebuilding outlines")
		}
	}

	originalGDEF := font.tables["GDEF"]
	convertedGDEF := result.tables["GDEF"]

	if len(originalGDEF) >= 8 && binary.BigEndian.Uint16(originalGDEF[6:]) != 0 && binary.BigEndian.Uint16(convertedGDEF[6:]) == 0 {
		report.Losses = append(report.Losses, "GDEF attachment points have no stable counterpart in the converted topology")
	}

	positioningTags := []Tag{"GPOS", "BASE"}

	for _, tag := range positioningTags {
		if !bytes.Equal(font.tables[tag], result.tables[tag]) {
			report.Losses = append(report.Losses, fmt.Sprintf("%s point-index positioning replaced by unhinted coordinates", tag))
		}
	}

	if len(originalGDEF) >= 10 {
		offset := int(binary.BigEndian.Uint16(originalGDEF[8:]))
		if offset != 0 && caretPointsRemoved(originalGDEF, convertedGDEF, offset) {
			report.Losses = append(report.Losses, "GDEF directional caret loss: point-index positions replaced by a single unhinted coordinate; horizontal and vertical positions cannot both be preserved")
		}
	}

	for _, tag := range report.DroppedTables {
		switch tag {
		case "glyf", "loca", "gvar", "CFF ", "CFF2", "VORG":
			// These representations have been translated to the target tables.
		default:
			report.Losses = append(report.Losses, fmt.Sprintf("removed %s table", tag))
		}
	}

	if report.HintsRemoved {
		report.Losses = append(report.Losses, "native outline hinting is not transferable")
	}

	if report.GlyphNamesRegenerated {
		report.Losses = append(report.Losses, "source has no glyph names; generated names")
	}

	if report.OutlineApproximation > 0 || report.CoordinateQuantization > 0 {
		report.Losses = append(report.Losses, "outline coordinates may be approximated or quantized")
	}
}

func caretPointsRemoved(data, output []byte, offset int) bool {
	// repairCarets has already validated this structure before loss reporting.
	count := int(binary.BigEndian.Uint16(data[offset+2:]))
	outputOffset := int(binary.BigEndian.Uint16(output[8:]))

	for index := range count {
		glyph := offset + int(binary.BigEndian.Uint16(data[offset+4+index*2:]))
		outputGlyph := outputOffset + int(binary.BigEndian.Uint16(output[outputOffset+4+index*2:]))
		carets := int(binary.BigEndian.Uint16(data[glyph:]))

		for caret := range carets {
			position := glyph + int(binary.BigEndian.Uint16(data[glyph+2+caret*2:]))
			outputPosition := outputGlyph + int(binary.BigEndian.Uint16(output[outputGlyph+2+caret*2:]))

			if binary.BigEndian.Uint16(data[position:]) == 2 && binary.BigEndian.Uint16(output[outputPosition:]) != 2 {
				return true
			}
		}
	}

	return false
}

func encodingLoss(outlines []variableOutline, flavor Flavor, tolerance float64) (bool, bool, error) {
	var (
		approximate bool
		quantized   bool
	)

	for _, outline := range outlines {
		if flavor == TrueType {
			quadratic, err := quadratize(outline, tolerance)
			if err != nil {
				return false, false, err
			}

			quantized = quantized || vectorsQuantized(quadratic.points, 1)

			for _, deltas := range quadratic.deltas {
				quantized = quantized || vectorsQuantized(deltas, 1)
			}
		}

		for variation := -1; variation < len(outline.variations); variation++ {
			segments := outline.outline.Segments

			if variation >= 0 {
				segments = outline.variations[variation].deltas
			}

			var position Vector

			for _, segment := range segments {
				count := 1

				if segment.Op == ClosePath {
					continue
				}

				if segment.Op == CurveTo {
					count = 3

					first := subtractVector(scaleVector(segment.Points[0], 3), position)
					second := subtractVector(scaleVector(segment.Points[1], 3), segment.Points[2])

					if flavor == TrueType && math.Hypot(first.X-second.X, first.Y-second.Y) > 1e-8 {
						approximate = true
					}
				}

				if flavor == CFF {
					quantized = quantized || vectorsQuantized(segment.Points[:count], 65536)
				}

				position = segment.Points[count-1]
			}
		}
	}

	return approximate, quantized, nil
}

func vectorsQuantized(points []Vector, scale float64) bool {
	for _, point := range points {
		if math.Abs(point.X*scale-math.Round(point.X*scale)) > 1e-8 || math.Abs(point.Y*scale-math.Round(point.Y*scale)) > 1e-8 {
			return true
		}
	}

	return false
}
