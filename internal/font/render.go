package font

import (
	"encoding/binary"
	"fmt"
	"math"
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
		operation:  metricOperation{font: source, metrics: metrics, horizontal: horizontal},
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
			native, tuples, glyphErr := instance.operation.nativeGlyph(uint16(glyph))
			if glyphErr != nil {
				return nil, glyphErr
			}

			deltas := applyGlyphDeltas(native, tuples, normalized, nil)
			if len(deltas) >= 4 {
				advance += deltas[len(deltas)-3].X - deltas[len(deltas)-4].X
			}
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
