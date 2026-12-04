package font

import (
	"encoding/binary"
	"fmt"
	"slices"
)

func (operation *metricOperation) horizontalPhantoms(glyph uint16, coordinates []float64, region Region, depth int) ([2]Vector, error) {
	if depth > 32 {
		return [2]Vector{}, fmt.Errorf("%w: composite metrics recursion", ErrInvalid)
	}

	native, tuples, err := operation.nativeGlyph(glyph)
	if err != nil {
		return [2]Vector{}, err
	}

	for _, component := range slices.Backward(native.Components) {
		if component.Flags&0x200 != 0 {
			return operation.horizontalPhantoms(component.GlyphID, coordinates, region, depth+1)
		}
	}

	deltas := applyGlyphDeltas(native, tuples, coordinates, region)
	return horizontalGlyphPhantoms(native, operation.metrics[glyph], deltas), nil
}

func (operation *metricOperation) horizontalOrigin(glyph uint16, expanded *expandedGlyph, scalars []float64, region Region) (float64, error) {
	origin := expanded.phantoms[0].X
	data := operation.font.tables["HVAR"]

	if operation.horizontal == nil || binary.BigEndian.Uint32(data[12:]) == 0 || len(expanded.points) == 0 {
		return origin, nil
	}

	var (
		delta float64
		err   error
	)

	if region != nil {
		delta, err = metricDelta(data, operation.horizontal, glyph, 12, region)
	} else if scalars != nil {
		delta, err = metricDeltaAt(data, operation.horizontal, glyph, 12, scalars)
	}

	return horizontalMinimum(expanded) - float64(operation.metrics[glyph].Bearing) - delta, err
}

func horizontalGlyphPhantoms(glyph *TrueTypeGlyph, metric Metric, deltas []Vector) [2]Vector {
	left := float64(glyph.Bounds.XMin) - float64(metric.Bearing)
	phantoms := [2]Vector{{X: left}, {X: left + float64(metric.Advance)}}

	if len(deltas) >= 4 {
		phantoms[0] = addVector(phantoms[0], deltas[len(deltas)-4])
		phantoms[1] = addVector(phantoms[1], deltas[len(deltas)-3])
	}

	return phantoms
}

func horizontalMinimum(expanded *expandedGlyph) float64 {
	if len(expanded.points) == 0 {
		return 0
	}

	minimum := expanded.points[0].X

	for _, point := range expanded.points[1:] {
		minimum = min(minimum, point.X)
	}

	return minimum
}
