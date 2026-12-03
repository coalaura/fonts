package font

import (
	"encoding/binary"
	"fmt"
	"math"
)

// MetricsAt returns instance advances and bearings in font units.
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

	var regions []Region

	if store != nil {
		regions = store.regions
	}

	if font.HasTable("gvar") {
		glyphRegions, regionErr := font.gvarRegions()
		if regionErr != nil {
			return nil, regionErr
		}

		for _, region := range glyphRegions {
			regions = appendRegion(regions, region)
		}
	}

	for glyph := range metrics {
		advance := float64(metrics[glyph].Advance)
		bearing := float64(metrics[glyph].Bearing)

		var origin float64

		for _, region := range regions {
			deltas, deltaErr := font.metricDeltas(uint16(glyph), region)
			if deltaErr != nil {
				return nil, deltaErr
			}

			delta := deltas[1].X - deltas[0].X

			if vertical {
				delta = deltas[2].Y - deltas[3].Y
			}

			scalar := region.Scalar(normalized)
			advance += delta * scalar

			if vertical {
				origin += deltas[2].Y * scalar
			} else {
				origin += deltas[0].X * scalar
			}

			if store != nil && binary.BigEndian.Uint32(font.tables[tag][12:]) != 0 {
				bearingDelta, bearingErr := metricDelta(font.tables[tag], store, uint16(glyph), 12, region)
				if bearingErr != nil {
					return nil, bearingErr
				}

				bearing += bearingDelta * scalar
			}
		}

		if store == nil || binary.BigEndian.Uint32(font.tables[tag][12:]) == 0 {
			change, changeErr := font.metricBoundChange(uint16(glyph), vertical, normalized)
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

func (font *Font) metricBoundChange(glyphID uint16, vertical bool, normalized []float64) (float64, error) {
	if font.HasTable("glyf") {
		glyph, err := font.TrueTypeGlyph(glyphID)
		if err != nil {
			return 0, err
		}

		expanded, err := font.expandGlyph(glyphID, normalized, nil, 0)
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

	cff, err := font.cff()
	if err != nil {
		return 0, err
	}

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

	return math.Floor(instance.Bounds().MinX) - math.Floor(base.Bounds().MinX), nil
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

func (font *Font) metricDeltas(glyphID uint16, region Region) ([4]Vector, error) {
	var result [4]Vector

	verticalVariations := font.tables["VVAR"]
	missingOriginMap := len(verticalVariations) < 24 || binary.BigEndian.Uint32(verticalVariations[20:]) == 0

	if font.IsVariable() && font.HasTable("vmtx") && !font.HasTable("glyf") && !font.HasTable("VORG") && missingOriginMap {
		return result, fmt.Errorf("%w: variable vertical origin requires VORG or a VVAR origin map", ErrUnrepresentable)
	}

	if font.HasTable("glyf") {
		glyph, err := font.TrueTypeGlyph(glyphID)
		if err != nil {
			return result, err
		}

		deltas, err := font.glyphDeltas(glyphID, glyph, nil, region)
		if err != nil {
			return result, err
		}

		if len(deltas) >= 4 {
			copy(result[:], deltas[len(deltas)-4:])
		}
	}

	metricTags := []Tag{"HVAR", "VVAR"}

	for _, tag := range metricTags {
		store, err := font.metricStore(tag)
		if err != nil {
			return result, err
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

		if binary.BigEndian.Uint32(font.tables[tag][20:]) != 0 {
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

func metricDelta(data []byte, store *variationStore, glyph uint16, field int, region Region) (float64, error) {
	offset := binary.BigEndian.Uint32(data[field:])

	outer := uint32(0)
	inner := uint32(glyph)

	if offset != 0 {
		if uint64(offset)+4 > uint64(len(data)) {
			return 0, fmt.Errorf("%w: metric index map", ErrInvalid)
		}

		mapping := data[int(offset):]
		entrySize := int(mapping[1]>>4&3) + 1
		bits := uint(mapping[1]&15) + 1
		count := uint32(binary.BigEndian.Uint16(mapping[2:]))
		header := 4

		if mapping[0] == 1 {
			if len(mapping) < 6 {
				return 0, ErrInvalid
			}

			count = binary.BigEndian.Uint32(mapping[2:])
			header = 6
		} else if mapping[0] != 0 {
			return 0, ErrInvalid
		}

		if count == 0 || uint64(count) > uint64((len(mapping)-header)/entrySize) {
			return 0, fmt.Errorf("%w: metric map count", ErrInvalid)
		}

		start := header + int(min(uint32(glyph), count-1))*entrySize
		value := uint32(0)

		for _, octet := range mapping[start : start+entrySize] {
			value = value<<8 | uint32(octet)
		}

		outer = value >> bits
		inner = value & ((1 << bits) - 1)
	} else if field != 8 {
		return 0, nil
	}

	if uint64(outer) >= uint64(len(store.data)) || uint64(inner) >= uint64(len(store.data[outer].deltas)) {
		return 0, fmt.Errorf("%w: metric delta index", ErrInvalid)
	}

	value := 0.0
	item := &store.data[outer]

	for index, regionIndex := range item.indices {
		if regionsEqual(region, store.regions[regionIndex]) {
			value += float64(item.deltas[inner][index])
		}
	}

	return value, nil
}

func encodeMetricVariations(source *Font, outlines []variableOutline, axes int, vertical bool) ([]byte, error) {
	regions := make([]Region, 0, 16)
	tag := Tag("HVAR")
	fields := []int{8}

	if vertical {
		tag = "VVAR"
		fields = append(fields, 20)
	}

	original, err := source.metricStore(tag)
	if err != nil {
		return nil, err
	}

	if original != nil {
		regions = append(regions, original.regions...)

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
						value = variation.phantoms[1].X - variation.phantoms[0].X

						if vertical {
							value = variation.phantoms[2].Y - variation.phantoms[3].Y

							if field == 20 {
								value = variation.phantoms[2].Y
							}
						}
					}
				}

				if field == 12 || field == 16 {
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
