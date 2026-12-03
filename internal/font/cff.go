package font

import (
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
	"strings"
)

type cffDictionary map[int][]float64

type cffPrivate struct {
	subroutines    [][]byte
	variationIndex int
	matrix         [6]float64
}

type cffFont struct {
	version     int
	charstrings [][]byte
	global      [][]byte
	private     []cffPrivate
	selection   []uint16
	store       *variationStore
	charset     []uint16
	strings     [][]byte
	cid         bool
	metadata    bool
}

var cffExpertCharsets = [][]uint16{
	{0, 1, 229, 230, 231, 232, 233, 234, 235, 236, 237, 238, 13, 14, 15, 99, 239, 240, 241, 242, 243, 244, 245, 246, 247, 248, 27, 28, 249, 250, 251, 252, 253, 254, 255, 256, 257, 258, 259, 260, 261, 262, 263, 264, 265, 266, 109, 110, 267, 268, 269, 270, 271, 272, 273, 274, 275, 276, 277, 278, 279, 280, 281, 282, 283, 284, 285, 286, 287, 288, 289, 290, 291, 292, 293, 294, 295, 296, 297, 298, 299, 300, 301, 302, 303, 304, 305, 306, 307, 308, 309, 310, 311, 312, 313, 314, 315, 316, 317, 318, 158, 155, 163, 319, 320, 321, 322, 323, 324, 325, 326, 150, 164, 169, 327, 328, 329, 330, 331, 332, 333, 334, 335, 336, 337, 338, 339, 340, 341, 342, 343, 344, 345, 346, 347, 348, 349, 350, 351, 352, 353, 354, 355, 356, 357, 358, 359, 360, 361, 362, 363, 364, 365, 366, 367, 368, 369, 370, 371, 372, 373, 374, 375, 376, 377, 378},
	{0, 1, 231, 232, 235, 236, 237, 238, 13, 14, 15, 99, 239, 240, 241, 242, 243, 244, 245, 246, 247, 248, 27, 28, 249, 250, 251, 253, 254, 255, 256, 257, 258, 259, 260, 261, 262, 263, 264, 265, 266, 109, 110, 267, 268, 269, 270, 272, 300, 301, 302, 305, 314, 315, 158, 155, 163, 320, 321, 322, 323, 324, 325, 326, 150, 164, 169, 327, 328, 329, 330, 331, 332, 333, 334, 335, 336, 337, 338, 339, 340, 341, 342, 343, 344, 345, 346},
}

func (font *Font) cff() (*cffFont, error) {
	data := font.tables["CFF "]
	version := 1

	if len(data) == 0 {
		data = font.tables["CFF2"]
		version = 2
	}

	if len(data) < 4 || int(data[0]) != version || data[1] != 0 {
		return nil, fmt.Errorf("%w: CFF header", ErrInvalid)
	}

	offset := int(data[2])
	result := &cffFont{version: version}

	var (
		dictionaryData []byte
		err            error
	)

	if version == 1 {
		if offset < 4 || offset > len(data) {
			return nil, fmt.Errorf("%w: CFF header size", ErrInvalid)
		}

		_, offset, err = cffIndex(data, offset, false)
		if err != nil {
			return nil, err
		}

		var dictionaries [][]byte

		dictionaries, offset, err = cffIndex(data, offset, false)
		if err != nil || len(dictionaries) != 1 {
			return nil, fmt.Errorf("%w: CFF top dictionary count", ErrInvalid)
		}

		dictionaryData = dictionaries[0]

		result.strings, offset, err = cffIndex(data, offset, false)
		if err != nil {
			return nil, err
		}
	} else {
		if len(data) < 5 || offset < 5 || offset > len(data) {
			return nil, fmt.Errorf("%w: CFF2 header size", ErrInvalid)
		}

		length := int(binary.BigEndian.Uint16(data[3:]))
		if length > len(data)-offset {
			return nil, fmt.Errorf("%w: CFF2 top dictionary", ErrInvalid)
		}

		dictionaryData = data[offset : offset+length]
		offset += length
	}

	result.global, _, err = cffIndex(data, offset, version == 2)
	if err != nil {
		return nil, err
	}

	dictionary, err := parseCFFDictionary(dictionaryData)
	if err != nil {
		return nil, err
	}

	_, result.cid = dictionary[1230]

	for operator := range dictionary {
		switch operator {
		case 5, 15, 16, 17, 18, 24, 1206, 1207, 1236, 1237:
			// Outline, charset, variation and subroutine data are translated.
		default:
			result.metadata = true
		}
	}

	if charstringType, exists := dictionary[1206]; exists && (len(charstringType) != 1 || charstringType[0] != 2) {
		return nil, fmt.Errorf("%w: CFF charstring type", ErrUnsupported)
	}

	charstringOffset, err := dictInteger(dictionary, 17, -1)
	if err != nil || charstringOffset < 0 {
		return nil, fmt.Errorf("%w: CFF CharStrings offset", ErrInvalid)
	}

	result.charstrings, _, err = cffIndex(data, charstringOffset, version == 2)
	if err != nil {
		return nil, err
	}

	if len(result.charstrings) != int(font.GlyphCount()) {
		return nil, fmt.Errorf("%w: CFF glyph count", ErrInvalid)
	}

	storeOffset, err := dictInteger(dictionary, 24, 0)
	if err != nil {
		return nil, err
	}

	if storeOffset != 0 {
		if version != 2 || storeOffset < 0 || storeOffset > len(data)-2 {
			return nil, fmt.Errorf("%w: CFF2 variation store offset", ErrInvalid)
		}

		result.store, err = parseVariationStore(data[storeOffset+2:])
		if err != nil {
			return nil, err
		}
	}

	matrix, err := cffMatrix(dictionary, [6]float64{0.001, 0, 0, 0.001, 0, 0})
	if err != nil {
		return nil, err
	}

	for index := range matrix {
		matrix[index] *= float64(font.UnitsPerEm())
	}

	arrayOffset, err := dictInteger(dictionary, 1236, 0)
	if err != nil {
		return nil, err
	}

	if arrayOffset == 0 {
		private, privateErr := readCFFPrivate(data, dictionary, version, matrix)
		if privateErr != nil {
			return nil, privateErr
		}

		result.private = []cffPrivate{private}
	} else {
		array, _, arrayErr := cffIndex(data, arrayOffset, version == 2)
		if arrayErr != nil || len(array) == 0 || len(array) > 65535 {
			return nil, fmt.Errorf("%w: CFF FDArray", ErrInvalid)
		}

		result.private = make([]cffPrivate, len(array))

		for index, record := range array {
			fontDictionary, dictionaryErr := parseCFFDictionary(record)
			if dictionaryErr != nil {
				return nil, dictionaryErr
			}

			localMatrix, matrixErr := cffMatrix(fontDictionary, [6]float64{1, 0, 0, 1, 0, 0})
			if matrixErr != nil {
				return nil, matrixErr
			}

			private, privateErr := readCFFPrivate(data, fontDictionary, version, multiplyMatrix(matrix, localMatrix))
			if privateErr != nil {
				return nil, privateErr
			}

			result.private[index] = private
		}
	}

	selectionOffset, err := dictInteger(dictionary, 1237, 0)
	if err != nil {
		return nil, err
	}

	result.selection = make([]uint16, len(result.charstrings))

	if selectionOffset != 0 {
		err = readFDSelect(data, selectionOffset, result.selection, len(result.private))
		if err != nil {
			return nil, err
		}
	} else if len(result.private) != 1 {
		return nil, fmt.Errorf("%w: CFF missing FDSelect", ErrInvalid)
	}

	if version == 1 {
		charsetOffset, charsetErr := dictInteger(dictionary, 15, 0)
		if charsetErr != nil {
			return nil, charsetErr
		}

		result.charset, err = readCharset(data, charsetOffset, len(result.charstrings))
		if err != nil {
			return nil, err
		}
	}

	return result, nil
}

func cffIndex(data []byte, offset int, wide bool) ([][]byte, int, error) {
	width := 2

	if wide {
		width = 4
	}

	if offset < 0 || offset > len(data)-width {
		return nil, 0, fmt.Errorf("%w: CFF INDEX count", ErrInvalid)
	}

	count := int(binary.BigEndian.Uint16(data[offset:]))

	if wide {
		count = BoundedUint32(data[offset:])
	}

	offset += width

	if count == 0 {
		return nil, offset, nil
	}

	if offset >= len(data) {
		return nil, 0, fmt.Errorf("%w: CFF INDEX offset size", ErrInvalid)
	}

	size := int(data[offset])
	offset++

	if size < 1 || size > 4 || count > 1000000 || count+1 > (len(data)-offset)/size {
		return nil, 0, fmt.Errorf("%w: CFF INDEX offsets", ErrInvalid)
	}

	start := offset + (count+1)*size
	previous := 0
	objects := make([][]byte, count)

	for index := 0; index <= count; index++ {
		var unsigned uint32

		for _, next := range data[offset+index*size : offset+(index+1)*size] {
			unsigned = unsigned<<8 | uint32(next)
		}

		if unsigned == 0 || uint64(unsigned-1) > uint64(len(data)-start) {
			return nil, 0, fmt.Errorf("%w: CFF INDEX object offset", ErrInvalid)
		}

		value := int(unsigned)
		if value < 1 || value-1 > len(data)-start || (index == 0 && value != 1) || (index > 0 && value < previous) {
			return nil, 0, fmt.Errorf("%w: CFF INDEX object offset", ErrInvalid)
		}

		if index > 0 {
			objects[index-1] = data[start+previous-1 : start+value-1]
		}

		previous = value
	}

	return objects, start + previous - 1, nil
}

func parseCFFDictionary(data []byte) (cffDictionary, error) {
	result := make(cffDictionary)
	stack := make([]float64, 0, 48)

	for offset := 0; offset < len(data); {
		value := data[offset]
		if value >= 32 || value == 28 || value == 29 || value == 30 || value == 255 {
			number, next, err := cffNumber(data, offset, true)
			if err != nil {
				return nil, err
			}

			stack = append(stack, number)
			offset = next

			if len(stack) > 513 {
				return nil, fmt.Errorf("%w: CFF dictionary operand limit", ErrInvalid)
			}

			continue
		}

		offset++
		operator := int(value)

		if value == 12 {
			if offset >= len(data) {
				return nil, fmt.Errorf("%w: CFF escaped dictionary operator", ErrInvalid)
			}

			operator = 1200 + int(data[offset])
			offset++
		}

		result[operator] = append([]float64(nil), stack...)
		stack = stack[:0]
	}

	if len(stack) != 0 {
		return nil, fmt.Errorf("%w: unfinished CFF dictionary", ErrInvalid)
	}

	return result, nil
}

func cffNumber(data []byte, offset int, dictionary bool) (float64, int, error) {
	value := data[offset]
	offset++

	switch {
	case value >= 32 && value <= 246:
		return float64(int(value) - 139), offset, nil
	case value >= 247 && value <= 254:
		if offset < len(data) {
			number := (int(value)-247)*256 + int(data[offset]) + 108

			if value >= 251 {
				number = -(int(value)-251)*256 - int(data[offset]) - 108
			}

			return float64(number), offset + 1, nil
		}
	case value == 28:
		if offset <= len(data)-2 {
			return float64(int16(binary.BigEndian.Uint16(data[offset:]))), offset + 2, nil
		}
	case value == 29 && dictionary:
		if offset <= len(data)-4 {
			return float64(int32(binary.BigEndian.Uint32(data[offset:]))), offset + 4, nil
		}
	case value == 255 && !dictionary:
		if offset <= len(data)-4 {
			return fixed(data[offset:]), offset + 4, nil
		}
	case value == 30 && dictionary:
		var text strings.Builder

		for offset < len(data) && text.Len() < 64 {
			packed := data[offset]
			offset++

			nibbles := [2]byte{packed >> 4, packed & 15}

			for _, nibble := range nibbles {
				switch {
				case nibble <= 9:
					text.WriteByte('0' + nibble)
				case nibble == 10:
					text.WriteByte('.')
				case nibble == 11:
					text.WriteByte('e')
				case nibble == 12:
					text.WriteString("e-")
				case nibble == 14:
					text.WriteByte('-')
				case nibble == 15:
					number, err := strconv.ParseFloat(text.String(), 64)
					if err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
						return 0, 0, fmt.Errorf("%w: CFF real number", ErrInvalid)
					}

					return number, offset, nil
				default:
					return 0, 0, fmt.Errorf("%w: CFF real nibble", ErrInvalid)
				}
			}
		}
	}

	return 0, 0, fmt.Errorf("%w: CFF number", ErrInvalid)
}

func dictInteger(dictionary cffDictionary, operator, fallback int) (int, error) {
	values, exists := dictionary[operator]
	if !exists {
		return fallback, nil
	}

	if len(values) != 1 || values[0] != math.Trunc(values[0]) || values[0] < -1 || values[0] > MaxSize {
		return 0, fmt.Errorf("%w: CFF integer operand", ErrInvalid)
	}

	return int(values[0]), nil
}

func readCFFPrivate(data []byte, dictionary cffDictionary, version int, matrix [6]float64) (cffPrivate, error) {
	result := cffPrivate{matrix: matrix}

	values, exists := dictionary[18]
	if !exists {
		return result, nil
	}

	if len(values) != 2 || values[0] < 0 || values[1] < 0 || values[0] > float64(len(data)) || values[1] > float64(len(data))-values[0] || values[0] != math.Trunc(values[0]) || values[1] != math.Trunc(values[1]) {
		return result, fmt.Errorf("%w: CFF Private range", ErrInvalid)
	}

	size := int(values[0])
	offset := int(values[1])

	private, err := parseCFFDictionary(data[offset : offset+size])
	if err != nil {
		return result, err
	}

	result.variationIndex, err = dictInteger(private, 22, 0)
	if err != nil || result.variationIndex < 0 {
		return result, fmt.Errorf("%w: CFF private vsindex", ErrInvalid)
	}

	subroutines, err := dictInteger(private, 19, 0)
	if err != nil {
		return result, err
	}

	if subroutines > 0 {
		result.subroutines, _, err = cffIndex(data, offset+subroutines, version == 2)
	}

	return result, err
}

func cffMatrix(dictionary cffDictionary, fallback [6]float64) ([6]float64, error) {
	values, exists := dictionary[1207]
	if !exists {
		return fallback, nil
	}

	if len(values) != 6 {
		return fallback, fmt.Errorf("%w: CFF FontMatrix", ErrInvalid)
	}

	result := [6]float64{}
	copy(result[:], values)

	return result, nil
}

func multiplyMatrix(left, right [6]float64) [6]float64 {
	return [6]float64{left[0]*right[0] + left[2]*right[1], left[1]*right[0] + left[3]*right[1], left[0]*right[2] + left[2]*right[3], left[1]*right[2] + left[3]*right[3], left[0]*right[4] + left[2]*right[5] + left[4], left[1]*right[4] + left[3]*right[5] + left[5]}
}

func readFDSelect(data []byte, offset int, selection []uint16, fonts int) error {
	if offset < 0 || offset >= len(data) {
		return fmt.Errorf("%w: CFF FDSelect offset", ErrInvalid)
	}

	format := data[offset]
	offset++

	switch format {
	case 0:
		if len(selection) > len(data)-offset {
			return fmt.Errorf("%w: CFF FDSelect array", ErrInvalid)
		}

		for index := range selection {
			selection[index] = uint16(data[offset+index])
		}
	case 3, 4:
		width := 2
		recordSize := 3

		if format == 4 {
			width = 4
			recordSize = 6
		}

		if offset > len(data)-width {
			return fmt.Errorf("%w: CFF FDSelect range count", ErrInvalid)
		}

		count := int(binary.BigEndian.Uint16(data[offset:]))

		if format == 4 {
			count = BoundedUint32(data[offset:])
		}

		offset += width
		if count == 0 || count > (len(data)-offset-width)/recordSize {
			return fmt.Errorf("%w: CFF FDSelect ranges", ErrInvalid)
		}

		for index := range count {
			record := data[offset+index*recordSize:]

			first := int(binary.BigEndian.Uint16(record))
			next := int(binary.BigEndian.Uint16(record[recordSize:]))
			selected := uint16(record[2])

			if format == 4 {
				first = BoundedUint32(record)
				next = BoundedUint32(record[recordSize:])
				selected = binary.BigEndian.Uint16(record[4:])
			}

			if (index == 0 && first != 0) || first >= next || next > len(selection) || (index == count-1 && next != len(selection)) {
				return fmt.Errorf("%w: CFF FDSelect range order", ErrInvalid)
			}

			for glyph := first; glyph < next; glyph++ {
				selection[glyph] = selected
			}
		}
	default:
		return fmt.Errorf("%w: CFF FDSelect format %d", ErrUnsupported, format)
	}

	for _, selected := range selection {
		if int(selected) >= fonts {
			return fmt.Errorf("%w: CFF FDSelect font index", ErrInvalid)
		}
	}

	return nil
}

func readCharset(data []byte, offset, count int) ([]uint16, error) {
	result := make([]uint16, count)

	if offset == 0 {
		if count > 229 {
			return nil, fmt.Errorf("%w: CFF ISOAdobe charset size", ErrInvalid)
		}

		for index := range result {
			result[index] = uint16(index)
		}

		return result, nil
	}

	if offset == 1 || offset == 2 {
		charset := cffExpertCharsets[offset-1]
		if count > len(charset) {
			return nil, fmt.Errorf("%w: CFF Expert charset size", ErrInvalid)
		}

		copy(result, charset[:count])

		return result, nil
	}

	if offset < 0 || offset >= len(data) {
		return nil, fmt.Errorf("%w: CFF charset offset", ErrInvalid)
	}

	format := data[offset]
	offset++

	for glyph := 1; glyph < count; {
		if offset > len(data)-2 {
			return nil, fmt.Errorf("%w: CFF charset record", ErrInvalid)
		}

		first := int(binary.BigEndian.Uint16(data[offset:]))
		offset += 2
		remaining := 0

		if format == 1 {
			if offset >= len(data) {
				return nil, fmt.Errorf("%w: CFF charset range", ErrInvalid)
			}

			remaining = int(data[offset])
			offset++
		} else if format == 2 {
			if offset > len(data)-2 {
				return nil, fmt.Errorf("%w: CFF charset range", ErrInvalid)
			}

			remaining = int(binary.BigEndian.Uint16(data[offset:]))
			offset += 2
		} else if format != 0 {
			return nil, fmt.Errorf("%w: CFF charset format", ErrInvalid)
		}

		if remaining >= count-glyph || first+remaining > 65535 {
			return nil, fmt.Errorf("%w: CFF charset range length", ErrInvalid)
		}

		for index := 0; index <= remaining; index++ {
			result[glyph] = uint16(first + index)
			glyph++
		}
	}

	return result, nil
}
