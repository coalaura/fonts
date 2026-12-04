package font

import (
	"encoding/binary"
	"fmt"
)

type defaultMetricResolver struct {
	glyf    []byte
	loca    []byte
	metrics []Metric
	width   int
}

// At the normalized default, only component flags can change an advance.
// Scan those records without allocating outlines or decoding gvar payloads.
func (resolver *defaultMetricResolver) advance(glyph uint16, depth int) (uint16, error) {
	if depth > 32 {
		return 0, fmt.Errorf("%w: composite metrics recursion", ErrInvalid)
	}

	data, err := glyphData(resolver.glyf, resolver.loca, resolver.width, glyph)
	if err != nil {
		return 0, err
	}

	if len(data) == 0 {
		return resolver.metrics[glyph].Advance, nil
	}

	if len(data) < 10 {
		return 0, fmt.Errorf("%w: glyph header", ErrInvalid)
	}

	if int16(binary.BigEndian.Uint16(data)) >= 0 {
		return resolver.metrics[glyph].Advance, nil
	}

	selected := -1
	position := 10

	for {
		if position+4 > len(data) {
			return 0, fmt.Errorf("%w: composite component", ErrInvalid)
		}

		flags := binary.BigEndian.Uint16(data[position:])

		child := binary.BigEndian.Uint16(data[position+2:])
		if int(child) >= len(resolver.metrics) {
			return 0, fmt.Errorf("%w: component glyph", ErrInvalid)
		}

		if flags&0x200 != 0 {
			selected = int(child)
		}

		position += 6

		if flags&ComponentWords != 0 {
			position += 2
		}

		switch {
		case flags&ComponentScale != 0:
			position += 2
		case flags&ComponentXYScale != 0:
			position += 4
		case flags&ComponentMatrix != 0:
			position += 8
		}

		if position > len(data) {
			return 0, fmt.Errorf("%w: composite arguments", ErrInvalid)
		}

		if flags&ComponentMore == 0 {
			break
		}
	}

	if selected >= 0 {
		return resolver.advance(uint16(selected), depth+1)
	}

	return resolver.metrics[glyph].Advance, nil
}

func (font *Font) defaultAdvances(destination []float64, metrics []Metric) error {
	head := font.tables["head"]
	if len(head) < 54 {
		return fmt.Errorf("%w: head", ErrInvalid)
	}

	format := binary.BigEndian.Uint16(head[50:])
	if format > 1 {
		return fmt.Errorf("%w: loca format", ErrInvalid)
	}

	resolver := defaultMetricResolver{
		glyf:    font.tables["glyf"],
		loca:    font.tables["loca"],
		metrics: metrics,
		width:   2 + 2*int(format),
	}

	for glyph := range destination {
		advance, err := resolver.advance(uint16(glyph), 0)
		if err != nil {
			return err
		}

		destination[glyph] = float64(advance)
	}

	return nil
}
