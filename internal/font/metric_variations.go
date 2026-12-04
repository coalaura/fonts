package font

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"
)

type metricOperation struct {
	font            *Font
	horizontal      *variationStore
	vertical        *variationStore
	cff             *cffFont
	metrics         []Metric
	verticalMetrics []Metric
	verticalOrigins bool
	glyphs          []*TrueTypeGlyph
	tuples          [][]glyphTuple
	coordinates     []float64
}

// MetricsAt returns instance advances and bearings rounded to whole font units.
// For drawing and measurement, render.Face.GlyphAdvance retains fractional
// design units until conversion to 26.6 pixel coordinates.
func (font *Font) MetricsAt(vertical bool, coordinates map[Tag]float64) ([]Metric, error) {
	metrics, err := font.Metrics(vertical)
	if err != nil {
		return nil, err
	}

	normalized, err := font.NormalizeCoordinates(coordinates)
	if err != nil {
		return nil, err
	}

	tag := Tag("HVAR")

	if vertical {
		tag = "VVAR"
	}

	store, err := font.metricStore(tag)
	if err != nil {
		return nil, err
	}

	operation := &metricOperation{font: font}

	operation.metrics, err = font.Metrics(false)
	if err != nil {
		return nil, err
	}

	if !vertical {
		operation.horizontal = store
	} else {
		operation.verticalMetrics = slices.Clone(metrics)
	}

	if font.HasTable("glyf") {
		operation.glyphs = make([]*TrueTypeGlyph, len(metrics))
		operation.tuples = make([][]glyphTuple, len(metrics))
	}

	if font.HasTable("CFF ") || font.HasTable("CFF2") {
		operation.cff, err = font.cff()
		if err != nil {
			return nil, err
		}
	}

	var scalars []float64

	if store != nil {
		scalars = make([]float64, len(store.regions))

		for index, region := range store.regions {
			scalars[index] = region.Scalar(normalized)
		}
	}

	for glyph := range metrics {
		advance := float64(metrics[glyph].Advance)
		bearing := float64(metrics[glyph].Bearing)

		if !vertical && font.HasTable("glyf") {
			expanded, glyphErr := operation.expandGlyph(uint16(glyph), normalized, nil, 0)
			if glyphErr != nil {
				return nil, glyphErr
			}

			origin, originErr := operation.horizontalOrigin(uint16(glyph), expanded, scalars, nil)
			if originErr != nil {
				return nil, originErr
			}

			advance = expanded.phantoms[1].X - expanded.phantoms[0].X
			bearing = horizontalMinimum(expanded) - origin

			if store != nil {
				delta, deltaErr := metricDeltaAt(font.tables[tag], store, uint16(glyph), 8, scalars)
				if deltaErr != nil {
					return nil, deltaErr
				}

				advance = float64(metrics[glyph].Advance) + delta
			}

			if advance < 0 || advance > 65535 || bearing < -32768 || bearing > 32767 {
				return nil, fmt.Errorf("%w: instance horizontal metrics", ErrInvalid)
			}

			metrics[glyph] = Metric{Advance: uint16(math.Round(advance)), Bearing: int16(math.Round(bearing))}

			continue
		}

		var phantoms [4]Vector

		if font.HasTable("glyf") {
			native, _, glyphErr := operation.nativeGlyph(uint16(glyph))
			if glyphErr != nil {
				return nil, glyphErr
			}

			phantoms, err = operation.glyphPhantoms(uint16(glyph), normalized, nil, 0)
			if err != nil {
				return nil, err
			}

			// Express inherited absolute phantoms relative to this glyph's
			// stored metrics so VVAR can override each mapped quantity.
			top := float64(native.Bounds.YMax) + bearing

			phantoms[2].Y -= top
			phantoms[3].Y -= top - advance
		}

		delta := phantoms[1].X - phantoms[0].X
		origin := phantoms[0].X

		if vertical {
			delta = phantoms[2].Y - phantoms[3].Y
			origin = phantoms[2].Y
		}

		if store != nil {
			delta, err = metricDeltaAt(font.tables[tag], store, uint16(glyph), 8, scalars)
			if err != nil {
				return nil, err
			}

			if vertical && !font.HasTable("glyf") && binary.BigEndian.Uint32(font.tables[tag][20:]) != 0 {
				origin, err = metricDeltaAt(font.tables[tag], store, uint16(glyph), 20, scalars)
				if err != nil {
					return nil, err
				}
			}

			if binary.BigEndian.Uint32(font.tables[tag][12:]) != 0 {
				bearingDelta, bearingErr := metricDeltaAt(font.tables[tag], store, uint16(glyph), 12, scalars)
				if bearingErr != nil {
					return nil, bearingErr
				}

				bearing += bearingDelta
			}
		}

		advance += delta

		if store == nil || binary.BigEndian.Uint32(font.tables[tag][12:]) == 0 {
			change, changeErr := operation.metricBoundChange(uint16(glyph), vertical, normalized)
			if changeErr != nil {
				return nil, changeErr
			}

			if vertical {
				bearing += origin - change
			} else {
				bearing += change - origin
			}
		}

		if advance < 0 || advance > 65535 {
			return nil, fmt.Errorf("%w: instance advance", ErrInvalid)
		}

		if bearing < -32768 || bearing > 32767 {
			return nil, fmt.Errorf("%w: instance bearing", ErrInvalid)
		}

		metrics[glyph].Advance = uint16(math.Round(advance))
		metrics[glyph].Bearing = int16(math.Round(bearing))
	}

	return metrics, nil
}

func (operation *metricOperation) metricBoundChange(glyphID uint16, vertical bool, normalized []float64) (float64, error) {
	font := operation.font
	if font.HasTable("glyf") {
		glyph, _, err := operation.nativeGlyph(glyphID)
		if err != nil {
			return 0, err
		}

		expanded, err := operation.expandGlyph(glyphID, normalized, nil, 0)
		if err != nil || len(expanded.points) == 0 {
			return 0, err
		}

		minimum := expanded.points[0].X
		maximum := expanded.points[0].Y

		for _, point := range expanded.points[1:] {
			minimum = min(minimum, point.X)
			maximum = max(maximum, point.Y)
		}

		if vertical {
			return maximum - float64(glyph.Bounds.YMax), nil
		}

		return minimum - float64(glyph.Bounds.XMin), nil
	}

	if !font.HasTable("CFF ") && !font.HasTable("CFF2") {
		return 0, nil
	}

	cff := operation.cff

	if cff.store == nil {
		return 0, nil
	}

	weights := make([]float64, len(cff.store.regions))

	base, err := cff.outline(glyphID, weights, 0)
	if err != nil {
		return 0, err
	}

	for index, region := range cff.store.regions {
		weights[index] = region.Scalar(normalized)
	}

	instance, err := cff.outline(glyphID, weights, 0)
	if err != nil {
		return 0, err
	}

	if vertical {
		return math.Ceil(instance.Bounds().MaxY) - math.Ceil(base.Bounds().MaxY), nil
	}

	return instance.Bounds().MinX - base.Bounds().MinX, nil
}

func (font *Font) metricStore(tag Tag) (*variationStore, error) {
	data := font.tables[tag]
	if len(data) == 0 {
		return nil, nil
	}

	minimum := 20

	if tag == "VVAR" {
		minimum = 24
	}

	if len(data) < minimum || binary.BigEndian.Uint32(data) != 0x10000 {
		return nil, fmt.Errorf("%w: %s header", ErrInvalid, tag)
	}

	offset := binary.BigEndian.Uint32(data[4:])
	if offset < uint32(minimum) || uint64(offset) >= uint64(len(data)) {
		return nil, fmt.Errorf("%w: %s variation store", ErrInvalid, tag)
	}

	return parseVariationStore(data[int(offset):])
}

func (operation *metricOperation) metricDeltas(glyphID uint16, region Region) ([4]Vector, error) {
	font := operation.font

	var result [4]Vector

	verticalVariations := font.tables["VVAR"]
	missingOriginMap := len(verticalVariations) < 24 || binary.BigEndian.Uint32(verticalVariations[20:]) == 0

	if operation.verticalOrigins && font.IsVariable() && font.HasTable("vmtx") && !font.HasTable("glyf") && !font.HasTable("VORG") && missingOriginMap {
		return result, fmt.Errorf("%w: variable vertical origin requires VORG or a VVAR origin map", ErrUnrepresentable)
	}

	if font.HasTable("glyf") {
		base, err := operation.glyphPhantoms(glyphID, nil, nil, 0)
		if err != nil {
			return result, err
		}

		varied, err := operation.glyphPhantoms(glyphID, nil, region, 0)
		if err != nil {
			return result, err
		}

		for index := range result {
			result[index] = subtractVector(varied[index], base[index])
		}
	}

	metricTags := []Tag{"HVAR", "VVAR"}

	for _, tag := range metricTags {
		store := operation.horizontal

		if tag == "VVAR" {
			store = operation.vertical
		}

		if store == nil {
			continue
		}

		advance, err := metricDelta(font.tables[tag], store, glyphID, 8, region)
		if err != nil {
			return result, err
		}

		if tag == "HVAR" {
			result[1].X = result[0].X + advance

			continue
		}

		if !font.HasTable("glyf") && binary.BigEndian.Uint32(font.tables[tag][20:]) != 0 {
			result[2].Y, err = metricDelta(font.tables[tag], store, glyphID, 20, region)
			if err != nil {
				return result, err
			}
		} else if !font.HasTable("glyf") && !font.HasTable("VORG") {
			return result, fmt.Errorf("%w: variable vertical origin requires VORG or a VVAR origin map", ErrUnrepresentable)
		}

		result[3].Y = result[2].Y - advance
	}

	return result, nil
}

func (font *Font) metricOperation(vertical bool) (*metricOperation, error) {
	operation := &metricOperation{font: font, verticalOrigins: vertical}

	if font.HasTable("glyf") {
		operation.glyphs = make([]*TrueTypeGlyph, font.GlyphCount())
		operation.tuples = make([][]glyphTuple, font.GlyphCount())
	}

	var err error

	operation.metrics, err = font.Metrics(false)
	if err != nil {
		return nil, err
	}

	operation.horizontal, err = font.metricStore("HVAR")
	if err != nil {
		return nil, err
	}

	if vertical {
		if font.HasTable("vmtx") {
			operation.verticalMetrics, err = font.Metrics(true)
			if err != nil {
				return nil, err
			}
		}

		operation.vertical, err = font.metricStore("VVAR")
		if err != nil {
			return nil, err
		}
	}

	if font.flavor == CFF {
		operation.cff, err = font.cff()
		if err != nil {
			return nil, err
		}
	}

	return operation, nil
}

func (operation *metricOperation) nativeGlyph(glyphID uint16) (*TrueTypeGlyph, []glyphTuple, error) {
	if int(glyphID) >= operation.font.GlyphCount() {
		return nil, nil, ErrInvalid
	}

	if len(operation.glyphs) > 0 && operation.glyphs[glyphID] != nil {
		return operation.glyphs[glyphID], operation.tuples[glyphID], nil
	}

	glyph, err := operation.font.TrueTypeGlyph(glyphID)
	if err != nil {
		return nil, nil, err
	}

	count := len(glyph.Points)

	if len(glyph.Components) > 0 {
		count = len(glyph.Components)
	}

	tuples, err := operation.font.glyphTuplesAt(glyphID, count+4, operation.coordinates)
	if err != nil {
		return nil, nil, err
	}

	if len(operation.glyphs) > 0 {
		operation.glyphs[glyphID] = glyph
		operation.tuples[glyphID] = tuples
	}

	return glyph, tuples, nil
}

func metricDelta(data []byte, store *variationStore, glyph uint16, field int, region Region) (float64, error) {
	item, deltas, err := metricItem(data, store, glyph, field)
	if err != nil || item == nil {
		return 0, err
	}

	value := 0.0

	for index, regionIndex := range item.indices {
		if regionsEqual(region, store.regions[regionIndex]) {
			value += float64(deltas[index])
		}
	}

	return value, nil
}

func metricDeltaAt(data []byte, store *variationStore, glyph uint16, field int, scalars []float64) (float64, error) {
	item, deltas, err := metricItem(data, store, glyph, field)
	if err != nil || item == nil {
		return 0, err
	}

	value := 0.0

	for index, regionIndex := range item.indices {
		value += float64(deltas[index]) * scalars[regionIndex]
	}

	return value, nil
}

func metricItem(data []byte, store *variationStore, glyph uint16, field int) (*variationData, []int32, error) {
	offset := binary.BigEndian.Uint32(data[field:])

	outer := uint32(0)
	inner := uint32(glyph)

	if offset != 0 {
		if uint64(offset)+4 > uint64(len(data)) {
			return nil, nil, fmt.Errorf("%w: metric index map", ErrInvalid)
		}

		mapping := data[int(offset):]
		entrySize := int(mapping[1]>>4&3) + 1
		bits := uint(mapping[1]&15) + 1
		count := uint32(binary.BigEndian.Uint16(mapping[2:]))
		header := 4

		if mapping[0] == 1 {
			if len(mapping) < 6 {
				return nil, nil, ErrInvalid
			}

			count = binary.BigEndian.Uint32(mapping[2:])
			header = 6
		} else if mapping[0] != 0 {
			return nil, nil, ErrInvalid
		}

		if count == 0 || uint64(count) > uint64((len(mapping)-header)/entrySize) {
			return nil, nil, fmt.Errorf("%w: metric map count", ErrInvalid)
		}

		start := header + int(min(uint32(glyph), count-1))*entrySize
		value := uint32(0)

		for _, octet := range mapping[start : start+entrySize] {
			value = value<<8 | uint32(octet)
		}

		outer = value >> bits
		inner = value & ((1 << bits) - 1)
	} else if field != 8 {
		return nil, nil, nil
	}

	if outer == 0xffff && inner == 0xffff {
		return nil, nil, nil
	}

	if uint64(outer) >= uint64(len(store.data)) || uint64(inner) >= uint64(len(store.data[outer].deltas)) {
		return nil, nil, fmt.Errorf("%w: metric delta index", ErrInvalid)
	}

	item := &store.data[outer]
	return item, item.deltas[inner], nil
}

func encodeMetricVariations(operation *metricOperation, outlines []variableOutline, axes int, vertical bool) ([]byte, error) {
	source := operation.font
	regions := make([]Region, 0, 16)
	tag := Tag("HVAR")
	fields := []int{8}

	if vertical {
		tag = "VVAR"
		fields = append(fields, 20)
	}

	original := operation.horizontal

	if vertical {
		original = operation.vertical
	}

	if original != nil {
		for _, region := range original.regions {
			regions = appendRegion(regions, region)
		}

		for field := 12; field <= 16; field += 4 {
			if binary.BigEndian.Uint32(source.tables[tag][field:]) != 0 {
				fields = append(fields, field)
			}
		}
	}

	for _, outline := range outlines {
		for _, variation := range outline.variations {
			regions = appendRegion(regions, variation.region)
		}
	}

	if len(regions) > 32767 || len(regions) > MaxSize/(max(1, len(outlines))*2*len(fields)) {
		return nil, ErrLimit
	}

	indices := make([]uint16, len(regions))

	for index := range indices {
		indices[index] = uint16(index)
	}

	lists := make([][]uint16, len(fields))

	for index := range lists {
		lists[index] = indices
	}

	store := encodeRegionStore(regions, lists, axes)

	for item, field := range fields {
		block := make([]byte, 6+len(regions)*2, 6+len(regions)*2+len(outlines)*len(regions)*2)
		binary.BigEndian.PutUint16(block, uint16(len(outlines)))
		binary.BigEndian.PutUint16(block[2:], uint16(len(regions)))
		binary.BigEndian.PutUint16(block[4:], uint16(len(regions)))

		for index := range indices {
			binary.BigEndian.PutUint16(block[6+index*2:], uint16(index))
		}

		for glyphID, outline := range outlines {
			for _, region := range regions {
				value := 0.0

				for _, variation := range outline.variations {
					if regionsEqual(region, variation.region) {
						delta := variation.phantoms[1].X - variation.phantoms[0].X

						if vertical {
							delta = variation.phantoms[2].Y - variation.phantoms[3].Y

							if field == 20 {
								delta = variation.phantoms[2].Y
							}
						}

						value += delta
					}
				}

				if field == 12 || field == 16 {
					var err error

					value, err = metricDelta(source.tables[tag], original, uint16(glyphID), field, region)
					if err != nil {
						return nil, err
					}
				}

				if value < -32768 || value > 32767 || value != math.Trunc(value) {
					return nil, fmt.Errorf("%w: metric variation delta", ErrUnrepresentable)
				}

				block = binary.BigEndian.AppendUint16(block, uint16(int16(value)))
			}
		}

		binary.BigEndian.PutUint32(store[8+item*4:], uint32(len(store)))

		store = append(store, block...)
		if len(store) > MaxSize {
			return nil, ErrLimit
		}
	}

	header := 20

	if vertical {
		header = 24
	}

	result := make([]byte, header)
	binary.BigEndian.PutUint32(result, 0x10000)
	binary.BigEndian.PutUint32(result[4:], uint32(header))

	result = append(result, store...)

	for item, field := range fields {
		if field == 8 {
			continue
		}

		binary.BigEndian.PutUint32(result[field:], uint32(len(result)))
		result = append(result, 0, 0x3f)
		result = binary.BigEndian.AppendUint16(result, uint16(len(outlines)))

		for index := range outlines {
			result = binary.BigEndian.AppendUint32(result, uint32(item)<<16|uint32(index))
		}
	}

	return result, nil
}
