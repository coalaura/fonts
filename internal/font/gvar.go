package font

import (
	"encoding/binary"
	"fmt"
)

type glyphTuple struct {
	region Region
	points []int
	deltas []Vector
}

func (font *Font) glyphTuples(glyphID uint16, pointCount int) ([]glyphTuple, error) {
	return font.glyphTuplesAt(glyphID, pointCount, nil)
}

func (font *Font) glyphTuplesAt(glyphID uint16, pointCount int, coordinates []float64) ([]glyphTuple, error) {
	data, exists := font.tables["gvar"]
	if !exists {
		return nil, nil
	}

	if len(data) < 20 || binary.BigEndian.Uint32(data) != 0x10000 || int(binary.BigEndian.Uint16(data[12:])) != font.GlyphCount() {
		return nil, fmt.Errorf("%w: gvar header", ErrInvalid)
	}

	axes := int(binary.BigEndian.Uint16(data[4:]))
	sharedCount := int(binary.BigEndian.Uint16(data[6:]))
	sharedOffset := BoundedUint32(data[8:])
	dataOffset := BoundedUint32(data[16:])

	if axes < 1 || axes > 256 || sharedOffset > len(data) || sharedCount > (len(data)-sharedOffset)/(axes*2) || dataOffset > len(data) {
		return nil, fmt.Errorf("%w: gvar shared tuples", ErrInvalid)
	}

	width := 2

	if binary.BigEndian.Uint16(data[14:])&1 != 0 {
		width = 4
	}

	if int(font.GlyphCount())+1 > (len(data)-20)/width {
		return nil, fmt.Errorf("%w: gvar offsets", ErrInvalid)
	}

	offset := 20 + int(glyphID)*width
	start := int(binary.BigEndian.Uint16(data[offset:])) * 2
	end := int(binary.BigEndian.Uint16(data[offset+2:])) * 2

	if width == 4 {
		start = BoundedUint32(data[offset:])
		end = BoundedUint32(data[offset+4:])
	}

	if start > end || end > len(data)-dataOffset {
		return nil, fmt.Errorf("%w: gvar glyph range", ErrInvalid)
	}

	if start == end {
		return nil, nil
	}

	block := data[dataOffset+start : dataOffset+end]
	if len(block) < 4 {
		return nil, fmt.Errorf("%w: gvar glyph header", ErrInvalid)
	}

	flags := binary.BigEndian.Uint16(block)

	count := int(flags & 0xfff)
	serializedOffset := int(binary.BigEndian.Uint16(block[2:]))

	if serializedOffset < 4 || serializedOffset > len(block) || count > (serializedOffset-4)/4 {
		return nil, fmt.Errorf("%w: gvar tuple headers", ErrInvalid)
	}

	serialized := block[serializedOffset:]

	var (
		sharedPoints []int
		err          error
	)

	if flags&0x8000 != 0 {
		sharedPoints, serialized, err = packedPoints(serialized, pointCount)
		if err != nil {
			return nil, err
		}
	}

	result := make([]glyphTuple, 0, count)

	var regionBuffer [256]RegionAxis

	offset = 4

	for range count {
		if offset > serializedOffset-4 {
			return nil, fmt.Errorf("%w: gvar tuple header", ErrInvalid)
		}

		size := int(binary.BigEndian.Uint16(block[offset:]))
		tupleIndex := binary.BigEndian.Uint16(block[offset+2:])
		offset += 4
		region := regionBuffer[:axes]

		if tupleIndex&0x8000 != 0 {
			if axes > (serializedOffset-offset)/2 {
				return nil, fmt.Errorf("%w: gvar peak tuple", ErrInvalid)
			}

			for axis := range region {
				region[axis].Peak = f2dot14(block[offset+axis*2:])
			}

			offset += axes * 2
		} else {
			shared := int(tupleIndex & 0xfff)
			if shared >= sharedCount {
				return nil, fmt.Errorf("%w: gvar shared tuple index", ErrInvalid)
			}

			for axis := range region {
				region[axis].Peak = f2dot14(data[sharedOffset+(shared*axes+axis)*2:])
			}
		}

		for axis := range region {
			value := region[axis].Peak
			region[axis] = RegionAxis{Start: min(0, value), Peak: value, End: max(0, value)}
		}

		if tupleIndex&0x4000 != 0 {
			if axes > (serializedOffset-offset)/4 {
				return nil, fmt.Errorf("%w: gvar intermediate tuple", ErrInvalid)
			}

			for axis := range region {
				region[axis].Start = f2dot14(block[offset+axis*2:])
				region[axis].End = f2dot14(block[offset+(axes+axis)*2:])
			}

			offset += axes * 4
		}

		if size > len(serialized) {
			return nil, fmt.Errorf("%w: gvar tuple data", ErrInvalid)
		}

		payload := serialized[:size]
		serialized = serialized[size:]

		// Rendering needs only active tuples. Keep header/range validation, but
		// avoid allocating and decoding packed deltas that cannot contribute.
		if coordinates != nil && Region(region).Scalar(coordinates) == 0 {
			continue
		}

		result = append(result, glyphTuple{region: append(Region(nil), region...)})

		tuple := &result[len(result)-1]
		tuple.points = sharedPoints

		if tupleIndex&0x2000 != 0 {
			tuple.points, payload, err = packedPoints(payload, pointCount)
			if err != nil {
				return nil, err
			}
		}

		deltaCount := len(tuple.points)

		if tuple.points == nil {
			deltaCount = pointCount
		}

		tuple.deltas = make([]Vector, deltaCount)

		payload, err = packedDeltas(payload, tuple.deltas, false)
		if err != nil {
			return nil, err
		}

		payload, err = packedDeltas(payload, tuple.deltas, true)
		if err != nil || len(payload) != 0 {
			return nil, fmt.Errorf("%w: gvar delta payload", ErrInvalid)
		}
	}

	return result, nil
}

func applyGlyphDeltas(glyph *TrueTypeGlyph, tuples []glyphTuple, coordinates []float64, selected Region) []Vector {
	if len(tuples) == 0 {
		return nil
	}

	pointCount := len(glyph.Points)

	if len(glyph.Components) > 0 {
		pointCount = len(glyph.Components)
	}

	result := make([]Vector, pointCount+4)
	deltas := make([]Vector, pointCount+4)
	touched := make([]bool, pointCount+4)

	for _, tuple := range tuples {
		scalar := tuple.region.Scalar(coordinates)

		if selected != nil {
			scalar = 0

			if regionsEqual(tuple.region, selected) {
				scalar = 1
			}
		}

		if scalar == 0 {
			continue
		}

		clear(deltas)
		clear(touched)

		if tuple.points == nil {
			copy(deltas, tuple.deltas)
		} else {
			for index, point := range tuple.points {
				deltas[point] = tuple.deltas[index]
				touched[point] = true
			}

			if len(glyph.Components) == 0 {
				interpolateUntouched(glyph, deltas, touched)
			}
		}

		for index, delta := range deltas {
			result[index].X += delta.X * scalar
			result[index].Y += delta.Y * scalar
		}
	}

	return result
}

func packedPoints(data []byte, limit int) ([]int, []byte, error) {
	if len(data) == 0 {
		return nil, nil, fmt.Errorf("%w: gvar point count", ErrInvalid)
	}

	count := int(data[0])
	data = data[1:]

	if count&0x80 != 0 {
		if len(data) == 0 {
			return nil, nil, fmt.Errorf("%w: gvar point count", ErrInvalid)
		}

		count = (count&0x7f)<<8 | int(data[0])
		data = data[1:]
	}

	if count == 0 {
		return nil, data, nil
	}

	if count > limit {
		return nil, nil, fmt.Errorf("%w: gvar point count exceeds glyph", ErrInvalid)
	}

	points := make([]int, 0, count)
	point := 0

	for len(points) < count {
		if len(data) == 0 {
			return nil, nil, fmt.Errorf("%w: gvar point run", ErrInvalid)
		}

		control := data[0]
		data = data[1:]
		run := int(control&0x7f) + 1
		width := 1

		if control&0x80 != 0 {
			width = 2
		}

		if run > count-len(points) || run > len(data)/width {
			return nil, nil, fmt.Errorf("%w: gvar point run length", ErrInvalid)
		}

		for range run {
			delta := int(data[0])

			if width == 2 {
				delta = int(binary.BigEndian.Uint16(data))
			}

			data = data[width:]

			point += delta
			if point >= limit || (len(points) > 0 && delta == 0) {
				return nil, nil, fmt.Errorf("%w: gvar point index", ErrInvalid)
			}

			points = append(points, point)
		}
	}

	return points, data, nil
}

func packedDeltas(data []byte, deltas []Vector, vertical bool) ([]byte, error) {
	for index := 0; index < len(deltas); {
		if len(data) == 0 {
			return nil, fmt.Errorf("%w: gvar delta run", ErrInvalid)
		}

		control := data[0]
		data = data[1:]
		run := int(control&0x3f) + 1
		width := 1

		if control&0x80 != 0 {
			width = 0
		} else if control&0x40 != 0 {
			width = 2
		}

		if run > len(deltas)-index || run*width > len(data) {
			return nil, fmt.Errorf("%w: gvar delta run length", ErrInvalid)
		}

		for range run {
			value := 0.0

			switch width {
			case 1:
				value = float64(int8(data[0]))
			case 2:
				value = float64(int16(binary.BigEndian.Uint16(data)))
			}

			data = data[width:]

			if vertical {
				deltas[index].Y = value
			} else {
				deltas[index].X = value
			}

			index++
		}
	}

	return data, nil
}

func interpolateUntouched(glyph *TrueTypeGlyph, deltas []Vector, touched []bool) {
	start := 0

	for _, endpoint := range glyph.EndPoints {
		end := int(endpoint)
		first := -1

		for point := start; point <= end; point++ {
			if touched[point] {
				first = point

				break
			}
		}

		if first >= 0 {
			previous := first

			for steps := 1; steps <= end-start+1; steps++ {
				next := start + (first-start+steps)%(end-start+1)
				if !touched[next] {
					continue
				}

				for point := start + (previous-start+1)%(end-start+1); point != next; point = start + (point-start+1)%(end-start+1) {
					deltas[point].X = interpolateDelta(float64(glyph.Points[point].X), float64(glyph.Points[previous].X), float64(glyph.Points[next].X), deltas[previous].X, deltas[next].X)
					deltas[point].Y = interpolateDelta(float64(glyph.Points[point].Y), float64(glyph.Points[previous].Y), float64(glyph.Points[next].Y), deltas[previous].Y, deltas[next].Y)
				}

				previous = next
			}
		}

		start = end + 1
	}
}

func interpolateDelta(value, first, second, firstDelta, secondDelta float64) float64 {
	if first == second {
		if firstDelta == secondDelta {
			return firstDelta
		}

		return 0
	}

	if first > second {
		first, second = second, first
		firstDelta, secondDelta = secondDelta, firstDelta
	}

	if value <= first {
		return firstDelta
	}

	if value >= second {
		return secondDelta
	}

	return firstDelta + (secondDelta-firstDelta)*(value-first)/(second-first)
}

func regionsEqual(left, right Region) bool {
	if len(left) != len(right) {
		return false
	}

	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}

	return true
}
