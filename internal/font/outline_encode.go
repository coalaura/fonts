package font

import (
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
)

func (font *Font) installCFF(outlines []variableOutline, axes int) error {
	metrics, err := font.Metrics(false)
	if err != nil {
		return err
	}

	box := combinedBounds(outlines)
	coordinates := [4]float64{math.Floor(box.MinX), math.Floor(box.MinY), math.Ceil(box.MaxX), math.Ceil(box.MaxY)}

	for _, coordinate := range coordinates {
		if coordinate < -32768 || coordinate > 32767 {
			return fmt.Errorf("%w: font bounds exceed signed 16-bit range", ErrUnsupported)
		}
	}

	variable := axes > 0
	programs := make([][]byte, len(outlines))
	regions := make([]Region, 0, 16)
	storeIndices := make([][]uint16, 0, len(outlines))
	storeIndexByRegions := make(map[string]int, len(outlines))
	regionKey := make([]byte, 0, 64)

	for index, outline := range outlines {
		indices := make([]uint16, len(outline.variations))

		for variationIndex, variation := range outline.variations {
			regions = appendRegion(regions, variation.region)
			if len(regions) > 65535 {
				return fmt.Errorf("%w: CFF2 variation region count", ErrUnsupported)
			}

			for regionIndex, region := range regions {
				if regionsEqual(region, variation.region) {
					indices[variationIndex] = uint16(regionIndex)

					break
				}
			}
		}

		// Reuse identical region lists instead of emitting one VarData per glyph.
		regionKey = regionKey[:0]

		for _, region := range indices {
			regionKey = binary.BigEndian.AppendUint16(regionKey, region)
		}

		key := string(regionKey)

		storeIndex, exists := storeIndexByRegions[key]
		if !exists {
			storeIndex = len(storeIndices)
			storeIndexByRegions[key] = storeIndex
			storeIndices = append(storeIndices, indices)
		}

		programs[index], err = encodeCharstring(outline, variable, storeIndex, metrics[index].Advance)
		if err != nil {
			return fmt.Errorf("glyph %d: %w", index, err)
		}

		if !variable && len(programs[index]) > 65535 {
			return fmt.Errorf("%w: glyph %d CharString exceeds 65535 bytes", ErrUnsupported, index)
		}
	}

	if len(regions) > 65535 {
		return ErrLimit
	}

	var globalSubroutines []byte

	if variable {
		globalSubroutines, err = compactCFF2Programs(programs)
		if err != nil {
			return err
		}
	}

	charstrings, err := encodeCFFIndex(programs, variable)
	if err != nil {
		return err
	}

	matrix := make([]byte, 0, 32)
	matrix = appendDictReal(matrix, 1/float64(font.UnitsPerEm()))
	matrix = append(matrix, 139, 139)
	matrix = appendDictReal(matrix, 1/float64(font.UnitsPerEm()))
	matrix = append(matrix, 139, 139, 12, 7)

	var data []byte

	if variable {
		store := encodeRegionStore(regions, storeIndices, axes)
		if len(store) > 65535 {
			return fmt.Errorf("%w: CFF2 variation store is %d bytes (limit 65535)", ErrUnsupported, len(store))
		}

		privateDictionary := appendDictInteger(nil, 0)
		privateDictionary = appendDictInteger(privateDictionary, 0)
		privateDictionary = append(privateDictionary, 18)

		fontDictionaries, indexErr := encodeCFFIndex([][]byte{privateDictionary}, true)
		if indexErr != nil {
			return indexErr
		}

		topLength := len(matrix) + 6 + 7 + 6
		charstringOffset := 5 + topLength + len(globalSubroutines)
		arrayOffset := charstringOffset + len(charstrings)
		storeOffset := arrayOffset + len(fontDictionaries)

		top := append([]byte(nil), matrix...)
		top = appendDictInteger(top, charstringOffset)
		top = append(top, 17)
		top = appendDictInteger(top, arrayOffset)
		top = append(top, 12, 36)
		top = appendDictInteger(top, storeOffset)
		top = append(top, 24)

		data = make([]byte, 0, storeOffset+len(store)+2)
		data = append(data, 2, 0, 5, byte(topLength>>8), byte(topLength))
		data = append(data, top...)
		data = append(data, globalSubroutines...)
		data = append(data, charstrings...)
		data = append(data, fontDictionaries...)
		data = binary.BigEndian.AppendUint16(data, uint16(len(store)))
		data = append(data, store...)

		font.tables["CFF2"] = data
	} else {
		postScript := "ConvertedFont"

		records, namesErr := font.Names()
		if namesErr == nil {
			for _, record := range records.Records {
				if record.NameID == 6 {
					text, textErr := record.Text()
					if textErr == nil && len(text) > 0 && len(text) <= 127 {
						postScript = text

						break
					}
				}
			}
		}

		names, indexErr := encodeCFFIndex([][]byte{[]byte(postScript)}, false)
		if indexErr != nil {
			return indexErr
		}

		glyphNames, glyphNameErr := font.GlyphNames()
		if glyphNameErr != nil {
			return glyphNameErr
		}

		cid := len(outlines) > 65145
		if cid && len(glyphNames) != 0 {
			return fmt.Errorf("%w: CFF1 glyph name SID limit", ErrUnsupported)
		}

		stringCount := len(outlines) - 1

		if cid {
			stringCount = 2
		}

		strings := make([][]byte, stringCount)

		if cid {
			strings[0] = []byte("Adobe")
			strings[1] = []byte("Identity")
		} else {
			for index := range strings {
				if len(glyphNames) == len(outlines) {
					strings[index] = []byte(glyphNames[index+1])
				} else {
					strings[index] = strconv.AppendInt([]byte("gid"), int64(index+1), 10)
				}
			}
		}

		stringIndex, indexErr := encodeCFFIndex(strings, false)
		if indexErr != nil {
			return indexErr
		}

		fontBox := make([]byte, 0, 21)

		for _, coordinate := range coordinates {
			fontBox = appendDictInteger(fontBox, int(coordinate))
		}

		fontBox = append(fontBox, 5)
		topLength := len(matrix) + len(fontBox) + 6 + 6 + 11

		if cid {
			// ROS, CIDCount, FDArray and FDSelect replace the top-level Private.
			topLength += 17 + 7 + 7 + 7 - 11
		}

		// INDEX uses four-byte offsets, so a one-element INDEX has 11 bytes
		// of framing. Fixed-width DICT operands make offsets independent of
		// their encoded magnitude.
		charstringOffset := 4 + len(names) + 11 + topLength + len(stringIndex) + 2
		charsetOffset := charstringOffset + len(charstrings)
		privateOffset := charsetOffset + 1 + (len(outlines)-1)*2
		arrayOffset := privateOffset
		selectOffset := arrayOffset + 22

		top := make([]byte, 0, topLength)

		if cid {
			top = appendDictInteger(top, 391)
			top = appendDictInteger(top, 392)
			top = appendDictInteger(top, 0)
			top = append(top, 12, 30)
			top = appendDictInteger(top, len(outlines))
			top = append(top, 12, 34)
		}

		top = append(top, matrix...)
		top = append(top, fontBox...)
		top = appendDictInteger(top, charstringOffset)
		top = append(top, 17)
		top = appendDictInteger(top, charsetOffset)
		top = append(top, 15)

		if cid {
			top = appendDictInteger(top, arrayOffset)
			top = append(top, 12, 36)
			top = appendDictInteger(top, selectOffset)
			top = append(top, 12, 37)
		} else {
			top = appendDictInteger(top, 0)
			top = appendDictInteger(top, privateOffset)
			top = append(top, 18)
		}

		topIndex, topErr := encodeCFFIndex([][]byte{top}, false)
		if topErr != nil {
			return topErr
		}

		data = make([]byte, 0, privateOffset)
		data = append(data, 1, 0, 4, 4)
		data = append(data, names...)
		data = append(data, topIndex...)
		data = append(data, stringIndex...)
		data = append(data, 0, 0)
		data = append(data, charstrings...)
		data = append(data, 0)

		for index := 1; index < len(outlines); index++ {
			identifier := index + 390

			if cid {
				identifier = index
			}

			data = binary.BigEndian.AppendUint16(data, uint16(identifier))
		}

		if cid {
			// One FD with an empty Private DICT and one format-3 FDSelect range
			// assign every glyph to the same unhinted font dictionary.
			private := appendDictInteger(nil, 0)
			private = appendDictInteger(private, selectOffset)
			private = append(private, 18)

			array, arrayErr := encodeCFFIndex([][]byte{private}, false)
			if arrayErr != nil {
				return arrayErr
			}

			data = append(data, array...)
			data = append(data, 3, 0, 1, 0, 0, 0)
			data = binary.BigEndian.AppendUint16(data, uint16(len(outlines)))
		}

		font.tables["CFF "] = data
	}

	if len(data) > MaxSize {
		return ErrLimit
	}

	maxp := make([]byte, 6)
	binary.BigEndian.PutUint32(maxp, 0x5000)
	binary.BigEndian.PutUint16(maxp[4:], uint16(len(outlines)))

	font.tables["maxp"] = maxp
	head := font.tables["head"]

	for index, coordinate := range coordinates {
		binary.BigEndian.PutUint16(head[36+index*2:], uint16(int16(coordinate)))
	}

	binary.BigEndian.PutUint16(head[50:], 0)
	binary.BigEndian.PutUint16(head[16:], binary.BigEndian.Uint16(head[16:])&^0x1e)

	metrics, err = font.Metrics(false)
	if err != nil {
		return err
	}

	for index := range metrics {
		metrics[index].Bearing = int16(math.Floor(outlines[index].outline.Bounds().MinX))
	}

	err = font.SetMetrics(false, metrics)
	if err != nil {
		return err
	}

	if font.HasTable("vmtx") {
		vertical, metricErr := font.Metrics(true)
		if metricErr != nil {
			return metricErr
		}

		vorg := font.tables["VORG"]
		if len(vorg) >= 8 {
			count := int(binary.BigEndian.Uint16(vorg[6:]))
			if count > (len(vorg)-8)/4 {
				return ErrInvalid
			}

			for index := range vertical {
				origin := int(int16(binary.BigEndian.Uint16(vorg[4:])))

				for record := range count {
					if int(binary.BigEndian.Uint16(vorg[8+record*4:])) == index {
						origin = int(int16(binary.BigEndian.Uint16(vorg[10+record*4:])))

						break
					}
				}

				bearing := origin - int(math.Ceil(outlines[index].outline.Bounds().MaxY))
				if bearing < -32768 || bearing > 32767 {
					return ErrUnrepresentable
				}

				vertical[index].Bearing = int16(bearing)
			}
		}

		return font.SetMetrics(true, vertical)
	}

	return nil
}

func combinedBounds(outlines []variableOutline) OutlineBounds {
	var (
		bounds      OutlineBounds
		initialized bool
	)

	for _, value := range outlines {
		if len(value.outline.Segments) == 0 {
			continue
		}

		box := value.outline.Bounds()

		if !initialized {
			bounds = box
			initialized = true
		} else {
			bounds.MinX = min(bounds.MinX, box.MinX)
			bounds.MinY = min(bounds.MinY, box.MinY)
			bounds.MaxX = max(bounds.MaxX, box.MaxX)
			bounds.MaxY = max(bounds.MaxY, box.MaxY)
		}
	}

	return bounds
}

func encodeCFFIndex(objects [][]byte, wide bool) ([]byte, error) {
	if !wide && len(objects) > 65535 {
		return nil, ErrLimit
	}

	size := 3 + (len(objects)+1)*4

	if wide {
		size += 2
	}

	for _, object := range objects {
		size += len(object)
	}

	if size > MaxSize {
		return nil, ErrLimit
	}

	result := make([]byte, 0, size)

	if wide {
		result = binary.BigEndian.AppendUint32(result, uint32(len(objects)))
	} else {
		result = binary.BigEndian.AppendUint16(result, uint16(len(objects)))
	}

	if len(objects) == 0 {
		return result, nil
	}

	result = append(result, 4)
	offset := 1

	for _, object := range objects {
		result = binary.BigEndian.AppendUint32(result, uint32(offset))
		offset += len(object)
	}

	result = binary.BigEndian.AppendUint32(result, uint32(offset))

	for _, object := range objects {
		result = append(result, object...)
	}

	return result, nil
}

func encodeCharstring(outline variableOutline, variable bool, variationIndex int, advance uint16) ([]byte, error) {
	if len(outline.variations) > 500 {
		return nil, fmt.Errorf("%w: CFF2 blend stack limit", ErrUnsupported)
	}

	result := make([]byte, 0, len(outline.outline.Segments)*12)

	var err error

	if variable && len(outline.variations) > 0 {
		result, err = appendCharstringNumber(result, float64(variationIndex))
		result = append(result, 15)
	} else if !variable {
		result, err = appendCharstringNumber(result, float64(advance))
	}

	if err != nil {
		return nil, err
	}

	current := make([]Vector, len(outline.variations)+1)
	values := make([]float64, 6*len(current))

	for index, segment := range outline.outline.Segments {
		if segment.Op == ClosePath {
			continue
		}

		count := 1
		operator := byte(5)

		switch segment.Op {
		case MoveTo:
			operator = 21
		case CurveTo:
			count = 3
			operator = 8
		}

		for point := range count {
			for variant := range current {
				position := segment.Points[point]

				if variant > 0 {
					position = outline.variations[variant-1].deltas[index].Points[point]
				}

				// Quantize absolute positions before differencing: rounding each
				// relative operand would accumulate drift along long contours.
				position.X = math.Round(position.X*65536) / 65536
				position.Y = math.Round(position.Y*65536) / 65536

				delta := subtractVector(position, current[variant])
				values[point*2*len(current)+variant] = delta.X
				values[(point*2+1)*len(current)+variant] = delta.Y
				current[variant] = position
			}
		}

		result, err = appendBlendOperands(result, values[:count*2*len(current)], len(current))
		if err != nil {
			return nil, err
		}

		result = append(result, operator)
		if len(result) > MaxSize {
			return nil, ErrLimit
		}
	}

	if !variable {
		result = append(result, 14)
	}

	return result, nil
}

func appendBlendOperands(destination []byte, values []float64, stride int) ([]byte, error) {
	operands := len(values) / stride

	for first := 0; first < operands; {
		last := first + 1

		varying := hasBlendDelta(values[first*stride : last*stride])
		if varying {
			// Earlier operands remain on the Type 2 stack after each blend.
			limit := min(operands, first+(513-first-1)/stride)

			for last < limit && hasBlendDelta(values[last*stride:(last+1)*stride]) {
				last++
			}
		}

		var err error

		for operand := first; operand < last; operand++ {
			destination, err = appendCharstringNumber(destination, values[operand*stride])
			if err != nil {
				return nil, err
			}
		}

		if varying {
			for operand := first; operand < last; operand++ {
				for _, delta := range values[operand*stride+1 : (operand+1)*stride] {
					destination, err = appendCharstringNumber(destination, delta)
					if err != nil {
						return nil, err
					}
				}
			}

			destination, err = appendCharstringNumber(destination, float64(last-first))
			if err != nil {
				return nil, err
			}

			destination = append(destination, 16)
		}

		first = last
	}

	return destination, nil
}

func hasBlendDelta(values []float64) bool {
	for _, value := range values[1:] {
		if value != 0 {
			return true
		}
	}

	return false
}

func appendCharstringNumber(destination []byte, value float64) ([]byte, error) {
	if math.IsNaN(value) || math.IsInf(value, 0) || value < -32768 || value >= 32768 {
		return nil, fmt.Errorf("%w: CFF charstring operand range", ErrUnsupported)
	}

	if value == math.Trunc(value) {
		number := int(value)
		if number >= -107 && number <= 107 {
			return append(destination, byte(number+139)), nil
		}

		if number >= 108 && number <= 1131 {
			number -= 108
			return append(destination, byte(number/256+247), byte(number%256)), nil
		}

		if number >= -1131 && number <= -108 {
			number = -number - 108
			return append(destination, byte(number/256+251), byte(number%256)), nil
		}

		return binary.BigEndian.AppendUint16(append(destination, 28), uint16(int16(number))), nil
	}

	return binary.BigEndian.AppendUint32(append(destination, 255), uint32(int32(math.Round(value*65536)))), nil
}

func appendDictInteger(destination []byte, value int) []byte {
	return binary.BigEndian.AppendUint32(append(destination, 29), uint32(value))
}

func appendDictReal(destination []byte, value float64) []byte {
	text := strconv.FormatFloat(value, 'f', -1, 64)
	destination = append(destination, 30)
	pending := byte(0xff)

	for _, character := range text {
		nibble := byte(character - '0')

		switch character {
		case '.':
			nibble = 10
		case '-':
			nibble = 14
		}

		if pending == 0xff {
			pending = nibble
		} else {
			destination = append(destination, pending<<4|nibble)
			pending = 0xff
		}
	}

	if pending == 0xff {
		return append(destination, 0xff)
	}

	return append(destination, pending<<4|15)
}

func encodeRegionStore(regions []Region, indices [][]uint16, axes int) []byte {
	regionOffset := 8 + len(indices)*4
	dataOffset := regionOffset + 4 + len(regions)*axes*6
	size := dataOffset

	for _, list := range indices {
		size += 6 + len(list)*2
	}

	result := make([]byte, size)
	binary.BigEndian.PutUint16(result, 1)
	binary.BigEndian.PutUint32(result[2:], uint32(regionOffset))
	binary.BigEndian.PutUint16(result[6:], uint16(len(indices)))
	binary.BigEndian.PutUint16(result[regionOffset:], uint16(axes))
	binary.BigEndian.PutUint16(result[regionOffset+2:], uint16(len(regions)))

	offset := regionOffset + 4

	for _, region := range regions {
		for _, axis := range region {
			binary.BigEndian.PutUint16(result[offset:], uint16(int16(math.Round(axis.Start*16384))))
			binary.BigEndian.PutUint16(result[offset+2:], uint16(int16(math.Round(axis.Peak*16384))))
			binary.BigEndian.PutUint16(result[offset+4:], uint16(int16(math.Round(axis.End*16384))))

			offset += 6
		}
	}

	offset = dataOffset

	for index, list := range indices {
		binary.BigEndian.PutUint32(result[8+index*4:], uint32(offset))
		binary.BigEndian.PutUint16(result[offset+4:], uint16(len(list)))

		for regionIndex, region := range list {
			binary.BigEndian.PutUint16(result[offset+6+regionIndex*2:], region)
		}

		offset += 6 + len(list)*2
	}

	return result
}

func encodeGlyphVariations(variations []outlineVariation, deltas [][]Vector, points int) ([]byte, error) {
	if len(variations) > 4095 {
		return nil, ErrLimit
	}

	axes := len(variations[0].region)

	headerSize := 4 + len(variations)*(4+axes*6)
	if headerSize > 65535 {
		return nil, ErrLimit
	}

	result := make([]byte, headerSize)
	binary.BigEndian.PutUint16(result, uint16(len(variations)))
	binary.BigEndian.PutUint16(result[2:], uint16(headerSize))

	offset := 4

	for index, variation := range variations {
		start := len(result)
		result = append(result, 0)

		for axis := range 2 {
			for first := 0; first < points+4; {
				count := min(64, points+4-first)
				result = append(result, 0x40|byte(count-1))

				for point := first; point < first+count; point++ {
					value := 0.0

					if point < points {
						value = deltas[index][point].X

						if axis == 1 {
							value = deltas[index][point].Y
						}
					} else {
						value = variation.phantoms[point-points].X

						if axis == 1 {
							value = variation.phantoms[point-points].Y
						}
					}

					value = math.Round(value)
					if value < -32768 || value > 32767 {
						return nil, fmt.Errorf("%w: gvar delta range", ErrUnsupported)
					}

					result = binary.BigEndian.AppendUint16(result, uint16(int16(value)))
				}

				first += count
			}
		}

		if len(result)-start > 65535 {
			return nil, ErrLimit
		}

		binary.BigEndian.PutUint16(result[offset:], uint16(len(result)-start))
		binary.BigEndian.PutUint16(result[offset+2:], 0xe000)

		offset += 4

		for field := range 3 {
			for _, axis := range variation.region {
				value := axis.Peak

				switch field {
				case 1:
					value = axis.Start
				case 2:
					value = axis.End
				}

				binary.BigEndian.PutUint16(result[offset:], uint16(int16(math.Round(value*16384))))
				offset += 2
			}
		}
	}

	return result, nil
}
