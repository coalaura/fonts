package font

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"
)

// RenderInstance holds immutable font-wide decoding data for a rendering face.
// Outlines are decoded on demand and are not retained in a glyph cache.
type RenderInstance struct {
	operation         metricOperation
	normalized        []float64
	weights           []float64
	horizontalScalars []float64
	Advances          []float64
	EvenOdd           bool
	MetricDeltas      map[Tag]float64
}

func (instance *RenderInstance) Outline(glyph uint16) (*Outline, error) {
	operation := &instance.operation

	if int(glyph) >= len(instance.Advances) {
		return nil, ErrInvalid
	}

	if operation.cff != nil {
		return operation.cff.outline(glyph, instance.weights, 0)
	}

	expanded, err := operation.expandGlyph(glyph, instance.normalized, nil, 0)
	if err != nil {
		return nil, err
	}

	origin := expanded.originX - float64(operation.metrics[glyph].Bearing)

	hvar := operation.font.tables["HVAR"]
	if operation.horizontal != nil && binary.BigEndian.Uint32(hvar[12:]) != 0 && len(expanded.points) != 0 {
		delta, deltaErr := metricDeltaAt(hvar, operation.horizontal, glyph, 12, instance.horizontalScalars)
		if deltaErr != nil {
			return nil, deltaErr
		}

		minimum := expanded.points[0].X

		for _, point := range expanded.points[1:] {
			minimum = min(minimum, point.X)
		}

		origin = minimum - float64(operation.metrics[glyph].Bearing) - delta
	}

	outline := expanded.outline()
	translateOutline(outline, Vector{X: -origin})

	return outline, nil
}

func (instance *RenderInstance) horizontalPhantoms(glyph uint16, depth int) ([2]Vector, error) {
	if depth > 32 {
		return [2]Vector{}, fmt.Errorf("%w: composite metrics recursion", ErrInvalid)
	}

	native, tuples, err := instance.operation.nativeGlyph(glyph)
	if err != nil {
		return [2]Vector{}, err
	}

	// The last USE_MY_METRICS component supplies untransformed phantom points,
	// including when that component inherits its own metrics recursively.
	for _, component := range slices.Backward(native.Components) {
		if component.Flags&0x200 != 0 {
			return instance.horizontalPhantoms(component.GlyphID, depth+1)
		}
	}

	metric := instance.operation.metrics[glyph]
	left := float64(native.Bounds.XMin) - float64(metric.Bearing)
	phantoms := [2]Vector{{X: left}, {X: left + float64(metric.Advance)}}

	deltas := applyGlyphDeltas(native, tuples, instance.normalized, nil)
	if len(deltas) >= 4 {
		phantoms[0] = addVector(phantoms[0], deltas[len(deltas)-4])
		phantoms[1] = addVector(phantoms[1], deltas[len(deltas)-3])
	}

	return phantoms, nil
}

func NewRenderInstance(source *Font, coordinates map[Tag]float64) (*RenderInstance, error) {
	normalized, err := source.NormalizeCoordinates(coordinates)
	if err != nil {
		return nil, err
	}

	metrics, err := source.Metrics(false)
	if err != nil {
		return nil, err
	}

	horizontal, err := source.metricStore("HVAR")
	if err != nil {
		return nil, err
	}

	instance := &RenderInstance{
		operation:  metricOperation{font: source, metrics: metrics, horizontal: horizontal, coordinates: normalized},
		normalized: normalized,
		Advances:   make([]float64, len(metrics)),
	}

	if source.flavor == CFF {
		instance.operation.cff, err = source.cff()
		if err != nil {
			return nil, err
		}

		instance.EvenOdd = instance.operation.cff.version == 1
		instance.weights = renderScalars(instance.operation.cff.store, normalized)
	}

	instance.horizontalScalars = renderScalars(horizontal, normalized)
	variable := false

	for _, coordinate := range normalized {
		variable = variable || coordinate != 0
	}

	for glyph, metric := range metrics {
		advance := float64(metric.Advance)

		if horizontal != nil {
			delta, deltaErr := metricDeltaAt(source.tables["HVAR"], horizontal, uint16(glyph), 8, instance.horizontalScalars)
			if deltaErr != nil {
				return nil, deltaErr
			}

			advance += delta
		} else if variable && source.HasTable("glyf") && source.HasTable("gvar") {
			// Without HVAR only gvar's phantom points supply instance advances.
			phantoms, glyphErr := instance.horizontalPhantoms(uint16(glyph), 0)
			if glyphErr != nil {
				return nil, glyphErr
			}

			advance = phantoms[1].X - phantoms[0].X
		}

		if advance < 0 || advance > 65535 || math.IsNaN(advance) {
			return nil, fmt.Errorf("%w: instance advance", ErrInvalid)
		}

		instance.Advances[glyph] = advance
	}

	instance.MetricDeltas, err = renderMetricDeltas(source.tables["MVAR"], normalized)
	if err != nil {
		return nil, err
	}

	return instance, nil
}

func renderScalars(store *variationStore, normalized []float64) []float64 {
	if store == nil {
		return nil
	}

	scalars := make([]float64, len(store.regions))

	for index, region := range store.regions {
		scalars[index] = region.Scalar(normalized)
	}

	return scalars
}

func renderMetricDeltas(data []byte, normalized []float64) (map[Tag]float64, error) {
	if len(data) == 0 {
		return nil, nil
	}

	if len(data) < 12 || binary.BigEndian.Uint32(data) != 0x10000 || binary.BigEndian.Uint16(data[4:]) != 0 {
		return nil, fmt.Errorf("%w: MVAR header", ErrInvalid)
	}

	size := int(binary.BigEndian.Uint16(data[6:]))

	count := int(binary.BigEndian.Uint16(data[8:]))
	offset := int(binary.BigEndian.Uint16(data[10:]))

	if count == 0 && offset == 0 {
		return nil, nil
	}

	if size < 8 || count > (len(data)-12)/size || offset < 12+count*size || offset >= len(data) {
		return nil, fmt.Errorf("%w: MVAR records or store offset", ErrInvalid)
	}

	store, err := parseVariationStore(data[offset:])
	if err != nil {
		return nil, err
	}

	scalars := renderScalars(store, normalized)
	result := make(map[Tag]float64, count)

	for index := range count {
		record := data[12+index*size:]

		outer := int(binary.BigEndian.Uint16(record[4:]))
		inner := int(binary.BigEndian.Uint16(record[6:]))

		if outer == 0xffff && inner == 0xffff {
			continue
		}

		if outer >= len(store.data) || inner >= len(store.data[outer].deltas) {
			return nil, fmt.Errorf("%w: MVAR delta index", ErrInvalid)
		}

		item := &store.data[outer]
		delta := 0.0

		for region, value := range item.deltas[inner] {
			delta += float64(value) * scalars[item.indices[region]]
		}

		result[Tag(record[:4])] = delta
	}

	return result, nil
}
