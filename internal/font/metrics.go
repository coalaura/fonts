package font

import (
	"encoding/binary"
	"fmt"
	"math"
)

type Metric struct {
	Advance uint16
	Bearing int16
}

func (font *Font) Metrics(vertical bool) ([]Metric, error) {
	headerTag, metricsTag := metricTags(vertical)

	header := font.tables[headerTag]
	data := font.tables[metricsTag]

	if len(header) < 36 {
		return nil, fmt.Errorf("%w: %s header", ErrInvalid, headerTag)
	}

	count := int(binary.BigEndian.Uint16(header[34:]))
	glyphs := font.GlyphCount()

	if count == 0 || count > glyphs || len(data) < count*4+(glyphs-count)*2 {
		return nil, fmt.Errorf("%w: %s count or length", ErrInvalid, metricsTag)
	}

	metrics := make([]Metric, glyphs)

	var advance uint16

	for index := range metrics {
		if index < count {
			advance = binary.BigEndian.Uint16(data[index*4:])
			metrics[index] = Metric{Advance: advance, Bearing: int16(binary.BigEndian.Uint16(data[index*4+2:]))}
		} else {
			metrics[index] = Metric{Advance: advance, Bearing: int16(binary.BigEndian.Uint16(data[count*4+(index-count)*2:]))}
		}
	}

	return metrics, nil
}

// SetMetrics changes default metrics; existing variation deltas remain relative
// to these defaults. Glyph count and glyph IDs are not changed.
// CFF1 advance edits are rejected because widths are also encoded in charstrings.
func (font *Font) SetMetrics(vertical bool, metrics []Metric) error {
	if len(metrics) == 0 || len(metrics) != font.GlyphCount() {
		return fmt.Errorf("%w: metrics must match glyph count", ErrInvalid)
	}

	if !vertical && font.HasTable("CFF ") {
		original, err := font.Metrics(false)
		if err != nil {
			return err
		}

		for index, metric := range metrics {
			if metric.Advance != original[index].Advance {
				return fmt.Errorf("%w: CFF1 advance edits require rebuilding charstrings", ErrUnsupported)
			}
		}
	}

	headerTag, metricsTag := metricTags(vertical)

	header := append([]byte(nil), font.tables[headerTag]...)
	if len(header) < 36 {
		return fmt.Errorf("%w: missing %s", ErrInvalid, headerTag)
	}

	data := make([]byte, len(metrics)*4)

	var maximum uint16

	minimum := int16(32767)
	minimumOpposite := 32767
	maximumExtent := -32768

	var (
		hasOutlines bool
		cff         *cffFont
		weights     []float64
	)

	if font.flavor == CFF {
		var err error

		cff, err = font.cff()
		if err != nil {
			return err
		}

		if cff.store != nil {
			weights = make([]float64, len(cff.store.regions))
		}
	}

	for index, metric := range metrics {
		binary.BigEndian.PutUint16(data[index*4:], metric.Advance)
		binary.BigEndian.PutUint16(data[index*4+2:], uint16(metric.Bearing))
		maximum = max(maximum, metric.Advance)

		var (
			bounds   Bounds
			nonempty bool
		)

		if cff == nil {
			glyph, err := font.TrueTypeGlyph(uint16(index))
			if err != nil {
				return err
			}

			bounds = glyph.Bounds
			nonempty = len(glyph.Points) > 0 || len(glyph.Components) > 0

			if !vertical && font.IsVariable() && metric.Bearing != bounds.XMin {
				return fmt.Errorf("%w: variable TrueType bearing must equal xMin for glyph %d", ErrInvalid, index)
			}
		} else {
			outline, err := cff.outline(uint16(index), weights, 0)
			if err != nil {
				return err
			}

			box := outline.Bounds()
			if box.MinX < -32768 || box.MinY < -32768 || box.MaxX > 32767 || box.MaxY > 32767 {
				return fmt.Errorf("%w: outline bounds exceed signed 16-bit range", ErrUnsupported)
			}

			bounds = Bounds{XMin: int16(math.Floor(box.MinX)), YMin: int16(math.Floor(box.MinY)), XMax: int16(math.Ceil(box.MaxX)), YMax: int16(math.Ceil(box.MaxY))}
			nonempty = len(outline.Segments) > 0
		}

		if !nonempty {
			continue
		}

		hasOutlines = true
		span := int(bounds.XMax) - int(bounds.XMin)

		if vertical {
			span = int(bounds.YMax) - int(bounds.YMin)
		}

		minimum = min(minimum, metric.Bearing)
		minimumOpposite = min(minimumOpposite, int(metric.Advance)-int(metric.Bearing)-span)
		maximumExtent = max(maximumExtent, int(metric.Bearing)+span)
	}

	if !hasOutlines {
		minimum = 0
		minimumOpposite = 0
		maximumExtent = 0
	}

	if minimumOpposite < -32768 || minimumOpposite > 32767 || maximumExtent > 32767 {
		return fmt.Errorf("%w: metric extrema exceed signed 16-bit range", ErrUnsupported)
	}

	binary.BigEndian.PutUint16(header[10:], maximum)
	binary.BigEndian.PutUint16(header[12:], uint16(minimum))
	binary.BigEndian.PutUint16(header[14:], uint16(int16(minimumOpposite)))
	binary.BigEndian.PutUint16(header[16:], uint16(int16(maximumExtent)))
	binary.BigEndian.PutUint16(header[34:], uint16(len(metrics)))

	font.tables[headerTag] = header
	font.tables[metricsTag] = data

	if !vertical && len(font.tables["head"]) >= 18 {
		head := font.tables["head"]
		flags := binary.BigEndian.Uint16(head[16:])

		if font.IsVariable() && font.HasTable("glyf") {
			flags |= 2
		} else {
			flags &^= 2
		}

		binary.BigEndian.PutUint16(head[16:], flags)
	}

	delete(font.tables, "DSIG")

	return nil
}

func metricTags(vertical bool) (Tag, Tag) {
	if vertical {
		return "vhea", "vmtx"
	}

	return "hhea", "hmtx"
}
