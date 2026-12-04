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

	origin, err := operation.horizontalOrigin(glyph, expanded, instance.horizontalScalars, nil)
	if err != nil {
		return nil, err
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
	phantomAdvances := horizontal == nil && source.HasTable("glyf") && source.HasTable("gvar")
	defaultInstance := true

	for _, coordinate := range normalized {
		defaultInstance = defaultInstance && coordinate == 0
	}

	defaultAdvances := phantomAdvances && defaultInstance

	if defaultAdvances {
		err = source.defaultAdvances(instance.Advances, metrics)
		if err != nil {
			return nil, err
		}
	}

	for glyph, metric := range metrics {
		advance := float64(metric.Advance)

		if horizontal != nil {
			delta, deltaErr := metricDeltaAt(source.tables["HVAR"], horizontal, uint16(glyph), 8, instance.horizontalScalars)
			if deltaErr != nil {
				return nil, deltaErr
			}

			advance += delta
		} else if defaultAdvances {
			advance = instance.Advances[glyph]
		} else if phantomAdvances {
			// Without HVAR only gvar's phantom points supply instance advances.
			phantoms, glyphErr := instance.operation.glyphPhantoms(uint16(glyph), normalized, nil, 0)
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
