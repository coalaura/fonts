package woff2

import (
	"encoding/binary"
	"fmt"

	"github.com/coalaura/fonts/internal/font"
)

type cursor struct {
	data   []byte
	offset int
	err    error
}

func (input *cursor) take(count int) []byte {
	if input.err != nil {
		return nil
	}

	if count < 0 || count > len(input.data)-input.offset {
		input.err = fmt.Errorf("%w: truncated WOFF2 stream", font.ErrInvalid)

		return nil
	}

	result := input.data[input.offset : input.offset+count]
	input.offset += count

	return result
}

func (input *cursor) byte() byte {
	data := input.take(1)
	if len(data) == 0 {
		return 0
	}

	return data[0]
}

func (input *cursor) uint16() uint16 {
	data := input.take(2)
	if len(data) == 0 {
		return 0
	}

	return binary.BigEndian.Uint16(data)
}

func (input *cursor) uint32() uint32 {
	data := input.take(4)
	if len(data) == 0 {
		return 0
	}

	return binary.BigEndian.Uint32(data)
}

func (input *cursor) base128() uint32 {
	var result uint32

	for index := range 5 {
		value := input.byte()
		if (index == 0 && value == 0x80) || result&0xfe000000 != 0 {
			input.err = fmt.Errorf("%w: UIntBase128 overflow or leading zero", font.ErrInvalid)

			return 0
		}

		result = result<<7 | uint32(value&0x7f)

		if value&0x80 == 0 {
			return result
		}
	}

	input.err = fmt.Errorf("%w: UIntBase128 length", font.ErrInvalid)

	return 0
}

func (input *cursor) uint255() uint16 {
	value := input.byte()

	switch value {
	case 253:
		return input.uint16()
	case 254:
		return uint16(input.byte()) + 506
	case 255:
		return uint16(input.byte()) + 253
	default:
		return uint16(value)
	}
}

func appendBase128(data []byte, value uint32) []byte {
	shift := 28

	for shift > 0 && value>>shift == 0 {
		shift -= 7
	}

	for shift > 0 {
		data = append(data, byte(value>>shift)&0x7f|0x80)
		shift -= 7
	}

	return append(data, byte(value)&0x7f)
}

func append255(data []byte, value uint16) []byte {
	switch {
	case value < 253:
		return append(data, byte(value))
	case value < 506:
		return append(data, 255, byte(value-253))
	case value < 762:
		return append(data, 254, byte(value-506))
	default:
		data = append(data, 253)

		return binary.BigEndian.AppendUint16(data, value)
	}
}
