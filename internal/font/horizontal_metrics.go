package font

import (
	"encoding/binary"
	"fmt"
	"slices"
)

func (operation *metricOperation) glyphPhantoms(glyph uint16, coordinates []float64, region Region, depth int) ([4]Vector, error) {
	if depth > 32 {
		return [4]Vector{}, fmt.Errorf("%w: composite metrics recursion", ErrInvalid)
	}

	native, tuples, err := operation.nativeGlyph(glyph)
	if err != nil {
		return [4]Vector{}, err
	}

	for _, component := range slices.Backward(native.Components) {
		if component.Flags&0x200 != 0 {
			return operation.glyphPhantoms(component.GlyphID, coordinates, region, depth+1)
		}
	}

	deltas := applyGlyphDeltas(native, tuples, coordinates, region)
	return operation.nativePhantoms(glyph, native, deltas), nil
}

func (operation *metricOperation) nativePhantoms(glyph uint16, native *TrueTypeGlyph, deltas []Vector) [4]Vector {
	metric := operation.metrics[glyph]
	left := float64(native.Bounds.XMin) - float64(metric.Bearing)
	phantoms := [4]Vector{{X: left}, {X: left + float64(metric.Advance)}}

	if len(operation.verticalMetrics) > 0 {
		vertical := operation.verticalMetrics[glyph]
		top := float64(native.Bounds.YMax) + float64(vertical.Bearing)

		phantoms[2].Y = top
		phantoms[3].Y = top - float64(vertical.Advance)
	}

	if len(deltas) >= 4 {
		for index := range phantoms {
			phantoms[index] = addVector(phantoms[index], deltas[len(deltas)-4+index])
		}
	}

	return phantoms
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
