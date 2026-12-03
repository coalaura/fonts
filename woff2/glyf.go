package woff2

import (
	"encoding/binary"
	"fmt"

	"github.com/coalaura/fonts/internal/font"
)

type glyphStreams struct {
	contours     cursor
	points       cursor
	flags        cursor
	glyphs       cursor
	components   cursor
	bounds       cursor
	instructions cursor
	bitmap       []byte
	overlap      []byte
}

func (streams *glyphStreams) glyph(index, count int) ([]byte, error) {
	contours := int(int16(streams.contours.uint16()))
	explicitBounds := streams.bitmap[index/8]&(0x80>>uint(index%8)) != 0

	if contours == 0 {
		if explicitBounds {
			return nil, fmt.Errorf("%w: empty glyph bounding box", font.ErrInvalid)
		}

		return nil, nil
	}

	if contours < -1 {
		return nil, fmt.Errorf("%w: transformed contour count", font.ErrInvalid)
	}

	glyph := &font.TrueTypeGlyph{}

	var (
		composite         []byte
		instructionLength int
	)

	if contours == -1 {
		if !explicitBounds {
			return nil, fmt.Errorf("%w: missing composite bounding box", font.ErrInvalid)
		}

		start := streams.components.offset
		hasInstructions := false

		for components := 0; ; components++ {
			if components >= 4096 {
				return nil, font.ErrLimit
			}

			flags := streams.components.uint16()
			length := 4

			if flags&font.ComponentWords != 0 {
				length += 2
			}

			switch flags & (font.ComponentScale | font.ComponentXYScale | font.ComponentMatrix) {
			case font.ComponentScale:
				length += 2
			case font.ComponentXYScale:
				length += 4
			case font.ComponentMatrix:
				length += 8
			case 0:
			default:
				return nil, fmt.Errorf("%w: composite transform flags", font.ErrInvalid)
			}

			streams.components.take(length)

			if streams.components.err != nil {
				return nil, streams.components.err
			}

			hasInstructions = hasInstructions || flags&font.ComponentInstructions != 0

			if flags&font.ComponentMore == 0 {
				break
			}
		}

		composite = make([]byte, 10, 10+streams.components.offset-start)
		binary.BigEndian.PutUint16(composite, 0xffff)
		composite = append(composite, streams.components.data[start:streams.components.offset]...)

		if hasInstructions {
			instructionLength = int(streams.glyphs.uint255())
			composite = binary.BigEndian.AppendUint16(composite, uint16(instructionLength))
			composite = append(composite, streams.instructions.take(instructionLength)...)
		}
	} else {
		glyph.EndPoints = make([]uint16, contours)
		pointCount := 0

		for contour := range contours {
			points := int(streams.points.uint255())
			pointCount += points

			if points == 0 || pointCount > 65536 {
				return nil, fmt.Errorf("%w: transformed point count", font.ErrInvalid)
			}

			glyph.EndPoints[contour] = uint16(pointCount - 1)
		}

		flags := streams.flags.take(pointCount)

		if streams.flags.err != nil {
			return nil, streams.flags.err
		}

		glyph.Points = make([]font.Point, pointCount)

		var (
			xCoordinate int
			yCoordinate int
		)

		for pointIndex, flag := range flags {
			xDelta, yDelta := decodeTriplet(&streams.glyphs, flag&127)

			xCoordinate += xDelta
			yCoordinate += yDelta

			if xCoordinate < -32768 || xCoordinate > 32767 || yCoordinate < -32768 || yCoordinate > 32767 {
				return nil, fmt.Errorf("%w: transformed point coordinate", font.ErrInvalid)
			}

			glyph.Points[pointIndex] = font.Point{X: int16(xCoordinate), Y: int16(yCoordinate), OnCurve: flag&128 == 0}
		}

		instructionLength = int(streams.glyphs.uint255())
		glyph.Instructions = streams.instructions.take(instructionLength)

		if len(streams.overlap) > 0 {
			glyph.Overlap = streams.overlap[index/8]&(0x80>>uint(index%8)) != 0
		}

		if !explicitBounds {
			first := glyph.Points[0]
			glyph.Bounds = font.Bounds{XMin: first.X, YMin: first.Y, XMax: first.X, YMax: first.Y}

			for _, point := range glyph.Points[1:] {
				glyph.Bounds.XMin = min(glyph.Bounds.XMin, point.X)
				glyph.Bounds.YMin = min(glyph.Bounds.YMin, point.Y)
				glyph.Bounds.XMax = max(glyph.Bounds.XMax, point.X)
				glyph.Bounds.YMax = max(glyph.Bounds.YMax, point.Y)
			}
		}
	}

	if explicitBounds {
		glyph.Bounds = font.Bounds{
			XMin: int16(streams.bounds.uint16()),
			YMin: int16(streams.bounds.uint16()),
			XMax: int16(streams.bounds.uint16()),
			YMax: int16(streams.bounds.uint16()),
		}
	}

	readers := []*cursor{&streams.contours, &streams.points, &streams.flags, &streams.glyphs, &streams.components, &streams.bounds, &streams.instructions}

	for _, reader := range readers {
		if reader.err != nil {
			return nil, reader.err
		}
	}

	if contours == -1 {
		binary.BigEndian.PutUint16(composite[2:], uint16(glyph.Bounds.XMin))
		binary.BigEndian.PutUint16(composite[4:], uint16(glyph.Bounds.YMin))
		binary.BigEndian.PutUint16(composite[6:], uint16(glyph.Bounds.XMax))
		binary.BigEndian.PutUint16(composite[8:], uint16(glyph.Bounds.YMax))

		_, err := font.DecodeGlyph(composite, count)
		return composite, err
	}

	return font.EncodeGlyph(glyph)
}

func reconstructGlyf(data []byte, expectedGlyphs, expectedFormat uint16) ([]byte, []byte, error) {
	input := cursor{data: data}

	version := input.uint16()
	options := input.uint16()
	count := int(input.uint16())
	format := input.uint16()

	if version != 0 || options&^1 != 0 || count == 0 || count != int(expectedGlyphs) || format > 1 || format != expectedFormat {
		return nil, nil, fmt.Errorf("%w: transformed glyf header", font.ErrInvalid)
	}

	var lengths [7]uint32

	for index := range lengths {
		lengths[index] = input.uint32()
	}

	if lengths[0] != uint32(count*2) {
		return nil, nil, fmt.Errorf("%w: contour stream length", font.ErrInvalid)
	}

	streams := glyphStreams{}
	readers := []*cursor{&streams.contours, &streams.points, &streams.flags, &streams.glyphs, &streams.components, &streams.bounds, &streams.instructions}

	for index, reader := range readers {
		reader.data = input.take(int(lengths[index]))
	}

	if options&1 != 0 {
		streams.overlap = input.take((count + 7) / 8)
	}

	if input.err != nil {
		return nil, nil, input.err
	}

	if input.offset != len(data) {
		return nil, nil, fmt.Errorf("%w: transformed glyf trailing data", font.ErrInvalid)
	}

	streams.bitmap = streams.bounds.take(((count + 31) / 32) * 4)
	if streams.bounds.err != nil {
		return nil, nil, streams.bounds.err
	}

	glyf := make([]byte, 0, len(data))
	loca := make([]byte, 0, (count+1)*int(2+2*format))

	for index := range count + 1 {
		if format == 0 {
			if len(glyf)/2 > 65535 {
				return nil, nil, fmt.Errorf("%w: short loca overflow", font.ErrInvalid)
			}

			loca = binary.BigEndian.AppendUint16(loca, uint16(len(glyf)/2))
		} else {
			loca = binary.BigEndian.AppendUint32(loca, uint32(len(glyf)))
		}

		if index == count {
			break
		}

		glyph, err := streams.glyph(index, count)
		if err != nil {
			return nil, nil, fmt.Errorf("glyph %d: %w", index, err)
		}

		if len(glyf)+len(glyph)+1 > font.MaxSize {
			return nil, nil, font.ErrLimit
		}

		glyf = append(glyf, glyph...)
		if len(glyf)%2 != 0 {
			glyf = append(glyf, 0)
		}
	}

	for _, reader := range readers {
		if reader.err != nil {
			return nil, nil, reader.err
		}

		if reader.offset != len(reader.data) {
			return nil, nil, fmt.Errorf("%w: unused transformed glyph stream", font.ErrInvalid)
		}
	}

	return glyf, loca, nil
}

func decodeTriplet(input *cursor, flag byte) (int, int) {
	value := int(flag)

	switch {
	case value < 10:
		return 0, signed(value, ((value&14)<<7)+int(input.byte()))
	case value < 20:
		return signed(value, (((value-10)&14)<<7)+int(input.byte())), 0
	case value < 84:
		packed := int(input.byte())

		adjusted := value - 20

		xDelta := 1 + (adjusted & 0x30) + (packed >> 4)
		yDelta := 1 + ((adjusted & 0x0c) << 2) + (packed & 15)

		return signed(value, xDelta), signed(value>>1, yDelta)
	case value < 120:
		adjusted := value - 84

		xDelta := 1 + ((adjusted / 12) << 8) + int(input.byte())
		yDelta := 1 + (((adjusted % 12) >> 2) << 8) + int(input.byte())

		return signed(value, xDelta), signed(value>>1, yDelta)
	case value < 124:
		first := int(input.byte())
		second := int(input.byte())
		third := int(input.byte())

		return signed(value, (first<<4)+(second>>4)), signed(value>>1, ((second&15)<<8)+third)
	default:
		xDelta := int(input.uint16())
		yDelta := int(input.uint16())

		return signed(value, xDelta), signed(value>>1, yDelta)
	}
}

func signed(flag, value int) int {
	if flag&1 == 0 {
		return -value
	}

	return value
}

func transformGlyf(value *font.Font) ([]byte, error) {
	if value.Flavor() != font.TrueType || !value.HasTable("glyf") {
		return nil, nil
	}

	offsets, err := value.GlyphOffsets()
	if err != nil {
		return nil, err
	}

	data, _ := value.Table("glyf")
	head, _ := value.Table("head")
	count := value.GlyphCount()

	var streams [7][]byte

	bitmap := make([]byte, ((count+31)/32)*4)
	overlap := make([]byte, (count+7)/8)
	hasOverlap := false

	for index := range count {
		raw := data[offsets[index]:offsets[index+1]]

		glyph, err := font.DecodeGlyph(raw, count)
		if err != nil {
			return nil, err
		}

		contours := len(glyph.EndPoints)

		if len(glyph.Components) > 0 {
			contours = -1
		}

		if contours == 0 && len(raw) != 0 {
			// The transform cannot retain instructions or bounds on empty glyphs.
			return nil, nil
		}

		streams[0] = binary.BigEndian.AppendUint16(streams[0], uint16(contours))

		if contours == 0 {
			continue
		}

		bitmap[index/8] |= 0x80 >> uint(index%8)

		streams[5] = binary.BigEndian.AppendUint16(streams[5], uint16(glyph.Bounds.XMin))
		streams[5] = binary.BigEndian.AppendUint16(streams[5], uint16(glyph.Bounds.YMin))
		streams[5] = binary.BigEndian.AppendUint16(streams[5], uint16(glyph.Bounds.XMax))
		streams[5] = binary.BigEndian.AppendUint16(streams[5], uint16(glyph.Bounds.YMax))

		if contours == -1 {
			encoded, err := font.EncodeGlyph(glyph)
			if err != nil {
				return nil, err
			}

			end := len(encoded)

			if len(glyph.Instructions) > 0 {
				end -= 2 + len(glyph.Instructions)
				streams[3] = append255(streams[3], uint16(len(glyph.Instructions)))
			}

			streams[4] = append(streams[4], encoded[10:end]...)
		} else {
			previous := -1

			for _, endpoint := range glyph.EndPoints {
				points := int(endpoint) - previous
				if points > 65535 {
					return nil, nil
				}

				streams[1] = append255(streams[1], uint16(points))
				previous = int(endpoint)
			}

			var (
				xPrevious int
				yPrevious int
			)

			for _, point := range glyph.Points {
				xDelta := int(point.X) - xPrevious
				yDelta := int(point.Y) - yPrevious
				flag := byte(124)

				if !point.OnCurve {
					flag |= 128
				}

				if xDelta >= 0 {
					flag |= 1
				} else {
					xDelta = -xDelta
				}

				if yDelta >= 0 {
					flag |= 2
				} else {
					yDelta = -yDelta
				}

				streams[2] = append(streams[2], flag)
				streams[3] = binary.BigEndian.AppendUint16(streams[3], uint16(xDelta))
				streams[3] = binary.BigEndian.AppendUint16(streams[3], uint16(yDelta))

				xPrevious = int(point.X)
				yPrevious = int(point.Y)
			}

			streams[3] = append255(streams[3], uint16(len(glyph.Instructions)))

			if glyph.Overlap {
				overlap[index/8] |= 0x80 >> uint(index%8)
				hasOverlap = true
			}
		}

		streams[6] = append(streams[6], glyph.Instructions...)
	}

	size := 36 + len(bitmap)

	for _, stream := range streams {
		size += len(stream)
	}

	if hasOverlap {
		size += len(overlap)
	}

	if size > font.MaxSize {
		return nil, font.ErrLimit
	}

	result := make([]byte, 36, size)

	if hasOverlap {
		binary.BigEndian.PutUint16(result[2:], 1)
	}

	binary.BigEndian.PutUint16(result[4:], uint16(count))
	binary.BigEndian.PutUint16(result[6:], binary.BigEndian.Uint16(head[50:]))

	for index, stream := range streams {
		length := len(stream)

		if index == 5 {
			length += len(bitmap)
			result = append(result, bitmap...)
		}

		binary.BigEndian.PutUint32(result[8+index*4:], uint32(length))
		result = append(result, stream...)
	}

	if hasOverlap {
		result = append(result, overlap...)
	}

	return result, nil
}
