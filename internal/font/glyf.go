package font

import (
	"encoding/binary"
	"fmt"
)

const (
	ComponentWords        = 0x0001
	ComponentXY           = 0x0002
	ComponentScale        = 0x0008
	ComponentMore         = 0x0020
	ComponentXYScale      = 0x0040
	ComponentMatrix       = 0x0080
	ComponentInstructions = 0x0100
)

type Bounds struct {
	XMin int16
	YMin int16
	XMax int16
	YMax int16
}

type Point struct {
	X       int16
	Y       int16
	OnCurve bool
}

type Component struct {
	Flags   uint16
	GlyphID uint16
	// Arguments are signed offsets when ComponentXY is set, otherwise point indices.
	Argument1 int32
	Argument2 int32
	// Transform contains xx, xy, yx, yy in signed 2.14 fixed point.
	Transform [4]int16
}

type TrueTypeGlyph struct {
	Bounds       Bounds
	EndPoints    []uint16
	Points       []Point
	Components   []Component
	Instructions []byte
	Overlap      bool
}

func (font *Font) GlyphOffsets() ([]uint32, error) {
	head := font.tables["head"]
	loca := font.tables["loca"]
	glyf := font.tables["glyf"]

	if len(head) < 54 {
		return nil, fmt.Errorf("%w: head", ErrInvalid)
	}

	format := binary.BigEndian.Uint16(head[50:])
	width := 2

	if format == 1 {
		width = 4
	} else if format != 0 {
		return nil, fmt.Errorf("%w: loca format", ErrInvalid)
	}

	count := font.GlyphCount() + 1
	if len(loca) < count*width {
		return nil, fmt.Errorf("%w: loca length", ErrInvalid)
	}

	offsets := make([]uint32, count)

	for index := range offsets {
		if width == 2 {
			offsets[index] = uint32(binary.BigEndian.Uint16(loca[index*2:])) * 2
		} else {
			offsets[index] = binary.BigEndian.Uint32(loca[index*4:])
		}

		if uint64(offsets[index]) > uint64(len(glyf)) || (index > 0 && offsets[index] < offsets[index-1]) {
			return nil, fmt.Errorf("%w: loca offset", ErrInvalid)
		}
	}

	return offsets, nil
}

func (font *Font) TrueTypeGlyph(glyphID uint16) (*TrueTypeGlyph, error) {
	data, err := font.glyphData(glyphID)
	if err != nil {
		return nil, err
	}

	return DecodeGlyph(data, font.GlyphCount())
}

func (font *Font) glyphData(glyphID uint16) ([]byte, error) {
	if font.flavor != TrueType {
		return nil, ErrOutlineConversion
	}

	if int(glyphID) >= font.GlyphCount() {
		return nil, fmt.Errorf("%w: glyph ID", ErrInvalid)
	}

	head := font.tables["head"]
	loca := font.tables["loca"]
	glyf := font.tables["glyf"]

	if len(head) < 54 {
		return nil, fmt.Errorf("%w: head", ErrInvalid)
	}

	format := binary.BigEndian.Uint16(head[50:])
	width := 2

	if format == 1 {
		width = 4
	} else if format != 0 {
		return nil, fmt.Errorf("%w: loca format", ErrInvalid)
	}

	return glyphData(glyf, loca, width, glyphID)
}

func glyphData(glyf, loca []byte, width int, glyphID uint16) ([]byte, error) {
	if (int(glyphID)+2)*width > len(loca) {
		return nil, fmt.Errorf("%w: loca length", ErrInvalid)
	}

	position := int(glyphID) * width
	start := uint32(binary.BigEndian.Uint16(loca[position:])) * 2
	end := uint32(binary.BigEndian.Uint16(loca[position+2:])) * 2

	if width == 4 {
		start = binary.BigEndian.Uint32(loca[position:])
		end = binary.BigEndian.Uint32(loca[position+4:])
	}

	if start > end || uint64(end) > uint64(len(glyf)) {
		return nil, fmt.Errorf("%w: loca offset", ErrInvalid)
	}

	return glyf[start:end], nil
}

func DecodeGlyph(data []byte, glyphCount int) (*TrueTypeGlyph, error) {
	glyph := &TrueTypeGlyph{}

	if len(data) == 0 {
		return glyph, nil
	}

	if len(data) < 10 {
		return nil, fmt.Errorf("%w: glyph header", ErrInvalid)
	}

	contours := int(int16(binary.BigEndian.Uint16(data)))

	glyph.Bounds = Bounds{
		XMin: int16(binary.BigEndian.Uint16(data[2:])),
		YMin: int16(binary.BigEndian.Uint16(data[4:])),
		XMax: int16(binary.BigEndian.Uint16(data[6:])),
		YMax: int16(binary.BigEndian.Uint16(data[8:])),
	}

	if contours < 0 {
		return decodeComposite(data, glyph, glyphCount)
	}

	if len(data) < 12+contours*2 {
		return nil, fmt.Errorf("%w: glyph contours", ErrInvalid)
	}

	glyph.EndPoints = make([]uint16, contours)
	count := 0

	for index := range glyph.EndPoints {
		end := binary.BigEndian.Uint16(data[10+index*2:])
		if int(end) < count {
			return nil, fmt.Errorf("%w: glyph endpoints", ErrInvalid)
		}

		glyph.EndPoints[index] = end
		count = int(end) + 1
	}

	offset := 10 + contours*2
	instructionLength := int(binary.BigEndian.Uint16(data[offset:]))
	offset += 2

	if instructionLength > len(data)-offset {
		return nil, fmt.Errorf("%w: glyph instructions", ErrInvalid)
	}

	glyph.Instructions = append([]byte(nil), data[offset:offset+instructionLength]...)
	offset += instructionLength
	flags := make([]byte, count)

	for index := 0; index < count; {
		if offset >= len(data) {
			return nil, fmt.Errorf("%w: glyph flags", ErrInvalid)
		}

		flag := data[offset]
		offset++
		repeat := 1

		if flag&8 != 0 {
			if offset >= len(data) {
				return nil, fmt.Errorf("%w: glyph flag repeat", ErrInvalid)
			}

			repeat += int(data[offset])
			offset++
		}

		if repeat > count-index {
			return nil, fmt.Errorf("%w: glyph flag count", ErrInvalid)
		}

		for range repeat {
			flags[index] = flag
			index++
		}
	}

	glyph.Points = make([]Point, count)

	if count > 0 {
		glyph.Overlap = flags[0]&0x40 != 0
	}

	for axis := range 2 {
		coordinate := int16(0)

		for index, flag := range flags {
			short := byte(2 << axis)
			same := byte(16 << axis)
			delta := int16(0)

			if flag&short != 0 {
				if offset >= len(data) {
					return nil, fmt.Errorf("%w: short glyph coordinate", ErrInvalid)
				}

				delta = int16(data[offset])
				offset++

				if flag&same == 0 {
					delta = -delta
				}
			} else if flag&same == 0 {
				if offset > len(data)-2 {
					return nil, fmt.Errorf("%w: glyph coordinate", ErrInvalid)
				}

				delta = int16(binary.BigEndian.Uint16(data[offset:]))
				offset += 2
			}

			coordinate += delta

			if axis == 0 {
				glyph.Points[index].X = coordinate
				glyph.Points[index].OnCurve = flag&1 != 0
			} else {
				glyph.Points[index].Y = coordinate
			}
		}
	}

	return glyph, nil
}

func EncodeGlyph(glyph *TrueTypeGlyph) ([]byte, error) {
	if glyph == nil || len(glyph.Points) > 65536 || len(glyph.EndPoints) > 32767 || len(glyph.Instructions) > 65535 {
		return nil, fmt.Errorf("%w: glyph size", ErrInvalid)
	}

	if len(glyph.Components) == 0 && len(glyph.EndPoints) == 0 && len(glyph.Instructions) == 0 {
		if len(glyph.Points) != 0 {
			return nil, fmt.Errorf("%w: points without contours", ErrInvalid)
		}

		return nil, nil
	}

	data := make([]byte, 10, 12+len(glyph.EndPoints)*2+len(glyph.Points)*5+len(glyph.Instructions))
	binary.BigEndian.PutUint16(data, uint16(len(glyph.EndPoints)))
	binary.BigEndian.PutUint16(data[2:], uint16(glyph.Bounds.XMin))
	binary.BigEndian.PutUint16(data[4:], uint16(glyph.Bounds.YMin))
	binary.BigEndian.PutUint16(data[6:], uint16(glyph.Bounds.XMax))
	binary.BigEndian.PutUint16(data[8:], uint16(glyph.Bounds.YMax))

	if len(glyph.Components) > 0 {
		return encodeComposite(data, glyph)
	}

	previous := -1

	for _, endpoint := range glyph.EndPoints {
		if int(endpoint) <= previous || int(endpoint) >= len(glyph.Points) {
			return nil, fmt.Errorf("%w: contour endpoints", ErrInvalid)
		}

		data = binary.BigEndian.AppendUint16(data, endpoint)
		previous = int(endpoint)
	}

	if previous+1 != len(glyph.Points) {
		return nil, fmt.Errorf("%w: contour point count", ErrInvalid)
	}

	data = binary.BigEndian.AppendUint16(data, uint16(len(glyph.Instructions)))
	data = append(data, glyph.Instructions...)

	flags := make([]byte, len(glyph.Points))
	xCoordinates := make([]byte, 0, len(glyph.Points)*2)
	yCoordinates := make([]byte, 0, len(glyph.Points)*2)

	var (
		xPrevious int16
		yPrevious int16
	)

	for index, point := range glyph.Points {
		flag := byte(0)

		if point.OnCurve {
			flag = 1
		}

		if index == 0 && glyph.Overlap {
			flag |= 0x40
		}

		xDelta := point.X - xPrevious
		yDelta := point.Y - yPrevious

		xCoordinates, flag = appendCoordinate(xCoordinates, xDelta, flag, 2, 16)
		yCoordinates, flag = appendCoordinate(yCoordinates, yDelta, flag, 4, 32)

		flags[index] = flag

		xPrevious = point.X
		yPrevious = point.Y
	}

	for index := 0; index < len(flags); {
		end := index + 1

		for end < len(flags) && end-index < 256 && flags[end] == flags[index] {
			end++
		}

		if end-index > 1 {
			data = append(data, flags[index]|8, byte(end-index-1))
		} else {
			data = append(data, flags[index])
		}

		index = end
	}

	data = append(data, xCoordinates...)
	data = append(data, yCoordinates...)

	return data, nil
}

func appendCoordinate(data []byte, delta int16, flag, short, same byte) ([]byte, byte) {
	if delta == 0 {
		return data, flag | same
	}

	if delta > 0 && delta <= 255 {
		return append(data, byte(delta)), flag | short | same
	}

	if delta < 0 && delta >= -255 {
		return append(data, byte(-delta)), flag | short
	}

	return binary.BigEndian.AppendUint16(data, uint16(delta)), flag
}

func decodeComposite(data []byte, glyph *TrueTypeGlyph, glyphCount int) (*TrueTypeGlyph, error) {
	offset := 10
	instructions := false

	for {
		if offset > len(data)-4 || len(glyph.Components) >= 4096 {
			return nil, fmt.Errorf("%w: glyph component", ErrInvalid)
		}

		flags := binary.BigEndian.Uint16(data[offset:])

		component := Component{
			Flags:     flags,
			GlyphID:   binary.BigEndian.Uint16(data[offset+2:]),
			Transform: [4]int16{16384, 0, 0, 16384},
		}
		if int(component.GlyphID) >= glyphCount {
			return nil, fmt.Errorf("%w: component glyph ID", ErrInvalid)
		}

		offset += 4
		width := 1

		if flags&ComponentWords != 0 {
			width = 2
		}

		if offset > len(data)-width*2 {
			return nil, fmt.Errorf("%w: component arguments", ErrInvalid)
		}

		if width == 2 {
			component.Argument1 = int32(binary.BigEndian.Uint16(data[offset:]))
			component.Argument2 = int32(binary.BigEndian.Uint16(data[offset+2:]))

			if flags&ComponentXY != 0 {
				component.Argument1 = int32(int16(component.Argument1))
				component.Argument2 = int32(int16(component.Argument2))
			}
		} else {
			component.Argument1 = int32(data[offset])
			component.Argument2 = int32(data[offset+1])

			if flags&ComponentXY != 0 {
				component.Argument1 = int32(int8(component.Argument1))
				component.Argument2 = int32(int8(component.Argument2))
			}
		}

		offset += width * 2

		values := 0

		switch flags & (ComponentScale | ComponentXYScale | ComponentMatrix) {
		case ComponentScale:
			values = 1
		case ComponentXYScale:
			values = 2
		case ComponentMatrix:
			values = 4
		case 0:
		default:
			return nil, fmt.Errorf("%w: conflicting component transforms", ErrInvalid)
		}

		if offset > len(data)-values*2 {
			return nil, fmt.Errorf("%w: component transform", ErrInvalid)
		}

		switch values {
		case 1:
			component.Transform[0] = int16(binary.BigEndian.Uint16(data[offset:]))
			component.Transform[3] = component.Transform[0]
		case 2:
			component.Transform[0] = int16(binary.BigEndian.Uint16(data[offset:]))
			component.Transform[3] = int16(binary.BigEndian.Uint16(data[offset+2:]))
		case 4:
			for index := range component.Transform {
				component.Transform[index] = int16(binary.BigEndian.Uint16(data[offset+index*2:]))
			}
		}

		offset += values * 2
		instructions = instructions || flags&ComponentInstructions != 0

		glyph.Components = append(glyph.Components, component)

		if flags&ComponentMore == 0 {
			break
		}
	}

	if instructions {
		if offset > len(data)-2 {
			return nil, fmt.Errorf("%w: composite instructions", ErrInvalid)
		}

		length := int(binary.BigEndian.Uint16(data[offset:]))
		offset += 2

		if length > len(data)-offset {
			return nil, fmt.Errorf("%w: composite instruction length", ErrInvalid)
		}

		glyph.Instructions = append([]byte(nil), data[offset:offset+length]...)
	}

	return glyph, nil
}

func encodeComposite(data []byte, glyph *TrueTypeGlyph) ([]byte, error) {
	if len(glyph.Points) != 0 || len(glyph.EndPoints) != 0 || len(glyph.Components) > 4096 {
		return nil, fmt.Errorf("%w: mixed simple and composite glyph", ErrInvalid)
	}

	binary.BigEndian.PutUint16(data, 0xffff)

	for index, component := range glyph.Components {
		flags := component.Flags &^ (ComponentMore | ComponentInstructions | ComponentScale | ComponentXYScale | ComponentMatrix)

		if index+1 < len(glyph.Components) {
			flags |= ComponentMore
		} else if len(glyph.Instructions) > 0 {
			flags |= ComponentInstructions
		}

		matrix := component.Transform
		if matrix[1] != 0 || matrix[2] != 0 {
			flags |= ComponentMatrix
		} else if matrix[0] != matrix[3] {
			flags |= ComponentXYScale
		} else if matrix[0] != 16384 {
			flags |= ComponentScale
		}

		minimum := int32(0)
		maximum := int32(255)

		if flags&ComponentXY != 0 {
			minimum = -128
			maximum = 127
		}

		if component.Argument1 < minimum || component.Argument1 > maximum || component.Argument2 < minimum || component.Argument2 > maximum {
			flags |= ComponentWords
		}

		minimum = 0
		maximum = 65535

		if flags&ComponentXY != 0 {
			minimum = -32768
			maximum = 32767
		}

		if component.Argument1 < minimum || component.Argument1 > maximum || component.Argument2 < minimum || component.Argument2 > maximum {
			return nil, fmt.Errorf("%w: component argument range", ErrInvalid)
		}

		data = binary.BigEndian.AppendUint16(data, flags)
		data = binary.BigEndian.AppendUint16(data, component.GlyphID)

		if flags&ComponentWords != 0 {
			data = binary.BigEndian.AppendUint16(data, uint16(component.Argument1))
			data = binary.BigEndian.AppendUint16(data, uint16(component.Argument2))
		} else {
			data = append(data, byte(component.Argument1), byte(component.Argument2))
		}

		switch flags & (ComponentScale | ComponentXYScale | ComponentMatrix) {
		case ComponentScale:
			data = binary.BigEndian.AppendUint16(data, uint16(matrix[0]))
		case ComponentXYScale:
			data = binary.BigEndian.AppendUint16(data, uint16(matrix[0]))
			data = binary.BigEndian.AppendUint16(data, uint16(matrix[3]))
		case ComponentMatrix:
			for _, value := range matrix {
				data = binary.BigEndian.AppendUint16(data, uint16(value))
			}
		}
	}

	if len(glyph.Instructions) > 0 {
		data = binary.BigEndian.AppendUint16(data, uint16(len(glyph.Instructions)))
		data = append(data, glyph.Instructions...)
	}

	return data, nil
}
